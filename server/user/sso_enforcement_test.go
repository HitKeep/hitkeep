package user

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/database"
	"hitkeep/server/shared"
	"hitkeep/sso"
)

func TestTeamSSOEnforcement(t *testing.T) {
	t.Parallel()
	h, store, operator := setupUserSecurityTestEnv(t)
	defer store.Close()
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner, err := store.CreateUser(ctx, "owner@example.com", "hash")
	must(err)
	team, err := store.CreateTenant(ctx, owner, "Company", "")
	must(err)
	must(store.SetActiveTenantID(ctx, owner, team.ID))
	issuer := newOIDCDiscoveryServer(t)
	h.ctx.SSO = sso.NewClient(issuer.Client())
	provider := database.TeamSSOConfig{
		TeamID: team.ID, ProviderType: "oidc", IssuerURL: issuer.URL + "/",
		ClientID: "dashboard", ClientSecretEncrypted: "encrypted", Enabled: true,
		AllowedDomains: []string{"example.com", "example.org"},
	}
	must(store.UpsertTeamSSOConfig(ctx, provider))
	current := func() *database.TeamSSOConfig {
		t.Helper()
		cfg, err := store.GetTeamSSOConfig(ctx, team.ID)
		must(err)
		return cfg
	}
	proof := &auth.SSOProof{TeamID: team.ID, ConfigVersion: current().UpdatedAt.UnixMicro()}
	login := database.ResolveSSOUserInput{
		TeamID: team.ID, IssuerURL: provider.IssuerURL, Subject: "owner", Email: "owner@example.com",
		PasswordHash: "hash", ExpectedUserID: owner, ConfirmedUserID: owner,
		ProviderVersion: proof.ConfigVersion - 1,
	}
	if _, err := store.ResolveSSOUser(ctx, login); !errors.Is(err, database.ErrTeamSSONotFound) {
		t.Fatalf("a superseded provider completed sign-in: %v", err)
	}
	login.ProviderVersion = proof.ConfigVersion
	_, err = store.ResolveSSOUser(ctx, login)
	must(err)
	members, err := store.ListTeamMembers(ctx, team.ID)
	must(err)
	if len(members) != 1 || members[0].SSOStatus != "linked" {
		t.Fatal("the linked owner was not identified")
	}

	validDNS := false
	verify := func(_ context.Context, name string) ([]string, error) {
		if name == "_hitkeep-sso.example.com." || validDNS && name == "_hitkeep-sso.example.org." {
			return []string{h.ssoVerificationTXT(team.ID)}, nil
		}
		return []string{h.ssoVerificationTXT(uuid.New())}, nil
	}
	change := func(user uuid.UUID, sso *auth.SSOProof, required bool, want int, code string) {
		t.Helper()
		body := `{"required":false}`
		if required {
			body = `{"required":true}`
		}
		req := withTestUser(httptest.NewRequest(http.MethodPut, "/api/user/teams/"+team.ID.String()+"/sso/enforcement", strings.NewReader(body)), user)
		req = req.WithContext(context.WithValue(req.Context(), shared.AuthSessionKey, shared.AuthSessionContext{SSO: sso}))
		req.SetPathValue("id", team.ID.String())
		w := httptest.NewRecorder()
		h.handleTeamSSOEnforcement(verify)(w, req)
		if w.Code != want || !strings.Contains(w.Body.String(), code) {
			t.Fatalf("policy request: got %d %s, want %d %s", w.Code, w.Body.String(), want, code)
		}
	}
	change(operator, nil, true, http.StatusForbidden, "")
	change(owner, nil, true, http.StatusConflict, "sso_sign_in_required")
	change(owner, proof, true, http.StatusConflict, "sso_dns_unverified")
	validDNS = true
	pending, err := store.CreateTeamInvite(ctx, team.ID, "other@outside.test", "member", nil, owner, false)
	must(err)
	change(owner, proof, true, http.StatusConflict, "sso_domain_mismatch")
	must(store.RevokeTeamInvite(ctx, team.ID, pending.ID))
	change(owner, proof, true, http.StatusNoContent, "")
	deadline := current().RequiredFrom
	if deadline == nil || time.Until(*deadline) < 6*24*time.Hour || time.Until(*deadline) > 7*24*time.Hour {
		t.Fatalf("wrong grace deadline: %v", deadline)
	}
	change(owner, proof, true, http.StatusNoContent, "")
	if !deadline.Equal(*current().RequiredFrom) || !errors.Is(store.UpsertTeamSSOConfig(ctx, provider), database.ErrSSOEnforced) || !errors.Is(store.DeleteTeamSSOConfig(ctx, team.ID), database.ErrSSOEnforced) {
		t.Fatal("a retry, edit or removal bypassed enforcement")
	}

	site, err := store.CreateSite(ctx, owner, "protected.example.com")
	must(err)
	client, _, err := store.CreateAPIClient(ctx, owner, "client", "", auth.InstanceUser, map[uuid.UUID]auth.SiteRole{site.ID: auth.SiteViewer}, nil)
	must(err)
	report, err := store.CreateReportDefinition(ctx, owner, api.CreateReportRequest{
		Scope: api.ReportScopePersonal, Name: "Summary", SiteIDs: []uuid.UUID{site.ID}, SiteMode: api.ReportSiteModeSelected,
		Schedule: api.ReportSchedule{Frequency: api.ReportFrequencyDaily, Timezone: "UTC", LocalTime: "08:00"},
		Preset:   api.ReportPresetSiteSummary, Status: api.ReportStatusDraft,
	}, "secret")
	must(err)
	local, _, err := auth.GenerateSessionToken("test-secret", "http://localhost:8080", owner, time.Hour, nil)
	must(err)
	access := func(cookie *http.Cookie, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/user/bootstrap", nil)
		req.AddCookie(cookie)
		w := httptest.NewRecorder()
		h.ctx.RequireHumanAuth(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		})(w, req)
		if w.Code != want || want == http.StatusUnauthorized && !strings.Contains(w.Body.String(), "sso_required") {
			t.Fatalf("dashboard response: got %d %s, want %d", w.Code, w.Body.String(), want)
		}
	}
	password := &http.Cookie{Name: auth.CookieName, Value: local}
	access(password, http.StatusNoContent)
	_, err = store.DB().ExecContext(ctx, "UPDATE team_sso_configs SET required_from = now() WHERE tenant_id = ?", team.ID)
	must(err)
	access(password, http.StatusUnauthorized)
	remember, err := store.CreateRememberMeToken(ctx, owner)
	must(err)
	access(&http.Cookie{Name: auth.RememberMeCookieName, Value: remember}, http.StatusUnauthorized)
	for _, session := range []*auth.SSOProof{proof, {TeamID: team.ID, ConfigVersion: proof.ConfigVersion - 1}, {TeamID: uuid.New(), ConfigVersion: proof.ConfigVersion}} {
		token, _, err := auth.GenerateSessionToken("test-secret", "http://localhost:8080", owner, time.Hour, session)
		must(err)
		want := http.StatusUnauthorized
		if session == proof {
			want = http.StatusNoContent
		}
		access(&http.Cookie{Name: auth.CookieName, Value: token}, want)
	}

	localRequest, err := store.DashboardSSO(ctx, owner, nil)
	must(err)
	if _, err := store.GetActiveTenantID(localRequest, owner); !errors.Is(err, database.ErrSSORequired) {
		t.Fatalf("implicit team lookup bypassed SSO: %v", err)
	}
	must(store.SelectLocalLoginTeam(ctx, owner))
	access(password, http.StatusNoContent)
	restricted, err := store.DashboardSSO(ctx, owner, nil)
	must(err)
	if !database.TeamSSOBlocked(restricted, team.ID) {
		t.Fatal("switching teams removed the SSO restriction")
	}
	if _, err := store.GetTenantRole(restricted, team.ID, owner); !errors.Is(err, database.ErrSSORequired) {
		t.Fatalf("role lookup bypassed SSO: %v", err)
	}
	groups, err := store.GetSitesByTeam(restricted, owner)
	must(err)
	for _, group := range groups {
		if group.ID == team.ID && len(group.Sites) != 0 {
			t.Fatal("cross-team site list leaked protected sites")
		}
	}
	if _, _, err := store.GetLiveSite(restricted, site.ID); !errors.Is(err, database.ErrSiteAccessDenied) {
		t.Fatalf("live site access: %v", err)
	}
	exported, err := store.TakeoutSites(restricted, owner, uuid.Nil)
	must(err)
	if _, ok := exported[site.ID]; ok {
		t.Fatal("account export included a protected site")
	}
	exportedReports, err := store.TakeoutReportIDs(restricted, owner)
	must(err)
	if exportedReports == nil || len(exportedReports) != 0 {
		t.Fatalf("expected an empty report allowlist, got %#v", exportedReports)
	}
	if ok, err := store.CanViewReport(restricted, report.ID, owner); err != nil || ok {
		t.Fatalf("personal report allowed=%v err=%v", ok, err)
	}
	if _, _, err := store.RotateAPIClient(restricted, owner, client.ID); !errors.Is(err, database.ErrAPIClientNotFound) {
		t.Fatalf("API client rotation: %v", err)
	}
	if _, err := store.CreateTeamInvite(ctx, team.ID, "new@outside.test", "member", nil, owner, false); !errors.Is(err, database.ErrSSODomainMismatch) {
		t.Fatalf("outside invitation: %v", err)
	}

	if err := store.UpdateUserProfile(restricted, owner, "new@outside.test", "", ""); !errors.Is(err, database.ErrSSOEnforced) {
		t.Fatalf("a local session changed the protected account address: %v", err)
	}
	must(store.UpdateUserProfile(restricted, owner, "owner@example.com", "Local", "Name"))
	issuer.Close()
	change(operator, nil, false, http.StatusNoContent, "")
	if current().RequiredFrom != nil {
		t.Fatal("recovery did not turn off enforcement")
	}
	var auditCount int
	must(store.DB().QueryRowContext(ctx, "SELECT count(*) FROM instance_audit_log WHERE action IN ('sso.enforcement_enabled', 'sso.enforcement_disabled')").Scan(&auditCount))
	if auditCount != 2 {
		t.Fatalf("got %d audit events, want exactly one per change", auditCount)
	}
}
