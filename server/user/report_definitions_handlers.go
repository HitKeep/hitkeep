package user

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/appurl"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/mailables"
	"hitkeep/mailer"
	"hitkeep/reporting"
	"hitkeep/server/shared"
	"hitkeep/worker"
)

func decodeReportJSON(w http.ResponseWriter, r *http.Request, target any) error {
	return json.UnmarshalReadStrict(http.MaxBytesReader(w, r.Body, 1<<20), target)
}

func writeReportError(ctx context.Context, w http.ResponseWriter, status int, code, message string) {
	shared.WriteJSON(ctx, w, status, map[string]string{"code": code, "message": message})
}

func writeReportChanged(w http.ResponseWriter, r *http.Request) {
	writeReportError(r.Context(), w, http.StatusConflict, "report_changed", "The report or recipient preferences changed. Reload the report and try again.")
}

func (h *handler) handleReportGetAction() http.HandlerFunc {
	runs := h.ctx.Handler(shared.HandlerConfig{RequireAuth: true, RateLimiter: h.ctx.ApiLimiter}, h.handleListReportRuns())
	unsubscribe := h.ctx.Handler(shared.HandlerConfig{RateLimiter: h.ctx.ApiLimiter}, h.handleUnsubscribeReport())
	return func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("report_id") == "unsubscribe" {
			r.SetPathValue("opaque_token", r.PathValue("action"))
			unsubscribe.ServeHTTP(w, r)
			return
		}
		if r.PathValue("action") == "runs" {
			runs.ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
	}
}

func (h *handler) handleReportPostAction() http.HandlerFunc {
	testSend := h.ctx.Handler(shared.HandlerConfig{RequireAuth: true, HumanOnly: true, RateLimiter: h.ctx.ApiLimiter}, h.handleTestSendReport())
	resubscribe := h.ctx.Handler(shared.HandlerConfig{RequireAuth: true, HumanOnly: true, RateLimiter: h.ctx.ApiLimiter}, h.handleResubscribeReport())
	unsubscribe := h.ctx.Handler(shared.HandlerConfig{RateLimiter: h.ctx.ApiLimiter}, h.handleUnsubscribeReport())
	return func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("report_id") == "unsubscribe" {
			r.SetPathValue("opaque_token", r.PathValue("action"))
			unsubscribe.ServeHTTP(w, r)
			return
		}
		switch r.PathValue("action") {
		case "test-send":
			testSend.ServeHTTP(w, r)
		case "resubscribe":
			resubscribe.ServeHTTP(w, r)
		default:
			http.NotFound(w, r)
		}
	}
}

func (h *handler) handleListReports() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		reports, err := h.ctx.Store.ListReportDefinitions(r.Context(), userID)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to list reports", "user_id", userID, "error_code", "report_list_failed")
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, reports)
	}
}

func (h *handler) handleCreateReport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		var req api.CreateReportRequest
		if err := decodeReportJSON(w, r, &req); err != nil {
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_request", "Invalid report definition")
			return
		}
		var err error
		req, err = h.canonicalizeReportRecipients(r, req, nil)
		if err != nil {
			writeReportAuthorizationError(r.Context(), w, err)
			return
		}
		if req.Status == api.ReportStatusActive && h.ctx.Mailer == nil {
			writeReportError(r.Context(), w, http.StatusConflict, "mail_unavailable", "Mail delivery is unavailable; save this report as a draft")
			return
		}
		if _, err := h.authorizeReportRequest(r, userID, req, nil); err != nil {
			writeReportAuthorizationError(r.Context(), w, err)
			return
		}
		report, err := h.ctx.Store.CreateReportDefinition(r.Context(), userID, req, h.ctx.Config.JWTSecret)
		if err != nil {
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_report", err.Error())
			return
		}
		if report.TenantID != nil {
			h.appendReportAudit(r, *report.TenantID, userID, report.ID, "report.created", "Report created")
		}
		h.sendUnsentReportConfirmations(r, report.ID, h.reportRecipientLocale(r, userID))
		if refreshed, refreshErr := h.ctx.Store.GetReportDefinition(r.Context(), report.ID); refreshErr == nil {
			report = refreshed
		}
		shared.WriteJSON(r.Context(), w, http.StatusCreated, report)
	}
}

func (h *handler) handleGetReport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reportID, ok := reportIDFromPath(w, r)
		if !ok {
			return
		}
		userID := shared.GetUserIDFromContext(r)
		allowed, err := h.ctx.Store.CanViewReport(r.Context(), reportID, userID)
		if err != nil || !allowed {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		report, err := h.ctx.Store.GetReportDefinition(r.Context(), reportID)
		if err != nil {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		manageable, manageErr := h.ctx.Store.CanManageReport(r.Context(), reportID, userID)
		if manageErr != nil || !manageable {
			report.Recipients = currentReportRecipient(report.Recipients, userID)
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, report)
	}
}

func (h *handler) handleUpdateReport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reportID, ok := reportIDFromPath(w, r)
		if !ok {
			return
		}
		userID := shared.GetUserIDFromContext(r)
		allowed, err := h.ctx.Store.CanManageReport(r.Context(), reportID, userID)
		if err != nil || !allowed {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		var patch api.UpdateReportRequest
		if err := decodeReportJSON(w, r, &patch); err != nil {
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_request", "Invalid report update")
			return
		}
		current, err := h.ctx.Store.GetReportDefinition(r.Context(), reportID)
		if err != nil {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		var report *api.ReportDefinition
		var externalRecipientsAllowed bool
		switch {
		case patch.ExpectedUpdatedAt != nil && !patch.ExpectedUpdatedAt.Equal(current.UpdatedAt):
			err = database.ErrReportChanged
		case patch.Status != nil && *patch.Status == api.ReportStatusActive && h.ctx.Mailer == nil:
			writeReportError(r.Context(), w, http.StatusConflict, "mail_unavailable", "Mail delivery is unavailable; keep this report as a draft")
			return
		case patch.Status != nil && *patch.Status == api.ReportStatusPaused && patch == (api.UpdateReportRequest{Status: patch.Status}):
			report, err = h.ctx.Store.PauseReportDefinition(r.Context(), userID, reportID)
		default:
			merged := database.MergeReportPatch(current, patch)
			merged, err = h.canonicalizeReportRecipients(r, merged, current)
			if err != nil {
				writeReportAuthorizationError(r.Context(), w, err)
				return
			}
			externalRecipientsAllowed, err = h.authorizeReportRequest(r, userID, merged, current)
			if err != nil {
				writeReportAuthorizationError(r.Context(), w, err)
				return
			}
			patch.RecipientUserIDs = &merged.RecipientUserIDs
			patch.ExternalRecipientEmails = &merged.ExternalRecipientEmails
			report, err = h.ctx.Store.UpdateReportDefinitionIfCurrent(r.Context(), userID, current, patch, h.ctx.Config.JWTSecret)
		}
		if errors.Is(err, database.ErrReportNotFound) {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		if errors.Is(err, database.ErrReportChanged) {
			writeReportChanged(w, r)
			return
		}
		if err != nil {
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_report", err.Error())
			return
		}
		if report.TenantID != nil {
			h.appendReportAudit(r, *report.TenantID, userID, report.ID, "report.updated", "Report updated")
		}
		if externalRecipientsAllowed {
			h.sendUnsentReportConfirmations(r, report.ID, h.reportRecipientLocale(r, userID))
		}
		if refreshed, refreshErr := h.ctx.Store.GetReportDefinition(r.Context(), report.ID); refreshErr == nil {
			report = refreshed
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, report)
	}
}

func (h *handler) handleDeleteReport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reportID, ok := reportIDFromPath(w, r)
		if !ok {
			return
		}
		userID := shared.GetUserIDFromContext(r)
		allowed, err := h.ctx.Store.CanManageReport(r.Context(), reportID, userID)
		if err != nil || !allowed {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		report, _ := h.ctx.Store.GetReportDefinition(r.Context(), reportID)
		if err := h.ctx.Store.DeleteReportDefinition(r.Context(), reportID); err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if report != nil && report.TenantID != nil {
			h.appendReportAudit(r, *report.TenantID, userID, reportID, "report.deleted", "Report deleted")
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *handler) handlePreviewReport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID := shared.GetUserIDFromContext(r)
		var req api.ReportPreviewRequest
		if err := decodeReportJSON(w, r, &req); err != nil {
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_request", "Invalid preview request")
			return
		}
		switch req.Audience {
		case "":
			req.Audience = api.ReportRecipientKindMember
		case api.ReportRecipientKindMember, api.ReportRecipientKindExternal:
		default:
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_audience", "Invalid preview audience")
			return
		}
		var current *api.ReportDefinition
		var err error
		if req.ReportID != nil {
			if manageable, err := h.ctx.Store.CanManageReport(r.Context(), *req.ReportID, userID); err != nil || !manageable {
				http.Error(w, "Not found", http.StatusNotFound)
				return
			}
			current, err = h.ctx.Store.GetReportDefinition(r.Context(), *req.ReportID)
			if err != nil {
				http.Error(w, "Not found", http.StatusNotFound)
				return
			}
		}
		req.Definition, err = h.canonicalizeReportRecipients(r, req.Definition, current)
		if err != nil {
			writeReportAuthorizationError(r.Context(), w, err)
			return
		}
		externalRecipientsAllowed, err := h.authorizeReportRequest(r, userID, req.Definition, current)
		if err != nil {
			writeReportAuthorizationError(r.Context(), w, err)
			return
		}
		// All-accessible mode would resolve the manager's personal portfolio.
		if req.Definition.Scope == api.ReportScopeTeam && req.Definition.SiteMode == api.ReportSiteModeAllAccessible {
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_report", "Team reports require explicit sites")
			return
		}
		next, err := reporting.NextOccurrence(req.Definition.Schedule, time.Now().UTC())
		if err != nil {
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_schedule", "Invalid report schedule")
			return
		}
		start, end, _, _, err := reporting.PeriodBounds(req.Definition.Schedule, next)
		if err != nil {
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_schedule", "Invalid report schedule")
			return
		}
		report := &api.ReportDefinition{
			Name: req.Definition.Name, Scope: req.Definition.Scope, Preset: req.Definition.Preset,
			SiteMode: req.Definition.SiteMode, Schedule: req.Definition.Schedule, Status: api.ReportStatusDraft,
		}
		for _, siteID := range req.Definition.SiteIDs {
			site, siteErr := h.ctx.Store.GetSiteByID(r.Context(), siteID)
			if siteErr != nil || site == nil {
				writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_site", "Invalid report site")
				return
			}
			report.Sites = append(report.Sites, api.ReportSite{ID: site.ID, Domain: site.Domain})
		}
		locale := h.reportRecipientLocale(r, userID)
		email, shouldSend, err := h.reportContentBuilder().Build(r.Context(), worker.ReportContentRequest{
			Report: report, RecipientUserID: userID, RecipientLocale: locale,
			SelfContained: req.Audience == api.ReportRecipientKindExternal,
			ScheduledFor:  next, PeriodStart: start, PeriodEnd: end,
		})
		if err != nil {
			writeReportError(r.Context(), w, http.StatusUnprocessableEntity, "content_unavailable", "Report content is unavailable")
			return
		}
		subject := req.Definition.Name
		// The preview renders the exact email the recipient would receive;
		// nothing rendered is persisted.
		var rendered mailer.Rendered
		if shouldSend && email != nil {
			rendered, err = mailer.Render(email, mailer.RenderOptions{Config: h.ctx.Config})
			if err != nil {
				writeReportError(r.Context(), w, http.StatusUnprocessableEntity, "content_unavailable", "Report content is unavailable")
				return
			}
			subject = rendered.Subject
		}
		siteCount := len(req.Definition.SiteIDs)
		if req.Definition.SiteMode == api.ReportSiteModeAllAccessible {
			// The concrete personal portfolio is resolved again at send time.
			siteCount = 0
		}
		confirmed, pending, err := h.ctx.Store.ReportPreviewRecipientCounts(r.Context(), userID, current, req.Definition, externalRecipientsAllowed)
		if err != nil {
			writeReportError(r.Context(), w, http.StatusInternalServerError, "recipient_check_failed", "Could not check report recipients")
			return
		}
		preview := api.ReportPreview{
			Subject: subject, Preset: req.Definition.Preset, Schedule: req.Definition.Schedule,
			SiteCount: siteCount, RecipientCount: confirmed, PendingRecipientCount: pending,
			PeriodStart: start, PeriodEnd: end, Suppressed: !shouldSend,
			ScheduledFor: next, Audience: req.Audience,
			// Browsers cannot resolve cid: images, so previews inline them.
			Preheader: rendered.Preheader, HTML: rendered.PreviewHTML(), Text: rendered.Text,
		}
		if h.ctx.Config != nil {
			preview.FromName, preview.FromAddress = h.ctx.Config.MailFromName, h.ctx.Config.MailFromAddress
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, preview)
	}
}

func (h *handler) handleTestSendReport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Mailer == nil {
			writeReportError(r.Context(), w, http.StatusConflict, "mail_unavailable", "Mail delivery is unavailable")
			return
		}
		reportID, ok := reportIDFromPath(w, r)
		if !ok {
			return
		}
		userID := shared.GetUserIDFromContext(r)
		allowed, err := h.ctx.Store.CanManageReport(r.Context(), reportID, userID)
		if err != nil || !allowed {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		report, err := h.ctx.Store.GetReportForDelivery(r.Context(), reportID)
		if err != nil {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		canReadSites := func() bool {
			allowed, err := h.ctx.Store.RecipientCanAccessReportSites(r.Context(), report, userID)
			return err == nil && allowed
		}
		if len(report.Sites) > 0 && !canReadSites() {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		next, err := reporting.NextOccurrence(report.Schedule, time.Now().UTC())
		if err != nil {
			writeReportError(r.Context(), w, http.StatusUnprocessableEntity, "invalid_schedule", "Report schedule is invalid")
			return
		}
		start, end, _, _, err := reporting.PeriodBounds(report.Schedule, next)
		if err != nil {
			writeReportError(r.Context(), w, http.StatusUnprocessableEntity, "invalid_schedule", "Report schedule is invalid")
			return
		}
		email, shouldSend, err := h.reportContentBuilder().Build(r.Context(), worker.ReportContentRequest{
			Report: report, RecipientUserID: userID, RecipientLocale: h.reportRecipientLocale(r, userID),
			ScheduledFor: next, PeriodStart: start, PeriodEnd: end,
		})
		if err != nil {
			writeReportError(r.Context(), w, http.StatusUnprocessableEntity, "content_unavailable", "Report content is unavailable")
			return
		}
		if !shouldSend || email == nil {
			writeReportError(r.Context(), w, http.StatusUnprocessableEntity, "empty_report_suppressed", "This report has no content to send")
			return
		}
		user, err := h.ctx.Store.GetUserByID(r.Context(), userID)
		if err != nil || user == nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if allowed, err := h.ctx.Store.CanManageReport(r.Context(), reportID, userID); err != nil || !allowed || !canReadSites() {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		messageID := fmt.Sprintf("<report-test.%s@hitkeep>", uuid.New())
		if err := h.ctx.Mailer.SendWithOptions(user.Email, email, mailer.SendOptions{MessageID: messageID, Headers: map[string]string{"Auto-Submitted": "auto-generated"}}); err != nil {
			details := mailer.DescribeError(err)
			shared.LoggerFromContext(r.Context()).Warn("Report test send failed", "report_id", report.ID, "user_id", userID, "message_id", messageID, "error_code", "smtp_send_failed", "error_stage", details.Stage, "error_kind", details.Kind, "error_message", details.Message, "smtp_code", details.SMTPCode)
			writeReportError(r.Context(), w, http.StatusBadGateway, "smtp_send_failed", "Mail server did not accept the test message")
			return
		}
		if report.TenantID != nil {
			h.appendReportAudit(r, *report.TenantID, userID, report.ID, "report.test_sent", "Report test accepted by mail server")
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, api.ReportTestSendResponse{Status: "accepted", MessageID: messageID, SentAt: time.Now().UTC()})
	}
}

func (h *handler) reportContentBuilder() *worker.ReportContentBuilder {
	return worker.NewReportContentBuilder(h.ctx.Store, h.ctx.AnalyticsStore, h.ctx.Config.PublicURL)
}

func (h *handler) reportRecipientLocale(r *http.Request, userID uuid.UUID) string {
	locale := "en"
	if prefs, err := h.ctx.Store.GetUserPreferences(r.Context(), userID); err == nil && prefs != nil && prefs.DefaultLocale != "" {
		locale = prefs.DefaultLocale
	}
	return locale
}

func (h *handler) handleListReportRuns() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reportID, ok := reportIDFromPath(w, r)
		if !ok {
			return
		}
		userID := shared.GetUserIDFromContext(r)
		allowed, err := h.ctx.Store.CanViewReport(r.Context(), reportID, userID)
		if err != nil || !allowed {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		runs, err := h.ctx.Store.ListReportRuns(r.Context(), reportID, 25)
		if err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		manageable, manageErr := h.ctx.Store.CanManageReport(r.Context(), reportID, userID)
		if manageErr != nil || !manageable {
			for index := range runs {
				runs[index].Deliveries = currentReportDeliveries(runs[index].Deliveries, userID)
			}
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, runs)
	}
}

func (h *handler) handleRetryReportRun() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		runID, ok := shared.PathUUID(w, r, "run_id", "Invalid run ID")
		if !ok {
			return
		}
		reportID, err := h.ctx.Store.GetReportIDForRun(r.Context(), runID)
		if err != nil {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		userID := shared.GetUserIDFromContext(r)
		allowed, err := h.ctx.Store.CanManageReport(r.Context(), reportID, userID)
		if err != nil || !allowed {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		if h.ctx.Mailer == nil {
			writeReportError(r.Context(), w, http.StatusConflict, "mail_unavailable", "Mail delivery is unavailable")
			return
		}
		if err := h.ctx.Store.RetryReportRun(r.Context(), runID, time.Now().UTC()); err != nil {
			if errors.Is(err, database.ErrReportNoRetryableDeliveries) {
				writeReportError(r.Context(), w, http.StatusConflict, "no_retryable_deliveries", "No failed deliveries in this run can be retried")
				return
			}
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		if report, _ := h.ctx.Store.GetReportDefinition(r.Context(), reportID); report != nil && report.TenantID != nil {
			h.appendReportAudit(r, *report.TenantID, userID, report.ID, "report.retry_requested", "Report retry requested")
		}
		w.WriteHeader(http.StatusAccepted)
	}
}

func (h *handler) handleUnsubscribeReport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := r.PathValue("opaque_token")
		reportID, recipientID, ok := reporting.VerifyUnsubscribeToken(h.ctx.Config.JWTSecret, token)
		if !ok {
			http.Error(w, "Invalid unsubscribe link", http.StatusBadRequest)
			return
		}
		if err := h.ctx.Store.OptOutReportRecipient(r.Context(), reportID, recipientID, reporting.UnsubscribeTokenHash(token), time.Now().UTC()); err != nil {
			http.Error(w, "Invalid unsubscribe link", http.StatusBadRequest)
			return
		}
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><html><body><main><h1>Report unsubscribed</h1><p>You will no longer receive this report.</p><p>If the report appears in HitKeep Reporting, you can resubscribe there. If you received an email invitation, ask the report manager for a new invitation and confirm it.</p></main></body></html>")
	}
}

func (h *handler) handleGetReportRecipientConfirmation() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		confirmation, err := h.ctx.Store.GetReportRecipientConfirmation(r.Context(), r.PathValue("opaque_token"), time.Now().UTC())
		if err != nil {
			if errors.Is(err, database.ErrReportConfirmationExpired) {
				writeReportError(r.Context(), w, http.StatusGone, "confirmation_expired", "This confirmation link has expired")
				return
			}
			writeReportError(r.Context(), w, http.StatusBadRequest, "confirmation_invalid", "This confirmation link is invalid")
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, confirmation)
	}
}

func (h *handler) handleConfirmReportRecipient() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := r.PathValue("opaque_token")
		auditTarget, _ := h.ctx.Store.GetReportConfirmationAuditTarget(r.Context(), token)
		var req api.ReportRecipientConfirmationRequest
		if err := decodeReportJSON(w, r, &req); err != nil {
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_request", "Invalid confirmation action")
			return
		}
		var err error
		switch req.Action {
		case "decline":
			err = h.ctx.Store.DeclineReportRecipient(r.Context(), token, time.Now().UTC())
		case "confirm":
			err = h.ctx.Store.ConfirmReportRecipient(r.Context(), token, time.Now().UTC())
		default:
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_request", "Invalid confirmation action")
			return
		}
		if err != nil {
			if errors.Is(err, database.ErrReportConfirmationExpired) {
				writeReportError(r.Context(), w, http.StatusGone, "confirmation_expired", "This confirmation link has expired")
				return
			}
			writeReportError(r.Context(), w, http.StatusBadRequest, "confirmation_invalid", "This confirmation link is invalid")
			return
		}
		if auditTarget != nil {
			state := "confirmed"
			if req.Action == "decline" {
				state = "declined"
			}
			h.appendReportRecipientAudit(r, auditTarget.TenantID, uuid.Nil, auditTarget.ReportID, auditTarget.RecipientID, "report.recipient_consent_"+state, state)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func (h *handler) handleResendReportRecipientConfirmation() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h.ctx.Mailer == nil {
			writeReportError(r.Context(), w, http.StatusConflict, "mail_unavailable", "Mail delivery is unavailable")
			return
		}
		reportID, ok := reportIDFromPath(w, r)
		if !ok {
			return
		}
		recipientID, err := uuid.Parse(r.PathValue("recipient_id"))
		if err != nil {
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_recipient", "Invalid report recipient")
			return
		}
		actorID := shared.GetUserIDFromContext(r)
		allowed, err := h.ctx.Store.CanManageReport(r.Context(), reportID, actorID)
		if err != nil || !allowed {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		report, err := h.ctx.Store.GetReportDefinition(r.Context(), reportID)
		if err != nil || report.TenantID == nil {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		if !h.ctx.Limits().AllowsExternalReportRecipients(r.Context(), actorID, *report.TenantID) {
			writeReportError(r.Context(), w, http.StatusForbidden, "plan_upgrade_required", "External report recipients require the Pro plan or higher")
			return
		}
		var request struct {
			ExpectedUpdatedAt *time.Time `json:"expected_updated_at"`
		}
		if err := json.UnmarshalReadOptionalStrict(http.MaxBytesReader(w, r.Body, 1<<20), &request); err != nil && !errors.Is(err, io.EOF) {
			writeReportError(r.Context(), w, http.StatusBadRequest, "invalid_request", "Invalid confirmation request")
			return
		}
		prepared, err := h.ctx.Store.PrepareReportRecipientConfirmationIfCurrent(
			r.Context(), report, recipientID, h.reportRecipientLocale(r, actorID), time.Now().UTC(), true, request.ExpectedUpdatedAt,
		)
		if err != nil {
			switch {
			case errors.Is(err, database.ErrReportChanged):
				writeReportChanged(w, r)
			case errors.Is(err, database.ErrReportConfirmationCooldown):
				writeReportError(r.Context(), w, http.StatusTooManyRequests, "confirmation_recently_sent", "A confirmation email was sent recently")
			case errors.Is(err, database.ErrReportConfirmationInvalid):
				http.Error(w, "Not found", http.StatusNotFound)
			default:
				http.Error(w, "Internal server error", http.StatusInternalServerError)
			}
			return
		}
		if err := h.sendPreparedReportConfirmation(r, prepared); err != nil {
			if errors.Is(err, database.ErrReportChanged) {
				writeReportChanged(w, r)
				return
			}
			details := mailer.DescribeError(err)
			shared.LoggerFromContext(r.Context()).Warn("Mail server did not accept report confirmation", "recipient_id", prepared.RecipientID, "error_code", "smtp_send_failed", "error_stage", details.Stage, "error_kind", details.Kind, "error_message", details.Message, "smtp_code", details.SMTPCode)
			writeReportError(r.Context(), w, http.StatusBadGateway, "smtp_send_failed", "Mail server did not accept the confirmation email")
			return
		}
		h.appendReportRecipientAudit(r, *report.TenantID, actorID, reportID, recipientID, "report.recipient_confirmation_resent", "pending")
		w.WriteHeader(http.StatusAccepted)
	}
}

func (h *handler) sendUnsentReportConfirmations(r *http.Request, reportID uuid.UUID, locale string) {
	if err := h.ctx.Store.CaptureExternalReportRecipientLocale(r.Context(), reportID, locale, time.Now().UTC()); err != nil {
		shared.LoggerFromContext(r.Context()).Warn("Failed to capture report recipient locale", "report_id", reportID, "error_code", "confirmation_locale_failed")
	}
	if h.ctx.Mailer == nil {
		return
	}
	recipientIDs, err := h.ctx.Store.ListUnsentExternalReportRecipients(r.Context(), reportID)
	if err != nil {
		shared.LoggerFromContext(r.Context()).Warn("Failed to list pending report confirmations", "report_id", reportID, "error_code", "confirmation_list_failed")
		return
	}
	for _, recipientID := range recipientIDs {
		prepared, err := h.ctx.Store.PrepareReportRecipientConfirmation(r.Context(), reportID, recipientID, locale, time.Now().UTC(), false)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Warn("Failed to prepare report confirmation", "report_id", reportID, "recipient_id", recipientID, "error_code", "confirmation_prepare_failed")
			continue
		}
		if err := h.sendPreparedReportConfirmation(r, prepared); err != nil && !errors.Is(err, database.ErrReportChanged) {
			details := mailer.DescribeError(err)
			shared.LoggerFromContext(r.Context()).Warn("Mail server did not accept report confirmation", "recipient_id", prepared.RecipientID, "error_code", "smtp_send_failed", "error_stage", details.Stage, "error_kind", details.Kind, "error_message", details.Message, "smtp_code", details.SMTPCode)
		}
	}
}

func (h *handler) sendPreparedReportConfirmation(r *http.Request, prepared *database.PreparedReportConfirmation) error {
	if prepared == nil || h.ctx.Mailer == nil {
		return mailer.ErrMailerDisabled
	}
	link := appurl.Path(h.ctx.Config.PublicURL, "/report-confirmation") + "?token=" + url.QueryEscape(prepared.Token)
	email := mailables.NewReportRecipientConfirmation(link, prepared.Locale, prepared.Metadata)
	// The link may have been revoked while the invitation was prepared.
	if _, err := h.ctx.Store.GetReportConfirmationAuditTarget(r.Context(), prepared.Token); err != nil {
		if errors.Is(err, database.ErrReportConfirmationInvalid) {
			return database.ErrReportChanged
		}
		return err
	}
	if err := h.ctx.Mailer.Send(prepared.Email, email); err != nil {
		_ = h.ctx.Store.RecordReportConfirmationSendResult(r.Context(), prepared, "smtp_send_failed", time.Now().UTC())
		return err
	}
	return h.ctx.Store.RecordReportConfirmationSendResult(r.Context(), prepared, "", time.Now().UTC())
}

func (h *handler) handleResubscribeReport() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		reportID, ok := reportIDFromPath(w, r)
		if !ok {
			return
		}
		userID := shared.GetUserIDFromContext(r)
		allowed, err := h.ctx.Store.CanViewReport(r.Context(), reportID, userID)
		if err != nil || !allowed {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		report, err := h.ctx.Store.GetReportDefinition(r.Context(), reportID)
		if err != nil || len(currentReportRecipient(report.Recipients, userID)) == 0 {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		if err := h.ctx.Store.ResubscribeReportRecipient(r.Context(), reportID, userID, time.Now().UTC()); err != nil {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func currentReportRecipient(recipients []api.ReportRecipient, userID uuid.UUID) []api.ReportRecipient {
	for _, recipient := range recipients {
		if recipient.UserID != nil && *recipient.UserID == userID {
			return []api.ReportRecipient{recipient}
		}
	}
	return []api.ReportRecipient{}
}

func currentReportDeliveries(deliveries []api.ReportDelivery, userID uuid.UUID) []api.ReportDelivery {
	for _, delivery := range deliveries {
		if delivery.RecipientUserID != nil && *delivery.RecipientUserID == userID {
			return []api.ReportDelivery{delivery}
		}
	}
	return []api.ReportDelivery{}
}

func reportIDFromPath(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	return shared.PathUUID(w, r, "report_id", "Invalid report ID")
}

func reportUpdatePreservesExistingExternalScope(current *api.ReportDefinition, next api.CreateReportRequest) bool {
	if current == nil || database.ReportConsentScopeChanged(current, next) {
		return false
	}
	currentEmails := make([]string, 0, len(current.Recipients))
	for _, recipient := range current.Recipients {
		if recipient.Kind == api.ReportRecipientKindExternal {
			currentEmails = append(currentEmails, strings.ToLower(strings.TrimSpace(recipient.Email)))
		}
	}
	for _, email := range next.ExternalRecipientEmails {
		if !slices.Contains(currentEmails, strings.ToLower(strings.TrimSpace(email))) {
			return false
		}
	}
	return true
}

var errReportForbidden = errors.New("report forbidden")
var errReportInvalidRecipient = errors.New("invalid report recipient")
var errReportPlanUpgradeRequired = errors.New("report plan upgrade required")

func (h *handler) canonicalizeReportRecipients(r *http.Request, req api.CreateReportRequest, current *api.ReportDefinition) (api.CreateReportRequest, error) {
	if req.Scope != api.ReportScopeTeam || req.TenantID == nil {
		return req, nil
	}
	if database.TeamSSOBlocked(r.Context(), *req.TenantID) {
		return req, errReportForbidden
	}
	members, err := h.ctx.Store.ListTeamMembers(r.Context(), *req.TenantID)
	if err != nil {
		return req, err
	}
	memberByEmail := make(map[string]uuid.UUID, len(members))
	for _, member := range members {
		memberByEmail[strings.ToLower(strings.TrimSpace(member.Email))] = member.UserID
	}
	external := make([]string, 0, len(req.ExternalRecipientEmails))
	for _, raw := range req.ExternalRecipientEmails {
		email := strings.ToLower(strings.TrimSpace(raw))
		if memberID, ok := memberByEmail[email]; ok {
			req.RecipientUserIDs = append(req.RecipientUserIDs, memberID)
			continue
		}
		if email != "" && !slices.Contains(external, email) {
			external = append(external, email)
		}
	}
	req.RecipientUserIDs = uniqueReportUserIDs(req.RecipientUserIDs)
	// Keep a declined invitation on its original row until the recipient
	// confirms again, whether the editor supplied their address or team ID.
	if current != nil {
		for _, recipient := range current.Recipients {
			if recipient.Kind != api.ReportRecipientKindExternal || recipient.OptedOutAt == nil {
				continue
			}
			email := strings.ToLower(strings.TrimSpace(recipient.Email))
			memberID, ok := memberByEmail[email]
			if !ok {
				continue
			}
			if i := slices.Index(req.RecipientUserIDs, memberID); i >= 0 {
				req.RecipientUserIDs = slices.Delete(req.RecipientUserIDs, i, i+1)
				external = append(external, email)
			}
		}
	}
	req.ExternalRecipientEmails = external
	return req, nil
}

func uniqueReportUserIDs(values []uuid.UUID) []uuid.UUID {
	result := make([]uuid.UUID, 0, len(values))
	for _, value := range values {
		if value != uuid.Nil && !slices.Contains(result, value) {
			result = append(result, value)
		}
	}
	return result
}

// A manager may retain existing addresses after a downgrade. The return
// value separately controls whether those recipients can receive mail.
func (h *handler) authorizeReportRequest(r *http.Request, actorID uuid.UUID, req api.CreateReportRequest, current *api.ReportDefinition) (bool, error) {
	if current != nil && (current.Scope != req.Scope || current.TenantID != nil && (req.TenantID == nil || *req.TenantID != *current.TenantID)) {
		return false, errReportForbidden
	}
	if req.TenantID != nil && database.TeamSSOBlocked(r.Context(), *req.TenantID) ||
		req.SiteMode == api.ReportSiteModeAllAccessible && database.DashboardNeedsSSO(r.Context()) {
		return false, errReportForbidden
	}
	if req.Scope == api.ReportScopePersonal {
		if len(req.ExternalRecipientEmails) > 0 {
			return false, errReportInvalidRecipient
		}
		for _, siteID := range req.SiteIDs {
			allowed, err := h.ctx.Store.CanAccessSiteForReports(r.Context(), actorID, siteID)
			if err != nil || !allowed {
				return false, errReportForbidden
			}
		}
		return false, nil
	}
	if req.Scope != api.ReportScopeTeam || req.TenantID == nil {
		return false, errors.New("invalid report scope")
	}
	if len(req.ExternalRecipientEmails) > database.MaxExternalReportRecipients {
		return false, errReportInvalidRecipient
	}
	for _, raw := range req.ExternalRecipientEmails {
		email := strings.ToLower(strings.TrimSpace(raw))
		parsed, err := mail.ParseAddress(email)
		if err != nil || !strings.EqualFold(parsed.Address, email) {
			return false, errReportInvalidRecipient
		}
	}
	members, err := h.ctx.Store.ListTeamMembers(r.Context(), *req.TenantID)
	if err != nil {
		return false, err
	}
	memberIDs := make(map[uuid.UUID]api.TeamMember, len(members))
	for _, member := range members {
		memberIDs[member.UserID] = member
	}
	actor, found := memberIDs[actorID]
	if !found || !canManageTeam(actor.Role) {
		return false, errReportForbidden
	}
	externalAllowed := len(req.ExternalRecipientEmails) > 0 && h.ctx.Limits().AllowsExternalReportRecipients(r.Context(), actorID, *req.TenantID)
	if len(req.ExternalRecipientEmails) > 0 && !externalAllowed && !reportUpdatePreservesExistingExternalScope(current, req) {
		return false, errReportPlanUpgradeRequired
	}
	for _, siteID := range req.SiteIDs {
		tenantID, err := h.ctx.Store.GetSiteTenantID(r.Context(), siteID)
		if err != nil || tenantID != *req.TenantID {
			return false, errReportForbidden
		}
		allowed, err := h.ctx.Store.CanAccessSiteForReports(r.Context(), actorID, siteID)
		if err != nil || !allowed {
			return false, errReportForbidden
		}
	}
	for _, recipientID := range req.RecipientUserIDs {
		if _, ok := memberIDs[recipientID]; !ok {
			return false, errReportInvalidRecipient
		}
		for _, siteID := range req.SiteIDs {
			allowed, err := h.ctx.Store.CanAccessSiteForReports(r.Context(), recipientID, siteID)
			if err != nil || !allowed {
				return false, errReportInvalidRecipient
			}
		}
	}
	return externalAllowed, nil
}

func writeReportAuthorizationError(ctx context.Context, w http.ResponseWriter, err error) {
	if errors.Is(err, errReportPlanUpgradeRequired) {
		writeReportError(ctx, w, http.StatusForbidden, "plan_upgrade_required", "External report recipients require the Pro plan or higher")
		return
	}
	if errors.Is(err, errReportForbidden) {
		writeReportError(ctx, w, http.StatusForbidden, "forbidden", "You cannot manage this report")
		return
	}
	if errors.Is(err, errReportInvalidRecipient) {
		writeReportError(ctx, w, http.StatusBadRequest, "invalid_recipient", "Recipients must be eligible team members or valid external addresses on a team report")
		return
	}
	writeReportError(ctx, w, http.StatusBadRequest, "invalid_report", "Invalid report definition")
}

func (h *handler) appendReportAudit(r *http.Request, teamID, actorID, reportID uuid.UUID, action, details string) {
	h.ctx.AppendAuditEvent(r.Context(), r, shared.AuditEvent{
		ActorID: actorID, TeamID: teamID, Action: action, TargetType: "report",
		TargetID: reportID.String(), Outcome: "success", Details: strings.TrimSpace(details),
	})
}

func (h *handler) appendReportRecipientAudit(r *http.Request, teamID, actorID, reportID, recipientID uuid.UUID, action, state string) {
	h.ctx.AppendAuditEvent(r.Context(), r, shared.AuditEvent{
		ActorID: actorID, TeamID: teamID, Action: action, TargetType: "report_recipient",
		TargetID: recipientID.String(), Outcome: "success",
		Details: fmt.Sprintf("report_id=%s state=%s", reportID, strings.TrimSpace(state)),
	})
}
