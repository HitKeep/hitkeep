package user

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/entitlements"
	json "hitkeep/jsonapi"
)

func setupDeclinedReport(t *testing.T) (*handler, uuid.UUID, api.CreateReportRequest, *api.ReportDefinition) {
	t.Helper()
	h, store, ownerID := setupUserSecurityTestEnv(t)
	t.Cleanup(func() { store.Close() })
	ctx := t.Context()
	team, err := store.CreateTenant(ctx, ownerID, "Recipient consent", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveTenantID(ctx, ownerID, team.ID); err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, ownerID, "recipient-consent.example.test")
	if err != nil {
		t.Fatal(err)
	}
	const email = "recipient@example.test"
	definition := api.CreateReportRequest{
		Name: "Daily report", Scope: api.ReportScopeTeam, TenantID: &team.ID, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID}, ExternalRecipientEmails: []string{email},
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
		Status:   api.ReportStatusDraft,
	}
	report, err := store.CreateReportDefinition(ctx, ownerID, definition, h.ctx.Config.JWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Recipients) != 1 || report.Recipients[0].Kind != api.ReportRecipientKindExternal {
		t.Fatal("expected one external recipient before team membership")
	}
	recipientID := report.Recipients[0].ID
	now := time.Now().UTC().Truncate(time.Second)
	invitation, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, recipientID, "en", now, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DeclineReportRecipient(ctx, invitation.Token, now); err != nil {
		t.Fatal(err)
	}
	report, err = store.GetReportDefinition(ctx, report.ID)
	if err != nil || len(report.Recipients) != 1 || report.Recipients[0].OptedOutAt == nil || !report.Recipients[0].OptedOutAt.Equal(now) {
		t.Fatalf("decline did not record the opt-out: %v", err)
	}
	return h, ownerID, definition, report
}

func joinReportTeam(t *testing.T, h *handler, ownerID uuid.UUID, definition api.CreateReportRequest) uuid.UUID {
	t.Helper()
	ctx, store := t.Context(), h.ctx.Store
	memberID, err := store.CreateUser(ctx, definition.ExternalRecipientEmails[0], "hash")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddTeamMember(ctx, *definition.TenantID, memberID, "member", ownerID); err != nil {
		t.Fatal(err)
	}
	if err := store.AddSiteMember(ctx, definition.SiteIDs[0], memberID, "viewer", ownerID); err != nil {
		t.Fatal(err)
	}
	return memberID
}

func checkReportPreviewRecipients(t *testing.T, h *handler, ownerID uuid.UUID, request api.ReportPreviewRequest, want int) {
	t.Helper()
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	response := previewReportAs(t, h, ownerID, body, api.ReportRecipientKindMember)
	if response.Code != http.StatusOK {
		t.Fatalf("preview returned %d: %s", response.Code, response.Body.String())
	}
	var result api.ReportPreview
	if err := json.UnmarshalRead(response.Body, &result); err != nil {
		t.Fatal(err)
	}
	if result.RecipientCount != want || result.PendingRecipientCount != 0 {
		t.Errorf("preview has %d recipients and %d pending, want %d and 0", result.RecipientCount, result.PendingRecipientCount, want)
	}
}

func TestReportEditPreservesExternalOptOutAfterJoiningTeam(t *testing.T) {
	t.Parallel()
	h, ownerID, definition, report := setupDeclinedReport(t)
	ctx, store := t.Context(), h.ctx.Store
	memberID := joinReportTeam(t, h, ownerID, definition)
	recipientID, now := report.Recipients[0].ID, *report.Recipients[0].OptedOutAt
	preview := func(want int) {
		t.Helper()
		checkReportPreviewRecipients(t, h, ownerID, api.ReportPreviewRequest{ReportID: &report.ID, Definition: definition}, want)
	}
	update := func(patch api.UpdateReportRequest) api.ReportRecipient {
		t.Helper()
		response := performReportUpdate(t, h, ownerID, report.ID, patch)
		if response.Code != http.StatusOK {
			t.Fatalf("update returned %d: %s", response.Code, response.Body.String())
		}
		var saved api.ReportDefinition
		if err := json.UnmarshalRead(response.Body, &saved); err != nil {
			t.Fatal(err)
		}
		if len(saved.Recipients) != 1 {
			t.Fatalf("got %d recipients, want one", len(saved.Recipients))
		}
		return saved.Recipients[0]
	}

	definition.Name = "Renamed report"
	preview(0)
	retained := update(api.UpdateReportRequest{Name: &definition.Name})
	if retained.ID != recipientID || retained.OptedOutAt == nil || !retained.OptedOutAt.Equal(now) {
		t.Fatalf("rename lost the original opt-out: %+v", retained)
	}

	// The editor can also replace a typed address with the matching team ID.
	definition.RecipientUserIDs = []uuid.UUID{memberID}
	definition.ExternalRecipientEmails = []string{}
	updateSelection := func() api.ReportRecipient {
		t.Helper()
		return update(api.UpdateReportRequest{RecipientUserIDs: &definition.RecipientUserIDs, ExternalRecipientEmails: &definition.ExternalRecipientEmails})
	}
	if saved := updateSelection(); saved.ID != recipientID || saved.Status != api.ReportRecipientStatusOptedOut {
		t.Fatalf("member selection restored delivery: %+v", saved)
	}
	fresh, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, recipientID, "en", now.Add(time.Hour), true)
	if err != nil {
		t.Fatal(err)
	}
	preview(0)
	if err := store.ConfirmReportRecipient(ctx, fresh.Token, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	definition.ExternalRecipientEmails = []string{" RECIPIENT@EXAMPLE.TEST "}
	preview(1)
	if saved := updateSelection(); saved.UserID == nil || *saved.UserID != memberID || saved.Status != api.ReportRecipientStatusConfirmed {
		t.Fatalf("fresh consent did not restore a single member delivery: %+v", saved)
	}
}

func TestReportEditPreservesRemovedExternalOptOutAfterJoiningTeam(t *testing.T) {
	t.Parallel()
	for _, selection := range []string{"member ID", "email"} {
		t.Run(selection, func(t *testing.T) {
			h, ownerID, definition, report := setupDeclinedReport(t)
			owners, empty := []uuid.UUID{ownerID}, []string{}
			response := performReportUpdate(t, h, ownerID, report.ID, api.UpdateReportRequest{
				RecipientUserIDs: &owners, ExternalRecipientEmails: &empty,
			})
			var saved api.ReportDefinition
			if response.Code != http.StatusOK || json.UnmarshalRead(response.Body, &saved) != nil || len(saved.Recipients) != 1 || saved.Recipients[0].UserID == nil || *saved.Recipients[0].UserID != ownerID {
				t.Fatalf("removal did not leave only the owner: status %d, recipients %+v", response.Code, saved.Recipients)
			}

			memberID := joinReportTeam(t, h, ownerID, definition)
			definition.RecipientUserIDs, definition.ExternalRecipientEmails = owners, empty
			if selection == "email" {
				definition.ExternalRecipientEmails = []string{" RECIPIENT@EXAMPLE.TEST "}
			} else {
				definition.RecipientUserIDs = []uuid.UUID{ownerID, memberID}
			}
			preview := api.ReportPreviewRequest{ReportID: &report.ID, Definition: definition}
			checkReportPreviewRecipients(t, h, ownerID, preview, 1)
			response = performReportUpdate(t, h, ownerID, report.ID, api.UpdateReportRequest{
				RecipientUserIDs: &definition.RecipientUserIDs, ExternalRecipientEmails: &definition.ExternalRecipientEmails,
			})
			if response.Code != http.StatusOK {
				t.Fatalf("re-add returned %d: %s", response.Code, response.Body.String())
			}
			if err := json.UnmarshalRead(response.Body, &saved); err != nil {
				t.Fatal(err)
			}
			member := currentReportRecipient(saved.Recipients, memberID)
			if len(saved.Recipients) != 2 || len(member) != 1 || member[0].Kind != api.ReportRecipientKindMember || member[0].Status != api.ReportRecipientStatusOptedOut || member[0].OptedOutAt == nil {
				t.Fatalf("re-add lost the opt-out: %+v", saved.Recipients)
			}

			preview.Definition.RecipientUserIDs = []uuid.UUID{ownerID, memberID}
			preview.Definition.ExternalRecipientEmails = nil
			checkReportPreviewRecipients(t, h, ownerID, preview, 1)
			checkReportPreviewRecipients(t, h, ownerID, api.ReportPreviewRequest{Definition: preview.Definition}, 2)

			req := withTestUser(httptest.NewRequest(http.MethodPost, "/api/reports/"+report.ID.String()+"/resubscribe", nil), memberID)
			req.SetPathValue("report_id", report.ID.String())
			response = httptest.NewRecorder()
			h.handleResubscribeReport().ServeHTTP(response, req)
			if response.Code != http.StatusNoContent {
				t.Fatalf("self-resubscribe returned %d: %s", response.Code, response.Body.String())
			}
			checkReportPreviewRecipients(t, h, ownerID, preview, 2)
		})
	}
}

// Plan authorization runs after member matching. Decline at that boundary
// without sleeps, background writes or a test hook in the handler.
type reportConsentAtAuthorization func()

func (decline reportConsentAtAuthorization) ForTenant(context.Context, uuid.UUID) (*entitlements.Entitlements, error) {
	decline()
	return &entitlements.Entitlements{AllowExternalReportRecipients: true}, nil
}

func setupReportDuringEdit(t *testing.T) (*handler, uuid.UUID, *api.ReportDefinition) {
	t.Helper()
	h, store, _ := setupUserSecurityTestEnv(t)
	t.Cleanup(func() { store.Close() })
	ctx := t.Context()
	// Use a non-operator so that authorization enforces the team plan.
	manager, err := store.CreateUser(ctx, "manager@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	team, err := store.CreateTenant(ctx, manager, "Consent during edits", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetActiveTenantID(ctx, manager, team.ID); err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, manager, "consent-during-edit.example.test")
	if err != nil {
		t.Fatal(err)
	}
	const address = "reader@example.test"
	report, err := store.CreateReportDefinition(ctx, manager, api.CreateReportRequest{
		Name: "Original", Scope: api.ReportScopeTeam, TenantID: &team.ID, Preset: api.ReportPresetSiteSummary,
		SiteMode: api.ReportSiteModeSelected, SiteIDs: []uuid.UUID{site.ID},
		ExternalRecipientEmails: []string{address, "second@example.test"},
		Schedule:                api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
		Status:                  api.ReportStatusDraft,
	}, h.ctx.Config.JWTSecret)
	if err != nil {
		t.Fatal(err)
	}
	return h, manager, report
}

func TestReportEditRejectsARevisionFromBeforeRecipientRemoval(t *testing.T) {
	t.Parallel()
	h, manager, original := setupReportDuringEdit(t)
	remaining := []string{"second@example.test"}
	res := performReportUpdate(t, h, manager, original.ID, api.UpdateReportRequest{ExternalRecipientEmails: &remaining})
	var latest api.ReportDefinition
	if res.Code != http.StatusOK || json.UnmarshalRead(res.Body, &latest) != nil || len(latest.Recipients) != 1 {
		t.Fatalf("removing the first recipient returned %d", res.Code)
	}

	// A second editor opened the original report and sends the cached list after the removal.
	patch := func(body string) *httptest.ResponseRecorder {
		t.Helper()
		req := withTestUser(httptest.NewRequest(http.MethodPatch, "/api/reports/"+original.ID.String(), strings.NewReader(body)), manager)
		req.SetPathValue("report_id", original.ID.String())
		response := httptest.NewRecorder()
		h.handleUpdateReport().ServeHTTP(response, req)
		return response
	}
	stale := patch(`{"name":"Old draft","external_recipient_emails":["reader@example.test","second@example.test"],"expected_updated_at":"` + original.UpdatedAt.Format(time.RFC3339Nano) + `"}`)
	if stale.Code != http.StatusConflict || !strings.Contains(stale.Body.String(), `"code":"report_changed"`) {
		t.Fatalf("stale edit returned %d: %s", stale.Code, stale.Body.String())
	}
	saved, err := h.ctx.Store.GetReportDefinition(t.Context(), original.ID)
	if err != nil || saved.Name != original.Name || !saved.UpdatedAt.Equal(latest.UpdatedAt) || len(saved.Recipients) != 1 || saved.Recipients[0].Email != remaining[0] {
		t.Fatalf("stale edit changed the report: %v", err)
	}
	fresh := patch(`{"name":"Reviewed","expected_updated_at":"` + latest.UpdatedAt.Format(time.RFC3339Nano) + `"}`)
	var reviewed api.ReportDefinition
	if fresh.Code != http.StatusOK || json.UnmarshalRead(fresh.Body, &reviewed) != nil || reviewed.Name != "Reviewed" || len(reviewed.Recipients) != 1 {
		t.Fatalf("edit against current revision returned %d", fresh.Code)
	}
}

func TestReportEditDoesNotRestoreARecipientRemovedDuringAuthorization(t *testing.T) {
	t.Parallel()
	h, manager, report := setupReportDuringEdit(t)
	ctx, store := t.Context(), h.ctx.Store
	h.ctx.Config.CloudHosted = true
	remaining := []string{"second@example.test"}
	h.ctx.Entitlements = reportConsentAtAuthorization(func() {
		if _, err := store.UpdateReportDefinition(ctx, manager, report.ID, api.UpdateReportRequest{
			ExternalRecipientEmails: &remaining,
		}, h.ctx.Config.JWTSecret); err != nil {
			t.Fatal(err)
		}
	})
	name := "Stale rename"
	response := performReportUpdate(t, h, manager, report.ID, api.UpdateReportRequest{Name: &name})
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"report_changed"`) {
		t.Errorf("rename after a concurrent removal returned %d", response.Code)
	}
	saved, err := store.GetReportDefinition(ctx, report.ID)
	if err != nil || saved.Name != report.Name || len(saved.Recipients) != 1 || saved.Recipients[0].Email != remaining[0] {
		t.Fatalf("stale edit did not preserve the other manager's changes: %v", err)
	}
}

func TestReportEditRejectsMemberSwitchAfterConcurrentDecline(t *testing.T) {
	t.Parallel()
	h, manager, report := setupReportDuringEdit(t)
	ctx, store := t.Context(), h.ctx.Store
	const address = "reader@example.test"
	var recipientID uuid.UUID
	for _, r := range report.Recipients {
		if r.Email == address {
			recipientID = r.ID
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	invitation, err := store.PrepareReportRecipientConfirmation(ctx, report.ID, recipientID, "en", now, false)
	if err != nil {
		t.Fatal(err)
	}
	member, err := store.CreateUser(ctx, "Reader@Example.Test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddTeamMember(ctx, *report.TenantID, member, "member", manager); err != nil {
		t.Fatal(err)
	}
	if err := store.AddSiteMember(ctx, report.Sites[0].ID, member, "viewer", manager); err != nil {
		t.Fatal(err)
	}

	h.ctx.Config.CloudHosted = true
	h.ctx.Entitlements = reportConsentAtAuthorization(func() {
		if err := store.DeclineReportRecipient(ctx, invitation.Token, now); err != nil {
			t.Fatal(err)
		}
	})
	name := "Stale edit"
	response := performReportUpdate(t, h, manager, report.ID, api.UpdateReportRequest{Name: &name})
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), `"code":"report_changed"`) {
		t.Fatalf("stale update returned %d: %s", response.Code, response.Body.String())
	}
	saved, err := store.GetReportDefinition(ctx, report.ID)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Name != report.Name || len(saved.Recipients) != 2 {
		t.Fatal("stale edit changed the definition")
	}
	var declined api.ReportRecipient
	for _, r := range saved.Recipients {
		if r.UserID != nil {
			t.Fatal("stale edit created a member recipient")
		}
		if r.Email == address {
			declined = r
		}
	}
	if declined.ID != recipientID || declined.OptedOutAt == nil || !declined.OptedOutAt.Equal(now) {
		t.Fatal("stale edit replaced the declined invitation")
	}

	// A stale caller may supply the same user ID while omitting the email
	// list. It must not create a second, active copy beside the opt-out.
	samePerson := []uuid.UUID{member}
	if _, err := store.UpdateReportDefinition(ctx, manager, report.ID, api.UpdateReportRequest{RecipientUserIDs: &samePerson}, h.ctx.Config.JWTSecret); err == nil {
		t.Fatal("member update bypassed the retained opt-out")
	}

	// A manager can still remove the address and select a different person.
	members, external := []uuid.UUID{manager}, []string{}
	response = performReportUpdate(t, h, manager, report.ID, api.UpdateReportRequest{
		RecipientUserIDs: &members, ExternalRecipientEmails: &external,
	})
	if response.Code != http.StatusOK {
		t.Fatalf("explicit removal returned %d: %s", response.Code, response.Body.String())
	}
	saved, err = store.GetReportDefinition(ctx, report.ID)
	if err != nil || len(saved.Recipients) != 1 || saved.Recipients[0].UserID == nil || *saved.Recipients[0].UserID != manager {
		t.Fatalf("explicit removal did not leave only the requested manager, err=%v", err)
	}
}

func TestReportSelectionIsIndependentOfSubscription(t *testing.T) {
	t.Parallel()
	h, ownerID, definition, report := setupDeclinedReport(t)
	memberID := joinReportTeam(t, h, ownerID, definition)
	update := func(patch api.UpdateReportRequest) api.ReportDefinition {
		t.Helper()
		res := performReportUpdate(t, h, ownerID, report.ID, patch)
		var result api.ReportDefinition
		if res.Code != http.StatusOK || json.UnmarshalRead(res.Body, &result) != nil {
			t.Fatalf("update returned %d: %s", res.Code, res.Body.String())
		}
		return result
	}
	owner, member, empty := []uuid.UUID{ownerID}, []uuid.UUID{memberID}, []string{}
	update(api.UpdateReportRequest{RecipientUserIDs: &owner, ExternalRecipientEmails: &empty})
	only := update(api.UpdateReportRequest{RecipientUserIDs: &member})
	if len(only.Recipients) != 1 || only.Recipients[0].Status != api.ReportRecipientStatusOptedOut {
		t.Fatal("expected the sole member to retain their opt-out")
	}
	t.Run("pause without changing recipients", func(t *testing.T) {
		status := api.ReportStatusPaused
		res := performReportUpdate(t, h, ownerID, report.ID, api.UpdateReportRequest{Status: &status})
		var saved api.ReportDefinition
		if res.Code != http.StatusOK || json.UnmarshalRead(res.Body, &saved) != nil || saved.Status != status || len(saved.Recipients) != 1 || saved.Recipients[0].ID != only.Recipients[0].ID || saved.Recipients[0].Status != api.ReportRecipientStatusOptedOut {
			t.Fatalf("pause changed the selection or failed with status %d", res.Code)
		}
	})
	removed := update(api.UpdateReportRequest{RecipientUserIDs: &owner})
	if len(removed.Recipients) != 1 || removed.Recipients[0].UserID == nil || *removed.Recipients[0].UserID != ownerID {
		t.Fatal("an explicitly removed member stayed on the report")
	}
	req := withTestUser(httptest.NewRequest(http.MethodPost, "/api/reports/"+report.ID.String()+"/resubscribe", nil), memberID)
	req.SetPathValue("report_id", report.ID.String())
	res := httptest.NewRecorder()
	h.handleResubscribeReport().ServeHTTP(res, req)
	if res.Code != http.StatusNotFound {
		t.Fatalf("removed member resubscribe returned %d", res.Code)
	}
	restored := update(api.UpdateReportRequest{RecipientUserIDs: &member})
	if len(restored.Recipients) != 1 || restored.Recipients[0].ID == only.Recipients[0].ID || restored.Recipients[0].Status != api.ReportRecipientStatusOptedOut {
		t.Fatal("re-adding the member must keep the opt-out on a new recipient")
	}
}

func TestReportCanPauseAfterMemberLosesSiteAccess(t *testing.T) {
	t.Parallel()
	h, owner, definition, report := setupDeclinedReport(t)
	ctx, store := t.Context(), h.ctx.Store
	member := joinReportTeam(t, h, owner, definition)
	selected := []uuid.UUID{owner, member}
	active, pause := api.ReportStatusActive, api.ReportStatusPaused
	// Convert the address into a member while retaining its earlier opt-out.
	if _, err := store.UpdateReportDefinition(ctx, owner, report.ID, api.UpdateReportRequest{
		RecipientUserIDs: &[]uuid.UUID{owner}, ExternalRecipientEmails: &[]string{},
	}, h.ctx.Config.JWTSecret); err != nil {
		t.Fatal(err)
	}
	before, err := store.UpdateReportDefinition(ctx, owner, report.ID, api.UpdateReportRequest{
		RecipientUserIDs: &selected, Status: &active,
	}, h.ctx.Config.JWTSecret)
	if err != nil || before.NextRunAt == nil || len(before.Recipients) != 2 {
		t.Fatalf("activate report: %v", err)
	}
	if err := store.RemoveSiteMember(ctx, definition.SiteIDs[0], member, owner); err != nil {
		t.Fatal(err)
	}
	patch := api.UpdateReportRequest{Status: &pause}
	if res := performReportUpdate(t, h, member, report.ID, patch); res.Code != http.StatusNotFound {
		t.Fatalf("non-manager pause = %d", res.Code)
	}
	if res := performReportUpdate(t, h, owner, report.ID, api.UpdateReportRequest{Status: &pause, RecipientUserIDs: &selected}); res.Code != http.StatusBadRequest {
		t.Fatalf("pause with invalid selection = %d", res.Code)
	}
	res := performReportUpdate(t, h, owner, report.ID, patch)
	var saved api.ReportDefinition
	if res.Code != http.StatusOK || json.UnmarshalRead(res.Body, &saved) != nil || saved.Status != pause || saved.NextRunAt != nil || len(saved.Recipients) != 2 || saved.ConsentVersion != before.ConsentVersion {
		t.Fatalf("pause after site access loss failed with status %d", res.Code)
	}
	for i, recipient := range saved.Recipients {
		if recipient.ID != before.Recipients[i].ID || recipient.Status != before.Recipients[i].Status {
			t.Fatal("pause changed the recipient or subscription")
		}
	}
}

// Revoke the role between the handler's initial access check and the write.
type reportPatchBody struct {
	*strings.Reader
	beforeRead func()
}

func (body *reportPatchBody) Read(p []byte) (int, error) {
	if body.beforeRead != nil {
		body.beforeRead()
		body.beforeRead = nil
	}
	return body.Reader.Read(p)
}

func TestReportPauseRequiresCurrentManager(t *testing.T) {
	t.Parallel()
	h, owner, def, report := setupDeclinedReport(t)
	ctx, store := t.Context(), h.ctx.Store
	member := joinReportTeam(t, h, owner, def)
	if _, err := store.UpdateTeamMemberRole(ctx, *def.TenantID, owner, member, "admin"); err != nil {
		t.Fatal(err)
	}
	body := &reportPatchBody{strings.NewReader(`{"status":"paused"}`), func() {
		if _, err := store.UpdateTeamMemberRole(ctx, *def.TenantID, owner, member, "member"); err != nil {
			t.Fatal(err)
		}
	}}
	req := withTestUser(httptest.NewRequest(http.MethodPatch, "/api/reports/"+report.ID.String(), body), member)
	req.SetPathValue("report_id", report.ID.String())
	res := httptest.NewRecorder()
	h.handleUpdateReport().ServeHTTP(res, req)
	if body.beforeRead != nil || res.Code != http.StatusNotFound {
		t.Fatalf("pause after losing manager role = %d", res.Code)
	}
	if saved, err := store.GetReportDefinition(ctx, report.ID); err != nil || saved.Status != report.Status {
		t.Fatalf("report changed after role removal: %v", err)
	}
}
