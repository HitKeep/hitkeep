package worker

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
)

func TestRetentionQueueRechecksOwnerAndPolicy(t *testing.T) {
	ctx := t.Context()
	control := newTestStore(t)
	id := seedSite(t, ctx, control, 7)
	w := NewRetentionWorker(newTestTenantMgr(t, control), t.TempDir(), 365, nil)
	owner, err := control.GetSiteTenantID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	queue, err := w.loadRetentionSites(ctx, owner)
	if err != nil || len(queue) != 1 || queue[0].TenantID != owner {
		t.Fatalf("queue=%+v err=%v", queue, err)
	}
	site, err := control.GetSiteByID(ctx, id)
	if err != nil || site == nil {
		t.Fatalf("site=%+v err=%v", site, err)
	}
	if err := control.UpdateSiteRetention(ctx, id, site.UserID, 90, false); err != nil {
		t.Fatal(err)
	}
	// The staged day is valid under the live policy. The older GA4 row
	// must still expire, proving we used the current limit.
	now := time.Now().UTC().Truncate(24 * time.Hour)
	day := now.AddDate(0, 0, -30)
	key := database.SearchConsoleV2Key{
		SiteID: id, PropertyURI: "sc-domain:example.org", Revision: uuid.New(),
		Scope: database.SearchConsoleScopeOverall,
	}
	stageRetentionCell(t, ctx, control, key, day)
	for _, date := range []time.Time{day, now.AddDate(0, 0, -120)} {
		if err := control.Exec(ctx, "INSERT INTO imported_ga4_views_daily VALUES (?, uuid(), ?, 1)", id, date); err != nil {
			t.Fatal(err)
		}
	}

	process := func() {
		t.Helper()
		if err := w.processRetentionSite(ctx, queue[0], owner); err != nil {
			t.Fatal(err)
		}
		if run, cells, err := control.PendingSearchConsoleV2Import(ctx, key); err != nil || run == nil || len(cells) != 1 {
			t.Fatalf("lost staged import: %+v %+v %v", run, cells, err)
		}
		var remaining time.Time
		if err := control.DB().QueryRowContext(ctx, "SELECT min(date) FROM imported_ga4_views_daily WHERE site_id = ?", id).Scan(&remaining); err != nil || !remaining.Equal(day) {
			t.Fatalf("oldest retained day=%v err=%v", remaining, err)
		}
		if files, err := findParquetFiles(w.path); err != nil || len(files) != 1 {
			t.Fatalf("archives=%v err=%v", files, err)
		}
	}
	process()
	if err := control.SetSiteRetentionDaysSystem(ctx, id, 0, true); err != nil {
		t.Fatal(err)
	}
	process()
	other, err := control.CreateTenant(ctx, site.UserID, "Other", "")
	if err != nil {
		t.Fatal(err)
	}
	// Change the authoritative mapping without invalidating the ingest cache.
	if err := control.Exec(ctx, "UPDATE site_tenants SET tenant_id = ? WHERE site_id = ?", other.ID, id); err != nil {
		t.Fatal(err)
	}
	if err := control.SetSiteRetentionDaysSystem(ctx, id, 7, true); err != nil {
		t.Fatal(err)
	}
	process()
	if err := control.Exec(ctx, "DELETE FROM site_tenants WHERE site_id = ?", id); err != nil {
		t.Fatal(err)
	}
	process()
}

func TestRetentionChangedDuringArchiveRollsBack(t *testing.T) {
	for _, tc := range []struct {
		name    string
		export  bool
		newDays int
		move    bool
	}{
		{"extension during COPY", true, 90, false},
		{"unlimited during COPY", true, 0, false},
		{"pending only", false, 90, false},
		{"different owner with same period", true, 7, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			control := newTestStore(t)
			id := seedSite(t, ctx, control, 7)
			owner, err := control.GetSiteTenantID(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			site := retentionSite{ID: id, TenantID: owner}
			other := uuid.New()
			if tc.move {
				if err := control.Exec(ctx, "INSERT INTO tenants (id, name) VALUES (?, 'Other')", other); err != nil {
					t.Fatal(err)
				}
			}
			w := NewRetentionWorker(newTestTenantMgr(t, control), t.TempDir(), 365, nil)
			now := time.Now().UTC().Truncate(24 * time.Hour)
			cutoff := database.RetentionCutoff(now, 7)
			day := now.AddDate(0, 0, -30)
			key := database.SearchConsoleV2Key{
				SiteID: id, PropertyURI: "sc-domain:example.org", Revision: uuid.New(),
				Scope: database.SearchConsoleScopeOverall,
			}
			stageRetentionCell(t, ctx, control, key, day)
			if tc.export {
				if err := control.Exec(ctx, "INSERT INTO imported_ga4_views_daily VALUES (?, uuid(), ?, 1)", id, day); err != nil {
					t.Fatal(err)
				}
			}
			archive := filepath.Join(w.path, "late.parquet")
			err = control.WithPageVisibleTimeRetention(func() error {
				return w.archiveRetentionSnapshot(ctx, control.DB(), id, cutoff, archive, func(tx *sql.Tx) error {
					// Force the last possible policy change. The transaction
					// itself still sees seven days and its tentative deletes.
					if tc.move {
						// Inject a control-only owner change. A normal transfer
						// is already excluded by the visible-time lock.
						if err := control.UpdateSiteTenant(ctx, id, other); err != nil {
							return err
						}
					} else if err := control.SetSiteRetentionDaysSystem(ctx, id, tc.newDays, true); err != nil {
						return err
					}
					// A transfer can hold lifecycleMu while waiting for this
					// tenant. Finalization must never wait for it in return.
					release := control.SerializeGoogleSearchConsoleConnection()
					defer release()
					done := make(chan error, 1)
					go func() { done <- w.finalizeRetention(ctx, site, 7, cutoff, tx) }()
					select {
					case err := <-done:
						return err
					case <-time.After(5 * time.Second):
						return errors.New("retention blocked on lifecycle lock")
					}
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			if files, err := findParquetFiles(w.path); err != nil || (len(files) == 1) != tc.export {
				t.Fatalf("archives=%v err=%v", files, err)
			}
			if run, cells, err := control.PendingSearchConsoleV2Import(ctx, key); err != nil || run == nil || len(cells) != 1 {
				t.Fatalf("lost staged import: %+v %+v %v", run, cells, err)
			}
			if tc.export {
				var count int
				if err := control.DB().QueryRowContext(ctx, "SELECT count(*) FROM imported_ga4_views_daily WHERE site_id = ?", id).Scan(&count); err != nil || count != 1 {
					t.Fatalf("retained GA4 rows=%d err=%v", count, err)
				}
			}
		})
	}
}
