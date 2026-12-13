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
	end := time.Now().UTC().Truncate(time.Hour)
	for i := range 4 {
		count := 10
		if i == 0 {
			count = 60
		}
		for h := 1; h <= 3; h++ {
			if err := data.Exec(ctx, `INSERT INTO site_activity_hourly_counts(site_id,tenant_id,bucket,hits) VALUES(?,?,?,?)`, site, team, end.AddDate(0, 0, -7*i).Add(-time.Duration(h)*time.Hour), count); err != nil {
				t.Fatal(err)
			}
		}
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
	for _, want := range []string{"180", "30", end.Add(-3 * time.Hour).Format("15:04"), end.Format("15:04 UTC")} {
		if !strings.Contains(messages[0].Text, want) {
			t.Errorf("missing %q from detector comparison", want)
		}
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
	target := trafficAlertSite{site: site, team: team}
	if email, _, err := trafficAlertRecipient(ctx, control, target); err != nil || email == "" {
		t.Fatalf("expected current creator email, got %q, %v", email, err)
	}
	if err := control.Exec(ctx, "DELETE FROM tenant_members WHERE tenant_id=? AND user_id=(SELECT user_id FROM sites WHERE id=?)", team, site); err != nil {
		t.Fatal(err)
	}
	if _, _, err := trafficAlertRecipient(ctx, control, target); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("former team member remained eligible: %v", err)
	}
}
