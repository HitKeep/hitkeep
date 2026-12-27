package worker

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strconv"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/appurl"
	"hitkeep/database"
	"hitkeep/hklog"
	"hitkeep/mailables"
	"hitkeep/mailer"
	opportunitysvc "hitkeep/opportunities"
	"hitkeep/reporting"
)

// ReportContentRequest contains the recipient- and occurrence-specific inputs
// needed to build the same report content for scheduled delivery, preview, and
// test sends.
type ReportContentRequest struct {
	Report          *api.ReportDefinition
	RecipientUserID uuid.UUID
	RecipientLocale string
	SelfContained   bool
	ScheduledFor    time.Time
	PeriodStart     time.Time
	PeriodEnd       time.Time
}

// ReportContentBuilder produces report mailables without sending or persisting
// them. Keeping content generation separate from transport prevents previews
// and test sends from drifting away from scheduled delivery.
type ReportContentBuilder struct {
	shared                *database.Store
	resolveAnalyticsStore func(context.Context, uuid.UUID) (*database.Store, error)
	pubURL                string
}

func NewReportContentBuilder(
	shared *database.Store,
	resolveAnalyticsStore func(context.Context, uuid.UUID) (*database.Store, error),
	pubURL string,
) *ReportContentBuilder {
	return &ReportContentBuilder{shared: shared, resolveAnalyticsStore: resolveAnalyticsStore, pubURL: pubURL}
}

func (w *ReportWorker) runScheduleScanner(ctx context.Context) {
	w.Run(ctx)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			w.RunAt(ctx, now.UTC())
		}
	}
}

func (w *ReportWorker) RunAt(ctx context.Context, now time.Time) {
	if w.mailer == nil {
		hklog.LoggerFromContext(ctx).Debug("ReportWorker: mail delivery unavailable")
		return
	}
	shared := w.tenantMgr.Shared()
	if shared.ReportChangesPaused(ctx) {
		return
	}
	if err := shared.RecoverStaleReportDeliveries(ctx, now); err != nil {
		hklog.LoggerFromContext(ctx).Error("ReportWorker: failed to recover interrupted deliveries", "error_code", "delivery_recovery_failed")
		return
	}
	if _, err := shared.ClaimDueReportRuns(ctx, now); err != nil {
		hklog.LoggerFromContext(ctx).Error("ReportWorker: failed to claim due schedules", "error_code", "schedule_claim_failed")
		return
	}
	deliveryIDs, err := shared.ListDueReportDeliveries(ctx, now, 100)
	if err != nil {
		hklog.LoggerFromContext(ctx).Error("ReportWorker: failed to list due deliveries", "error_code", "delivery_list_failed")
		return
	}
	for _, deliveryID := range deliveryIDs {
		if ctx.Err() != nil {
			return
		}
		claimed, err := shared.ClaimReportDelivery(ctx, deliveryID, now)
		if err != nil || !claimed {
			continue
		}
		w.processNamedDelivery(ctx, deliveryID, now)
	}
}

func (w *ReportWorker) processNamedDelivery(ctx context.Context, deliveryID uuid.UUID, now time.Time) {
	shared := w.tenantMgr.Shared()
	delivery, err := shared.GetPendingReportDelivery(ctx, deliveryID)
	if err != nil {
		_ = shared.MarkReportDeliverySkipped(ctx, deliveryID, "delivery_state_unavailable", now)
		return
	}
	canAccess := false
	if delivery.RecipientKind == api.ReportRecipientKindMember && delivery.RecipientUserID != nil {
		canAccess, err = shared.RecipientCanAccessReportSites(ctx, delivery.Report, *delivery.RecipientUserID)
	} else if delivery.RecipientKind == api.ReportRecipientKindExternal {
		if !w.allowsExternalReportRecipient(ctx, delivery.Report) {
			_ = shared.MarkReportDeliverySkipped(ctx, deliveryID, "plan_upgrade_required", now)
			_ = shared.FinalizeReportRun(ctx, delivery.RunID, now)
			hklog.LoggerFromContext(ctx).Debug("ReportWorker: skipped external recipient without plan entitlement", "report_id", delivery.ReportID, "delivery_id", deliveryID, "recipient_id", delivery.RecipientID)
			return
		}
		canAccess, err = shared.ExternalRecipientCanAccessReportSites(ctx, delivery.Report)
	}
	if err != nil || !canAccess {
		_ = shared.MarkReportDeliverySkipped(ctx, deliveryID, "site_access_lost", now)
		_ = shared.FinalizeReportRun(ctx, delivery.RunID, now)
		hklog.LoggerFromContext(ctx).Debug("ReportWorker: skipped ineligible recipient", "report_id", delivery.ReportID, "delivery_id", deliveryID, "recipient_id", delivery.RecipientID)
		return
	}

	recipientUserID := uuid.Nil
	if delivery.RecipientUserID != nil {
		recipientUserID = *delivery.RecipientUserID
	}
	email, shouldSend, err := w.contentBuilder().Build(ctx, ReportContentRequest{
		Report: delivery.Report, RecipientUserID: recipientUserID, RecipientLocale: delivery.RecipientLocale,
		SelfContained: delivery.RecipientKind == api.ReportRecipientKindExternal,
		ScheduledFor:  delivery.ScheduledFor, PeriodStart: delivery.PeriodStart, PeriodEnd: delivery.PeriodEnd,
	})
	if err != nil {
		_ = shared.MarkReportDeliverySkipped(ctx, deliveryID, "content_unavailable", now)
		_ = shared.FinalizeReportRun(ctx, delivery.RunID, now)
		hklog.LoggerFromContext(ctx).Warn("ReportWorker: report content unavailable", "report_id", delivery.ReportID, "delivery_id", deliveryID, "error_code", "content_unavailable")
		return
	}
	if !shouldSend {
		_ = shared.MarkReportDeliverySkipped(ctx, deliveryID, "empty_report_suppressed", now)
		_ = shared.FinalizeReportRun(ctx, delivery.RunID, now)
		hklog.LoggerFromContext(ctx).Debug("ReportWorker: suppressed empty report", "report_id", delivery.ReportID, "delivery_id", deliveryID)
		return
	}

	token := reporting.UnsubscribeToken(w.tokenSecret, delivery.ReportID, delivery.RecipientID)
	tokenHash := reporting.UnsubscribeTokenHash(token)
	if err := shared.SetReportRecipientTokenHash(ctx, delivery.RecipientID, tokenHash); err != nil {
		_ = shared.MarkReportDeliverySkipped(ctx, deliveryID, "unsubscribe_unavailable", now)
		_ = shared.FinalizeReportRun(ctx, delivery.RunID, now)
		return
	}
	unsubscribeURL := appurl.Path(w.pubURL, "/api/reports/unsubscribe/"+url.PathEscape(token))
	email = mailables.WithReportUnsubscribe(email, unsubscribeURL)
	options := mailer.SendOptions{
		MessageID: delivery.MessageID,
		Headers: map[string]string{
			"List-Unsubscribe":      "<" + unsubscribeURL + ">",
			"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
			"Auto-Submitted":        "auto-generated",
		},
	}
	if err := w.mailer.SendWithOptions(delivery.RecipientEmail, email, options); err != nil {
		code := "smtp_send_failed"
		if errors.Is(err, mailer.ErrMailerDisabled) {
			code = "smtp_unavailable"
		}
		details := mailer.DescribeError(err)
		_ = shared.MarkReportDeliveryFailed(ctx, deliveryID, delivery.AttemptCount, code, now)
		_ = shared.FinalizeReportRun(ctx, delivery.RunID, now)
		hklog.LoggerFromContext(ctx).Warn("ReportWorker: mail delivery failed", "report_id", delivery.ReportID, "run_id", delivery.RunID, "delivery_id", deliveryID, "recipient_id", delivery.RecipientID, reportMailFailureLogAttr(delivery.RecipientKind, delivery.MessageID, delivery.AttemptCount, code, details))
		return
	}
	_ = shared.MarkReportDeliveryAccepted(ctx, deliveryID, now)
	_ = shared.FinalizeReportRun(ctx, delivery.RunID, now)
	hklog.LoggerFromContext(ctx).Debug("ReportWorker: delivery accepted by mail server", "report_id", delivery.ReportID, "run_id", delivery.RunID, "delivery_id", deliveryID, "recipient_id", delivery.RecipientID)
}

func reportMailFailureLogAttr(recipientKind api.ReportRecipientKind, messageID string, attempt int, code string, details mailer.ErrorDetails) slog.Attr {
	return slog.Group("mail",
		"recipient_kind", recipientKind,
		"message_id", messageID,
		"attempt", attempt,
		"error_code", code,
		"error_stage", details.Stage,
		"error_kind", details.Kind,
		"error_message", details.Message,
		"smtp_code", details.SMTPCode,
	)
}

func (w *ReportWorker) allowsExternalReportRecipient(ctx context.Context, report *api.ReportDefinition) bool {
	if report == nil || report.TenantID == nil {
		return false
	}
	return w.limits == nil || w.limits.AllowsExternalReportRecipients(ctx, uuid.Nil, *report.TenantID)
}

func (w *ReportWorker) contentBuilder() *ReportContentBuilder {
	return NewReportContentBuilder(w.tenantMgr.Shared(), w.resolveAnalyticsStore, w.pubURL)
}

func (b *ReportContentBuilder) Build(ctx context.Context, request ReportContentRequest) (mailer.Mailable, bool, error) {
	report := request.Report
	if report == nil || b == nil || b.shared == nil || b.resolveAnalyticsStore == nil {
		return nil, false, errors.New("report content dependencies unavailable")
	}
	sites, err := b.shared.ResolveReportSites(ctx, report, request.RecipientUserID)
	if err != nil {
		return nil, false, err
	}
	if len(sites) == 0 {
		return nil, false, nil
	}
	locale := request.RecipientLocale
	schedule := report.Schedule
	frequency := string(schedule.Frequency)
	freqLabel := mailables.LocalizedReportFrequencyLabel(locale, frequency)
	periodLabel := localizedScheduledPeriodLabel(locale, schedule, request.PeriodStart, request.PeriodEnd)
	var settingsURL string
	if !request.SelfContained && report.ID != uuid.Nil {
		settingsURL = appurl.Path(b.pubURL, "/settings/reports") + "?report=" + report.ID.String()
	}

	switch report.Preset {
	case api.ReportPresetSiteSummary, api.ReportPresetPortfolioDigest:
		start, end, priorStart, priorEnd, err := reporting.PeriodBounds(schedule, request.ScheduledFor)
		if err != nil {
			return nil, false, err
		}
		// Use the actual delivery window for totals and links. Do not compare
		// it to a different schedule if the definition changed after a claim.
		compare := start.Equal(request.PeriodStart) && end.Equal(request.PeriodEnd)
		portfolio := report.Preset == api.ReportPresetPortfolioDigest
		entries := make([]mailables.DigestSiteEntry, 0, len(sites))
		available := 0
		for _, site := range sites {
			store, err := b.resolveAnalyticsStore(ctx, site.ID)
			var current, previous mailables.ReportStats
			if err == nil {
				current, err = reportStats(ctx, store, site.ID, request.RecipientUserID, request.PeriodStart, request.PeriodEnd,
					database.ReportStatsSections{Rankings: !portfolio, Goals: true})
			}
			if err == nil && compare {
				previous, err = reportStats(ctx, store, site.ID, request.RecipientUserID, priorStart, priorEnd,
					database.ReportStatsSections{Goals: portfolio})
			}
			if err != nil {
				if !portfolio || ctx.Err() != nil {
					return nil, false, err
				}
				entries = append(entries, mailables.DigestSiteEntry{Domain: site.Domain, Unavailable: true})
				continue
			}

			var dashURL string
			if !request.SelfContained {
				dashURL = b.reportDashboardURL(site.ID, schedule, request.PeriodStart, request.PeriodEnd)
			}
			if !portfolio {
				loc, err := time.LoadLocation(schedule.Timezone)
				if err != nil {
					return nil, false, err
				}
				period := mailables.ReportPeriod{Start: request.PeriodStart.In(loc), End: request.PeriodEnd.In(loc)}
				previous.Unavailable = !compare
				if compare {
					period.PreviousLabel = reportPeriodLabel(locale, schedule.Frequency, priorStart.In(loc), priorEnd.In(loc))
				}
				if !request.SelfContained && current.Pageviews > 0 && schedule.Frequency == api.ReportFrequencyWeekly {
					// The chart is optional. Missing or incomplete data falls back to period totals.
					period.Days, err = store.GetDailyPageviewsForPeriod(ctx, site.ID, period.Start, period.End)
					if err != nil {
						if ctx.Err() != nil {
							return nil, false, ctx.Err()
						}
						period.Days = nil
					}
				}
				return mailables.NewSiteAnalyticsReport(locale, site.Domain, periodLabel, freqLabel,
					dashURL, settingsURL, current, previous, period), true, nil
			}
			available++
			entries = append(entries, mailables.DigestSiteEntry{
				Domain: site.Domain, DashURL: dashURL, PreviousUnavailable: !compare,
				Pageviews: current.Pageviews, PrevPageviews: previous.Pageviews,
				Sessions: current.Sessions, PrevSessions: previous.Sessions,
				Goals: goalCompletions(current.Goals), PrevGoals: goalCompletions(previous.Goals),
			})
		}
		if available == 0 {
			return nil, false, nil
		}
		var dashboardURL string
		if !request.SelfContained {
			dashboardURL = appurl.Path(b.pubURL, "/dashboard")
		}
		return mailables.NewAnalyticsDigestWithSubjectLabel(locale, periodLabel,
			mailables.LocalizedDigestFrequencyLabel(locale, frequency), mailables.LocalizedDigestSubjectFrequencyLabel(locale, frequency),
			dashboardURL, settingsURL, entries), true, nil

	case api.ReportPresetOpportunityBrief:
		site := sites[0]
		preview, err := opportunitysvc.SelectDigestPreviewForSite(ctx, b.shared, opportunitysvc.DigestPreviewForSiteInput{
			SiteID: site.ID, Frequency: report.Schedule.Frequency,
		})
		if err != nil {
			return nil, false, err
		}
		if !preview.ShouldSend {
			return nil, false, nil
		}
		opportunitiesURL := b.reportPageURL("/opportunities", site.ID, report.Schedule, request.PeriodStart, request.PeriodEnd)
		if request.SelfContained {
			opportunitiesURL = ""
		}
		return mailables.NewOpportunityDigestWithSubjectLabel(request.RecipientLocale, site.Domain, periodLabel,
			freqLabel, freqLabel, opportunitiesURL, settingsURL, preview), true, nil
	default:
		return nil, false, nil
	}
}

func reportStats(ctx context.Context, store *database.Store, siteID, userID uuid.UUID, start, end time.Time, sections database.ReportStatsSections) (mailables.ReportStats, error) {
	stats, err := store.GetReportStats(ctx, api.AnalyticsParams{
		SiteID: siteID, UserID: userID, Start: start, End: inclusivePeriodEnd(start, end),
	}, sections)
	if err != nil {
		return mailables.ReportStats{}, err
	}
	return mailables.ReportStats{
		Pageviews: stats.TotalPageviews, Sessions: stats.UniqueSessions,
		BounceRate: stats.BounceRate, AvgSessionDuration: stats.AvgSessionDuration,
		TopPages: stats.TopPages, TopReferrers: stats.TopReferrers, Goals: stats.Goals,
	}, nil
}

func goalCompletions(goals []api.GoalStats) int {
	total := 0
	for _, goal := range goals {
		total += goal.Conversions
	}
	return total
}

func localizedScheduledPeriodLabel(locale string, schedule api.ReportSchedule, start, end time.Time) string {
	loc, err := time.LoadLocation(schedule.Timezone)
	if err != nil {
		loc = time.UTC
	}
	start = start.In(loc)
	end = end.In(loc)
	return reportPeriodLabel(locale, schedule.Frequency, start, end)
}

func (b *ReportContentBuilder) reportDashboardURL(siteID uuid.UUID, schedule api.ReportSchedule, start, end time.Time) string {
	return b.reportPageURL("/dashboard", siteID, schedule, start, end)
}

func (b *ReportContentBuilder) reportPageURL(path string, siteID uuid.UUID, schedule api.ReportSchedule, start, end time.Time) string {
	loc, err := time.LoadLocation(schedule.Timezone)
	if err != nil {
		loc = time.UTC
	}
	query := url.Values{}
	query.Set("site", siteID.String())
	query.Set("from", start.In(loc).Format(time.DateOnly))
	query.Set("to", end.Add(-time.Nanosecond).In(loc).Format(time.DateOnly))
	query.Set("report", strconv.FormatBool(true))
	return appurl.Path(b.pubURL, path) + "?" + query.Encode()
}
