package database

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/database/migrations"
)

func TestGoogleSearchConsoleConnectionRoundTripAndDisconnect(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newSharedTestFixtureStore(t)

	userID, teamID := createGoogleSearchConsoleTestTeam(t, store)

	expiresAt := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	input := GoogleSearchConsoleConnectionInput{
		TeamID:             teamID,
		ConnectedByUserID:  userID,
		GoogleAccountEmail: "owner@example.com",
		GoogleAccountID:    "google-account-1",
		AccessToken:        "access-token-value",
		RefreshToken:       "refresh-token-value",
		TokenType:          "Bearer",
		Scope:              "https://www.googleapis.com/auth/webmasters.readonly",
		TokenExpiry:        expiresAt,
		ConnectedAt:        expiresAt.Add(-time.Minute),
	}
	if err := store.UpsertGoogleSearchConsoleConnection(ctx, input); err != nil {
		t.Fatalf("upsert connection: %v", err)
	}

	conn := requireDatabaseGoogleSearchConsoleConnection(t, store, teamID)
	if conn.GoogleAccountEmail != "owner@example.com" {
		t.Fatalf("expected account email, got %q", conn.GoogleAccountEmail)
	}
	if conn.AccessToken != "access-token-value" || conn.RefreshToken != "refresh-token-value" {
		t.Fatalf("expected token material to round-trip for worker use")
	}
	if !conn.TokenExpiry.Equal(expiresAt) {
		t.Fatalf("expected token expiry %s, got %s", expiresAt, conn.TokenExpiry)
	}

	disconnectedAt := expiresAt.Add(time.Minute)
	if err := store.DisconnectGoogleSearchConsoleConnection(ctx, teamID, disconnectedAt); err != nil {
		t.Fatalf("disconnect connection: %v", err)
	}

	conn, err := store.GetGoogleSearchConsoleConnection(ctx, teamID)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	if conn == nil {
		t.Fatalf("expected disconnected metadata to remain")
	}
	if conn.Connected {
		t.Fatalf("expected connected=false after disconnect")
	}
	if conn.AccessToken != "" || conn.RefreshToken != "" {
		t.Fatalf("expected token material to be cleared on disconnect")
	}
	if conn.DisconnectedAt == nil || !conn.DisconnectedAt.Equal(disconnectedAt) {
		t.Fatalf("expected disconnected_at %s, got %v", disconnectedAt, conn.DisconnectedAt)
	}
}

func TestGetGoogleSearchConsoleConnectionMissing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newSharedTestFixtureStore(t)

	conn, err := store.GetGoogleSearchConsoleConnection(ctx, uuid.New())
	if err != nil {
		t.Fatalf("get missing connection: %v", err)
	}
	if conn != nil {
		t.Fatalf("expected nil connection, got %+v", conn)
	}
}

func TestGoogleSearchConsoleLegacyErrorsAreHiddenBeforePruning(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newSharedTestFixtureStore(t)

	userID, teamID := createGoogleSearchConsoleTestTeam(t, store)
	oldSite, err := store.CreateSite(ctx, userID, "old-gsc-error.example.com")
	if err != nil {
		t.Fatalf("create old error site: %v", err)
	}
	recentSite, err := store.CreateSite(ctx, userID, "recent-gsc-error.example.com")
	if err != nil {
		t.Fatalf("create recent error site: %v", err)
	}
	now := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)
	oldAttempt := now.AddDate(0, 0, -31)
	recentAttempt := now.AddDate(0, 0, -29)
	for _, input := range []struct {
		siteID  uuid.UUID
		message string
	}{
		{siteID: oldSite.ID, message: "old provider payload"},
		{siteID: recentSite.ID, message: "recent provider payload"},
	} {
		if err := store.AppendAuditEntry(ctx, AuditEntryParams{
			TeamID: teamID, Action: "google_search_console.sync_failed", TargetType: "site", TargetID: input.siteID.String(), Outcome: "failure",
			Details: `outcome=failed;stage=query;category=credentials_invalid;http_status=400;provider_reason="private-reason";error_message=` + strconv.Quote(input.message),
		}); err != nil {
			t.Fatalf("seed audit entry: %v", err)
		}
	}
	if _, err := store.DB().ExecContext(ctx, "UPDATE instance_audit_log SET created_at = ? WHERE target_id = ?", oldAttempt, oldSite.ID.String()); err != nil {
		t.Fatalf("age old audit entry: %v", err)
	}
	if _, err := store.DB().ExecContext(ctx, "UPDATE instance_audit_log SET created_at = ? WHERE target_id = ?", recentAttempt, recentSite.ID.String()); err != nil {
		t.Fatalf("age recent audit entry: %v", err)
	}

	want := "outcome=failed;stage=query;category=credentials_invalid;http_status=400"
	team, total, err := store.ListTeamAuditEntries(ctx, teamID, "google_search_console.sync_failed", 10, 0)
	if err != nil || total != 2 || len(team) != 2 || team[0].Details != want || team[1].Details != want {
		t.Fatalf("team audit: %+v, %v", team, err)
	}
	filter := InstanceAuditFilter{Action: "google_search_console.sync_failed"}
	instance, total, err := store.ListInstanceAuditEntries(ctx, filter)
	if err != nil || total != 2 || len(instance) != 2 || instance[0].Details != want || instance[1].Details != want {
		t.Fatalf("instance audit: %+v, %v", instance, err)
	}
	export, err := store.ExportInstanceAuditEntries(ctx, filter)
	if err != nil || len(export) != 2 || export[0].Details != want || export[1].Details != want {
		t.Fatalf("export: %+v, %v", export, err)
	}
	for _, query := range []string{"provider payload", "private-reason"} {
		filter.Query = query
		if _, total, err := store.ListInstanceAuditEntries(ctx, filter); err != nil || total != 0 {
			t.Fatalf("instance audit search: %d, %v", total, err)
		}
		if entries, err := store.ExportInstanceAuditEntries(ctx, filter); err != nil || len(entries) != 0 {
			t.Fatalf("export search: %+v, %v", entries, err)
		}
		if _, total, err := store.ListTeamAuditEntriesFiltered(ctx, teamID, TeamAuditFilter{Query: query}); err != nil || total != 0 {
			t.Fatalf("team audit search: %d, %v", total, err)
		}
	}

	pruned, err := store.PruneGoogleSearchConsoleErrorMessages(ctx, now.AddDate(0, 0, -30))
	if err != nil {
		t.Fatalf("prune retained errors: %v", err)
	}
	if pruned != 1 {
		t.Fatalf("expected one audit payload pruned, got %d", pruned)
	}
	var details string
	if err := store.DB().QueryRowContext(ctx, "SELECT details FROM instance_audit_log WHERE target_id = ?", oldSite.ID.String()).Scan(&details); err != nil || details != want {
		t.Fatalf("pruned legacy details: %q, %v", details, err)
	}
	if err := store.DB().QueryRowContext(ctx, "SELECT details FROM instance_audit_log WHERE target_id = ?", recentSite.ID.String()).Scan(&details); err != nil || !strings.Contains(details, "recent provider payload") {
		t.Fatalf("expected recent legacy details to remain until retention cutoff: %q, %v", details, err)
	}
}

func TestGoogleSearchConsoleMappingWithAuditRollsBackWhenAuditFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newSharedTestFixtureStore(t)

	userID, teamID := createGoogleSearchConsoleTestTeam(t, store)
	site, err := store.CreateSite(ctx, userID, "audit-rollback.example.com")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleConnection(ctx, GoogleSearchConsoleConnectionInput{TeamID: teamID}))
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleProperty(ctx, GoogleSearchConsolePropertyInput{
		TeamID: teamID, URI: "sc-domain:audit-rollback.example.com",
	}))
	err = store.UpsertGoogleSearchConsoleSiteMappingWithAudit(ctx, GoogleSearchConsoleSiteMappingInput{
		SiteID:      site.ID,
		TeamID:      teamID,
		PropertyURI: "sc-domain:audit-rollback.example.com",
		MappedBy:    userID,
		MappedAt:    time.Now().UTC(),
	}, AuditEntryParams{
		TeamID:      teamID,
		ActorID:     userID,
		TargetType:  "site",
		TargetID:    site.ID.String(),
		TargetLabel: site.Domain,
		Outcome:     "success",
		Details:     "old_property_uri=;new_property_uri=sc-domain:audit-rollback.example.com",
	})
	if err == nil {
		t.Fatalf("expected missing audit action to fail")
	}

	mapping, err := store.GetGoogleSearchConsoleSiteMapping(ctx, site.ID)
	if err != nil {
		t.Fatalf("get mapping: %v", err)
	}
	if mapping != nil {
		t.Fatalf("expected mapping rollback when audit append fails, got %+v", mapping)
	}
	entries, total, err := store.ListTeamAuditEntries(ctx, teamID, "", 5, 0)
	if err != nil {
		t.Fatalf("list audit entries: %v", err)
	}
	if total != 0 || len(entries) != 0 {
		t.Fatalf("expected no partial audit entry, got total=%d entries=%+v", total, entries)
	}
}

func TestGoogleSearchConsoleMappingOwnsProgressAndAudit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSharedTestFixtureStore(t)
	userID, teamID := createGoogleSearchConsoleTestTeam(t, store)
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleConnection(ctx, GoogleSearchConsoleConnectionInput{TeamID: teamID}))
	siteID := seedGoogleSearchConsoleCandidateSite(t, store, userID, teamID, "remap.example.com")
	audit := AuditEntryParams{TeamID: teamID, ActorID: userID, Action: "google_search_console.property_mapped"}
	badAudit := AuditEntryParams{TeamID: teamID}
	getMapping := func() *GoogleSearchConsoleSiteMapping {
		t.Helper()
		mapping, err := store.GetGoogleSearchConsoleSiteMapping(ctx, siteID)
		requireNoDatabaseGoogleSearchConsoleError(t, err)
		return mapping
	}
	original := getMapping()
	now := time.Now().UTC().Truncate(time.Second)
	save := func(property string, entry AuditEntryParams) error {
		return store.UpsertGoogleSearchConsoleSiteMappingWithAudit(ctx, GoogleSearchConsoleSiteMappingInput{
			SiteID: siteID, TeamID: teamID, MappedBy: userID, MappedAt: original.MappedAt, PropertyURI: property,
		}, entry)
	}
	checkProgress := func() {
		t.Helper()
		state, err := store.GetGoogleSearchConsoleSyncState(ctx, siteID)
		requireNoDatabaseGoogleSearchConsoleError(t, err)
		if state == nil || state.LastSuccessAt == nil || !state.LastSuccessAt.Equal(now) || state.TotalsBackfilledPropertyURI != original.PropertyURI || getMapping().Revision != original.Revision {
			t.Fatalf("lost progress or revision: %+v", state)
		}
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
		SiteID: siteID, TeamID: teamID, State: "succeeded", LastSuccessAt: &now, TotalsBackfilledPropertyURI: original.PropertyURI,
	}))
	if err := save("https://remap.example.com/", audit); !errors.Is(err, ErrGoogleSearchConsolePropertyUnavailable) {
		t.Fatalf("remap outside the current list: %v", err)
	}
	checkProgress()
	for _, uri := range []string{original.PropertyURI, "https://remap.example.com/"} {
		requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleProperty(ctx, GoogleSearchConsolePropertyInput{TeamID: teamID, URI: uri}))
	}
	requireNoDatabaseGoogleSearchConsoleError(t, save(" "+original.PropertyURI+" ", audit))
	checkProgress()
	if err := save("https://remap.example.com/", badAudit); err == nil {
		t.Fatal("remap committed without an audit")
	}
	if err := store.DeleteGoogleSearchConsoleSiteMappingWithAudit(ctx, siteID, badAudit); err == nil {
		t.Fatal("unmap committed without an audit")
	}
	checkProgress()
	for _, status := range []string{"succeeded", "needs_attention", "failed"} {
		// A replacement must never inherit range, error, manual priority or backoff.
		requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
			SiteID: siteID, TeamID: teamID, State: status, LastSuccessAt: &now, ImportedStartDate: &now, ImportedEndDate: &now,
			NextRetryAt: new(now.Add(time.Hour)), Manual: true, LastErrorCategory: "property_access_lost", TotalsBackfilledPropertyURI: original.PropertyURI,
		}))
		requireNoDatabaseGoogleSearchConsoleError(t, save("https://remap.example.com/", audit))
		candidates, err := store.ListGoogleSearchConsoleSyncCandidates(ctx, now, 1, 0)
		if err != nil || len(candidates) != 1 || candidates[0].SiteID != siteID || candidates[0].State != "idle" || candidates[0].Manual || candidates[0].LastSuccessAt != nil || candidates[0].NextRetryAt != nil {
			t.Fatalf("replacement after %s not due for initial sync: %+v, %v", status, candidates, err)
		}
		if state, err := store.GetGoogleSearchConsoleSyncState(ctx, siteID); err != nil || state != nil {
			t.Fatalf("inherited status after %s: %+v, %v", status, state, err)
		}
		requireNoDatabaseGoogleSearchConsoleError(t, save(original.PropertyURI, audit))
	}
	if getMapping().Revision == original.Revision {
		t.Fatal("reused original revision on A to B to A")
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
		SiteID: siteID, TeamID: teamID, State: "needs_attention", LastErrorCategory: "authorization_revoked",
	}))
	audit.Action = "google_search_console.property_unmapped"
	requireNoDatabaseGoogleSearchConsoleError(t, store.DeleteGoogleSearchConsoleSiteMappingWithAudit(ctx, siteID, audit))
	system, err := store.GetGoogleSearchConsoleSystemStatus(ctx)
	if err != nil || system.MappedSites != 0 || system.NeedsAttentionSyncs != 0 || getMapping() != nil {
		t.Fatalf("stale system status after unmap: %+v, %v", system, err)
	}
	audit.Action = "google_search_console.property_mapped"
	requireNoDatabaseGoogleSearchConsoleError(t, save(original.PropertyURI, audit))
	if state, err := store.GetGoogleSearchConsoleSyncState(ctx, siteID); err != nil || state != nil {
		t.Fatalf("inherited status after re-adding property: %+v, %v", state, err)
	}
	other := uuid.New()
	if err := store.UpsertGoogleSearchConsoleSiteMapping(ctx, GoogleSearchConsoleSiteMappingInput{SiteID: siteID, TeamID: other, PropertyURI: original.PropertyURI}); !errors.Is(err, ErrActiveTenantChanged) {
		t.Fatalf("foreign team remap: %v", err)
	}
	if err := store.DeleteGoogleSearchConsoleSiteMappingWithAudit(ctx, siteID, AuditEntryParams{TeamID: other, Action: "google_search_console.property_unmapped"}); !errors.Is(err, ErrActiveTenantChanged) {
		t.Fatalf("foreign team unmap: %v", err)
	}
}

func TestGoogleSearchConsoleReconnectResumesAuthorizationOnlyAfterCommit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSharedTestFixtureStore(t)
	userID, teamID := createGoogleSearchConsoleTestTeam(t, store)
	conn := GoogleSearchConsoleConnectionInput{TeamID: teamID, ConnectedAt: time.Now().UTC()}
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleConnection(ctx, conn))
	siteID := seedGoogleSearchConsoleCandidateSite(t, store, userID, teamID, "reconnect.example.com")
	mapping, err := store.GetGoogleSearchConsoleSiteMapping(ctx, siteID)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleProperty(ctx, GoogleSearchConsolePropertyInput{TeamID: teamID, URI: mapping.PropertyURI}))
	revision := requireDatabaseGoogleSearchConsoleConnection(t, store, teamID).PropertyRevision
	last := time.Now().UTC().Truncate(time.Second)
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
		SiteID: siteID, TeamID: teamID, State: "needs_attention", LastSuccessAt: &last, LastErrorCategory: "authorization_revoked",
	}))
	if err := store.UpsertGoogleSearchConsoleConnectionWithAudit(ctx, conn, AuditEntryParams{TeamID: teamID}); err == nil {
		t.Fatal("reconnected without audit")
	}
	if property, err := store.GetGoogleSearchConsoleProperty(ctx, teamID, mapping.PropertyURI); err != nil || property == nil || requireDatabaseGoogleSearchConsoleConnection(t, store, teamID).PropertyRevision != revision {
		t.Fatalf("failed reconnect invalidated property list: %v", err)
	}
	if state, err := store.GetGoogleSearchConsoleSyncState(ctx, siteID); err != nil || state == nil || state.State != "needs_attention" {
		t.Fatalf("failed reconnect changed status: %+v, %v", state, err)
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleConnectionWithAudit(ctx, conn, AuditEntryParams{TeamID: teamID, Action: "google_search_console.connected"}))
	if property, err := store.GetGoogleSearchConsoleProperty(ctx, teamID, mapping.PropertyURI); err != nil || property != nil || requireDatabaseGoogleSearchConsoleConnection(t, store, teamID).PropertyRevision == revision {
		t.Fatalf("same-timestamp regrant retained property list: %v", err)
	}
	state, err := store.GetGoogleSearchConsoleSyncState(ctx, siteID)
	if err != nil || state == nil || state.State != "pending" || state.LastErrorCategory != "" || state.LastSuccessAt == nil || !state.LastSuccessAt.Equal(last) {
		t.Fatalf("reconnect did not preserve prior coverage and resume sync: %+v, %v", state, err)
	}
	if err := store.WithGoogleSearchConsoleMapping(ctx, *mapping, func() error { return nil }); !errors.Is(err, ErrGoogleSearchConsoleMappingChanged) {
		t.Fatalf("previous grant still authorized: %v", err)
	}
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
		SiteID: siteID, TeamID: teamID, State: "needs_attention", LastErrorCategory: "invalid_report_request",
	}))
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleConnection(ctx, conn))
	if due, err := store.ListGoogleSearchConsoleSyncCandidates(ctx, last, 10, 0); err != nil || len(due) != 0 {
		t.Fatalf("reconnect retried invalid report: %+v, %v", due, err)
	}
}

func TestGoogleSearchConsoleRestoredPropertyResumesOnlyItsMapping(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSharedTestFixtureStore(t)
	userID, teamID := createGoogleSearchConsoleTestTeam(t, store)
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleConnection(ctx, GoogleSearchConsoleConnectionInput{TeamID: teamID}))
	restored := seedGoogleSearchConsoleCandidateSite(t, store, userID, teamID, "restored.example.com")
	missing := seedGoogleSearchConsoleCandidateSite(t, store, userID, teamID, "missing.example.com")
	last := time.Now().UTC().Truncate(time.Second)
	for _, siteID := range []uuid.UUID{restored, missing} {
		requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
			SiteID: siteID, TeamID: teamID, State: "needs_attention", LastSuccessAt: &last, LastErrorCategory: "property_access_lost",
		}))
	}
	for _, permission := range []string{"siteUnverifiedUser", "siteOwner"} {
		want := "needs_attention"
		if permission == "siteOwner" {
			want = "pending"
		}
		revision := requireDatabaseGoogleSearchConsoleConnection(t, store, teamID).PropertyRevision
		requireNoDatabaseGoogleSearchConsoleError(t, store.ReplaceGoogleSearchConsolePropertiesWithAudit(ctx, revision,
			[]GoogleSearchConsolePropertyInput{{TeamID: teamID, URI: "sc-domain:restored.example.com", PermissionLevel: permission}},
			AuditEntryParams{TeamID: teamID, ActorID: userID, Action: "google_search_console.properties_refreshed"}))
		for id, expected := range map[uuid.UUID]string{restored: want, missing: "needs_attention"} {
			state, err := store.GetGoogleSearchConsoleSyncState(ctx, id)
			if err != nil || state == nil || state.State != expected || state.LastSuccessAt == nil || !state.LastSuccessAt.Equal(last) {
				t.Fatalf("permission %q: got %+v, %v, want %s with prior coverage", permission, state, err, expected)
			}
		}
	}
}

func TestGoogleSearchConsolePropertyReplacementIsAtomic(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSharedTestFixtureStore(t)
	userID, teamID := createGoogleSearchConsoleTestTeam(t, store)
	_, other := createGoogleSearchConsoleNamedTeam(t, store, "other@example.test", "Other Search Console team")
	const uri = "sc-domain:example.test"
	for _, id := range []uuid.UUID{teamID, other} {
		requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleConnection(ctx, GoogleSearchConsoleConnectionInput{TeamID: id}))
		requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleProperty(ctx, GoogleSearchConsolePropertyInput{TeamID: id, URI: uri, PermissionLevel: "siteOwner"}))
	}
	checkPermission := func(id uuid.UUID, want string) {
		t.Helper()
		got, err := store.GetGoogleSearchConsoleProperty(ctx, id, uri)
		if err != nil || got == nil || got.PermissionLevel != want {
			t.Fatalf("expected permission %q for %v, got %+v, %v", want, id, got, err)
		}
	}
	revision := requireDatabaseGoogleSearchConsoleConnection(t, store, teamID).PropertyRevision
	replace := func(inputs []GoogleSearchConsolePropertyInput, action string) error {
		release := store.SerializeGoogleSearchConsoleConnection()
		defer release()
		return store.ReplaceGoogleSearchConsolePropertiesWithAudit(ctx, revision, inputs, AuditEntryParams{TeamID: teamID, ActorID: userID, Action: action})
	}
	const action = "google_search_console.properties_refreshed"
	current := GoogleSearchConsolePropertyInput{TeamID: teamID, URI: uri, PermissionLevel: "siteRestrictedUser"}
	if err := replace([]GoogleSearchConsolePropertyInput{current, {TeamID: other, URI: uri}}, action); !errors.Is(err, ErrActiveTenantChanged) {
		t.Fatalf("accepted mixed teams: %v", err)
	}
	if err := replace([]GoogleSearchConsolePropertyInput{current}, ""); err == nil {
		t.Fatal("replaced properties without a success audit")
	}
	checkPermission(teamID, "siteOwner")
	requireNoDatabaseGoogleSearchConsoleError(t, replace([]GoogleSearchConsolePropertyInput{current}, action))
	if err := replace(nil, action); !errors.Is(err, ErrGoogleSearchConsolePropertiesChanged) {
		t.Fatalf("late list from the same grant overwrote the current list: %v", err)
	}
	checkPermission(teamID, "siteRestrictedUser")
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleConnection(ctx, GoogleSearchConsoleConnectionInput{TeamID: teamID}))
	checkPermission(other, "siteOwner")
}

func TestGoogleSearchConsoleUpgradePrunesStalePropertyBatches(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSharedTestFixtureStore(t)
	_, teamID := createGoogleSearchConsoleTestTeam(t, store)
	_, other := createGoogleSearchConsoleNamedTeam(t, store, "other@example.test", "Other Search Console team")
	connected := time.Now().UTC().Truncate(time.Second)
	for _, id := range []uuid.UUID{teamID, other} {
		requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleConnection(ctx, GoogleSearchConsoleConnectionInput{TeamID: id, ConnectedAt: connected}))
	}
	for _, property := range []GoogleSearchConsolePropertyInput{
		{TeamID: other, URI: "old grant", SeenAt: connected.Add(-time.Minute)},
		{TeamID: teamID, URI: "old list", SeenAt: connected},
		{TeamID: teamID, URI: "current", SeenAt: connected.Add(time.Minute)},
	} {
		requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleProperty(ctx, property))
	}
	migration, err := migrations.Fs.ReadFile("2026_12_13_070000_bind_search_console_properties_to_grant.sql")
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	_, err = store.DB().ExecContext(ctx, string(migration))
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	var count int
	var uri string
	err = store.DB().QueryRowContext(ctx, "SELECT count(*), min(property_uri) FROM google_search_console_properties WHERE team_id IN (?, ?)", teamID, other).Scan(&count, &uri)
	if err != nil || count != 1 || uri != "current" {
		t.Fatalf("upgraded properties: count=%d uri=%q err=%v", count, uri, err)
	}
}

func TestGoogleSearchConsoleUpgradeKeepsWebRetrySeparateFromAI(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSharedTestFixtureStore(t)
	userID, teamID := createGoogleSearchConsoleTestTeam(t, store)
	siteID := seedGoogleSearchConsoleCandidateSite(t, store, userID, teamID, "scope-upgrade.example.com")
	retry := time.Now().UTC().Add(time.Hour).Truncate(time.Second)
	// Recreate the pre-upgrade row with no scope column.
	_, err := store.DB().ExecContext(ctx, `CREATE OR REPLACE TABLE google_search_console_sync_state AS
		SELECT * EXCLUDE (scope) FROM google_search_console_sync_state`)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	_, err = store.DB().ExecContext(ctx, `INSERT INTO google_search_console_sync_state
		(site_id, team_id, state, manual, last_error_category, updated_at, next_retry_at, totals_backfilled_property_uri)
		VALUES (?, ?, 'failed', false, 'quota_limited', now(), ?, 'sc-domain:scope-upgrade.example.com')`, siteID, teamID, retry)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	migration, err := migrations.Fs.ReadFile("2026_12_17_030000_scope_search_console_sync_state.sql")
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	_, err = store.DB().ExecContext(ctx, string(migration))
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	requireNoDatabaseGoogleSearchConsoleError(t, store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
		SiteID: siteID, TeamID: teamID, Scope: SearchConsoleScopeGenerativeAI, State: "pending",
	}))
	web, err := store.GetGoogleSearchConsoleSyncState(ctx, siteID)
	if err != nil || web == nil || web.State != "failed" || web.NextRetryAt == nil || !web.NextRetryAt.Equal(retry) || web.TotalsBackfilledPropertyURI != "sc-domain:scope-upgrade.example.com" {
		t.Fatalf("lost legacy Web state: %+v, %v", web, err)
	}
}

func TestGoogleSearchConsoleUpgradeDropsInconsistentLegacyProgress(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := newSharedTestFixtureStore(t)
	userID, teamID := createGoogleSearchConsoleTestTeam(t, store)
	siteID := seedGoogleSearchConsoleCandidateSite(t, store, userID, teamID, "upgrade.example.com")
	migration, err := migrations.Fs.ReadFile("2026_12_13_000000_bind_search_console_sync_to_mapping.sql")
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	for _, tc := range []struct {
		teamID   uuid.UUID
		property string
		success  time.Time
		keep     bool
	}{
		{teamID, "sc-domain:other.example.com", time.Now(), false},
		{teamID, "", time.Now().Add(-time.Hour), false},
		{uuid.New(), "", time.Now(), false},
		{teamID, "sc-domain:upgrade.example.com", time.Now(), true},
	} {
		_, err := store.DB().ExecContext(ctx, `INSERT OR REPLACE INTO google_search_console_sync_state
			(site_id, team_id, state, totals_backfilled_property_uri, last_success_at) VALUES (?, ?, 'succeeded', ?, ?)`, siteID, tc.teamID, tc.property, tc.success)
		requireNoDatabaseGoogleSearchConsoleError(t, err)
		_, err = store.DB().ExecContext(ctx, string(migration))
		requireNoDatabaseGoogleSearchConsoleError(t, err)
		var exists bool
		err = store.DB().QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM google_search_console_sync_state WHERE site_id = ?)", siteID).Scan(&exists)
		if err != nil || exists != tc.keep {
			t.Fatalf("legacy progress %+v: exists=%v, err=%v", tc, exists, err)
		}
	}
}

func TestListGoogleSearchConsoleSyncCandidatesSelectsDueConnectedMappings(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newSharedTestFixtureStore(t)

	now := time.Date(2026, 6, 5, 12, 0, 0, 0, time.UTC)
	connectedUserID, connectedTeamID := createGoogleSearchConsoleNamedTeam(t, store, "gsc-connected@test.dev", "Connected GSC Team")
	disconnectedUserID, disconnectedTeamID := createGoogleSearchConsoleNamedTeam(t, store, "gsc-disconnected@test.dev", "Disconnected GSC Team")
	if err := store.UpsertGoogleSearchConsoleConnection(ctx, GoogleSearchConsoleConnectionInput{
		TeamID:       connectedTeamID,
		AccessToken:  "access-token",
		RefreshToken: "refresh-token",
		TokenType:    "Bearer",
		TokenExpiry:  now.Add(time.Hour),
		ConnectedAt:  now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("seed connected connection: %v", err)
	}
	if err := store.UpsertGoogleSearchConsoleConnection(ctx, GoogleSearchConsoleConnectionInput{
		TeamID:       disconnectedTeamID,
		AccessToken:  "access-token",
		RefreshToken: "refresh-token",
		TokenType:    "Bearer",
		TokenExpiry:  now.Add(time.Hour),
		ConnectedAt:  now.Add(-time.Hour),
	}); err != nil {
		t.Fatalf("seed disconnected connection: %v", err)
	}
	if err := store.DisconnectGoogleSearchConsoleConnection(ctx, disconnectedTeamID, now); err != nil {
		t.Fatalf("disconnect connection: %v", err)
	}

	pendingSite := seedGoogleSearchConsoleCandidateSite(t, store, connectedUserID, connectedTeamID, "pending-candidate.example.com")
	overdueSite := seedGoogleSearchConsoleCandidateSite(t, store, connectedUserID, connectedTeamID, "overdue-candidate.example.com")
	futureRetrySite := seedGoogleSearchConsoleCandidateSite(t, store, connectedUserID, connectedTeamID, "future-retry-candidate.example.com")
	attentionSite := seedGoogleSearchConsoleCandidateSite(t, store, connectedUserID, connectedTeamID, "attention-candidate.example.com")
	disconnectedSite := seedGoogleSearchConsoleCandidateSite(t, store, disconnectedUserID, disconnectedTeamID, "disconnected-candidate.example.com")

	lastSuccess := now.Add(-25 * time.Hour)
	if err := store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
		SiteID:        pendingSite,
		TeamID:        connectedTeamID,
		State:         "pending",
		LastAttemptAt: new(now.Add(-time.Hour)),
		Manual:        true,
	}); err != nil {
		t.Fatalf("seed pending sync state: %v", err)
	}
	if err := store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
		SiteID:        overdueSite,
		TeamID:        connectedTeamID,
		State:         "succeeded",
		LastSuccessAt: &lastSuccess,
	}); err != nil {
		t.Fatalf("seed overdue sync state: %v", err)
	}
	if err := store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
		SiteID:            futureRetrySite,
		TeamID:            connectedTeamID,
		State:             "failed",
		LastErrorCategory: "quota_limited",
		NextRetryAt:       new(now.Add(time.Hour)),
	}); err != nil {
		t.Fatalf("seed future retry sync state: %v", err)
	}
	if err := store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
		SiteID:            attentionSite,
		TeamID:            connectedTeamID,
		State:             "needs_attention",
		LastErrorCategory: "authorization_revoked",
	}); err != nil {
		t.Fatalf("seed attention sync state: %v", err)
	}
	if err := store.UpsertGoogleSearchConsoleSyncState(ctx, GoogleSearchConsoleSyncStateInput{
		SiteID: disconnectedSite,
		TeamID: disconnectedTeamID,
		State:  "pending",
		Manual: true,
	}); err != nil {
		t.Fatalf("seed disconnected sync state: %v", err)
	}

	candidates, err := store.ListGoogleSearchConsoleSyncCandidates(ctx, now, 10, 0)
	if err != nil {
		t.Fatalf("list sync candidates: %v", err)
	}
	if len(candidates) != 3 {
		t.Fatalf("expected manual Web, first AI and overdue Web, got %+v", candidates)
	}
	if candidates[0].SiteID != pendingSite || !candidates[0].Manual {
		t.Fatalf("expected manual pending candidate first, got %+v", candidates[0])
	}
	if candidates[1].SiteID != overdueSite || candidates[1].Scope != SearchConsoleScopeGenerativeAI || candidates[1].Manual {
		t.Fatalf("expected first AI import on the verified site, got %+v", candidates[1])
	}
	if candidates[2].SiteID != overdueSite || candidates[2].Scope != SearchConsoleScopeOverall || candidates[2].Manual {
		t.Fatalf("expected overdue Web import, got %+v", candidates[2])
	}
}

func TestGoogleSearchConsoleSyncStateKeepsBackfilledPropertyAcrossUpserts(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newSharedTestFixtureStore(t)
	userID, teamID := createGoogleSearchConsoleTestTeam(t, store)
	siteID := seedGoogleSearchConsoleCandidateSite(t, store, userID, teamID, "backfilled.example.com")

	upsert := func(input GoogleSearchConsoleSyncStateInput) *GoogleSearchConsoleSyncState {
		t.Helper()
		input.SiteID, input.TeamID = siteID, teamID
		if err := store.UpsertGoogleSearchConsoleSyncState(ctx, input); err != nil {
			t.Fatalf("upsert sync state: %v", err)
		}
		state, err := store.GetGoogleSearchConsoleSyncState(ctx, siteID)
		if err != nil || state == nil {
			t.Fatalf("get sync state: state=%+v err=%v", state, err)
		}
		return state
	}

	if state := upsert(GoogleSearchConsoleSyncStateInput{State: "pending"}); state.TotalsBackfilledPropertyURI != "" {
		t.Fatalf("expected no backfilled property on a new row, got %q", state.TotalsBackfilledPropertyURI)
	}
	upsert(GoogleSearchConsoleSyncStateInput{State: "succeeded", TotalsBackfilledPropertyURI: "sc-domain:example.com"})
	// Failure and manual-request writes rebuild the row without the field.
	if state := upsert(GoogleSearchConsoleSyncStateInput{State: "failed", Manual: true}); state.TotalsBackfilledPropertyURI != "sc-domain:example.com" {
		t.Fatalf("expected a later upsert to keep the backfilled property, got %q", state.TotalsBackfilledPropertyURI)
	}
	if state := upsert(GoogleSearchConsoleSyncStateInput{State: "succeeded", TotalsBackfilledPropertyURI: "sc-domain:other.example"}); state.TotalsBackfilledPropertyURI != "sc-domain:other.example" {
		t.Fatalf("expected a new backfill to replace the property, got %q", state.TotalsBackfilledPropertyURI)
	}
}

func createGoogleSearchConsoleTestTeam(t *testing.T, store *Store) (uuid.UUID, uuid.UUID) {
	t.Helper()
	return createGoogleSearchConsoleTestTeamWithEmail(t, store, "gsc-owner@test.dev")
}

func createGoogleSearchConsoleTestTeamWithEmail(t *testing.T, store *Store, email string) (uuid.UUID, uuid.UUID) {
	t.Helper()
	userID, err := store.CreateUser(context.Background(), email, "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	teamID, err := store.GetActiveTenantID(context.Background(), userID)
	if err != nil {
		t.Fatalf("active team: %v", err)
	}
	return userID, teamID
}

func createGoogleSearchConsoleNamedTeam(t *testing.T, store *Store, email, name string) (uuid.UUID, uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	userID, err := store.CreateUser(ctx, email, "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	team, err := store.CreateTenant(ctx, userID, name, "")
	if err != nil {
		t.Fatalf("create tenant: %v", err)
	}
	return userID, team.ID
}

func seedGoogleSearchConsoleCandidateSite(t *testing.T, store *Store, userID, teamID uuid.UUID, domain string) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	if err := store.SetActiveTenantID(ctx, userID, teamID); err != nil {
		t.Fatalf("set active tenant: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, domain)
	if err != nil {
		t.Fatalf("create candidate site: %v", err)
	}
	if err := store.UpsertGoogleSearchConsoleSiteMapping(ctx, GoogleSearchConsoleSiteMappingInput{
		SiteID:      site.ID,
		TeamID:      teamID,
		PropertyURI: "sc-domain:" + domain,
		MappedBy:    userID,
		MappedAt:    time.Now().UTC(),
	}); err != nil {
		t.Fatalf("seed candidate mapping: %v", err)
	}
	return site.ID
}

func requireDatabaseGoogleSearchConsoleConnection(t *testing.T, store *Store, teamID uuid.UUID) *GoogleSearchConsoleConnection {
	t.Helper()
	conn, err := store.GetGoogleSearchConsoleConnection(context.Background(), teamID)
	requireNoDatabaseGoogleSearchConsoleError(t, err)
	if conn == nil {
		t.Fatalf("expected connection")
	}
	if !conn.Connected {
		t.Fatalf("expected connected=true")
	}
	return conn
}

func requireNoDatabaseGoogleSearchConsoleError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatalf("unexpected Google Search Console store error: %v", err)
	}
}
