package admin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/auth"
	"hitkeep/blocking"
	"hitkeep/config"
	"hitkeep/database"
	json "hitkeep/jsonapi"
	"hitkeep/mailer"
	"hitkeep/server/shared"
	"hitkeep/testutil/testdb"
)

func setupSystemTestEnv(t *testing.T) (*handler, *database.Store, *database.TenantStoreManager, uuid.UUID, uuid.UUID, uuid.UUID) {
	t.Helper()

	basePath := t.TempDir()
	sharedPath := filepath.Join(basePath, "shared.db")
	store := testdb.SharedAtWithOptions(t, sharedPath, database.WithCheckpointInterval(5*time.Minute))

	ownerUserID, err := store.CreateUser(context.Background(), "owner@example.com", "hash")
	if err != nil {
		t.Fatalf("create owner user: %v", err)
	}
	adminUserID, err := store.CreateUser(context.Background(), "admin@example.com", "hash")
	if err != nil {
		t.Fatalf("create admin user: %v", err)
	}
	regularUserID, err := store.CreateUser(context.Background(), "user@example.com", "hash")
	if err != nil {
		t.Fatalf("create regular user: %v", err)
	}

	if err := store.UpdateInstanceRole(context.Background(), ownerUserID, auth.InstanceOwner, ownerUserID); err != nil {
		t.Fatalf("promote owner: %v", err)
	}
	if err := store.UpdateInstanceRole(context.Background(), adminUserID, auth.InstanceAdmin, ownerUserID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	prepareEmptySystemTestDataPlane(t, store, basePath)

	tenantStores := database.NewTenantStoreManager(store, basePath, database.WithTenantDataPlane(true))
	t.Cleanup(func() { _ = tenantStores.Close() })

	systemCounters := &database.SystemCounter{}
	backupStatus := &database.BackupStatusTracker{}
	backupStatus.SetConfig(false, "", 0, 0)
	importStageCleanupStatus := &database.ImportStageCleanupStatusTracker{}
	importStageCleanupStatus.SetConfig(true, 7)
	mailTestTracker := &database.MailTestTracker{}

	ctx := &shared.Context{
		Store:                    store,
		TenantStores:             tenantStores,
		SystemCounters:           systemCounters,
		BackupStatus:             backupStatus,
		ImportStageCleanupStatus: importStageCleanupStatus,
		MailTestTracker:          mailTestTracker,
		Config: &config.Config{
			PublicURL:                "http://localhost:8080",
			JWTSecret:                "test-secret",
			DBPath:                   sharedPath,
			DataPath:                 basePath,
			ImportStageRetentionDays: 7,
		},
		StartedAt: time.Now().UTC(),
	}

	return &handler{ctx: ctx}, store, tenantStores, ownerUserID, adminUserID, regularUserID
}

// prepareEmptySystemTestDataPlane builds the already-split topology needed by
// system handler tests. Migration crash/rewrite behavior is covered in the
// database package; repeating the physical control rewrite for every handler
// test made the race shard spend minutes rebuilding the same empty catalogs.
func prepareEmptySystemTestDataPlane(t *testing.T, control *database.Store, dataPath string) {
	t.Helper()
	ctx := context.Background()
	defaultTenantID, err := control.GetDefaultTenantID(ctx)
	if err != nil {
		t.Fatalf("resolve default tenant: %v", err)
	}
	tenantDir := filepath.Join(dataPath, "tenants", defaultTenantID.String())
	if err := os.MkdirAll(tenantDir, 0o700); err != nil {
		t.Fatalf("create default tenant directory: %v", err)
	}
	tenant := database.NewStore(filepath.Join(tenantDir, "hitkeep.db"))
	if err := tenant.Connect(); err != nil {
		t.Fatalf("connect default tenant test store: %v", err)
	}
	if err := tenant.MigrateTenant(ctx); err != nil {
		_ = tenant.Close()
		t.Fatalf("migrate default tenant test store: %v", err)
	}
	if err := tenant.Close(); err != nil {
		t.Fatalf("close default tenant test store: %v", err)
	}
	if _, err := control.DB().ExecContext(ctx, `
		INSERT INTO data_migrations (name, applied_at)
		VALUES
			('default_tenant_split_v1', now()),
			('default_tenant_split_compacted_v1', now())
		ON CONFLICT (name) DO NOTHING
	`); err != nil {
		t.Fatalf("mark empty test data plane as split: %v", err)
	}
}

func TestHandleGetSystem(t *testing.T) {
	t.Parallel()
	h, store, _, ownerID, _, regularUserID := setupSystemTestEnv(t)
	h.ctx.Config.MCPEnabled = true
	h.ctx.Config.MCPPath = "/agent"
	h.ctx.Config.MCPDocsEnabled = true
	h.ctx.Config.MCPDocsURL = "https://docs.example.com"
	h.ctx.Config.BackupPath = "s3://hitkeep/backups"
	h.ctx.Config.SpamFilterAutoUpdate = true
	h.ctx.Config.SpamFilterUpdateIntervalMin = 60
	h.ctx.Config.MailDriver = "smtp"
	h.ctx.Config.GoogleSearchConsoleClientID = "gsc-client-id"
	h.ctx.Config.GoogleSearchConsoleClientSecret = "gsc-client-secret"
	h.ctx.Config.CloudHosted = true
	h.ctx.Config.CloudPlanName = "Pro"
	h.ctx.Config.CloudSignupEnabled = true
	h.ctx.Config.StripeSecretKey = "sk_test_123"
	h.ctx.Config.SocialGoogleClientID = "google-client"
	h.ctx.Config.SocialGoogleClientSecret = "google-secret"
	h.ctx.Config.SocialGitHubClientID = "github-partial-client"
	h.ctx.Config.SocialSignupEnabled = true
	h.ctx.Mailer = mailer.NewWithDriver(&adminTestMailDriver{}, h.ctx.Config)
	if err := store.SetPasswordLoginEnabled(context.Background(), regularUserID, false); err != nil {
		t.Fatalf("disable regular user password login: %v", err)
	}
	if _, err := store.LinkSocialIdentity(context.Background(), database.LinkSocialIdentityInput{
		UserID: regularUserID, Provider: "microsoft", Subject: "11111111-2222-3333-4444-555555555555:aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
	}); err != nil {
		t.Fatalf("link sole Microsoft identity: %v", err)
	}

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetSystem().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	responseBody := w.Body.String()
	var info api.SystemInfo
	if err := json.UnmarshalRead(strings.NewReader(responseBody), &info); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if info.PublicURL != "http://localhost:8080" {
		t.Fatalf("expected public_url 'http://localhost:8080', got %q", info.PublicURL)
	}
	if info.RuntimeMode != "cloud" {
		t.Fatalf("expected runtime_mode cloud, got %q", info.RuntimeMode)
	}
	if _, ok := info.ConfigFlags["user_count"]; ok {
		t.Fatal("did not expect user_count to be reported as a config flag")
	}
	if _, ok := info.ConfigFlags["site_count"]; ok {
		t.Fatal("did not expect site_count to be reported as a config flag")
	}

	features := featureStatusByKey(info.EnabledFeatures)
	for _, key := range []string{"mcp", "mcp_docs", "automatic_backups", "spam_auto_update", "mail_delivery", "google_search_console", "managed_cloud", "cloud_signup", "billing", "social_google", "social_signup"} {
		feature, ok := features[key]
		if !ok {
			t.Fatalf("expected feature %q to be reported", key)
		}
		if !feature.Enabled {
			t.Fatalf("expected feature %q to be enabled", key)
		}
	}
	if features["automatic_backups"].Detail != "s3" {
		t.Fatalf("expected S3 backup detail, got %q", features["automatic_backups"].Detail)
	}
	if features["spam_auto_update"].Detail != "1h" {
		t.Fatalf("expected spam update interval detail 1h, got %q", features["spam_auto_update"].Detail)
	}
	if features["managed_cloud"].Detail != "Pro" {
		t.Fatalf("expected managed cloud detail Pro, got %q", features["managed_cloud"].Detail)
	}
	if features["google_search_console"].Detail != "oauth" {
		t.Fatalf("expected Search Console oauth detail, got %q", features["google_search_console"].Detail)
	}
	if features["social_google"].Detail != "configured;sole_method_users=0" {
		t.Fatalf("expected configured Google social status, got %#v", features["social_google"])
	}
	if features["social_github"].Enabled || features["social_github"].Detail != "partial_configuration;sole_method_users=0" {
		t.Fatalf("expected degraded partial GitHub configuration, got %#v", features["social_github"])
	}
	if features["social_microsoft"].Enabled || features["social_microsoft"].Detail != "not_configured;sole_method_users=1" {
		t.Fatalf("expected Microsoft lockout risk despite removed credentials, got %#v", features["social_microsoft"])
	}
	if strings.Contains(responseBody, "google-secret") {
		t.Fatal("system status exposed a social provider secret")
	}
}

func TestHandleGetAIStatusIsNonSecret(t *testing.T) {
	t.Parallel()
	h, store, _, ownerID, _, _ := setupSystemTestEnv(t)
	h.ctx.Config.AIEnabled = true
	h.ctx.Config.AIProvider = "openai-compatible"
	h.ctx.Config.AIModel = "gpt-test"
	h.ctx.Config.AIBaseURL = "https://gateway.example/v1"
	h.ctx.Config.AIRegion = "eu-central-1"
	h.ctx.Config.AIAPIKey = "super-secret-ai-key"
	h.ctx.Config.AIRequestLimit = 1
	h.ctx.Config.AITokenLimit = 100
	h.ctx.Config.AIBudgetWindowMinutes = 60

	_, err := store.AppendAIRun(context.Background(), database.AIRunParams{
		Feature:       "opportunities",
		Provider:      "openai-compatible",
		Model:         "gpt-test",
		OutputJSON:    `{}`,
		TotalTokens:   12,
		Status:        "failure",
		ErrorCategory: "budget_exhausted",
	})
	if err != nil {
		t.Fatalf("append ai run: %v", err)
	}

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/ai", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetAI().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "super-secret-ai-key") {
		t.Fatalf("AI system status leaked provider secret: %s", w.Body.String())
	}

	var status api.SystemAIStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !status.Enabled || !status.Configured {
		t.Fatalf("expected enabled configured AI status: %#v", status)
	}
	if status.AskAIEnabled || status.AskAIAvailable {
		t.Fatalf("expected Ask AI to remain disabled without HITKEEP_ASK_AI_ENABLED, got %#v", status)
	}
	if status.Provider != "openai-compatible" || status.Model != "gpt-test" {
		t.Fatalf("unexpected provider/model: %#v", status)
	}
	if status.BudgetExhausted || status.Status != "needs_attention" {
		t.Fatalf("expected exhausted audit to stay visible without consuming current budget, got %#v", status)
	}
	if status.LastErrorCategory != "budget_exhausted" {
		t.Fatalf("expected safe error category, got %q", status.LastErrorCategory)
	}
}

func TestHandleGetAIStatusIgnoresStaleProviderErrorsOutsideBudgetWindow(t *testing.T) {
	t.Parallel()
	h, store, _, ownerID, _, _ := setupSystemTestEnv(t)
	h.ctx.Config.AIEnabled = true
	h.ctx.Config.AIProvider = "bedrock"
	h.ctx.Config.AIModel = "eu.amazon.nova-2-lite-v1:0"
	h.ctx.Config.AIRegion = "eu-central-1"
	h.ctx.Config.AIBudgetWindowMinutes = 60

	_, err := store.AppendAIRun(context.Background(), database.AIRunParams{
		Feature:       "opportunities",
		Provider:      "bedrock",
		Model:         "eu.amazon.nova-2-lite-v1:0",
		OutputJSON:    `{}`,
		Status:        "failure",
		ErrorCategory: "provider_error",
		CreatedAt:     time.Now().UTC().Add(-2 * time.Hour),
	})
	if err != nil {
		t.Fatalf("append stale ai run: %v", err)
	}

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/ai", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetAI().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var status api.SystemAIStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if status.Status != "configured" {
		t.Fatalf("expected configured status after stale provider error aged out, got %#v", status)
	}
	if status.LastAttemptAt != nil || status.LastSuccessAt != nil || status.LastErrorCategory != "" {
		t.Fatalf("expected stale AI run details to be outside status window, got %#v", status)
	}
	if status.RequestsUsed != 0 || status.TokensUsed != 0 {
		t.Fatalf("expected stale AI run not to consume current usage, got requests=%d tokens=%d", status.RequestsUsed, status.TokensUsed)
	}
}

func TestHandleGetAIStatusReportsCloudManagedMode(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)
	h.ctx.Config.CloudHosted = true
	h.ctx.Config.AIEnabled = true
	h.ctx.Config.AIProvider = "bedrock"
	h.ctx.Config.AIModel = "claude-test"
	h.ctx.Config.AIAPIKey = "cloud-secret-ai-key"

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/ai", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetAI().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "cloud-secret-ai-key") {
		t.Fatalf("AI system status leaked cloud provider secret: %s", w.Body.String())
	}

	var status api.SystemAIStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if status.ConfigMode != "cloud_managed" {
		t.Fatalf("expected cloud_managed config mode, got %#v", status)
	}
}

func TestHandleGetAIStatusReportsAskAIAvailability(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)
	h.ctx.Config.AIEnabled = true
	h.ctx.Config.AskAIEnabled = true
	h.ctx.Config.AIProvider = "bedrock"
	h.ctx.Config.AIModel = "amazon.nova-lite-v1:0"
	h.ctx.Config.AIBudgetWindowMinutes = 60

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/ai", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetAI().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var status api.SystemAIStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !status.AskAIEnabled || !status.AskAIAvailable {
		t.Fatalf("expected Ask AI to be enabled and available, got %#v", status)
	}
}

func TestAIStatusRejectsUnsupportedProviderConfig(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)
	h.ctx.Config.AIEnabled = true
	h.ctx.Config.AIProvider = "not-a-provider"
	h.ctx.Config.AIModel = "gpt-test"
	h.ctx.Config.AIAPIKey = "super-secret-ai-key"

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/ai", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetAI().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "super-secret-ai-key") {
		t.Fatalf("AI system status leaked provider secret: %s", w.Body.String())
	}

	var status api.SystemAIStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if status.Configured || status.Status != "not_configured" {
		t.Fatalf("expected unsupported provider to be not configured, got %#v", status)
	}

	systemReq := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system", nil), ownerID)
	systemW := httptest.NewRecorder()
	h.handleGetSystem().ServeHTTP(systemW, systemReq)
	if systemW.Code != http.StatusOK {
		t.Fatalf("expected system 200, got %d: %s", systemW.Code, systemW.Body.String())
	}
	var info api.SystemInfo
	if err := json.UnmarshalRead(systemW.Body, &info); err != nil {
		t.Fatalf("decode system response: %v", err)
	}
	features := featureStatusByKey(info.EnabledFeatures)
	for _, key := range []string{"ai", "ai_opportunities"} {
		if features[key].Enabled {
			t.Fatalf("expected feature %q disabled for unsupported provider config, got %#v", key, features[key])
		}
	}
}

func TestAIStatusProviderConfiguration(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)
	for _, tc := range []struct {
		name string
		cfg  config.Config
		want string
	}{
		{"provider credentials from environment", config.Config{AIProvider: "openai", AIModel: "gpt-test"}, "configured"},
		{"keyless local provider", config.Config{AIProvider: "ollama", AIModel: "llama3"}, "configured"},
		{"missing gateway route", config.Config{AIProvider: "openai-compatible", AIModel: "gpt-test", AIAPIKey: "super-secret-ai-key"}, "not_configured"},
		{"Mantle role without region", config.Config{AIProvider: "openai-compatible", AIModel: "openai.gpt-oss-120b", AIBaseURL: "https://bedrock-mantle.eu-central-1.api.aws/v1"}, "not_configured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.cfg.AIEnabled = true
			tc.cfg.AskAIEnabled = true
			h.ctx.Config = &tc.cfg
			req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/ai", nil), ownerID)
			w := httptest.NewRecorder()
			h.handleGetAI().ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			if key := tc.cfg.AIAPIKey; key != "" && strings.Contains(w.Body.String(), key) {
				t.Fatal("AI status exposed the provider key")
			}
			var status api.SystemAIStatus
			if err := json.UnmarshalRead(w.Body, &status); err != nil {
				t.Fatal(err)
			}
			configured := tc.want == "configured"
			if status.Status != tc.want || status.Configured != configured || status.AskAIAvailable != configured || status.BaseURLConfigured != (tc.cfg.AIBaseURL != "") {
				t.Fatalf("want %s, got %+v", tc.want, status)
			}
		})
	}
}

func TestSystemRuntimeModeDefaultsToOSS(t *testing.T) {
	t.Parallel()
	conf := &config.Config{}
	if mode := systemRuntimeMode(conf); mode != "oss" {
		t.Fatalf("expected oss runtime mode, got %q", mode)
	}
}

func featureStatusByKey(features []api.SystemFeatureStatus) map[string]api.SystemFeatureStatus {
	byKey := make(map[string]api.SystemFeatureStatus, len(features))
	for _, feature := range features {
		byKey[feature.Key] = feature
	}
	return byKey
}

func TestHandleGetHealth(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/health", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetHealth().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var health api.SystemHealth
	if err := json.UnmarshalRead(w.Body, &health); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if health.Database != "ok" {
		t.Fatalf("expected database 'ok', got %q", health.Database)
	}
}

func TestHandleGetSearchConsoleReportsCredentialAndSyncHealth(t *testing.T) {
	t.Parallel()
	h, store, _, ownerID, _, _ := setupSystemTestEnv(t)
	h.ctx.Config.GoogleSearchConsoleClientID = "client-id"
	h.ctx.Config.GoogleSearchConsoleClientSecret = "client-secret"
	seedSearchConsoleNeedsAttentionSystemStatus(t, store, ownerID)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/search-console", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetSearchConsole().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var status api.SystemSearchConsoleStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status.Status != "needs_attention" {
		t.Fatalf("expected needs_attention status, got %q", status.Status)
	}
	if status.CredentialsStatus != "configured" || status.WorkerStatus != "enabled" {
		t.Fatalf("expected configured credentials and enabled worker, got credentials=%q worker=%q", status.CredentialsStatus, status.WorkerStatus)
	}
	if status.ConnectedTeams != 1 || status.MappedSites != 1 || status.NeedsAttentionSyncs != 1 {
		t.Fatalf("unexpected Search Console counts: %+v", status)
	}
	if status.LastAttemptAt == nil {
		t.Fatalf("expected last_attempt_at")
	}
}

func seedSearchConsoleNeedsAttentionSystemStatus(t *testing.T, store *database.Store, ownerID uuid.UUID) {
	t.Helper()

	ctx := context.Background()
	team, err := store.CreateTenant(ctx, ownerID, "Search Console Team", "")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	if err := store.SetActiveTenantID(ctx, ownerID, team.ID); err != nil {
		t.Fatalf("activate Search Console team: %v", err)
	}
	site, err := store.CreateSite(ctx, ownerID, "gsc-status.example")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	now := time.Now().UTC()
	upsertSearchConsoleSystemFixtures(t, store, team.ID, site.ID, ownerID, now)
}

func upsertSearchConsoleSystemFixtures(t *testing.T, store *database.Store, teamID, siteID, ownerID uuid.UUID, now time.Time) {
	t.Helper()

	ctx := context.Background()
	if err := store.UpsertGoogleSearchConsoleConnection(ctx, database.GoogleSearchConsoleConnectionInput{
		TeamID:             teamID,
		ConnectedByUserID:  ownerID,
		GoogleAccountEmail: "owner@example.com",
		AccessToken:        "access-token",
		RefreshToken:       "refresh-token",
		ConnectedAt:        now,
	}); err != nil {
		t.Fatalf("upsert Search Console connection: %v", err)
	}
	if err := store.UpsertGoogleSearchConsoleSiteMapping(ctx, database.GoogleSearchConsoleSiteMappingInput{
		SiteID:      siteID,
		TeamID:      teamID,
		PropertyURI: "sc-domain:gsc-status.example",
		MappedBy:    ownerID,
		MappedAt:    now,
	}); err != nil {
		t.Fatalf("upsert Search Console mapping: %v", err)
	}
	if err := store.UpsertGoogleSearchConsoleSyncState(ctx, database.GoogleSearchConsoleSyncStateInput{
		SiteID:            siteID,
		TeamID:            teamID,
		State:             "needs_attention",
		LastAttemptAt:     &now,
		LastErrorCategory: "authorization_revoked",
	}); err != nil {
		t.Fatalf("upsert Search Console sync state: %v", err)
	}
}

func TestHandleGetSearchConsoleReportsMissingCredentialsWithoutSecrets(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/search-console", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetSearchConsole().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var status api.SystemSearchConsoleStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status.Status != "not_configured" || status.CredentialsStatus != "missing" || status.WorkerStatus != "disabled" {
		t.Fatalf("expected not configured status, got %+v", status)
	}
	if strings.Contains(w.Body.String(), "client") || strings.Contains(w.Body.String(), "secret") || strings.Contains(w.Body.String(), "token") {
		t.Fatalf("Search Console system status leaked sensitive credential wording: %s", w.Body.String())
	}
}

type testPinger struct {
	err error
}

func (p testPinger) Ping() error {
	return p.err
}

func TestWorkerHealthStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		leader   bool
		producer nsqPinger
		want     string
		wantOK   bool
	}{
		{name: "follower is standby", leader: false, want: "standby", wantOK: true},
		{name: "leader missing producer", leader: true, want: "unavailable", wantOK: false},
		{name: "leader ping ok", leader: true, producer: testPinger{}, want: "ok", wantOK: true},
		{name: "leader ping error", leader: true, producer: testPinger{err: fmt.Errorf("nsq down")}, want: "error: nsq down", wantOK: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := workerHealthStatus(tt.leader, tt.producer)
			if got != tt.want || ok != tt.wantOK {
				t.Fatalf("workerHealthStatus() = (%q, %v), want (%q, %v)", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestHandleGetStorage(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/storage", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetStorage().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var storage api.SystemStorage
	if err := json.UnmarshalRead(w.Body, &storage); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if storage.SharedDBPath == "" {
		t.Fatal("expected non-empty shared_db_path")
	}
	if storage.SharedDBBytes <= 0 {
		t.Fatalf("expected positive shared_db_bytes, got %d", storage.SharedDBBytes)
	}
	if _, _, err := filesystemUsage(h.ctx.Config.DataPath); err == nil {
		if storage.DiskTotal <= 0 {
			t.Fatalf("expected positive disk_total_bytes, got %d", storage.DiskTotal)
		}
		if storage.DiskAvailable <= 0 {
			t.Fatalf("expected positive disk_available_bytes, got %d", storage.DiskAvailable)
		}
	}
	if len(storage.DuckDBMemory) == 0 {
		t.Fatal("expected duckdb_memory breakdown in storage status")
	}
	for _, stat := range storage.DuckDBMemory {
		if stat.Tag == "" {
			t.Fatal("expected every duckdb_memory row to carry a tag")
		}
	}
}

func TestHandleGetIngestStats(t *testing.T) {
	t.Parallel()
	h, store, tenants, ownerID, _, _ := setupSystemTestEnv(t)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/ingest", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetIngestStats().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var stats api.SystemIngestStats
	if err := json.UnmarshalRead(w.Body, &stats); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !stats.CountsAvailable || stats.RecentHits != 0 || stats.RecentEvents != 0 {
		t.Fatalf("expected a measured zero: %+v", stats)
	}
	id, err := store.GetDefaultTenantID(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tenant, err := tenants.ForTenant(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if err := tenant.Close(); err != nil {
		t.Fatal(err)
	}
	h.ctx.SystemCounters.Rejections.Store(4)
	w = httptest.NewRecorder()
	h.handleGetIngestStats().ServeHTTP(w, req)
	if err := json.UnmarshalRead(w.Body, &stats); err != nil || stats.CountsAvailable || stats.RecentRejections != 4 {
		t.Fatalf("failed tenant read: %+v, err=%v", stats, err)
	}
	w = httptest.NewRecorder()
	h.handleGetSystemReport().ServeHTTP(w, req)
	if !strings.Contains(w.Body.String(), "Hits and events unavailable") || strings.Contains(w.Body.String(), id.String()) {
		t.Fatalf("unexpected unavailable report: %s", w.Body)
	}
}

func TestHandleGetIngestStatsAggregatesTenantStores(t *testing.T) {
	t.Parallel()
	h, store, tenantStores, ownerID, _, _ := setupSystemTestEnv(t)
	ctx := context.Background()

	team, err := store.CreateTenant(ctx, ownerID, "Tenant Ingest", "")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	if err := store.SetActiveTenantID(ctx, ownerID, team.ID); err != nil {
		t.Fatalf("set active tenant: %v", err)
	}
	site, err := store.CreateSite(ctx, ownerID, "tenant-ingest.test")
	if err != nil {
		t.Fatalf("create tenant site: %v", err)
	}

	tenantStore, _, err := tenantStores.ResolveSiteStore(ctx, site.ID)
	if err != nil {
		t.Fatalf("resolve tenant store: %v", err)
	}
	now := time.Now().UTC()
	if err := tenantStore.CreateHit(ctx, &api.Hit{
		ID:        uuid.New(),
		SiteID:    site.ID,
		SessionID: uuid.New(),
		PageID:    uuid.New(),
		Timestamp: now,
		Path:      "/tenant",
	}); err != nil {
		t.Fatalf("create tenant hit: %v", err)
	}
	if err := tenantStore.CreateEvent(ctx, &api.Event{
		ID:         uuid.New(),
		SiteID:     site.ID,
		SessionID:  uuid.New(),
		Name:       "tenant.event",
		Properties: map[string]any{"scope": "tenant"},
		Timestamp:  now,
	}); err != nil {
		t.Fatalf("create tenant event: %v", err)
	}

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/ingest", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetIngestStats().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var stats api.SystemIngestStats
	if err := json.UnmarshalRead(w.Body, &stats); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !stats.CountsAvailable || stats.RecentHits < 1 {
		t.Fatalf("expected tenant hit to be counted, got %d", stats.RecentHits)
	}
	if stats.RecentEvents < 1 {
		t.Fatalf("expected tenant event to be counted, got %d", stats.RecentEvents)
	}
}

func TestBackupTargetsForAdministration(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)
	for _, tc := range []struct{ raw, display string }{
		{"s3://example.invalid/recovery", "s3://example.invalid/recovery"},
		{"s3://hidden-user:hidden-value@example.invalid/recovery?hidden=query#hidden-fragment", "s3://example.invalid/recovery"},
		{"s3://example.invalid/%zz?hidden=query", "[redacted]"},
		{"/srv/backups/daily archives", "/srv/backups/daily archives"},
	} {
		h.ctx.Config.BackupPath = tc.raw
		h.ctx.BackupStatus.SetConfig(true, tc.raw, 15, 4)
		for _, endpoint := range []struct {
			path    string
			handler http.HandlerFunc
			field   string
		}{
			{"/api/admin/system/storage", h.handleGetStorage(), "backup_path"},
			{"/api/admin/system/backups", h.handleGetBackups(), "config_path"},
		} {
			req := withAdminTestUser(httptest.NewRequest(http.MethodGet, endpoint.path, nil), ownerID)
			w := httptest.NewRecorder()
			endpoint.handler.ServeHTTP(w, req)
			if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "hidden") {
				t.Fatalf("%s returned an unexpected status or exposed private URL fields", endpoint.path)
			}
			var result map[string]any
			if err := json.UnmarshalRead(w.Body, &result); err != nil || result[endpoint.field] != tc.display {
				t.Fatalf("%s did not preserve the safe destination", endpoint.path)
			}
		}
		if h.ctx.Config.BackupPath != tc.raw || h.ctx.BackupStatus.Status().ConfigPath != tc.raw {
			t.Fatal("display redaction changed the configured backup destination")
		}
	}
}

func TestHandleGetBackups(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/backups", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetBackups().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var status api.SystemBackupStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// Backups disabled by default
	if status.Enabled || status.Freshness != "disabled" {
		t.Fatal("expected backups disabled by default")
	}
}

func TestHandleGetDatabaseAndRunCheckpoint(t *testing.T) {
	t.Parallel()
	h, store, _, ownerID, _, _ := setupSystemTestEnv(t)

	getReq := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/database", nil), ownerID)
	getRecorder := httptest.NewRecorder()
	h.handleGetDatabase().ServeHTTP(getRecorder, getReq)
	if getRecorder.Code != http.StatusOK {
		t.Fatalf("expected database status 200, got %d: %s", getRecorder.Code, getRecorder.Body.String())
	}
	var before api.SystemDatabaseStatus
	if err := json.UnmarshalRead(getRecorder.Body, &before); err != nil {
		t.Fatalf("decode database status: %v", err)
	}
	if before.CheckpointIntervalMinutes <= 0 {
		t.Fatalf("expected configured checkpoint interval, got %d", before.CheckpointIntervalMinutes)
	}

	checkpointReq := withAdminTestUser(httptest.NewRequest(http.MethodPost, "/api/admin/system/database/checkpoint", nil), ownerID)
	checkpointRecorder := httptest.NewRecorder()
	h.handleRunDatabaseCheckpoint().ServeHTTP(checkpointRecorder, checkpointReq)
	if checkpointRecorder.Code != http.StatusOK {
		t.Fatalf("expected checkpoint 200, got %d: %s", checkpointRecorder.Code, checkpointRecorder.Body.String())
	}
	if status := store.DatabaseStatus(); status.LastCheckpointAt == nil {
		t.Fatal("expected manual checkpoint to update database status")
	}
}

func TestHandleGetSpamFilter(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)
	generatedAt := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)
	spamPath := filepath.Join(t.TempDir(), "spam-filter.json")
	if err := blocking.SaveSpamFeedData(spamPath, blocking.SpamFeedData{
		GeneratedAt:          generatedAt,
		ReferrerHostDenylist: []string{"spam.example"},
		NetworkDenylist:      []string{"203.0.113.0/24"},
	}); err != nil {
		t.Fatalf("save spam feed data: %v", err)
	}
	filter := blocking.NewSpamFilter(spamPath, testAdminLogger())
	if err := filter.RefreshFromDisk(); err != nil {
		t.Fatalf("refresh spam filter: %v", err)
	}
	h.ctx.SpamFilter = filter
	h.ctx.Config.SpamFilterPath = spamPath

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/spam-filter", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetSpamFilter().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var status api.SystemSpamStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status.DBPath == "" {
		t.Fatal("expected non-empty db_path")
	}
	if status.RuleCount != 2 {
		t.Fatalf("expected rule_count 2, got %d", status.RuleCount)
	}
	if status.LastRefresh == nil || !status.LastRefresh.Equal(generatedAt) {
		t.Fatalf("expected last_refresh %s, got %v", generatedAt.Format(time.RFC3339), status.LastRefresh)
	}
}

func TestHandleGetCaches(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/caches", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetCaches().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var status api.SystemCacheStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status.PermissionsCache.MaxSize != 8192 {
		t.Fatalf("expected max size 8192, got %d", status.PermissionsCache.MaxSize)
	}
}

func TestHandleGetMail(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/mail", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetMail().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var status api.SystemMailStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if status.Configured {
		t.Fatal("expected default SMTP configuration without a host to be unavailable")
	}

	h.ctx.Config.MailHost = "smtp.example.com"
	h.ctx.Mailer = nil
	w = httptest.NewRecorder()
	h.handleGetMail().ServeHTTP(w, req)
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode unavailable mailer status: %v", err)
	}
	if status.Configured {
		t.Fatal("expected rejected or unavailable mailer configuration to be unavailable")
	}
}

func TestHandleSpamRefreshAction(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	// Without spam filter, should return 503
	req := withAdminTestUser(httptest.NewRequest(http.MethodPost, "/api/admin/system/spam-filter/refresh", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleRefreshSpamFilter().ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
	}
}

func TestHandleGetImportStageCleanup(t *testing.T) {
	t.Parallel()
	h, store, _, ownerID, _, _ := setupSystemTestEnv(t)
	ctx := context.Background()

	userID, err := store.CreateUser(ctx, "cleanup-status@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "cleanup-status.example")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	fileID := uuid.New()
	importJob, err := store.CreateSiteImportUpload(ctx, site.ID, userID, "plausible", []database.ImportFileCreate{
		{
			ID:           fileID,
			Filename:     "status.csv",
			RelativePath: filepath.Join("imports", site.ID.String(), fileID.String()+"-status.csv"),
			SizeBytes:    42,
		},
	})
	if err != nil {
		t.Fatalf("create import upload: %v", err)
	}
	old := time.Now().UTC().AddDate(0, 0, -8)
	if _, err := store.DB().ExecContext(ctx, `
		UPDATE site_imports
		SET status = ?, created_at = ?, updated_at = ?, validated_at = ?, finished_at = ?
		WHERE id = ?
	`, database.ImportStatusCompleted, old, old, old, old, importJob.ID); err != nil {
		t.Fatalf("age import: %v", err)
	}

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/import-stage-cleanup", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetImportStageCleanup().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var status api.SystemImportStageCleanupStatus
	if err := json.UnmarshalRead(w.Body, &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !status.Enabled || status.RetentionDays != 7 || status.StaleImports != 1 || status.StaleFiles != 1 || status.StaleBytes != 42 {
		t.Fatalf("unexpected cleanup status: %+v", status)
	}
}

func TestHandleRunImportStageCleanup(t *testing.T) {
	t.Parallel()
	h, store, _, ownerID, _, _ := setupSystemTestEnv(t)
	ctx := context.Background()

	userID, err := store.CreateUser(ctx, "cleanup-run@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "cleanup-run.example")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}
	fileID := uuid.New()
	relativePath := filepath.Join("imports", site.ID.String(), fileID.String()+"-run.csv")
	importJob, err := store.CreateSiteImportUpload(ctx, site.ID, userID, "plausible", []database.ImportFileCreate{
		{
			ID:           fileID,
			Filename:     "run.csv",
			RelativePath: relativePath,
			SizeBytes:    6,
		},
	})
	if err != nil {
		t.Fatalf("create import upload: %v", err)
	}
	path := filepath.Join(h.ctx.Config.DataPath, relativePath)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatalf("create stage dir: %v", err)
	}
	if err := os.WriteFile(path, []byte("abcdef"), 0600); err != nil {
		t.Fatalf("write stage file: %v", err)
	}
	if err := store.UpdateImportFileProgress(ctx, importJob.ID, fileID, 6, ""); err != nil {
		t.Fatalf("mark uploaded: %v", err)
	}
	old := time.Now().UTC().AddDate(0, 0, -8)
	if _, err := store.DB().ExecContext(ctx, `
		UPDATE site_imports
		SET status = ?, created_at = ?, updated_at = ?, validated_at = ?, finished_at = ?
		WHERE id = ?
	`, database.ImportStatusValidated, old, old, old, old, importJob.ID); err != nil {
		t.Fatalf("age import: %v", err)
	}

	req := withAdminTestUser(httptest.NewRequest(http.MethodPost, "/api/admin/system/import-stage-cleanup/run", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleRunImportStageCleanup().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp api.SystemImportStageCleanupRunResponse
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Result.FilesCleaned != 1 || resp.Result.ImportsMarkedFailed != 1 {
		t.Fatalf("unexpected run response: %+v", resp)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expected staged file removed, stat err: %v", err)
	}

	entries, _, err := store.ListInstanceAuditEntries(ctx, database.InstanceAuditFilter{Action: "import_stage_cleanup.run", Limit: 10})
	if err != nil {
		t.Fatalf("list audit: %v", err)
	}
	if len(entries) != 1 || entries[0].Outcome != "success" {
		t.Fatalf("expected success audit entry, got %+v", entries)
	}
}

func TestHandleMailTestAction(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	// Without mailer, should return 503
	req := withAdminTestUser(httptest.NewRequest(http.MethodPost, "/api/admin/system/mail/test", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleTestMail().ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
	}
}

func TestHandleListAudit(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/audit", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleListAudit().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp api.InstanceAuditListResponse
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	// Empty audit log is valid
	if resp.Total != 0 {
		t.Fatalf("expected empty audit, got %d entries", resp.Total)
	}
}

func TestHandleExportAuditJSON(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system", nil), ownerID)
	h.appendAudit(req, "export.test", "system", "", "", "success", "Export test")

	exportReq := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/audit/export", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleExportAudit().ServeHTTP(w, exportReq)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	contentType := w.Header().Get("Content-Type")
	if contentType != "application/json" {
		t.Fatalf("expected JSON content type, got %q", contentType)
	}

	var entries []api.InstanceAuditEntry
	if err := json.UnmarshalRead(w.Body, &entries); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("expected at least one exported entry")
	}
}

func TestHandleAuditRejectsInvalidFilters(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	tests := []struct {
		name   string
		path   string
		handle http.HandlerFunc
	}{
		{name: "list actor", path: "/api/admin/system/audit?actor_id=not-a-uuid", handle: h.handleListAudit()},
		{name: "list from", path: "/api/admin/system/audit?from=not-a-date", handle: h.handleListAudit()},
		{name: "list to", path: "/api/admin/system/audit?to=not-a-date", handle: h.handleListAudit()},
		{name: "list offset", path: "/api/admin/system/audit?offset=-1", handle: h.handleListAudit()},
		{name: "export actor", path: "/api/admin/system/audit/export?actor_id=not-a-uuid", handle: h.handleExportAudit()},
		{name: "export from", path: "/api/admin/system/audit/export?from=not-a-date", handle: h.handleExportAudit()},
		{name: "export limit", path: "/api/admin/system/audit/export?limit=-1", handle: h.handleExportAudit()},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := withAdminTestUser(httptest.NewRequest(http.MethodGet, tc.path, nil), ownerID)
			w := httptest.NewRecorder()
			tc.handle.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestHandleAuditAppendsAndListsEntries(t *testing.T) {
	t.Parallel()
	h, store, _, ownerID, _, _ := setupSystemTestEnv(t)
	ctx := context.Background()

	// Append an audit entry via helper
	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system", nil), ownerID)
	h.appendAudit(req, "test.action", "test_type", "test-1", "Test Label", "success", "Test details")

	// List audit entries
	listReq := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/audit", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleListAudit().ServeHTTP(w, listReq)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var resp api.InstanceAuditListResponse
	if err := json.UnmarshalRead(w.Body, &resp); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if resp.Total < 1 {
		t.Fatalf("expected at least 1 audit entry, got %d", resp.Total)
	}

	found := false
	for _, entry := range resp.Entries {
		if entry.Action == "test.action" {
			found = true
			if entry.TargetType != "test_type" {
				t.Fatalf("expected target_type 'test_type', got %q", entry.TargetType)
			}
			if entry.Outcome != "success" {
				t.Fatalf("expected outcome 'success', got %q", entry.Outcome)
			}
			break
		}
	}
	if !found {
		t.Fatal("expected test audit entry not found in list")
	}

	_ = ctx
	_ = store
}

func TestHandleExportAuditHonorsLimit(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system", nil), ownerID)
	h.appendAudit(req, "export.limit", "system", "1", "First", "success", "Export limit test")
	h.appendAudit(req, "export.limit", "system", "2", "Second", "success", "Export limit test")
	h.appendAudit(req, "export.limit", "system", "3", "Third", "success", "Export limit test")

	exportReq := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/audit/export?action=export.limit&limit=2", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleExportAudit().ServeHTTP(w, exportReq)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var entries []api.InstanceAuditEntry
	if err := json.UnmarshalRead(w.Body, &entries); err != nil {
		t.Fatalf("decode export: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 exported entries, got %d", len(entries))
	}
}

func TestHandleExportAuditCSV(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system", nil), ownerID)
	h.appendAudit(req, "csv.test", "system", "", "", "success", "CSV export test")

	exportReq := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/audit/export?format=csv", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleExportAudit().ServeHTTP(w, exportReq)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	contentType := w.Header().Get("Content-Type")
	if contentType != "text/csv" {
		t.Fatalf("expected CSV content type, got %q", contentType)
	}

	body := w.Body.String()
	if !strings.Contains(body, "action") {
		t.Fatal("expected CSV header row with 'action'")
	}
	if !strings.Contains(body, "csv.test") {
		t.Fatal("expected CSV data row with 'csv.test'")
	}
}

func TestHandleMailTestSuccess(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	drv := &adminTestMailDriver{}
	h.ctx.Mailer = mailer.NewWithDriver(drv, h.ctx.Config)

	h.ctx.Config.MailHost = "localhost"
	h.ctx.Config.MailPort = 25

	body := strings.NewReader(`{}`)
	req := withAdminTestUser(httptest.NewRequest(http.MethodPost, "/api/admin/system/mail/test", body), ownerID)
	w := httptest.NewRecorder()
	h.handleTestMail().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	if drv.subject != "HitKeep delivery test" {
		t.Fatalf("expected test email subject, got %q", drv.subject)
	}
	for _, part := range []string{drv.textBody, drv.htmlBody} {
		if !strings.Contains(part, "An administrator sent this test") || !strings.Contains(part, " UTC") {
			t.Error("expected the delivery test to explain its origin and send time")
		}
		for _, forbidden := range []string{"/admin/", "/login", "token=", "password"} {
			if strings.Contains(strings.ToLower(part), forbidden) {
				t.Errorf("unexpected account action in delivery test: %s", forbidden)
			}
		}
	}
	if len(drv.recipients) != 1 || drv.recipients[0] != "owner@example.com" {
		t.Fatalf("expected default recipient owner@example.com, got %#v", drv.recipients)
	}
}

func TestHandleMailTestUsesRequestedRecipient(t *testing.T) {
	t.Parallel()
	h, store, _, ownerID, _, _ := setupSystemTestEnv(t)
	if err := store.UpsertUserPreferences(t.Context(), ownerID, api.UserPreferences{DefaultLocale: "de"}); err != nil {
		t.Fatal(err)
	}

	drv := &adminTestMailDriver{}
	h.ctx.Mailer = mailer.NewWithDriver(drv, h.ctx.Config)

	body := strings.NewReader(`{"email":"ops@example.com"}`)
	req := withAdminTestUser(httptest.NewRequest(http.MethodPost, "/api/admin/system/mail/test", body), ownerID)
	w := httptest.NewRecorder()
	h.handleTestMail().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	if len(drv.recipients) != 1 || drv.recipients[0] != "ops@example.com" {
		t.Fatalf("expected requested recipient ops@example.com, got %#v", drv.recipients)
	}
	if drv.subject != "HitKeep-Test zur E-Mail-Zustellung" {
		t.Fatal("expected the administrator's locale for a delivery test")
	}
}

func TestHandleMailTestRejectsInvalidRecipient(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	drv := &adminTestMailDriver{}
	h.ctx.Mailer = mailer.NewWithDriver(drv, h.ctx.Config)

	body := strings.NewReader(`{"email":"not-an-email"}`)
	req := withAdminTestUser(httptest.NewRequest(http.MethodPost, "/api/admin/system/mail/test", body), ownerID)
	w := httptest.NewRecorder()
	h.handleTestMail().ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
	}

	if len(drv.recipients) != 0 {
		t.Fatalf("expected no outbound email, got %#v", drv.recipients)
	}
}

// failMailDriver returns an error on Send to simulate a broken mail transport.
type failMailDriver struct{}

func (d *failMailDriver) Send(message mailer.Message) error {
	return errors.New("provider response password=super-secret token=top-secret https://mail.example.test/reject")
}
func (d *failMailDriver) Close() error { return nil }

func TestHandleMailTestFailure(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	h.ctx.Mailer = mailer.NewWithDriver(&failMailDriver{}, h.ctx.Config)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))

	body := strings.NewReader(`{}`)
	req := withAdminTestUser(httptest.NewRequest(http.MethodPost, "/api/admin/system/mail/test", body), ownerID)
	req = req.WithContext(shared.WithLogger(req.Context(), logger))
	w := httptest.NewRecorder()
	h.handleTestMail().ServeHTTP(w, req)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d: %s", w.Code, w.Body.String())
	}
	rawError := "provider response password=super-secret token=top-secret https://mail.example.test/reject"
	if strings.Contains(w.Body.String(), rawError) || strings.Contains(logs.String(), rawError) {
		t.Fatalf("raw mail error leaked into response or logs: body=%q logs=%q", w.Body.String(), logs.String())
	}
	if !strings.Contains(w.Body.String(), "mail transport failed") || !strings.Contains(logs.String(), "error_stage=transport") || !strings.Contains(logs.String(), "error_kind=transport") {
		t.Fatalf("expected safe mail diagnostics, body=%q logs=%q", w.Body.String(), logs.String())
	}
}

func TestSystemMailRedaction(t *testing.T) {
	t.Parallel()
	h, _, _, ownerID, _, _ := setupSystemTestEnv(t)

	h.ctx.Config.MailUsername = "admin@example.com"
	h.ctx.Config.MailPassword = "super-secret-password"
	h.ctx.Config.MailHost = "smtp.example.com"
	h.ctx.Config.MailPort = 587
	h.ctx.Mailer = mailer.NewWithDriver(&adminTestMailDriver{}, h.ctx.Config)

	req := withAdminTestUser(httptest.NewRequest(http.MethodGet, "/api/admin/system/mail", nil), ownerID)
	w := httptest.NewRecorder()
	h.handleGetMail().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	responseBody := w.Body.String()
	var status api.SystemMailStatus
	if err := json.UnmarshalRead(strings.NewReader(responseBody), &status); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !status.Configured {
		t.Fatal("expected mail configured")
	}
	if status.Host != "smtp.example.com" {
		t.Fatalf("expected host 'smtp.example.com', got %q", status.Host)
	}
	if !strings.Contains(status.Username, "****") {
		t.Fatalf("expected username to be redacted, got %q", status.Username)
	}
	if !status.PasswordSet {
		t.Fatal("expected password_set true")
	}
	if strings.Contains(responseBody, "super-secret-password") {
		t.Fatal("response should not leak the password")
	}
}

func testAdminLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
