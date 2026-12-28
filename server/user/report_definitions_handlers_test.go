package user

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/entitlements"
	json "hitkeep/jsonapi"
	"hitkeep/mailer"
	"hitkeep/reporting"
	"hitkeep/server/shared"
)

type reportCaptureDriver struct {
	subject   string
	htmlBody  string
	textBody  string
	messageID string
	headers   map[string]string
	sendErr   error
}

func (d *reportCaptureDriver) Send(message mailer.Message) error {
	d.subject, d.htmlBody, d.textBody, d.messageID, d.headers = message.Subject, message.HTML, message.Text, message.MessageID, message.Headers
	return d.sendErr
}

func (d *reportCaptureDriver) Close() error { return nil }

func TestCreateReportValidatesQuarterHourAndMailAvailability(t *testing.T) {
	t.Parallel()
	h, store, userID := setupUserSecurityTestEnv(t)
	defer store.Close()
	site, err := store.CreateSite(context.Background(), userID, "report-handler.example.test")
	if err != nil {
		t.Fatal(err)
	}

	request := api.CreateReportRequest{
		Name: "Morning report", Scope: api.ReportScopePersonal, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID}, RecipientUserIDs: []uuid.UUID{uuid.New()},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "Europe/Berlin", LocalTime: "08:10"},
		Status:   api.ReportStatusDraft,
	}
	response := performReportCreate(t, h, userID, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("off-grid schedule status = %d, want %d: %s", response.Code, http.StatusBadRequest, response.Body.String())
	}

	request.Schedule.LocalTime = "08:15"
	request.Status = api.ReportStatusActive
	response = performReportCreate(t, h, userID, request)
	if response.Code != http.StatusConflict {
		t.Fatalf("active report without mail status = %d, want %d", response.Code, http.StatusConflict)
	}

	request.Status = api.ReportStatusDraft
	response = performReportCreate(t, h, userID, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("draft report status = %d, want %d: %s", response.Code, http.StatusCreated, response.Body.String())
	}
	var report api.ReportDefinition
	if err := json.UnmarshalRead(response.Body, &report); err != nil {
		t.Fatal(err)
	}
	if report.Schedule.Timezone != "Europe/Berlin" || report.Schedule.LocalTime != "08:15" {
		t.Fatalf("stored schedule = %+v", report.Schedule)
	}
	if len(report.Recipients) != 1 || report.Recipients[0].UserID == nil || *report.Recipients[0].UserID != userID {
		t.Fatalf("personal recipients = %+v, want current user only", report.Recipients)
	}
}

func TestCreateTeamReportRequiresRecipientAccessToEverySite(t *testing.T) {
	t.Parallel()
	h, store, ownerID := setupUserSecurityTestEnv(t)
	defer store.Close()
	ctx := context.Background()
	memberID, err := store.CreateUser(ctx, "report-member@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	team, err := store.CreateTenant(ctx, ownerID, "Reporting Team", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddTeamMember(ctx, team.ID, memberID, "member", ownerID); err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveTenantID(ctx, ownerID, team.ID); err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, ownerID, "team-report.example.test")
	if err != nil {
		t.Fatal(err)
	}

	request := api.CreateReportRequest{
		Name: "Team portfolio", Scope: api.ReportScopeTeam, TenantID: &team.ID, Preset: api.ReportPresetPortfolioDigest,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID}, RecipientUserIDs: []uuid.UUID{memberID},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyWeekly, Timezone: "UTC", LocalTime: "08:00", WeeklyDay: new(1)},
		Status:   api.ReportStatusDraft,
	}
	response := performReportCreate(t, h, ownerID, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("recipient without site access status = %d, want %d: %s", response.Code, http.StatusBadRequest, response.Body.String())
	}
	if err := store.AddSiteMember(ctx, site.ID, memberID, "viewer", ownerID); err != nil {
		t.Fatal(err)
	}
	response = performReportCreate(t, h, ownerID, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("authorized team report status = %d, want %d: %s", response.Code, http.StatusCreated, response.Body.String())
	}
}

func TestExternalReportRecipientsRequireTeamManagerAndCanonicalizeMembers(t *testing.T) {
	t.Parallel()
	h, store, ownerID := setupUserSecurityTestEnv(t)
	defer store.Close()
	ctx := context.Background()
	memberID, err := store.CreateUser(ctx, "canonical-member@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	team, err := store.CreateTenant(ctx, ownerID, "External Reporting Team", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddTeamMember(ctx, team.ID, memberID, "member", ownerID); err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveTenantID(ctx, ownerID, team.ID); err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, ownerID, "external-handler.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddSiteMember(ctx, site.ID, memberID, "viewer", ownerID); err != nil {
		t.Fatal(err)
	}

	personal := api.CreateReportRequest{
		Name: "Personal external", Scope: api.ReportScopePersonal, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID}, RecipientUserIDs: []uuid.UUID{ownerID}, ExternalRecipientEmails: []string{"client@example.test"},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"}, Status: api.ReportStatusDraft,
	}
	if response := performReportCreate(t, h, ownerID, personal); response.Code != http.StatusBadRequest {
		t.Fatalf("personal external status = %d, want 400", response.Code)
	}

	teamRequest := personal
	teamRequest.Name = "Canonical member"
	teamRequest.Scope = api.ReportScopeTeam
	teamRequest.TenantID = &team.ID
	teamRequest.RecipientUserIDs = nil
	teamRequest.ExternalRecipientEmails = []string{" CANONICAL-MEMBER@EXAMPLE.TEST "}
	response := performReportCreate(t, h, ownerID, teamRequest)
	if response.Code != http.StatusCreated {
		t.Fatalf("canonical report status = %d: %s", response.Code, response.Body.String())
	}
	var report api.ReportDefinition
	if err := json.UnmarshalRead(response.Body, &report); err != nil {
		t.Fatal(err)
	}
	if len(report.Recipients) != 1 || report.Recipients[0].Kind != api.ReportRecipientKindMember || report.Recipients[0].UserID == nil || *report.Recipients[0].UserID != memberID {
		t.Fatalf("canonical recipients = %+v", report.Recipients)
	}

	teamRequest.Name = "Member cannot manage"
	teamRequest.RecipientUserIDs = []uuid.UUID{memberID}
	teamRequest.ExternalRecipientEmails = []string{"client@example.test"}
	if response := performReportCreate(t, h, memberID, teamRequest); response.Code != http.StatusForbidden {
		t.Fatalf("member external status = %d, want 403: %s", response.Code, response.Body.String())
	}

	teamRequest.Name = "Too many recipients"
	teamRequest.RecipientUserIDs = []uuid.UUID{ownerID}
	teamRequest.ExternalRecipientEmails = make([]string, 26)
	for index := range teamRequest.ExternalRecipientEmails {
		teamRequest.ExternalRecipientEmails[index] = fmt.Sprintf("client-%d@example.test", index)
	}
	if response := performReportCreate(t, h, ownerID, teamRequest); response.Code != http.StatusBadRequest {
		t.Fatalf("recipient cap status = %d, want 400", response.Code)
	}
}

func TestExternalReportRecipientsRequirePaidCloudPlan(t *testing.T) {
	t.Parallel()
	h, store, _ := setupUserSecurityTestEnv(t)
	defer store.Close()
	ctx := context.Background()
	managerID, err := store.CreateUser(ctx, "cloud-report-manager@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	memberID, err := store.CreateUser(ctx, "cloud-report-member@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	team, err := store.CreateTenant(ctx, managerID, "Cloud reporting team", "")
	if err != nil {
		t.Fatal(err)
	}
	teamID := team.ID
	if err := store.SetActiveTenantID(ctx, managerID, teamID); err != nil {
		t.Fatal(err)
	}
	if err := store.AddTeamMember(ctx, teamID, memberID, "member", managerID); err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, managerID, "cloud-plan-report.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddSiteMember(ctx, site.ID, memberID, "viewer", managerID); err != nil {
		t.Fatal(err)
	}

	h.ctx.Config.CloudHosted = true
	h.ctx.Entitlements = entitlements.NewStaticProvider(
		entitlements.Entitlements{},
		entitlements.PlanInfo{Code: entitlements.PlanCodeFree, Name: "Free"},
	)
	request := api.CreateReportRequest{
		Name: "Cloud client report", Scope: api.ReportScopeTeam, TenantID: &teamID,
		Preset: api.ReportPresetSiteSummary, SiteMode: api.ReportSiteModeSelected,
		SiteIDs: []uuid.UUID{site.ID}, RecipientUserIDs: []uuid.UUID{managerID},
		ExternalRecipientEmails: []string{"client@example.test"},
		Schedule:                api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
		Status:                  api.ReportStatusDraft,
	}
	response := performReportCreate(t, h, managerID, request)
	if response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), `"code":"plan_upgrade_required"`) {
		t.Fatalf("Free external recipient status = %d, want 403 plan_upgrade_required: %s", response.Code, response.Body.String())
	}

	request.Name = "Canonical member on Free"
	request.RecipientUserIDs = nil
	request.ExternalRecipientEmails = []string{" CLOUD-REPORT-MEMBER@EXAMPLE.TEST "}
	response = performReportCreate(t, h, managerID, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("member canonicalization on Free status = %d, want 201: %s", response.Code, response.Body.String())
	}

	h.ctx.Entitlements = entitlements.NewStaticProvider(
		entitlements.Entitlements{AllowExternalReportRecipients: true},
		entitlements.PlanInfo{Code: "pro", Name: "Pro"},
	)
	request.Name = "Pro client report"
	request.RecipientUserIDs = []uuid.UUID{managerID}
	request.ExternalRecipientEmails = []string{"client@example.test"}
	response = performReportCreate(t, h, managerID, request)
	if response.Code != http.StatusCreated {
		t.Fatalf("Pro external recipient status = %d, want 201: %s", response.Code, response.Body.String())
	}
	var report api.ReportDefinition
	if err := json.UnmarshalRead(response.Body, &report); err != nil {
		t.Fatal(err)
	}
	var external api.ReportRecipient
	for _, recipient := range report.Recipients {
		if recipient.Kind == api.ReportRecipientKindExternal {
			external = recipient
		}
	}
	if external.ID == uuid.Nil {
		t.Fatal("Pro report did not retain its external recipient")
	}

	driver := &reportCaptureDriver{}
	h.ctx.Mailer = mailer.NewWithDriver(driver, h.ctx.Config)
	h.ctx.Entitlements = entitlements.NewStaticProvider(
		entitlements.Entitlements{},
		entitlements.PlanInfo{Code: entitlements.PlanCodeFree, Name: "Free"},
	)
	preview := func(actor uuid.UUID, id *uuid.UUID, definition api.CreateReportRequest) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(api.ReportPreviewRequest{Definition: definition, ReportID: id})
		if err != nil {
			t.Fatal(err)
		}
		return previewReportAs(t, h, actor, body, api.ReportRecipientKindExternal)
	}
	request.Name = "Later report"
	request.Schedule.LocalTime = "09:15"
	request.ExternalRecipientEmails = []string{" CLIENT@example.test "}
	if duplicate := preview(managerID, nil, request); duplicate.Code != http.StatusForbidden {
		t.Fatalf("Free preview without an existing report = %d", duplicate.Code)
	}
	if denied := preview(memberID, &report.ID, request); denied.Code != http.StatusNotFound {
		t.Fatalf("non-manager preview = %d", denied.Code)
	}
	rendered := preview(managerID, &report.ID, request)
	var content api.ReportPreview
	if rendered.Code != http.StatusOK || json.UnmarshalRead(rendered.Body, &content) != nil ||
		content.RecipientCount != 1 || content.PendingRecipientCount != 0 || !strings.Contains(content.HTML, site.Domain) {
		t.Fatalf("Free preview = %d, recipients=%d pending=%d", rendered.Code, content.RecipientCount, content.PendingRecipientCount)
	}
	paused := api.ReportStatusPaused
	update := performReportUpdate(t, h, managerID, report.ID, api.UpdateReportRequest{
		Name: &request.Name, Status: &paused, Schedule: &request.Schedule, ExternalRecipientEmails: &request.ExternalRecipientEmails,
	})
	if update.Code != http.StatusOK {
		t.Fatalf("Free pause with retained external recipient status = %d, want 200: %s", update.Code, update.Body.String())
	}
	var edited api.ReportDefinition
	if err := json.UnmarshalRead(update.Body, &edited); err != nil || edited.Status != paused || edited.Name != request.Name ||
		edited.Schedule.LocalTime != "09:15" || edited.ConsentVersion != report.ConsentVersion || len(edited.Recipients) != 2 || driver.subject != "" {
		t.Fatalf("retained recipient update = %+v, err=%v", edited, err)
	}
	added := request
	added.ExternalRecipientEmails = []string{"client@example.test", "another@example.test"}
	if resp := preview(managerID, &report.ID, added); resp.Code != http.StatusForbidden {
		t.Fatalf("Free preview with added recipient = %d", resp.Code)
	}
	if resp := performReportUpdate(t, h, managerID, report.ID, api.UpdateReportRequest{ExternalRecipientEmails: &added.ExternalRecipientEmails}); resp.Code != http.StatusForbidden {
		t.Fatalf("Free save with added recipient = %d", resp.Code)
	}
	portfolio := api.ReportPresetPortfolioDigest
	expanded := request
	expanded.Preset = portfolio
	if resp := preview(managerID, &report.ID, expanded); resp.Code != http.StatusForbidden {
		t.Fatalf("Free preview after scope change = %d", resp.Code)
	}
	update = performReportUpdate(t, h, managerID, report.ID, api.UpdateReportRequest{Preset: &portfolio})
	if update.Code != http.StatusForbidden || !strings.Contains(update.Body.String(), `"code":"plan_upgrade_required"`) {
		t.Fatalf("Free material scope update status = %d, want 403 plan_upgrade_required: %s", update.Code, update.Body.String())
	}
	resendRequest := withTestUser(httptest.NewRequest(http.MethodPost, "/api/reports/"+report.ID.String()+"/recipients/"+external.ID.String()+"/confirmation", nil), managerID)
	resendRequest.SetPathValue("report_id", report.ID.String())
	resendRequest.SetPathValue("recipient_id", external.ID.String())
	resend := httptest.NewRecorder()
	h.handleResendReportRecipientConfirmation().ServeHTTP(resend, resendRequest)
	if resend.Code != http.StatusForbidden || !strings.Contains(resend.Body.String(), `"code":"plan_upgrade_required"`) {
		t.Fatalf("Free confirmation resend status = %d, want 403 plan_upgrade_required: %s", resend.Code, resend.Body.String())
	}
	if driver.subject != "" {
		t.Fatal("restricted recipient received an invitation")
	}
	h.ctx.Config.CloudHosted = false
	prepared, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, external.ID, "en", time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ConfirmReportRecipient(ctx, prepared.Token, time.Now()); err != nil {
		t.Fatal(err)
	}
	rendered = preview(managerID, &report.ID, expanded)
	if rendered.Code != http.StatusOK || json.UnmarshalRead(rendered.Body, &content) != nil || content.RecipientCount != 1 || content.PendingRecipientCount != 1 {
		t.Fatalf("self-hosted scope change should require fresh confirmation, got %d, recipients=%d pending=%d", rendered.Code, content.RecipientCount, content.PendingRecipientCount)
	}
	h.ctx.Config.CloudHosted = true
	empty := []string{}
	update = performReportUpdate(t, h, managerID, report.ID, api.UpdateReportRequest{ExternalRecipientEmails: &empty})
	var removed api.ReportDefinition
	if err := json.UnmarshalRead(update.Body, &removed); err != nil || update.Code != http.StatusOK || len(removed.Recipients) != 1 || removed.Recipients[0].Kind != api.ReportRecipientKindMember {
		t.Fatalf("Free removal failed, status=%d recipients=%d err=%v", update.Code, len(removed.Recipients), err)
	}
}

func TestReportEditRequiresReviewAfterRecipientDecision(t *testing.T) {
	t.Parallel()
	h, manager, report := setupReportDuringEdit(t)
	store, ctx := h.ctx.Store, t.Context()
	id := report.Recipients[0].ID
	hash := reporting.UnsubscribeTokenHash(reporting.UnsubscribeToken(h.ctx.Config.JWTSecret, report.ID, id))
	if err := store.SetReportRecipientTokenHash(ctx, id, hash); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	review := func(status api.ReportRecipientStatus) {
		t.Helper()
		name := "Stale draft"
		res := performReportUpdate(t, h, manager, report.ID, api.UpdateReportRequest{Name: &name, ExpectedUpdatedAt: &report.UpdatedAt})
		if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), `"code":"report_changed"`) {
			t.Fatalf("stale draft after %s returned %d", status, res.Code)
		}
		fresh, err := store.GetReportDefinition(ctx, report.ID)
		if err != nil || !fresh.UpdatedAt.After(report.UpdatedAt) || fresh.Name != report.Name || fresh.Recipients[0].Status != status {
			t.Fatalf("recipient decision or report revision lost: %v", err)
		}
		report = fresh
	}

	first, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, id, "en", now, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ConfirmReportRecipient(ctx, first.Token, now); err != nil {
		t.Fatal(err)
	}
	review(api.ReportRecipientStatusConfirmed)
	if err := store.OptOutReportRecipient(ctx, report.ID, id, hash, now); err != nil {
		t.Fatal(err)
	}
	review(api.ReportRecipientStatusOptedOut)
	fresh, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, id, "en", now.Add(time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeclineReportRecipient(ctx, fresh.Token, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	review(api.ReportRecipientStatusOptedOut)
	name := "Reviewed"
	res := performReportUpdate(t, h, manager, report.ID, api.UpdateReportRequest{Name: &name, ExpectedUpdatedAt: &report.UpdatedAt})
	if res.Code != http.StatusOK {
		t.Fatalf("reviewed edit returned %d", res.Code)
	}
}

func TestReportRecipientConfirmationRequiresExplicitDecision(t *testing.T) {
	t.Parallel()
	h, store, managerID := setupUserSecurityTestEnv(t)
	defer store.Close()
	ctx := t.Context()
	tenantID, err := store.GetDefaultTenantID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, managerID, "confirmation-handler.example.test")
	if err != nil {
		t.Fatal(err)
	}
	report, err := store.CreateReportDefinition(ctx, managerID, api.CreateReportRequest{
		Name: "Consent handler", Scope: api.ReportScopeTeam, TenantID: &tenantID, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID}, RecipientUserIDs: []uuid.UUID{managerID}, ExternalRecipientEmails: []string{"client@example.test"},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"}, Status: api.ReportStatusDraft,
	}, h.ctx.Config.JWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	external := report.Recipients[0]
	if external.Kind != api.ReportRecipientKindExternal {
		external = report.Recipients[1]
	}
	prepared, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, external.ID, "en", time.Now().UTC(), false)
	if err != nil {
		t.Fatal(err)
	}

	post := func(body string, streamed bool) int {
		t.Helper()
		request := httptest.NewRequest(http.MethodPost, "/api/report-recipient-confirmations/test", strings.NewReader(body))
		request.SetPathValue("opaque_token", prepared.Token)
		if streamed {
			request.ContentLength = -1
		}
		response := httptest.NewRecorder()
		h.handleConfirmReportRecipient().ServeHTTP(response, request)
		return response.Code
	}
	for _, body := range []string{"", "null", "{}", `{"action":""}`, `{"action":null}`, `{"action":"later"}`, `{"action":`} {
		if post(body, false) != http.StatusBadRequest || post(body, true) != http.StatusBadRequest {
			t.Fatal("a missing or invalid decision must leave the invitation pending")
		}
	}
	if got := post(`{"action":"decline"}`, true); got != http.StatusNoContent {
		t.Fatalf("streamed decline status = %d", got)
	}
	after, err := store.GetReportDefinition(ctx, report.ID)
	if err != nil || externalRecipientStatusForHandler(after) != api.ReportRecipientStatusOptedOut {
		t.Fatalf("streamed decline did not opt out: %v", err)
	}
	if got := post(`{"action":"confirm"}`, false); got != http.StatusBadRequest {
		t.Fatalf("declined invitation was reusable, status = %d", got)
	}
}

func TestReportRecipientConfirmationGETDoesNotMutateAndPOSTIsSingleUse(t *testing.T) {
	t.Parallel()
	h, store, managerID := setupUserSecurityTestEnv(t)
	defer store.Close()
	ctx := context.Background()
	tenantID, err := store.GetDefaultTenantID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, managerID, "confirmation-handler.example.test")
	if err != nil {
		t.Fatal(err)
	}
	report, err := store.CreateReportDefinition(ctx, managerID, api.CreateReportRequest{
		Name: "Consent handler", Scope: api.ReportScopeTeam, TenantID: &tenantID, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID}, RecipientUserIDs: []uuid.UUID{managerID}, ExternalRecipientEmails: []string{"client@example.test"},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"}, Status: api.ReportStatusDraft,
	}, h.ctx.Config.JWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	external := report.Recipients[0]
	if external.Kind != api.ReportRecipientKindExternal {
		external = report.Recipients[1]
	}
	prepared, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, external.ID, "en", time.Now().UTC(), false)
	if err != nil {
		t.Fatal(err)
	}

	get := httptest.NewRequest(http.MethodGet, "/api/report-recipient-confirmations/"+prepared.Token, nil)
	get.SetPathValue("opaque_token", prepared.Token)
	getResponse := httptest.NewRecorder()
	h.handleGetReportRecipientConfirmation().ServeHTTP(getResponse, get)
	if getResponse.Code != http.StatusOK || !strings.Contains(getResponse.Body.String(), site.Domain) {
		t.Fatalf("confirmation GET = %d %s", getResponse.Code, getResponse.Body.String())
	}
	afterGET, err := store.GetReportDefinition(ctx, report.ID)
	if err != nil || externalRecipientStatusForHandler(afterGET) != api.ReportRecipientStatusPending {
		t.Fatalf("GET mutated confirmation: %+v err=%v", afterGET, err)
	}

	body := bytes.NewBufferString(`{"action":"confirm"}`)
	post := httptest.NewRequest(http.MethodPost, "/api/report-recipient-confirmations/"+prepared.Token, body)
	post.SetPathValue("opaque_token", prepared.Token)
	postResponse := httptest.NewRecorder()
	h.handleConfirmReportRecipient().ServeHTTP(postResponse, post)
	if postResponse.Code != http.StatusNoContent {
		t.Fatalf("confirmation POST = %d %s", postResponse.Code, postResponse.Body.String())
	}

	second := httptest.NewRequest(http.MethodPost, "/api/report-recipient-confirmations/"+prepared.Token, bytes.NewBufferString(`{"action":"confirm"}`))
	second.SetPathValue("opaque_token", prepared.Token)
	secondResponse := httptest.NewRecorder()
	h.handleConfirmReportRecipient().ServeHTTP(secondResponse, second)
	if secondResponse.Code != http.StatusBadRequest {
		t.Fatalf("reused confirmation status = %d, want 400", secondResponse.Code)
	}
}

func resendReportAs(h *handler, actor, reportID, recipientID uuid.UUID, body string) *httptest.ResponseRecorder {
	req := withTestUser(httptest.NewRequest(http.MethodPost, "/api/reports/"+reportID.String()+"/recipients/"+recipientID.String()+"/confirmation", strings.NewReader(body)), actor)
	req.SetPathValue("report_id", reportID.String())
	req.SetPathValue("recipient_id", recipientID.String())
	response := httptest.NewRecorder()
	h.handleResendReportRecipientConfirmation().ServeHTTP(response, req)
	return response
}

func TestReportResendChecksOptionalDashboardRevision(t *testing.T) {
	t.Parallel()
	h, manager, report := setupReportDuringEdit(t)
	store, ctx := h.ctx.Store, t.Context()
	driver := &reportCaptureDriver{}
	h.ctx.Mailer = mailer.NewWithDriver(driver, h.ctx.Config)
	id := report.Recipients[0].ID
	now := time.Now().UTC()
	first, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, id, "en", now.Add(-time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeclineReportRecipient(ctx, first.Token, now); err != nil {
		t.Fatal(err)
	}
	resend := func(at time.Time) *httptest.ResponseRecorder {
		return resendReportAs(h, manager, report.ID, id, `{"expected_updated_at":"`+at.Format(time.RFC3339Nano)+`"}`)
	}
	if res := resendReportAs(h, manager, report.ID, id, `{"expected_updated_at":"invalid"}`); res.Code != http.StatusBadRequest {
		t.Fatalf("malformed revision returned %d", res.Code)
	}
	if res := resend(report.UpdatedAt); res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), `"code":"report_changed"`) || driver.subject != "" {
		t.Fatalf("stale dashboard resend returned %d or sent mail", res.Code)
	}
	reviewed, err := store.GetReportDefinition(ctx, report.ID)
	if err != nil || reviewed.Recipients[0].OptedOutAt == nil || reviewed.Recipients[0].ConfirmationExpiresAt != nil {
		t.Fatalf("stale dashboard changed the declined invitation: %v", err)
	}
	if res := resend(reviewed.UpdatedAt); res.Code != http.StatusAccepted || driver.subject == "" {
		t.Fatalf("reviewed reinvitation returned %d", res.Code)
	}
}

func TestReportResendAfterRollbackOptOutRequiresOneReview(t *testing.T) {
	t.Parallel()
	h, manager, report := setupReportDuringEdit(t)
	store, ctx := h.ctx.Store, t.Context()
	driver := &reportCaptureDriver{}
	h.ctx.Mailer = mailer.NewWithDriver(driver, h.ctx.Config)
	id := report.Recipients[0].ID

	// The compatibility release can revoke an invitation without changing
	// the report revision. A repeated unsubscribe keeps the first opt-out.
	now := time.Now().UTC().Truncate(time.Second)
	before, revoked := now.Add(-time.Hour), now.Add(-time.Minute)
	if err := store.Exec(ctx, "UPDATE report_definitions SET updated_at = ? WHERE id = ?", before, report.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(ctx, `
		UPDATE report_recipients
		SET opted_out_at = ?, confirmation_sent_at = ?, updated_at = ?
		WHERE id = ?
	`, before.Add(-time.Hour), before, revoked, id); err != nil {
		t.Fatal(err)
	}

	resend := func(at time.Time) *httptest.ResponseRecorder {
		return resendReportAs(h, manager, report.ID, id, `{"expected_updated_at":"`+at.Format(time.RFC3339Nano)+`"}`)
	}
	if res := resend(before); res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), `"code":"report_changed"`) || driver.subject != "" {
		t.Fatalf("stale resend after rollback returned %d or handed off mail", res.Code)
	}
	reviewed, err := store.GetReportDefinition(ctx, report.ID)
	if err != nil || !reviewed.UpdatedAt.After(before) || reviewed.Recipients[0].OptedOutAt == nil || reviewed.Recipients[0].ConfirmationExpiresAt != nil {
		t.Fatalf("review must retain the opt-out and invalidate the old revision: %v", err)
	}
	if res := resend(reviewed.UpdatedAt); res.Code != http.StatusAccepted || driver.subject == "" {
		t.Fatalf("reviewed resend returned %d", res.Code)
	}
	if res := resend(reviewed.UpdatedAt); res.Code != http.StatusTooManyRequests {
		t.Fatalf("pending reinvitation must retain its cooldown, got %d", res.Code)
	}
}

func TestReportResendUsesTheAuthorizedRecipientState(t *testing.T) {
	t.Parallel()
	for _, confirm := range []bool{false, true} {
		h, manager, report := setupReportDuringEdit(t)
		store, ctx := h.ctx.Store, t.Context()
		driver := &reportCaptureDriver{}
		h.ctx.Mailer = mailer.NewWithDriver(driver, h.ctx.Config)
		id := report.Recipients[0].ID
		now := time.Now().UTC()
		first, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, id, "en", now.Add(-time.Hour), false)
		if err != nil {
			t.Fatal(err)
		}
		decide := store.DeclineReportRecipient
		want := api.ReportRecipientStatusOptedOut
		if confirm {
			decide = store.ConfirmReportRecipient
			want = api.ReportRecipientStatusConfirmed
		}
		h.ctx.Config.CloudHosted = true
		h.ctx.Entitlements = reportConsentAtAuthorization(func() {
			if err := decide(ctx, first.Token, now); err != nil {
				t.Fatal(err)
			}
		})
		res := resendReportAs(h, manager, report.ID, id, "")
		if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), `"code":"report_changed"`) || driver.subject != "" {
			t.Fatalf("resend after %s returned %d or sent mail", want, res.Code)
		}
		saved, err := store.GetReportDefinition(ctx, report.ID)
		if err != nil || saved.Recipients[0].Status != want || saved.Recipients[0].ConfirmationExpiresAt != nil {
			t.Fatalf("resend changed %s: %v", want, err)
		}
		if !confirm {
			h.ctx.Entitlements = reportConsentAtAuthorization(func() {})
			res = resendReportAs(h, manager, report.ID, id, "{}")
			if res.Code != http.StatusAccepted || driver.subject == "" {
				t.Fatalf("deliberate reinvitation returned %d", res.Code)
			}
			saved, err = store.GetReportDefinition(ctx, report.ID)
			if err != nil || saved.Recipients[0].OptedOutAt == nil || saved.Recipients[0].ConfirmationExpiresAt == nil {
				t.Fatalf("reinvitation must require a fresh decision: %v", err)
			}
		}
	}
}

func TestReportInvitationRevokedBeforeMailHandoff(t *testing.T) {
	t.Parallel()
	h, manager, report := setupReportDuringEdit(t)
	ctx, store := t.Context(), h.ctx.Store
	driver := &reportCaptureDriver{}
	h.ctx.Mailer = mailer.NewWithDriver(driver, h.ctx.Config)
	now := time.Now().UTC()
	invite, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, report.Recipients[0].ID, "en", now, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeclineReportRecipient(ctx, invite.Token, now); err != nil {
		t.Fatal(err)
	}
	req := withTestUser(httptest.NewRequest(http.MethodPost, "/", nil), manager)
	if err := h.sendPreparedReportConfirmation(req, invite); err == nil || driver.subject != "" {
		t.Fatal("revoked invitation reached the mailer")
	}
}

type reportDecisionDuringSend struct {
	reportCaptureDriver
	onSend func()
}

func (d *reportDecisionDuringSend) Send(m mailer.Message) error {
	d.onSend()
	return d.reportCaptureDriver.Send(m)
}

func TestReportInvitationIgnoresLateMailFailure(t *testing.T) {
	t.Parallel()
	h, manager, report := setupReportDuringEdit(t)
	ctx, store := t.Context(), h.ctx.Store
	id := report.Recipients[0].ID
	now := time.Now().UTC()
	first, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, id, "en", now.Add(-time.Hour), false)
	if err != nil {
		t.Fatal(err)
	}
	driver := &reportDecisionDuringSend{onSend: func() {
		if _, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, id, "en", now, true); err != nil {
			t.Fatal(err)
		}
	}}
	driver.sendErr = errors.New("synthetic failure")
	h.ctx.Mailer = mailer.NewWithDriver(driver, h.ctx.Config)
	req := withTestUser(httptest.NewRequest(http.MethodPost, "/", nil), manager)
	if err := h.sendPreparedReportConfirmation(req, first); err == nil {
		t.Fatal("expected the old send to fail")
	}
	saved, err := store.GetReportDefinition(ctx, report.ID)
	if err != nil || saved.Recipients[0].InvitationState != "sent" {
		t.Fatalf("late result marked the newer token failed: %v", err)
	}
}

func TestExternalReportInvitationFailureIsSafeAndResendable(t *testing.T) {
	t.Parallel()
	h, store, managerID := setupUserSecurityTestEnv(t)
	defer store.Close()
	driver := &reportCaptureDriver{sendErr: errors.New("raw provider 550 response")}
	h.ctx.Mailer = mailer.NewWithDriver(driver, h.ctx.Config)
	ctx := context.Background()
	if err := store.UpsertUserPreferences(ctx, managerID, api.UserPreferences{DefaultLocale: "de"}); err != nil {
		t.Fatal(err)
	}
	tenantID, err := store.GetDefaultTenantID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, managerID, "smtp-recovery.example.test")
	if err != nil {
		t.Fatal(err)
	}
	response := performReportCreate(t, h, managerID, api.CreateReportRequest{
		Name: "SMTP recovery", Scope: api.ReportScopeTeam, TenantID: &tenantID,
		Preset: api.ReportPresetSiteSummary, SiteMode: api.ReportSiteModeSelected,
		SiteIDs: []uuid.UUID{site.ID}, RecipientUserIDs: []uuid.UUID{managerID},
		ExternalRecipientEmails: []string{"smtp-client@example.test"},
		Schedule:                api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
		Status:                  api.ReportStatusActive,
	})
	if response.Code != http.StatusCreated || strings.Contains(response.Body.String(), "raw provider") {
		t.Fatalf("failed invitation response = %d %s", response.Code, response.Body.String())
	}
	var report api.ReportDefinition
	if err := json.UnmarshalRead(response.Body, &report); err != nil {
		t.Fatal(err)
	}
	var external api.ReportRecipient
	for _, recipient := range report.Recipients {
		if recipient.Kind == api.ReportRecipientKindExternal {
			external = recipient
		}
	}
	if external.Status != api.ReportRecipientStatusPending || external.InvitationState != "failed" {
		t.Fatalf("safe invitation failure = %+v", external)
	}
	var safeErrorCode, externalLocale string
	if err := store.DB().QueryRowContext(ctx,
		"SELECT confirmation_error_code, external_locale FROM report_recipients WHERE id = ?",
		external.ID,
	).Scan(&safeErrorCode, &externalLocale); err != nil || safeErrorCode != "smtp_send_failed" || externalLocale != "de" {
		t.Fatalf("safe invitation state code=%q locale=%q err=%v", safeErrorCode, externalLocale, err)
	}
	if _, err := store.DB().ExecContext(ctx,
		"UPDATE report_recipients SET confirmation_sent_at = ? WHERE id = ?",
		time.Now().UTC().Add(-16*time.Minute), external.ID,
	); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	failureRequest := withTestUser(httptest.NewRequest(http.MethodPost, "/api/reports/"+report.ID.String()+"/recipients/"+external.ID.String()+"/confirmation", nil), managerID)
	failureRequest = failureRequest.WithContext(shared.WithLogger(failureRequest.Context(), slog.New(slog.NewTextHandler(&logs, nil))))
	failureRequest.SetPathValue("report_id", report.ID.String())
	failureRequest.SetPathValue("recipient_id", external.ID.String())
	failureResponse := httptest.NewRecorder()
	h.handleResendReportRecipientConfirmation().ServeHTTP(failureResponse, failureRequest)
	if failureResponse.Code != http.StatusBadGateway {
		t.Fatalf("failed resend status = %d, want %d: %s", failureResponse.Code, http.StatusBadGateway, failureResponse.Body.String())
	}
	if count := strings.Count(logs.String(), "Mail server did not accept report confirmation"); count != 1 {
		t.Fatalf("expected one boundary confirmation failure log, got %d: %s", count, logs.String())
	}
	if strings.Contains(logs.String(), "raw provider 550 response") {
		t.Fatalf("confirmation failure log leaked raw provider error: %s", logs.String())
	}
	if _, err := store.DB().ExecContext(ctx,
		"UPDATE report_recipients SET confirmation_sent_at = ? WHERE id = ?",
		time.Now().UTC().Add(-16*time.Minute), external.ID,
	); err != nil {
		t.Fatal(err)
	}
	driver.sendErr = nil
	request := withTestUser(httptest.NewRequest(http.MethodPost, "/api/reports/"+report.ID.String()+"/recipients/"+external.ID.String()+"/confirmation", nil), managerID)
	request.SetPathValue("report_id", report.ID.String())
	request.SetPathValue("recipient_id", external.ID.String())
	resend := httptest.NewRecorder()
	h.handleResendReportRecipientConfirmation().ServeHTTP(resend, request)
	if resend.Code != http.StatusAccepted {
		t.Fatalf("resend status = %d: %s", resend.Code, resend.Body.String())
	}
	refreshed, err := store.GetReportDefinition(ctx, report.ID)
	if err != nil || externalRecipientStatusForHandler(refreshed) != api.ReportRecipientStatusPending {
		t.Fatalf("resend did not restore pending state: %+v err=%v", refreshed, err)
	}
}

func externalRecipientStatusForHandler(report *api.ReportDefinition) api.ReportRecipientStatus {
	for _, recipient := range report.Recipients {
		if recipient.Kind == api.ReportRecipientKindExternal {
			return recipient.Status
		}
	}
	return ""
}

func TestReportUnsubscribeTokenOptsOutOnlyItsRecipient(t *testing.T) {
	t.Parallel()
	h, store, userID := setupUserSecurityTestEnv(t)
	defer store.Close()
	ctx := context.Background()
	site, err := store.CreateSite(ctx, userID, "unsubscribe-report.example.test")
	if err != nil {
		t.Fatal(err)
	}
	report, err := store.CreateReportDefinition(ctx, userID, api.CreateReportRequest{
		Name: "Unsubscribe report", Scope: api.ReportScopePersonal, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID}, RecipientUserIDs: []uuid.UUID{userID},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
		Status:   api.ReportStatusActive,
	}, h.ctx.Config.JWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	token := reporting.UnsubscribeToken(h.ctx.Config.JWTSecret, report.ID, report.Recipients[0].ID)
	req := httptest.NewRequest(http.MethodPost, "/api/reports/unsubscribe/"+token, nil)
	req.SetPathValue("opaque_token", token)
	response := httptest.NewRecorder()
	h.handleUnsubscribeReport().ServeHTTP(response, req)
	if response.Code != http.StatusNoContent {
		t.Fatalf("unsubscribe status = %d, want %d: %s", response.Code, http.StatusNoContent, response.Body.String())
	}
	after, err := store.GetReportDefinition(ctx, report.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Recipients[0].OptedOutAt == nil {
		t.Fatal("recipient was not opted out")
	}

	req = httptest.NewRequest(http.MethodGet, "/api/reports/unsubscribe/"+token, nil)
	req.SetPathValue("opaque_token", token)
	response = httptest.NewRecorder()
	h.handleUnsubscribeReport().ServeHTTP(response, req)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Reporting") || !strings.Contains(response.Body.String(), "new invitation") {
		t.Fatalf("unsubscribe must explain both routes back to the report: %d", response.Code)
	}

	tampered := token + "x"
	req = httptest.NewRequest(http.MethodPost, "/api/reports/unsubscribe/"+tampered, nil)
	req.SetPathValue("opaque_token", tampered)
	response = httptest.NewRecorder()
	h.handleUnsubscribeReport().ServeHTTP(response, req)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("tampered token status = %d, want %d", response.Code, http.StatusBadRequest)
	}
}

func TestTeamPortfolioPreviewAndSaveRequireExplicitSites(t *testing.T) {
	t.Parallel()
	h, manager, report := setupReportDuringEdit(t)
	draft := api.CreateReportRequest{
		Name: "Team digest", Scope: report.Scope, TenantID: report.TenantID, Preset: api.ReportPresetPortfolioDigest,
		SiteMode: api.ReportSiteModeAllAccessible, SiteIDs: []uuid.UUID{report.Sites[0].ID},
		RecipientUserIDs: []uuid.UUID{manager}, ExternalRecipientEmails: []string{},
		Schedule: report.Schedule, Status: api.ReportStatusDraft,
	}
	preview := func() *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(api.ReportPreviewRequest{ReportID: &report.ID, Definition: draft})
		if err != nil {
			t.Fatal(err)
		}
		return previewReportAs(t, h, manager, body, api.ReportRecipientKindMember)
	}
	save := func() *httptest.ResponseRecorder {
		t.Helper()
		return performReportUpdate(t, h, manager, report.ID, api.UpdateReportRequest{
			ExpectedUpdatedAt: &report.UpdatedAt, Name: &draft.Name, Preset: &draft.Preset,
			SiteMode: &draft.SiteMode, SiteIDs: &draft.SiteIDs, Schedule: &draft.Schedule, Status: &draft.Status,
			RecipientUserIDs: &draft.RecipientUserIDs, ExternalRecipientEmails: &draft.ExternalRecipientEmails,
		})
	}

	// A site selected before changing modes must not make an all-sites team digest valid.
	for _, response := range []*httptest.ResponseRecorder{preview(), save()} {
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `"code":"invalid_report"`) {
			t.Fatalf("all-sites team digest returned %d, want 400 invalid_report", response.Code)
		}
	}
	draft.SiteMode = api.ReportSiteModeSelected
	result := preview()
	var rendered api.ReportPreview
	if result.Code != http.StatusOK || json.UnmarshalRead(result.Body, &rendered) != nil || rendered.SiteCount != 1 {
		t.Fatalf("explicit preview returned %d for %d sites", result.Code, rendered.SiteCount)
	}
	result = save()
	var saved api.ReportDefinition
	if result.Code != http.StatusOK || json.UnmarshalRead(result.Body, &saved) != nil || saved.SiteMode != draft.SiteMode ||
		saved.Preset != draft.Preset || len(saved.Sites) != 1 || saved.Sites[0].ID != draft.SiteIDs[0] {
		t.Fatalf("explicit save returned %d for %d sites", result.Code, len(saved.Sites))
	}
}

func TestReportPreviewUsesTheActualLocalizedReportContent(t *testing.T) {
	t.Parallel()
	h, store, userID := setupUserSecurityTestEnv(t)
	defer store.Close()
	ctx := context.Background()
	site, err := store.CreateSite(ctx, userID, "preview-content.example.test")
	if err != nil {
		t.Fatal(err)
	}
	reqBody, err := json.Marshal(api.ReportPreviewRequest{Definition: api.CreateReportRequest{
		Name: "Internal report name", Scope: api.ReportScopePersonal, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
		Status:   api.ReportStatusDraft,
	}})
	if err != nil {
		t.Fatal(err)
	}
	req := withTestUser(httptest.NewRequest(http.MethodPost, "/api/reports/preview", bytes.NewReader(reqBody)), userID)
	response := httptest.NewRecorder()
	h.handlePreviewReport().ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("preview status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	var preview api.ReportPreview
	if err := json.UnmarshalRead(response.Body, &preview); err != nil {
		t.Fatal(err)
	}
	if preview.RecipientCount != 1 || preview.PendingRecipientCount != 0 {
		t.Fatalf("personal preview without a recipient list = %d, pending %d", preview.RecipientCount, preview.PendingRecipientCount)
	}
	if preview.Subject == "Internal report name" || !strings.Contains(preview.Subject, site.Domain) {
		t.Fatalf("preview subject = %q, want rendered site-report subject", preview.Subject)
	}
	if preview.Suppressed {
		t.Fatal("site summary preview was unexpectedly suppressed")
	}
	if !strings.Contains(preview.HTML, site.Domain) || !strings.Contains(preview.Text, site.Domain) || !strings.Contains(preview.Preheader, site.Domain) {
		t.Fatal("preview must include the rendered HTML, text, and preheader of the actual report")
	}
	if !strings.Contains(preview.HTML, `lang="en"`) || preview.Audience != api.ReportRecipientKindMember || preview.ScheduledFor.IsZero() {
		t.Fatalf("preview metadata = audience %q scheduled %v", preview.Audience, preview.ScheduledFor)
	}
	if !strings.Contains(preview.HTML, "/dashboard") {
		t.Fatal("member preview should link to the dashboard")
	}

	external := previewReportAs(t, h, userID, reqBody, api.ReportRecipientKindExternal)
	if external.Code != http.StatusOK {
		t.Fatalf("external preview status = %d: %s", external.Code, external.Body.String())
	}
	var externalPreview api.ReportPreview
	if err := json.UnmarshalRead(external.Body, &externalPreview); err != nil {
		t.Fatal(err)
	}
	if externalPreview.Audience != api.ReportRecipientKindExternal || !strings.Contains(externalPreview.HTML, site.Domain) || strings.Contains(externalPreview.HTML, "/dashboard") {
		t.Fatal("external preview must render the self-contained report without dashboard links")
	}

	if invalid := previewReportAs(t, h, userID, reqBody, "everyone"); invalid.Code != http.StatusBadRequest {
		t.Fatalf("invalid audience status = %d, want %d", invalid.Code, http.StatusBadRequest)
	}
}

// previewReportAs posts a preview request with the given audience.
func previewReportAs(t *testing.T, h *handler, userID uuid.UUID, definitionRequest []byte, audience api.ReportRecipientKind) *httptest.ResponseRecorder {
	t.Helper()
	var request api.ReportPreviewRequest
	if err := json.Unmarshal(definitionRequest, &request); err != nil {
		t.Fatal(err)
	}
	request.Audience = audience
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	req := withTestUser(httptest.NewRequest(http.MethodPost, "/api/reports/preview", bytes.NewReader(body)), userID)
	response := httptest.NewRecorder()
	h.handlePreviewReport().ServeHTTP(response, req)
	return response
}

func TestReportTestSendSendsTheActualReportToTheCurrentUser(t *testing.T) {
	t.Parallel()
	h, store, userID := setupUserSecurityTestEnv(t)
	defer store.Close()
	driver := &reportCaptureDriver{}
	h.ctx.Mailer = mailer.NewWithDriver(driver, h.ctx.Config)
	ctx := context.Background()
	site, err := store.CreateSite(ctx, userID, "test-send-content.example.test")
	if err != nil {
		t.Fatal(err)
	}
	report, err := store.CreateReportDefinition(ctx, userID, api.CreateReportRequest{
		Name: "Internal test name", Scope: api.ReportScopePersonal, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID}, RecipientUserIDs: []uuid.UUID{userID},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
		Status:   api.ReportStatusDraft,
	}, h.ctx.Config.JWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	req := withTestUser(httptest.NewRequest(http.MethodPost, "/api/reports/"+report.ID.String()+"/test-send", nil), userID)
	req.SetPathValue("report_id", report.ID.String())
	response := httptest.NewRecorder()
	h.handleTestSendReport().ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("test-send status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	if driver.subject == "Internal test name" || !strings.Contains(driver.subject, site.Domain) {
		t.Fatalf("test-send subject = %q, want rendered site-report subject", driver.subject)
	}
	if !strings.Contains(driver.htmlBody, site.Domain) || !strings.Contains(driver.textBody, site.Domain) {
		t.Fatal("test-send did not render matching HTML and text report content")
	}
	if driver.messageID == "" || driver.headers["Auto-Submitted"] != "auto-generated" {
		t.Fatalf("test-send delivery metadata = message %q headers %+v", driver.messageID, driver.headers)
	}
}

func TestReportTestSendRequiresCurrentSiteAccess(t *testing.T) {
	t.Parallel()
	h, store, ownerID := setupUserSecurityTestEnv(t)
	defer store.Close()
	ctx := t.Context()
	viewerID, err := store.CreateUser(ctx, "report-viewer@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, ownerID, "shared-report.example.test")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddSiteMember(ctx, site.ID, viewerID, "viewer", ownerID); err != nil {
		t.Fatal(err)
	}
	report, err := store.CreateReportDefinition(ctx, viewerID, api.CreateReportRequest{
		Name: "Shared site", Scope: api.ReportScopePersonal, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
		Status:   api.ReportStatusDraft,
	}, h.ctx.Config.JWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	driver := &reportCaptureDriver{}
	h.ctx.Mailer = mailer.NewWithDriver(driver, h.ctx.Config)
	send := func() int {
		req := withTestUser(httptest.NewRequest(http.MethodPost, "/api/reports/"+report.ID.String()+"/test-send", nil), viewerID)
		req.SetPathValue("report_id", report.ID.String())
		response := httptest.NewRecorder()
		h.handleTestSendReport().ServeHTTP(response, req)
		return response.Code
	}
	if code := send(); code != http.StatusOK || driver.messageID == "" {
		t.Fatalf("authorized test send returned %d, sent=%v", code, driver.messageID != "")
	}
	driver.messageID = ""
	if err := store.RemoveSiteMember(ctx, site.ID, viewerID, ownerID); err != nil {
		t.Fatal(err)
	}
	if code := send(); code != http.StatusNotFound || driver.messageID != "" {
		t.Fatalf("revoked test send returned %d, sent=%v", code, driver.messageID != "")
	}
}

func TestRetryReportRunAuditsOnlyQueuedDeliveries(t *testing.T) {
	t.Parallel()
	h, store, owner := setupUserSecurityTestEnv(t)
	defer store.Close()
	ctx := t.Context()
	h.ctx.Mailer = mailer.NewWithDriver(&reportCaptureDriver{}, h.ctx.Config)
	teamID, err := store.GetDefaultTenantID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, owner, "report-retry.example.test")
	if err != nil {
		t.Fatal(err)
	}
	report, err := store.CreateReportDefinition(ctx, owner, api.CreateReportRequest{
		Name: "Retry", Scope: api.ReportScopeTeam, TenantID: &teamID, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID}, RecipientUserIDs: []uuid.UUID{owner},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
		Status:   api.ReportStatusActive,
	}, h.ctx.Config.JWTSecret)
	if err != nil || report.NextRunAt == nil {
		t.Fatalf("create report: %+v, err=%v", report, err)
	}
	ids, err := store.ClaimDueReportRuns(ctx, *report.NextRunAt)
	if err != nil || len(ids) != 1 {
		t.Fatalf("claimed runs: %v, err=%v", ids, err)
	}
	if err := store.Exec(ctx, "UPDATE report_deliveries SET status = 'failed', attempt_count = 4, next_attempt_at = NULL WHERE run_id = ?", ids[0]); err != nil {
		t.Fatal(err)
	}
	if err := store.FinalizeReportRun(ctx, ids[0], *report.NextRunAt); err != nil {
		t.Fatal(err)
	}
	retry := func() *httptest.ResponseRecorder {
		req := withTestUser(httptest.NewRequest(http.MethodPost, "/api/report-runs/"+ids[0].String()+"/retry", nil), owner)
		req.SetPathValue("run_id", ids[0].String())
		response := httptest.NewRecorder()
		h.handleRetryReportRun().ServeHTTP(response, req)
		return response
	}
	// Open the editor after the scheduler advances the revision, then pause from another tab.
	cached, err := store.GetReportDefinition(ctx, report.ID)
	if err != nil {
		t.Fatal(err)
	}
	pause := api.ReportStatusPaused
	res := performReportUpdate(t, h, owner, report.ID, api.UpdateReportRequest{Status: &pause})
	var paused api.ReportDefinition
	if res.Code != http.StatusOK || json.UnmarshalRead(res.Body, &paused) != nil || paused.Status != pause || paused.NextRunAt != nil {
		t.Fatalf("pause returned %d", res.Code)
	}
	name := "Renamed retry"
	edit := api.UpdateReportRequest{
		ExpectedUpdatedAt: &cached.UpdatedAt, Status: &cached.Status, Name: &name, Schedule: &cached.Schedule,
		SiteMode: &cached.SiteMode, SiteIDs: &[]uuid.UUID{site.ID}, Preset: &cached.Preset,
		RecipientUserIDs: &[]uuid.UUID{owner}, ExternalRecipientEmails: &[]string{},
	}
	res = performReportUpdate(t, h, owner, report.ID, edit)
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), `"code":"report_changed"`) {
		t.Fatalf("stale editor returned %d, want 409 report_changed", res.Code)
	}
	if blocked := retry(); blocked.Code != http.StatusConflict || !strings.Contains(blocked.Body.String(), `"code":"no_retryable_deliveries"`) {
		t.Fatalf("retry while paused returned %d", blocked.Code)
	}
	res = performReportUpdate(t, h, owner, report.ID, api.UpdateReportRequest{ExpectedUpdatedAt: &paused.UpdatedAt, Status: &cached.Status})
	var resumed api.ReportDefinition
	if res.Code != http.StatusOK || json.UnmarshalRead(res.Body, &resumed) != nil || resumed.Status != api.ReportStatusActive || resumed.NextRunAt == nil || resumed.Name != cached.Name {
		t.Fatalf("resume after rejected edit returned %d", res.Code)
	}
	if response := retry(); response.Code != http.StatusAccepted {
		t.Fatalf("retry status = %d, body = %s", response.Code, response.Body)
	}
	response := retry()
	var problem map[string]string
	if err := json.UnmarshalRead(response.Body, &problem); err != nil || response.Code != http.StatusConflict || problem["code"] != "no_retryable_deliveries" {
		t.Fatalf("empty retry status = %d, problem = %v, err = %v", response.Code, problem, err)
	}
	if _, total, err := store.ListTeamAuditEntries(ctx, teamID, "report.retry_requested", 5, 0); err != nil || total != 1 {
		t.Fatalf("expected one accepted retry in audit, got %d, err=%v", total, err)
	}
}

func performReportCreate(t *testing.T, h *handler, userID uuid.UUID, request api.CreateReportRequest) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	req := withTestUser(httptest.NewRequest(http.MethodPost, "/api/reports", bytes.NewReader(body)), userID)
	response := httptest.NewRecorder()
	h.handleCreateReport().ServeHTTP(response, req)
	return response
}

func performReportUpdate(t *testing.T, h *handler, userID, reportID uuid.UUID, request api.UpdateReportRequest) *httptest.ResponseRecorder {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	req := withTestUser(httptest.NewRequest(http.MethodPatch, "/api/reports/"+reportID.String(), bytes.NewReader(body)), userID)
	req.SetPathValue("report_id", reportID.String())
	response := httptest.NewRecorder()
	h.handleUpdateReport().ServeHTTP(response, req)
	return response
}
