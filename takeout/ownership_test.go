package takeout

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/database"
)

func requireRejectedAccountTakeout(t *testing.T, service *TakeoutService, plan *takeoutPlan, want error) {
	t.Helper()
	file, err := service.exportData(t.Context(), plan, "json")
	if file != "" || !errors.Is(err, want) {
		t.Fatalf("stale account export returned %q, %v, want %v", file, err, want)
	}
	if entries, err := os.ReadDir(service.path); err != nil || len(entries) != 0 {
		t.Fatalf("rejected export left files: %v, %v", entries, err)
	}
}

func TestAccountTakeoutTransferBeforeRoutingAndAfterSelection(t *testing.T) {
	ctx, control, _, owner, site := setupTakeoutFixture(t)
	root := t.TempDir()
	manager := database.NewTenantStoreManager(control, root)
	t.Cleanup(func() { _ = manager.Close() })
	service := NewTakeoutServiceWithTenantStores(control, manager, filepath.Join(root, "exports"))
	home, err := control.GetSiteTenantID(ctx, site)
	requireTakeoutSuccess(t, err)
	admin, err := control.CreateUser(ctx, "source-admin@example.test", "hash")
	requireTakeoutSuccess(t, err)
	requireTakeoutSuccess(t, control.AddTeamMember(ctx, home, admin, database.TenantRoleAdmin, owner))
	stays, err := control.CreateSite(ctx, owner, "stays.example.test")
	requireTakeoutSuccess(t, err)
	createTakeoutHit(t, control, stays.ID, "/stays")
	other, err := control.CreateTenant(ctx, owner, "Destination", "")
	requireTakeoutSuccess(t, err)

	// The owner retains access in both teams. Only the owning team changes
	// between these two reads of the unmapped site.
	ownerPlan, err := service.prepareTakeout(ctx, owner, uuid.Nil)
	requireTakeoutSuccess(t, err)
	if ownerPlan.sites[site].TeamID != home || ownerPlan.sites[site].Revision != uuid.Nil {
		t.Fatal("missing unmapped site in original selection")
	}

	// A second request relies solely on the original team's admin role.
	// Transfer between its control read and routing also removes its mapping.
	m := mapTakeoutSite(t, control, site, "sc-domain:takeout.test")
	selected, err := control.TakeoutSites(ctx, admin, uuid.Nil)
	requireTakeoutSuccess(t, err)
	if selected[site].TeamID != home || selected[site].Revision != m.Revision {
		t.Fatal("missing authorized mapping before transfer")
	}
	audit := func(team uuid.UUID, action string) database.AuditEntryParams {
		return database.AuditEntryParams{
			TeamID: team, ActorID: owner, Action: action, Outcome: "success",
			TargetType: "site", TargetID: site.String(),
		}
	}
	requireTakeoutSuccess(t, manager.TransferSite(ctx, site, other.ID,
		audit(home, "site.transferred_out"), audit(other.ID, "site.transferred_in"),
		audit(home, "google_search_console.property_unmapped")))
	destination, err := manager.ForTenant(ctx, other.ID)
	requireTakeoutSuccess(t, err)
	createTakeoutHit(t, destination, site, "/destination-only")

	rejectRoute := func(user uuid.UUID, snapshot map[uuid.UUID]database.TakeoutSite) {
		t.Helper()
		if sources, err := service.takeoutSourcesForSites(ctx, user, snapshot); sources != nil || !errors.Is(err, errTakeoutAccessChanged) {
			t.Fatalf("routed stale selection for %s: %v, %v", user, sources, err)
		}
	}
	rejectRoute(admin, selected)
	rejectRoute(owner, ownerPlan.sites)
	requireRejectedAccountTakeout(t, service, ownerPlan, errTakeoutAccessChanged)

	for _, user := range []uuid.UUID{admin, owner} {
		file, err := service.ExportUserData(ctx, user, "csv")
		requireTakeoutSuccess(t, err)
		paths := readTakeoutHitPaths(t, file)
		service.CleanupExportFile(file)
		if !paths["/stays"] || paths["/destination-only"] != (user == owner) || paths["/utm"] != (user == owner) {
			t.Fatalf("wrong sites in fresh export for %s: %v", user, paths)
		}
	}
}

func TestAccountTakeoutRechecksUnmappedSites(t *testing.T) {
	ctx, control, service, owner, site := setupTakeoutFixture(t)
	viewer, err := control.CreateUser(ctx, "site-viewer@example.test", "hash")
	requireTakeoutSuccess(t, err)
	requireTakeoutSuccess(t, control.AddSiteMember(ctx, site, viewer, auth.SiteViewer, owner))

	selectSite := func() *takeoutPlan {
		t.Helper()
		plan, err := service.prepareTakeout(ctx, viewer, uuid.Nil)
		requireTakeoutSuccess(t, err)
		if plan.sites[site].SiteID != site || plan.sites[site].Revision != uuid.Nil {
			t.Fatal("expected a native-only site")
		}
		return plan
	}
	plan := selectSite()
	// Gaining another site cannot extend the original export.
	extra, err := control.CreateSite(ctx, owner, "another.example.test")
	requireTakeoutSuccess(t, err)
	createTakeoutHit(t, control, extra.ID, "/another")
	requireTakeoutSuccess(t, control.AddSiteMember(ctx, extra.ID, viewer, auth.SiteViewer, owner))
	file, err := service.exportData(ctx, plan, "csv")
	requireTakeoutSuccess(t, err)
	paths := readTakeoutHitPaths(t, file)
	service.CleanupExportFile(file)
	if !paths["/utm"] || paths["/another"] {
		t.Fatalf("unexpected original selection: %v", paths)
	}

	// Keep access to the second site while the first loses authorization.
	plan = selectSite()
	requireTakeoutSuccess(t, control.RemoveSiteMember(ctx, site, viewer, owner))
	requireRejectedAccountTakeout(t, service, plan, errTakeoutAccessChanged)
	requireTakeoutSuccess(t, control.AddSiteMember(ctx, site, viewer, auth.SiteViewer, owner))
	mapTakeoutSite(t, control, extra.ID, "sc-domain:another.example.test")
	plan = selectSite()
	requireTakeoutSuccess(t, control.DeleteSite(ctx, site))
	requireRejectedAccountTakeout(t, service, plan, errTakeoutAccessChanged)
}

func TestAccountTakeoutRechecksAccountWithoutSites(t *testing.T) {
	ctx, control, service, _, _ := setupTakeoutFixture(t)
	user, err := control.CreateUser(ctx, "no-sites@example.test", "hash")
	requireTakeoutSuccess(t, err)
	plan, err := service.prepareTakeout(ctx, user, uuid.Nil)
	requireTakeoutSuccess(t, err)
	if len(plan.sites) != 0 {
		t.Fatal("ordinary membership alone granted site access")
	}
	requireTakeoutSuccess(t, control.Exec(ctx, `
		INSERT INTO account_deletion_intents
			(attempt_id, user_id, consequence_hash, choices, consequences, cloud, phase, expires_at)
		VALUES ('takeout', ?, 'fixture', '{}', '{}', false, 'removing', now() + INTERVAL '1 minute')
	`, user))
	requireRejectedAccountTakeout(t, service, plan, database.ErrAccountDeletionBlocked)
}
