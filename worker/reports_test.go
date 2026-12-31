package worker

import (
	"context"
	"errors"
	"html"
	"log/slog"
	"maps"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/entitlements"
	"hitkeep/mailer"
	"hitkeep/reporting"
	"hitkeep/testutil/testdb"
)

func TestReportMailFailureFieldsAreGrouped(t *testing.T) {
	attr := reportMailFailureLogAttr("external", "message-123", 2, "smtp_send_failed", mailer.ErrorDetails{
		Stage: "transport", Kind: "temporary_rejection", Message: "mail transport failed", SMTPCode: "421",
	})
	if attr.Key != "mail" || attr.Value.Kind() != slog.KindGroup {
		t.Fatalf("expected mail group, got %#v", attr)
	}
	fields := make(map[string]slog.Value)
	for _, field := range attr.Value.Group() {
		fields[field.Key] = field.Value
	}
	for _, key := range []string{"recipient_kind", "message_id", "attempt", "error_code", "error_stage", "error_kind", "error_message", "smtp_code"} {
		if _, ok := fields[key]; !ok {
			t.Fatalf("mail group is missing %q: %#v", key, fields)
		}
	}
}

type capturedScheduledReport struct {
	to         []string
	messageID  string
	headers    map[string]string
	html, text string
}

type scheduledReportDriver struct {
	messages      []capturedScheduledReport
	failRemaining int
}

func (d *scheduledReportDriver) Send(message mailer.Message) error {
	copiedHeaders := make(map[string]string, len(message.Headers))
	maps.Copy(copiedHeaders, message.Headers)
	d.messages = append(d.messages, capturedScheduledReport{to: append([]string(nil), message.To...), messageID: message.MessageID, headers: copiedHeaders, html: message.HTML, text: message.Text})
	if d.failRemaining > 0 {
		d.failRemaining--
		return errors.New("smtp unavailable")
	}
	return nil
}

func (d *scheduledReportDriver) Close() error { return nil }

func TestReportPeriodLabelDailyUsesSingleDay(t *testing.T) {
	start := time.Date(2026, time.March, 30, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, time.March, 31, 0, 0, 0, 0, time.UTC)

	if got := reportPeriodLabel("en", api.ReportFrequencyDaily, start, end); got != "Mar 30, 2026" {
		t.Fatalf("expected daily label Mar 30, 2026, got %q", got)
	}
}

func TestReportPeriodLabelWeeklyUsesRange(t *testing.T) {
	start := time.Date(2026, time.March, 23, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, time.March, 30, 0, 0, 0, 0, time.UTC)

	if got := reportPeriodLabel("en", api.ReportFrequencyWeekly, start, end); got != "Mar 23–29, 2026" {
		t.Fatalf("expected weekly label Mar 23–29, 2026, got %q", got)
	}
}

func TestReportPeriodLabelMonthlyUsesMonthAndYear(t *testing.T) {
	start := time.Date(2026, time.March, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, time.April, 1, 0, 0, 0, 0, time.UTC)

	if got := reportPeriodLabel("en", api.ReportFrequencyMonthly, start, end); got != "March 2026" {
		t.Fatalf("expected monthly label March 2026, got %q", got)
	}
}

func TestInclusivePeriodEndUsesExclusiveBoundary(t *testing.T) {
	start := time.Date(2026, time.March, 30, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, time.March, 31, 0, 0, 0, 0, time.UTC)

	got := inclusivePeriodEnd(start, end)
	want := end.Add(-time.Nanosecond)
	if !got.Equal(want) {
		t.Fatalf("expected inclusive end %s, got %s", want.Format(time.RFC3339Nano), got.Format(time.RFC3339Nano))
	}
}

func TestReportContentBuilderBuildsTheScheduledSiteSummaryContent(t *testing.T) {
	store := setupReportContentStore(t)
	ctx := context.Background()
	userID, err := store.CreateUser(ctx, "report-content@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, userID, "content-builder.example.test")
	if err != nil {
		t.Fatal(err)
	}
	report := &api.ReportDefinition{
		ID: uuid.New(), Name: "Morning summary", Scope: api.ReportScopePersonal,
		Preset: api.ReportPresetSiteSummary, SiteMode: api.ReportSiteModeSelected,
		Sites:    []api.ReportSite{{ID: site.ID, Domain: site.Domain}},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "Europe/Berlin", LocalTime: "08:00"},
	}
	scheduledFor := time.Date(2026, time.March, 30, 6, 0, 0, 0, time.UTC)
	start, end, _, _, err := reportingPeriod(report.Schedule, scheduledFor)
	if err != nil {
		t.Fatal(err)
	}
	builder := NewReportContentBuilder(store, func(context.Context, uuid.UUID) (*database.Store, error) { return store, nil }, "https://hitkeep.example")
	email, shouldSend, err := builder.Build(ctx, ReportContentRequest{
		Report: report, RecipientUserID: userID, RecipientLocale: "en",
		ScheduledFor: scheduledFor, PeriodStart: start, PeriodEnd: end,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !shouldSend || email == nil {
		t.Fatal("site summary content was unexpectedly suppressed")
	}
	if !strings.Contains(email.Subject(), site.Domain) {
		t.Fatalf("subject = %q, want site domain", email.Subject())
	}
	rendered, err := mailer.Render(email, mailer.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// March 29 in Berlin is a 23-hour day. A reader elsewhere must see the same interval.
	want := "https://hitkeep.example/dashboard?" + url.Values{
		"site":   {site.ID.String()},
		"from":   {"2026-03-28T23:00:00Z"},
		"to":     {"2026-03-29T21:59:59.999Z"},
		"report": {"true"},
	}.Encode()
	if !strings.Contains(rendered.Text, want) || !strings.Contains(html.UnescapeString(rendered.HTML), want) {
		t.Fatalf("missing scheduled dashboard link %q", want)
	}
}

func TestReportContentBuilderMakesExternalSiteSummarySelfContained(t *testing.T) {
	store := setupReportContentStore(t)
	ctx := context.Background()
	userID, err := store.CreateUser(ctx, "external-content@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, userID, "external-content.example.test")
	if err != nil {
		t.Fatal(err)
	}
	report := &api.ReportDefinition{
		ID: uuid.New(), Name: "External summary", Scope: api.ReportScopeTeam,
		Preset: api.ReportPresetSiteSummary, SiteMode: api.ReportSiteModeSelected,
		Sites:    []api.ReportSite{{ID: site.ID, Domain: site.Domain}},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
	}
	scheduledFor := time.Date(2026, time.March, 30, 8, 0, 0, 0, time.UTC)
	start, end, _, _, err := reportingPeriod(report.Schedule, scheduledFor)
	if err != nil {
		t.Fatal(err)
	}
	builder := NewReportContentBuilder(store, func(context.Context, uuid.UUID) (*database.Store, error) { return store, nil }, "https://private.example")
	email, shouldSend, err := builder.Build(ctx, ReportContentRequest{
		Report: report, RecipientLocale: "en", SelfContained: true,
		ScheduledFor: scheduledFor, PeriodStart: start, PeriodEnd: end,
	})
	if err != nil || !shouldSend {
		t.Fatalf("external content shouldSend=%v err=%v", shouldSend, err)
	}
	rendered, err := mailer.Render(email, mailer.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{rendered.HTML, rendered.Text} {
		if strings.Contains(body, "https://private.example") || !strings.Contains(body, site.Domain) {
			t.Fatal("external content leaked a deep link or lost the domain")
		}
	}
}

func TestReportWorkerExternalDeliveryRequiresPaidCloudPlan(t *testing.T) {
	ctx := context.Background()
	teamID := uuid.New()
	report := &api.ReportDefinition{TenantID: &teamID}
	cloudConfig := &config.Config{CloudHosted: true}

	free := entitlements.NewStaticProvider(
		entitlements.Entitlements{},
		entitlements.PlanInfo{Code: entitlements.PlanCodeFree, Name: "Free"},
	)
	worker := (&ReportWorker{}).WithEntitlements(entitlements.NewService(nil, free, cloudConfig))
	if worker.allowsExternalReportRecipient(ctx, report) {
		t.Fatal("expected the worker to block external delivery after a downgrade to Free")
	}

	pro := entitlements.NewStaticProvider(
		entitlements.Entitlements{AllowExternalReportRecipients: true},
		entitlements.PlanInfo{Code: "pro", Name: "Pro"},
	)
	worker.WithEntitlements(entitlements.NewService(nil, pro, cloudConfig))
	if !worker.allowsExternalReportRecipient(ctx, report) {
		t.Fatal("expected the worker to allow external delivery on Pro")
	}
	if worker.allowsExternalReportRecipient(ctx, &api.ReportDefinition{}) {
		t.Fatal("expected the worker to reject external delivery without a team")
	}

	cloudConfig.CloudHosted = false
	worker.WithEntitlements(entitlements.NewService(nil, free, cloudConfig))
	if !worker.allowsExternalReportRecipient(ctx, report) {
		t.Fatal("expected self-hosted delivery to remain unrestricted")
	}
}

func TestReportContentBuilderSuppressesAnEmptyOpportunityBrief(t *testing.T) {
	store := setupReportContentStore(t)
	ctx := context.Background()
	userID, err := store.CreateUser(ctx, "empty-opportunity-report@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, userID, "empty-opportunity.example.test")
	if err != nil {
		t.Fatal(err)
	}
	report := &api.ReportDefinition{
		ID: uuid.New(), Scope: api.ReportScopePersonal, Preset: api.ReportPresetOpportunityBrief,
		SiteMode: api.ReportSiteModeSelected, Sites: []api.ReportSite{{ID: site.ID, Domain: site.Domain}},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyWeekly, Timezone: "UTC", LocalTime: "08:00", WeeklyDay: new(1)},
	}
	scheduledFor := time.Date(2026, time.March, 30, 8, 0, 0, 0, time.UTC)
	start, end, _, _, err := reportingPeriod(report.Schedule, scheduledFor)
	if err != nil {
		t.Fatal(err)
	}
	builder := NewReportContentBuilder(store, func(context.Context, uuid.UUID) (*database.Store, error) { return store, nil }, "https://hitkeep.example")
	email, shouldSend, err := builder.Build(ctx, ReportContentRequest{
		Report: report, RecipientUserID: userID, RecipientLocale: "en",
		ScheduledFor: scheduledFor, PeriodStart: start, PeriodEnd: end,
	})
	if err != nil {
		t.Fatal(err)
	}
	if shouldSend || email != nil {
		t.Fatalf("empty opportunity content = %T/%v, want suppressed", email, shouldSend)
	}
}

func TestReportWorkerDeliversDueReportOnceWithStableDeliveryIdentity(t *testing.T) {
	store := setupReportContentStore(t)
	report, now := setupDueReportWorkerFixture(t, store, "scheduled-report@example.test")
	driver := &scheduledReportDriver{}
	worker := NewReportWorker(newTestTenantMgr(t, store), mailer.NewWithDriver(driver, nil), "https://hitkeep.example", "worker-test-secret")

	worker.RunAt(context.Background(), now)

	if len(driver.messages) != 1 {
		t.Fatalf("mail attempts = %d, want exactly one", len(driver.messages))
	}
	message := driver.messages[0]
	if len(message.to) != 1 || message.to[0] != "scheduled-report@example.test" {
		t.Fatalf("recipients = %v", message.to)
	}
	if !strings.HasPrefix(message.messageID, "<report.") || !strings.HasSuffix(message.messageID, "@hitkeep>") {
		t.Fatalf("message ID = %q", message.messageID)
	}
	if message.headers["Auto-Submitted"] != "auto-generated" || message.headers["List-Unsubscribe-Post"] != "List-Unsubscribe=One-Click" || !strings.Contains(message.headers["List-Unsubscribe"], "/api/reports/unsubscribe/") {
		t.Fatalf("delivery headers = %#v", message.headers)
	}
	optOut := strings.Trim(message.headers["List-Unsubscribe"], "<>")
	if !strings.Contains(message.html, optOut) || !strings.Contains(message.text, optOut) {
		t.Fatal("header and visible opt-out links differ")
	}

	runs, err := store.ListReportRuns(context.Background(), report.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Status != "completed" || len(runs[0].Deliveries) != 1 || runs[0].Deliveries[0].Status != "accepted" || runs[0].Deliveries[0].AttemptCount != 1 || runs[0].Deliveries[0].SMTPAcceptedAt == nil {
		t.Fatalf("accepted run = %+v", runs)
	}
	var storedMessageID string
	if err := store.DB().QueryRowContext(context.Background(), "SELECT message_id FROM report_deliveries WHERE id = ?", runs[0].Deliveries[0].ID).Scan(&storedMessageID); err != nil {
		t.Fatal(err)
	}
	if storedMessageID != message.messageID {
		t.Fatalf("stored message ID = %q, sent = %q", storedMessageID, message.messageID)
	}
	updated, err := store.GetReportDefinition(context.Background(), report.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.NextRunAt == nil || !updated.NextRunAt.After(now) {
		t.Fatalf("next run = %v, want after %v", updated.NextRunAt, now)
	}

	worker.RunAt(context.Background(), now)
	if len(driver.messages) != 1 {
		t.Fatalf("repeated occurrence sent %d messages, want one", len(driver.messages))
	}
	runs, err = store.ListReportRuns(context.Background(), report.ID, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("repeated occurrence runs = %+v, err = %v", runs, err)
	}
}

func TestReportWorkerReusesMessageIDAfterSMTPFailure(t *testing.T) {
	store := setupReportContentStore(t)
	report, now := setupDueReportWorkerFixture(t, store, "retry-report@example.test")
	driver := &scheduledReportDriver{failRemaining: 1}
	worker := NewReportWorker(newTestTenantMgr(t, store), mailer.NewWithDriver(driver, nil), "https://hitkeep.example", "worker-test-secret")

	worker.RunAt(context.Background(), now)
	runs, err := store.ListReportRuns(context.Background(), report.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(runs) != 1 || runs[0].Status != "running" || len(runs[0].Deliveries) != 1 || runs[0].Deliveries[0].Status != "failed" || runs[0].Deliveries[0].AttemptCount != 1 || runs[0].Deliveries[0].NextAttemptAt == nil {
		t.Fatalf("failed attempt = %+v", runs)
	}

	worker.RunAt(context.Background(), now.Add(5*time.Minute))
	if len(driver.messages) != 2 || driver.messages[0].messageID == "" || driver.messages[1].messageID != driver.messages[0].messageID {
		t.Fatalf("retry message identities = %+v", driver.messages)
	}
	runs, err = store.ListReportRuns(context.Background(), report.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if runs[0].Status != "completed" || runs[0].Deliveries[0].Status != "accepted" || runs[0].Deliveries[0].AttemptCount != 2 || runs[0].Deliveries[0].SMTPAcceptedAt == nil {
		t.Fatalf("successful retry = %+v", runs[0])
	}
}

func TestReportWorkerRechecksScheduleOnRetry(t *testing.T) {
	for _, retry := range []string{"automatic", "manual"} {
		for _, edit := range []string{"pause", "weekly to daily", "timezone", "local time only"} {
			t.Run(retry+"/"+edit, func(t *testing.T) {
				ctx := t.Context()
				store := setupReportContentStore(t)
				report, now := setupDueReportWorkerFixture(t, store, "schedule@example.test")
				if edit == "weekly to daily" {
					if err := store.Exec(ctx, "UPDATE report_definitions SET frequency = 'weekly', weekly_day = ? WHERE id = ?", int(now.Weekday()), report.ID); err != nil {
						t.Fatal(err)
					}
				}
				driver := &scheduledReportDriver{failRemaining: 1}
				const secret = "worker-test-secret"
				worker := NewReportWorker(newTestTenantMgr(t, store), mailer.NewWithDriver(driver, nil), "https://hitkeep.example", secret)
				worker.RunAt(ctx, now)
				run := singleDeliveryRun(t, store, report.ID)
				if len(driver.messages) != 1 || run.Deliveries[0].Status != "failed" {
					t.Fatal("expected the first attempt to fail at SMTP")
				}
				schedule := report.Schedule
				patch := api.UpdateReportRequest{Schedule: &schedule}
				switch edit {
				case "pause":
					patch = api.UpdateReportRequest{Status: new(api.ReportStatusPaused)}
				case "timezone":
					schedule.Timezone = "Europe/Berlin"
				case "local time only":
					schedule.LocalTime = "09:00"
				case "weekly to daily":
					if run.PeriodEnd.Sub(run.PeriodStart) != 7*24*time.Hour {
						t.Fatal("expected a complete week")
					}
				}
				if _, err := store.UpdateReportDefinition(ctx, *report.CreatedBy, report.ID, patch, secret); err != nil {
					t.Fatal(err)
				}
				at := now.Add(5 * time.Minute)
				if retry == "manual" {
					at = now.Add(time.Minute)
					err := store.RetryReportRun(ctx, run.ID, at)
					if edit == "pause" && !errors.Is(err, database.ErrReportNoRetryableDeliveries) || edit != "pause" && err != nil {
						t.Errorf("manual retry after %s: %v", edit, err)
					}
				}
				worker.RunAt(ctx, at)
				after := singleDeliveryRun(t, store, report.ID)
				if edit == "local time only" {
					if len(driver.messages) != 2 || after.Deliveries[0].Status != "accepted" {
						t.Fatal("a time-only edit blocked an unchanged reporting period")
					}
				} else if len(driver.messages) != 1 || after.Deliveries[0].Status != "skipped" || after.Status != "skipped" {
					t.Fatalf("stale attempt reached mailer or stayed pending: calls=%d, run=%s, delivery=%s", len(driver.messages), after.Status, after.Deliveries[0].Status)
				}
			})
		}
	}
}

func TestReportWorkerHonorsOptOutAcrossIdentityChanges(t *testing.T) {
	for _, tc := range []struct {
		name        string
		changeEmail bool
		remove      bool
	}{
		{name: "join after removal", remove: true},
		{name: "change to removed address", changeEmail: true, remove: true},
		{name: "change to retained address", changeEmail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := setupReportContentStore(t)
			const manager = "manager@example.test"
			const secret = "worker-test-secret"
			report, now := setupDueReport(t, store, manager, true)
			owner, external := *report.CreatedBy, report.Recipients[0]
			driver := &scheduledReportDriver{}
			worker := NewReportWorker(newTestTenantMgr(t, store), mailer.NewWithDriver(driver, nil), "https://hitkeep.example", secret)
			check := func(at time.Time, want ...string) {
				t.Helper()
				driver.messages = nil
				worker.RunAt(ctx, at)
				got := make(map[string]int)
				for _, message := range driver.messages {
					for _, address := range message.to {
						got[address]++
					}
				}
				if len(got) != len(want) {
					t.Fatalf("got %d different recipients, want %d", len(got), len(want))
				}
				for _, address := range want {
					if got[address] != 1 {
						t.Fatalf("expected exactly one delivery for each of %d recipients", len(want))
					}
				}
			}
			check(now, external.Email)
			token := reporting.UnsubscribeToken(secret, report.ID, external.ID)
			if err := store.OptOutReportRecipient(ctx, report.ID, external.ID, reporting.UnsubscribeTokenHash(token), now); err != nil {
				t.Fatal(err)
			}
			members := []uuid.UUID{owner}
			patch := api.UpdateReportRequest{RecipientUserIDs: &members}
			if tc.remove {
				patch.ExternalRecipientEmails = &[]string{}
				if _, err := store.UpdateReportDefinition(ctx, owner, report.ID, patch, secret); err != nil {
					t.Fatal(err)
				}
				if history := singleDeliveryRun(t, store, report.ID); history.Deliveries[0].RecipientEmail != "" {
					t.Fatal("removed address still visible in history")
				}
			}
			address := external.Email
			if tc.changeEmail {
				address = "previous@example.test"
			}
			member, err := store.CreateUser(ctx, address, "hash")
			if err != nil {
				t.Fatal(err)
			}
			if err := store.AddTeamMember(ctx, *report.TenantID, member, "member", owner); err != nil {
				t.Fatal(err)
			}
			if err := store.AddSiteMember(ctx, report.Sites[0].ID, member, "viewer", owner); err != nil {
				t.Fatal(err)
			}
			members = append(members, member)
			if _, err := store.UpdateReportDefinition(ctx, owner, report.ID, patch, "rotated-secret"); err != nil {
				t.Fatal(err)
			}
			next := now.Add(24 * time.Hour)
			if err := store.Exec(ctx, "UPDATE report_definitions SET next_run_at = ? WHERE id = ?", next.Add(-4*time.Hour), report.ID); err != nil {
				t.Fatal(err)
			}
			if tc.changeEmail {
				check(next, manager, address)
				if err := store.UpdateUserProfile(ctx, member, external.Email, "", ""); err != nil {
					t.Fatal(err)
				}
				next = next.Add(24 * time.Hour)
			}
			check(next, manager)
			if tc.remove {
				if err := store.ResubscribeReportRecipient(ctx, report.ID, member, next); err != nil {
					t.Fatal(err)
				}
			} else {
				invite, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, external.ID, "en", next, true)
				if err != nil {
					t.Fatal(err)
				}
				if err := store.ConfirmReportRecipient(ctx, invite.Token, next); err != nil {
					t.Fatal(err)
				}
			}
			check(next.Add(24*time.Hour), manager, external.Email)
		})
	}
}

func TestReportWorkerRechecksRecipientOnRetry(t *testing.T) {
	for _, retry := range []string{"automatic", "manual"} {
		for _, change := range []string{"member opt-out", "external opt-out", "scope reset", "scope reconfirmed", "old confirmation", "removed", "confirmed"} {
			t.Run(retry+"/"+change, func(t *testing.T) {
				ctx := t.Context()
				store := setupReportContentStore(t)
				report, now := setupDueReport(t, store, "manager@example.test", change != "member opt-out")
				recipient := report.Recipients[0]
				driver := &scheduledReportDriver{failRemaining: 1}
				worker := NewReportWorker(newTestTenantMgr(t, store), mailer.NewWithDriver(driver, nil), "https://hitkeep.example", "worker-test-secret")
				worker.RunAt(ctx, now)
				run := singleDeliveryRun(t, store, report.ID)
				if len(driver.messages) != 1 || driver.messages[0].to[0] != recipient.Email || run.Deliveries[0].Status != "failed" {
					t.Fatalf("first attempt = %+v, calls = %d", run, len(driver.messages))
				}

				var err error
				switch change {
				case "member opt-out", "external opt-out":
					token := reporting.UnsubscribeToken("worker-test-secret", report.ID, recipient.ID)
					err = store.OptOutReportRecipient(ctx, report.ID, recipient.ID, reporting.UnsubscribeTokenHash(token), now)
				case "scope reset", "scope reconfirmed":
					preset := api.ReportPresetPortfolioDigest
					_, err = store.UpdateReportDefinition(ctx, *report.CreatedBy, report.ID, api.UpdateReportRequest{Preset: &preset}, "worker-test-secret")
					if err == nil && change == "scope reconfirmed" {
						invite, prepareErr := store.PrepareReportRecipientConfirmation(ctx, report.ID, recipient.ID, "en", now.Add(time.Second), false)
						if prepareErr != nil {
							t.Fatal(prepareErr)
						}
						err = store.ConfirmReportRecipient(ctx, invite.Token, now.Add(2*time.Second))
					}
				case "old confirmation":
					err = store.Exec(ctx, "UPDATE report_recipients SET consent_version = 0 WHERE id = ?", recipient.ID)
				case "removed":
					_, err = store.UpdateReportDefinition(ctx, *report.CreatedBy, report.ID, api.UpdateReportRequest{
						RecipientUserIDs: &[]uuid.UUID{*report.CreatedBy}, ExternalRecipientEmails: &[]string{},
					}, "worker-test-secret")
				}
				if err != nil {
					t.Fatal(err)
				}
				retryAt := now.Add(5 * time.Minute)
				if retry == "manual" {
					retryAt = now.Add(time.Minute)
					err := store.RetryReportRun(ctx, run.ID, retryAt)
					if change == "confirmed" && err != nil || change != "confirmed" && !errors.Is(err, database.ErrReportNoRetryableDeliveries) {
						t.Fatalf("unexpected manual retry result for %s: %v", change, err)
					}
				}
				if change != "confirmed" {
					if due, err := store.ListDueReportDeliveries(ctx, retryAt, 10); err != nil || len(due) != 0 {
						t.Fatalf("ineligible delivery still due: %v, err=%v", due, err)
					}
					if claimed, err := store.ClaimReportDelivery(ctx, run.Deliveries[0].ID, retryAt); err != nil || claimed {
						t.Fatalf("ineligible delivery claimed=%v, err=%v", claimed, err)
					}
				}
				worker.RunAt(ctx, retryAt)
				after := singleDeliveryRun(t, store, report.ID)
				delivery := after.Deliveries[0]
				if after.ID != run.ID || after.CompletedAt == nil || delivery.ID != run.Deliveries[0].ID || delivery.RecipientID != recipient.ID || delivery.NextAttemptAt != nil {
					t.Fatalf("delivery history = %+v", after)
				}
				if change == "confirmed" {
					if len(driver.messages) != 2 || driver.messages[1].messageID != driver.messages[0].messageID || after.Status != "completed" || delivery.Status != "accepted" {
						t.Fatalf("eligible retry = %+v, calls = %d", after, len(driver.messages))
					}
					return
				}
				if len(driver.messages) != 1 || after.Status != "skipped" || delivery.Status != "skipped" || delivery.AttemptCount != 1 || delivery.SMTPAcceptedAt != nil {
					t.Fatalf("ineligible retry = %+v, calls = %d", after, len(driver.messages))
				}
				if change == "removed" && (delivery.RecipientEmail != "" || delivery.RecipientUserID != nil) {
					t.Fatal("removed recipient retained identifying details")
				}
				if change == "scope reconfirmed" {
					next := now.Add(24 * time.Hour)
					if err := store.Exec(ctx, "UPDATE report_definitions SET next_run_at = ? WHERE id = ?", next.Add(-4*time.Hour), report.ID); err != nil {
						t.Fatal(err)
					}
					worker.RunAt(ctx, next)
					if len(driver.messages) != 2 || driver.messages[1].messageID == driver.messages[0].messageID {
						t.Fatal("reconfirmation should allow the next scheduled report only")
					}
				}
			})
		}
	}
}

func TestReportWorkerStaleClaimCannotFinishReplacement(t *testing.T) {
	for _, manual := range []bool{false, true} {
		ctx := t.Context()
		store := setupReportContentStore(t)
		report, now := setupDueReportWorkerFixture(t, store, "overlap@example.test")
		now = now.Add(123456789 * time.Nanosecond)
		if _, err := store.ClaimDueReportRuns(ctx, now); err != nil {
			t.Fatal(err)
		}
		run := singleDeliveryRun(t, store, report.ID)
		id := run.Deliveries[0].ID
		claim := func(at time.Time) *database.PendingReportDelivery {
			t.Helper()
			if ok, err := store.ClaimReportDelivery(ctx, id, at); err != nil || !ok {
				t.Fatalf("claimed=%v: %v", ok, err)
			}
			delivery, err := store.GetPendingReportDelivery(ctx, id, at)
			if err != nil {
				t.Fatal(err)
			}
			return delivery
		}
		old := claim(now)
		later := now.Add(11 * time.Minute)
		if err := store.RecoverStaleReportDeliveries(ctx, later); err != nil {
			t.Fatal(err)
		}
		if manual {
			if err := store.RetryReportRun(ctx, run.ID, later); err != nil {
				t.Fatal(err)
			}
		}
		fresh := claim(later)
		if _, err := store.GetPendingReportDelivery(ctx, id, now); !errors.Is(err, database.ErrReportNotFound) {
			t.Fatalf("stale worker read a replacement claim: %v", err)
		}
		if ok, err := store.CanSendReportDelivery(ctx, old); err != nil || ok {
			t.Errorf("stale claim still valid after replacement, manual=%v: %v", manual, err)
		}
		// A late skip, SMTP error or acceptance belongs only to the original attempt.
		_ = store.MarkReportDeliverySkipped(ctx, id, "recipient_unavailable", now)
		_ = store.MarkReportDeliveryFailed(ctx, id, old.AttemptCount, "smtp_send_failed", now)
		_ = store.MarkReportDeliveryAccepted(ctx, id, now)
		if ok, err := store.CanSendReportDelivery(ctx, fresh); err != nil || !ok {
			t.Errorf("replacement overwritten by stale claim, manual=%v: %v", manual, err)
		}
	}
}

func TestReportWorkerConsentLostAfterClaim(t *testing.T) {
	ctx := t.Context()
	store := setupReportContentStore(t)
	report, now := setupDueReportWorkerFixture(t, store, "late@example.test")
	if _, err := store.ClaimDueReportRuns(ctx, now); err != nil {
		t.Fatal(err)
	}
	deliveryID := singleDeliveryRun(t, store, report.ID).Deliveries[0].ID
	if claimed, err := store.ClaimReportDelivery(ctx, deliveryID, now); err != nil || !claimed {
		t.Fatalf("claimed=%v, err=%v", claimed, err)
	}
	pending, err := store.GetPendingReportDelivery(ctx, deliveryID, now)
	if err != nil {
		t.Fatal(err)
	}
	token := reporting.UnsubscribeToken("worker-test-secret", report.ID, pending.RecipientID)
	if err := store.OptOutReportRecipient(ctx, report.ID, pending.RecipientID, reporting.UnsubscribeTokenHash(token), now); err != nil {
		t.Fatal(err)
	}
	if allowed, err := store.CanSendReportDelivery(ctx, pending); err != nil || allowed {
		t.Fatalf("stale recipient allowed=%v err=%v", allowed, err)
	}
	if _, err := store.GetPendingReportDelivery(ctx, deliveryID, now); !errors.Is(err, database.ErrReportNotFound) {
		t.Fatalf("pending recipient lookup after opt-out: %v", err)
	}
	driver := &scheduledReportDriver{}
	worker := NewReportWorker(newTestTenantMgr(t, store), mailer.NewWithDriver(driver, nil), "https://hitkeep.example", "worker-test-secret")
	worker.processNamedDelivery(ctx, deliveryID, now)
	run := singleDeliveryRun(t, store, report.ID)
	if len(driver.messages) != 0 || run.Status != "skipped" || run.CompletedAt == nil || run.Deliveries[0].Status != "skipped" {
		t.Fatalf("late opt-out run = %+v, calls = %d", run, len(driver.messages))
	}
}

func TestReportDeliveryRechecksScopeAtHandoff(t *testing.T) {
	for _, change := range []string{"member portfolio loses one site", "external team archived", "timezone changed"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			store := setupReportContentStore(t)
			external := change != "member portfolio loses one site"
			report, now := setupDueReport(t, store, "handoff@example.test", external)
			ownerID := *report.CreatedBy
			var revoke func() error
			if change == "timezone changed" {
				revoke = func() error {
					schedule := report.Schedule
					schedule.Timezone = "Europe/Berlin"
					_, err := store.UpdateReportDefinition(ctx, ownerID, report.ID, api.UpdateReportRequest{Schedule: &schedule}, "worker-test-secret")
					return err
				}
			} else if external {
				revoke = func() error {
					return store.Exec(ctx, "INSERT INTO tenant_archives (tenant_id, archived_at, archived_by) VALUES (?, ?, ?)", *report.TenantID, now, ownerID)
				}
			} else {
				// The owner retains their own site after losing the second one.
				otherID, err := store.CreateUser(ctx, "other@example.test", "hash")
				if err != nil {
					t.Fatal(err)
				}
				site, err := store.CreateSite(ctx, otherID, "shared.example.test")
				if err != nil {
					t.Fatal(err)
				}
				if err := store.AddSiteMember(ctx, site.ID, ownerID, "viewer", otherID); err != nil {
					t.Fatal(err)
				}
				preset, mode := api.ReportPresetPortfolioDigest, api.ReportSiteModeAllAccessible
				if _, err := store.UpdateReportDefinition(ctx, ownerID, report.ID, api.UpdateReportRequest{
					Preset: &preset, SiteMode: &mode, SiteIDs: &[]uuid.UUID{},
				}, "worker-test-secret"); err != nil {
					t.Fatal(err)
				}
				if err := store.Exec(ctx, "UPDATE report_definitions SET next_run_at = ? WHERE id = ?", now.Add(-4*time.Hour), report.ID); err != nil {
					t.Fatal(err)
				}
				revoke = func() error { return store.RemoveSiteMember(ctx, site.ID, ownerID, otherID) }
			}
			if _, err := store.ClaimDueReportRuns(ctx, now); err != nil {
				t.Fatal(err)
			}
			deliveryID := singleDeliveryRun(t, store, report.ID).Deliveries[0].ID
			if ok, err := store.ClaimReportDelivery(ctx, deliveryID, now); err != nil || !ok {
				t.Fatalf("claim = %v, err=%v", ok, err)
			}
			pending, err := store.GetPendingReportDelivery(ctx, deliveryID, now)
			if err != nil {
				t.Fatal(err)
			}
			if !external {
				if sites, err := store.ResolveReportSites(ctx, pending.Report, ownerID); err != nil || len(sites) != 2 {
					t.Fatalf("expected two sites before rendering, got %d, err=%v", len(sites), err)
				}
			}
			if ok, err := store.CanSendReportDelivery(ctx, pending); err != nil || !ok {
				t.Fatalf("eligible delivery = %v, err=%v", ok, err)
			}
			if err := revoke(); err != nil {
				t.Fatal(err)
			}
			if ok, err := store.CanSendReportDelivery(ctx, pending); err != nil || ok {
				t.Fatalf("stale report scope allowed = %v, err=%v", ok, err)
			}
		})
	}
}

type reportDowngradeProvider struct{ checked bool }

func (p *reportDowngradeProvider) ForTenant(context.Context, uuid.UUID) (*entitlements.Entitlements, error) {
	allowed := !p.checked
	p.checked = true
	return &entitlements.Entitlements{AllowExternalReportRecipients: allowed}, nil
}

func TestReportWorkerRechecksPlanAtHandoff(t *testing.T) {
	store := setupReportContentStore(t)
	report, now := setupDueReport(t, store, "downgrade@example.test", true)
	driver := &scheduledReportDriver{}
	worker := NewReportWorker(newTestTenantMgr(t, store), mailer.NewWithDriver(driver, nil), "https://hitkeep.example", "worker-test-secret")
	worker.WithEntitlements(entitlements.NewService(nil, &reportDowngradeProvider{}, &config.Config{CloudHosted: true}))
	worker.RunAt(t.Context(), now)
	run := singleDeliveryRun(t, store, report.ID)
	if len(driver.messages) != 0 || run.Status != "skipped" || run.Deliveries[0].SafeErrorCode != "plan_upgrade_required" {
		t.Fatalf("late downgrade status=%q code=%q calls=%d", run.Status, run.Deliveries[0].SafeErrorCode, len(driver.messages))
	}
}

func TestReportWorkerRecoversInterruptedFinalAttempt(t *testing.T) {
	ctx := t.Context()
	store := setupReportContentStore(t)
	report, now := setupDueReportWorkerFixture(t, store, "interrupted@example.test")
	driver := &scheduledReportDriver{failRemaining: 3}
	worker := NewReportWorker(newTestTenantMgr(t, store), mailer.NewWithDriver(driver, nil), "https://hitkeep.example", "worker-test-secret")
	worker.RunAt(ctx, now)
	worker.RunAt(ctx, now.Add(5*time.Minute))
	worker.RunAt(ctx, now.Add(35*time.Minute))
	fourth := now.Add(155 * time.Minute)
	id := singleDeliveryRun(t, store, report.ID).Deliveries[0].ID
	if claimed, err := store.ClaimReportDelivery(ctx, id, fourth); err != nil || !claimed {
		t.Fatalf("fourth claim = %v, err=%v", claimed, err)
	}
	worker.RunAt(ctx, fourth.Add(10*time.Minute))
	run := singleDeliveryRun(t, store, report.ID)
	delivery := run.Deliveries[0]
	if len(driver.messages) != 3 || run.Status != "failed" || run.CompletedAt == nil || delivery.Status != "failed" ||
		delivery.AttemptCount != 4 || delivery.NextAttemptAt != nil || delivery.SafeErrorCode != "worker_interrupted" {
		t.Fatalf("interrupted run = %+v, calls = %d", run, len(driver.messages))
	}
}

func singleDeliveryRun(t *testing.T, store *database.Store, reportID uuid.UUID) api.ReportRun {
	t.Helper()
	runs, err := store.ListReportRuns(t.Context(), reportID, 10)
	if err != nil || len(runs) != 1 || len(runs[0].Deliveries) != 1 {
		t.Fatalf("expected one run with one delivery, got %+v, err=%v", runs, err)
	}
	return runs[0]
}

func setupDueReportWorkerFixture(t *testing.T, store *database.Store, email string) (*api.ReportDefinition, time.Time) {
	t.Helper()
	return setupDueReport(t, store, email, false)
}

func setupDueReport(t *testing.T, store *database.Store, email string, external bool) (*api.ReportDefinition, time.Time) {
	t.Helper()
	ctx := context.Background()
	userID, err := store.CreateUser(ctx, email, "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, userID, "delivery-"+uuid.NewString()+".example.test")
	if err != nil {
		t.Fatal(err)
	}
	req := api.CreateReportRequest{
		Name: "Daily delivery", Scope: api.ReportScopePersonal, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID}, RecipientUserIDs: []uuid.UUID{userID},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
		Status:   api.ReportStatusActive,
	}
	if external {
		tenantID, err := store.GetSiteTenantID(ctx, site.ID)
		if err != nil {
			t.Fatal(err)
		}
		req.Scope = api.ReportScopeTeam
		req.TenantID = &tenantID
		req.RecipientUserIDs = nil
		req.ExternalRecipientEmails = []string{"external@example.test"}
	}
	report, err := store.CreateReportDefinition(ctx, userID, req, "worker-test-secret")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 22, 12, 0, 0, 0, time.UTC)
	if external {
		invitation, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, report.Recipients[0].ID, "en", now.Add(-time.Hour), false)
		if err != nil {
			t.Fatal(err)
		}
		if err := store.ConfirmReportRecipient(ctx, invitation.Token, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.DB().ExecContext(ctx, "UPDATE report_definitions SET next_run_at = ? WHERE id = ?", time.Date(2026, 7, 22, 8, 0, 0, 0, time.UTC), report.ID); err != nil {
		t.Fatal(err)
	}
	return report, now
}

func setupReportContentStore(t *testing.T) *database.Store {
	t.Helper()
	return testdb.Shared(t)
}

func reportingPeriod(schedule api.ReportSchedule, scheduledFor time.Time) (time.Time, time.Time, time.Time, time.Time, error) {
	return reporting.PeriodBounds(schedule, scheduledFor)
}

func TestPortfolioRetainsPartialScopeWithoutRefreshingCharts(t *testing.T) {
	ctx := t.Context()
	store := setupReportContentStore(t)
	userID, err := store.CreateUser(ctx, "portfolio@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, userID, "portfolio.example.test")
	if err != nil {
		t.Fatal(err)
	}
	report := &api.ReportDefinition{
		ID: uuid.New(), Scope: api.ReportScopeTeam, Preset: api.ReportPresetPortfolioDigest, SiteMode: api.ReportSiteModeSelected,
		Sites:    []api.ReportSite{{ID: site.ID, Domain: site.Domain}, {ID: uuid.New(), Domain: "unavailable.example.test"}},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyWeekly, Timezone: "UTC", LocalTime: "08:00", WeeklyDay: new(1)},
	}
	scheduled := time.Date(2026, 3, 30, 8, 0, 0, 0, time.UTC)
	start, end, prior, _, err := reporting.PeriodBounds(report.Schedule, scheduled)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []time.Time{prior, start} {
		if err := store.CreateHit(ctx, &api.Hit{
			SiteID: site.ID, SessionID: uuid.New(), PageID: uuid.New(), Path: "/", Timestamp: at.Add(time.Hour),
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Exec(ctx, `INSERT INTO imported_traffic_daily (site_id, import_id, date, pageviews, visits, source_file)
		VALUES (?, ?, ?, 123, 34, 'traffic.csv')`, site.ID, uuid.New(), start); err != nil {
		t.Fatal(err)
	}
	builder := NewReportContentBuilder(store, func(_ context.Context, id uuid.UUID) (*database.Store, error) {
		if id != site.ID {
			return nil, errors.New("unavailable")
		}
		return store, nil
	}, "https://private.example")
	request := ReportContentRequest{
		Report: report, RecipientLocale: "en", SelfContained: true, ScheduledFor: scheduled,
		PeriodStart: start, PeriodEnd: end,
	}
	email, send, err := builder.Build(ctx, request)
	if err != nil || !send {
		t.Fatalf("portfolio send=%v err=%v", send, err)
	}
	rendered, err := mailer.Render(email, mailer.RenderOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{rendered.Text, rendered.HTML} {
		for _, want := range []string{site.Domain, "124", "Sessions", "35", "unavailable.example.test", "Data unavailable"} {
			if !strings.Contains(part, want) {
				t.Fatalf("portfolio lost %q", want)
			}
		}
		if strings.Contains(part, "private.example") {
			t.Fatal("external portfolio includes member URLs")
		}
	}
	var dirty int
	if err := store.DB().QueryRowContext(ctx, `
		SELECT count(*) FROM rollup_dirty_buckets
		WHERE site_id = ? AND rollup_type = 'hit' AND bucket_unit = 'day'
	`, site.ID).Scan(&dirty); err != nil || dirty != 2 {
		t.Fatalf("portfolio should leave both chart buckets dirty, got %d, err=%v", dirty, err)
	}
	report.Sites = report.Sites[1:]
	if email, send, err := builder.Build(ctx, request); err != nil || send || email != nil {
		t.Fatalf("all sites unavailable: got %T send=%v err=%v", email, send, err)
	}
}
