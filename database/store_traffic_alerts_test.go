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

func TestConcurrentTrafficAlertPatches(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store, owner, site := setupAppenderStore(t)
	other, err := store.CreateSite(ctx, owner, "another-alert-site.example.test")
	if err != nil {
		t.Fatal(err)
	}
	check := func(want TrafficAlertRule) {
		t.Helper()
		got, err := store.GetTrafficAlertRule(ctx, site.ID)
		if err != nil || got != want {
			t.Fatalf("got %+v, want %+v, err=%v", got, want, err)
		}
	}
	on, off := true, false
	// Race the initial insert and then concurrent edits of an existing rule.
	for i := range 2 {
		if i != 0 {
			if err := store.SetTrafficAlertRule(ctx, site.ID, TrafficAlertRule{Email: true, Drop: true, Outage: true}); err != nil {
				t.Fatal(err)
			}
		}
		start := make(chan struct{})
		results := make(chan error, 2)
		for _, changes := range []map[string]*bool{
			{"enabled": &on, "notify_email": &off},
			{"drop_enabled": &off, "notify_webhook": &on},
		} {
			go func() {
				<-start
				results <- store.PatchTrafficAlertRule(ctx, site.ID, changes)
			}()
		}
		close(start)
		for range 2 {
			if err := <-results; err != nil {
				t.Error(err)
			}
		}
		check(TrafficAlertRule{Enabled: true, Webhook: true, Spike: i == 0, Outage: true})
	}
	if err := store.PatchTrafficAlertRule(ctx, site.ID, map[string]*bool{"notify_email": &on}); err != nil {
		t.Fatal(err)
	}
	check(TrafficAlertRule{Enabled: true, Email: true, Webhook: true, Outage: true})
	want := TrafficAlertRule{Email: true, Spike: true, Drop: true, Outage: true}
	if got, err := store.GetTrafficAlertRule(ctx, other.ID); err != nil || got != want {
		t.Fatalf("unrelated site %v, err=%v", got, err)
	}
}
