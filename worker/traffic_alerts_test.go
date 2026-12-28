package worker

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"hitkeep/config"
	"hitkeep/database"
	"hitkeep/entitlements"
	"hitkeep/mailer"
	"hitkeep/webhooks"
)

type trafficMailRecorder []mailer.Message

func (messages *trafficMailRecorder) Send(msg mailer.Message) error {
	*messages = append(*messages, msg)
	return nil
}

func (*trafficMailRecorder) Close() error { return nil }

type trafficWebhookRecorder []webhooks.Event

func (events *trafficWebhookRecorder) Emit(_ context.Context, event webhooks.Event) (webhooks.Emission, error) {
	*events = append(*events, event)
	return webhooks.Emission{}, nil
}

func TestTrafficAlertsOnlyNotifyOptedInSitesOnce(t *testing.T) {
	ctx := t.Context()
	control := newTestStore(t)
	site := seedSite(t, ctx, control, 90)
	mgr := newTestTenantMgr(t, control)
	data, team, err := mgr.ResolveSiteStore(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	end := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC)
	for i := range 4 {
		count := 10
		for h := 1; h <= 3; h++ {
			if i == 0 && h == 1 {
				count = 1680
			} else if i == 0 {
				count = 60
			}
			if err := data.Exec(ctx, `INSERT INTO site_activity_hourly_counts(site_id,tenant_id,bucket,hits) VALUES(?,?,?,?)`, site, team, end.AddDate(0, 0, -7*i).Add(-time.Duration(h)*time.Hour), count); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Two sessions across three paths. The two busiest buckets tie across
	// the last hour, so the earliest one should win.
	if err := data.Exec(ctx, `INSERT INTO hits(site_id,page_id,session_id,timestamp,path)
		SELECT ?,uuid(),CASE WHEN i < 1200 THEN '00000000-0000-0000-0000-000000000001'::UUID
			ELSE '00000000-0000-0000-0000-000000000002'::UUID END,
			?::TIMESTAMPTZ + CASE WHEN i < 60 THEN 0 WHEN i < 120 THEN 60
				WHEN i < 960 THEN 127 ELSE 131 END * INTERVAL '1 minute', '/private/' || (i % 3)
		FROM range(1800) t(i)`, site, end.Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := data.Exec(ctx, `INSERT INTO hits(site_id,page_id,session_id,timestamp,path)
		VALUES (?,uuid(),uuid(),?,'/next')`, site, end); err != nil {
		t.Fatal(err)
	}
	var events trafficWebhookRecorder
	var messages trafficMailRecorder
	mail := mailer.NewWithDriver(&messages, &config.Config{})
	scan := func() {
		t.Helper()
		if err := scanTrafficAlerts(ctx, mgr, mail, &events, entitlements.NewService(control, nil, nil), end); err != nil {
			t.Fatal(err)
		}
	}
	scan()
	if len(events) != 0 || len(messages) != 0 {
		t.Fatal("sent before opt-in")
	}
	if err := control.SetTrafficAlertRule(ctx, site, database.TrafficAlertRule{Enabled: true, Email: true, Webhook: true, Spike: true}); err != nil {
		t.Fatal(err)
	}
	scan()
	scan()
	if len(events) != 1 || events[0].Type != webhooks.EventTrafficSpike || *events[0].SiteID != site {
		t.Fatalf("events: %+v", events)
	}
	if len(messages) != 1 {
		t.Fatalf("sent %d alerts, want one", len(messages))
	}
	for _, want := range []string{
		"1,800", "30", "1,770 more pageviews", "previous 3 weeks",
		"Peak pageviews in 5 minutes: 840 · 00:05–00:10 UTC", "Sessions: 2", "Distinct page paths: 3",
		end.Add(-3 * time.Hour).Format("15:04"), end.Format("15:04 UTC"),
	} {
		if !strings.Contains(messages[0].Text, want) {
			t.Errorf("missing %q from detector comparison", want)
		}
	}
	for _, private := range []string{"/private/", "00000000-0000-0000", "/next"} {
		if strings.Contains(messages[0].Text+messages[0].HTML, private) {
			t.Errorf("traffic email leaked %q", private)
		}
	}

	// Keep the same spike active past the six-hour cooldown, then recover.
	for hour := 1; hour <= 10; hour++ {
		count := 60
		if hour > 6 && hour < 10 {
			count = 10
		}
		for week := range 4 {
			hits := 10
			if week == 0 {
				hits = count
			}
			if err := data.Exec(ctx, `INSERT INTO site_activity_hourly_counts(site_id,tenant_id,bucket,hits) VALUES(?,?,?,?)`, site, team, end.AddDate(0, 0, -7*week), hits); err != nil {
				t.Fatal(err)
			}
		}
		end = end.Add(time.Hour)
		scan()
		if hour <= 9 && (len(messages) != 1 || len(events) != 1) {
			t.Fatalf("repeat notification for one spike at hour %d", hour)
		}
	}
	if len(messages) != 2 || len(events) != 2 {
		t.Fatal("a new spike after recovery should notify again")
	}
	if strings.Contains(messages[1].Text, "Sessions:") || strings.Contains(messages[1].Text, "Peak pageviews") {
		t.Error("raw hits did not match the hourly total, but breakdown was included")
	}
}

func TestTrafficAlertRecipientRequiresCurrentTeamMembership(t *testing.T) {
	ctx := t.Context()
	control := newTestStore(t)
	site := seedSite(t, ctx, control, 90)
	team, err := control.GetSiteTenantID(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	if err := control.SetTrafficAlertRule(ctx, site, database.TrafficAlertRule{Enabled: true, Email: true, Spike: true}); err != nil {
		t.Fatal(err)
	}
	target := trafficAlertSite{site: site, team: team}
	if email, _, err := trafficAlertRecipient(ctx, control, target, "spike"); err != nil || email == "" {
		t.Fatalf("expected current creator email, got %q, %v", email, err)
	}
	if _, _, err := trafficAlertRecipient(ctx, control, target, "drop"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("disabled detector remained eligible: %v", err)
	}
	if err := control.Exec(ctx, "DELETE FROM tenant_members WHERE tenant_id=? AND user_id=(SELECT user_id FROM sites WHERE id=?)", team, site); err != nil {
		t.Fatal(err)
	}
	if _, _, err := trafficAlertRecipient(ctx, control, target, "spike"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("former team member remained eligible: %v", err)
	}
}

func TestTrafficAlertRollbackKeepsPartialDelivery(t *testing.T) {
	ctx := t.Context()
	control := newTestStore(t)
	site := seedSite(t, ctx, control, 90)
	mgr := newTestTenantMgr(t, control)
	data, team, err := mgr.ResolveSiteStore(ctx, site)
	if err != nil {
		t.Fatal(err)
	}
	end := time.Date(2026, 12, 14, 1, 0, 0, 0, time.UTC)
	for i := range 4 {
		count := 10
		for h := 1; h <= 3; h++ {
			if i == 0 && h == 1 {
				count = 1680
			} else if i == 0 {
				count = 60
			}
			if err := data.Exec(ctx, `INSERT INTO site_activity_hourly_counts(site_id,tenant_id,bucket,hits) VALUES(?,?,?,?)`, site, team, end.AddDate(0, 0, -7*i).Add(-time.Duration(h)*time.Hour), count); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := control.SetTrafficAlertRule(ctx, site, database.TrafficAlertRule{Enabled: true, Email: true, Webhook: true, Spike: true}); err != nil {
		t.Fatal(err)
	}
	if err := control.Exec(ctx, `
		ALTER TABLE site_alert_incidents ADD COLUMN email_status VARCHAR;
		ALTER TABLE site_alert_incidents ADD COLUMN webhook_status VARCHAR;`); err != nil {
		t.Fatal(err)
	}
	if err := control.Exec(ctx, `
		INSERT INTO site_alert_incidents(site_id,kind,window_start,observed,expected,status,created_at,email_status,webhook_status)
		VALUES (?, 'spike', ?, 1800, 30, 'delivery_failed', ?, 'failed', 'queued')`,
		site, end.Add(-10*time.Hour), end.Add(-7*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var events trafficWebhookRecorder
	var messages trafficMailRecorder
	mail := mailer.NewWithDriver(&messages, &config.Config{})
	scan := func(want int) {
		t.Helper()
		if err := scanTrafficAlerts(ctx, mgr, mail, &events, entitlements.NewService(control, nil, nil), end); err != nil {
			t.Fatal(err)
		}
		if len(events) != want || len(messages) != want {
			t.Fatalf("got %d webhooks and %d messages, want %d each", len(events), len(messages), want)
		}
	}
	scan(0)
	// Rollback can happen before the new worker sees an old incident.
	// An earlier process may have handed off mail without recording it.
	for _, status := range []string{"pending", "delivery_failed"} {
		if err := control.Exec(ctx, `UPDATE site_alert_incidents
			SET status=?, email_status=NULL, webhook_status=NULL WHERE site_id=?`, status, site); err != nil {
			t.Fatal(err)
		}
		scan(0)
	}
	if err := control.Exec(ctx, "UPDATE site_alert_incidents SET resolved_at=?,status='resolved' WHERE site_id=?", end.Add(-time.Hour), site); err != nil {
		t.Fatal(err)
	}
	scan(1)
}
