package database

import (
	"testing"
	"time"
)

func TestTrafficWarningReportsMeasuredPageDelta(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, _, site := setupAppenderStore(t)
	team, err := store.GetSiteTenantID(ctx, site.ID)
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().UTC().Truncate(time.Hour)
	for week, count := range []int{70, 30, 25, 35, 30} {
		at := end.AddDate(0, 0, -7*week).Add(-24 * time.Hour)
		if err := store.Exec(ctx, "INSERT INTO site_activity_hourly_counts(site_id,tenant_id,bucket,hits) VALUES(?,?,?,?)", site.ID, team, at, count); err != nil {
			t.Fatal(err)
		}
		if err := store.Exec(ctx, "INSERT INTO hits(site_id,page_id,session_id,timestamp,path) SELECT ?,uuid(),uuid(),?,'/launch' FROM range(?)", site.ID, at, count); err != nil {
			t.Fatal(err)
		}
	}
	w, err := store.TrafficWarning(ctx, site.ID, end, 24, true)
	if err != nil || w.Status != "spike" || w.Observed != 70 || w.Expected != 30 || w.Driver != "/launch" || w.DriverDelta != 40 {
		t.Fatalf("warning=%+v, err=%v", w, err)
	}
}
