package database

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/google/uuid"

	"hitkeep/analytics/anomaly"
)

func (s *Store) TrafficWarning(ctx context.Context, site uuid.UUID, now time.Time, hours int, driver bool) (anomaly.Result, error) {
	end := now.UTC().Truncate(time.Hour)
	rows, err := s.db.QueryContext(ctx, `SELECT bucket,hits FROM site_activity_hourly_counts WHERE site_id=? AND bucket>=? AND bucket<? ORDER BY bucket`, site, end.Add(-activityCountWindow), end)
	if err != nil {
		return anomaly.Result{}, err
	}
	defer rows.Close()
	counts := make(map[time.Time]int64)
	var first time.Time
	for rows.Next() {
		var hour time.Time
		var count int64
		if err := rows.Scan(&hour, &count); err != nil {
			return anomaly.Result{}, err
		}
		hour = hour.UTC()
		if first.IsZero() {
			first = hour
		}
		counts[hour] = count
	}
	if err := rows.Err(); err != nil {
		return anomaly.Result{}, err
	}
	result := anomaly.Evaluate(counts, first, now, hours)
	if driver && result.Notable() {
		// Attribute only a change in the same direction, compared with last week's corresponding window.
		sign := 1
		if result.Status != "spike" {
			sign = -1
		}
		err = s.db.QueryRowContext(ctx, `SELECT path,count(*) FILTER(WHERE timestamp>=?)-count(*) FILTER(WHERE timestamp<?) AS delta FROM hits WHERE site_id=? AND ((timestamp>=? AND timestamp<?) OR (timestamp>=? AND timestamp<?)) GROUP BY path HAVING delta*?>0 ORDER BY abs(delta) DESC,path LIMIT 1`, result.Start, result.Start, site, result.Start, end, result.Start.AddDate(0, 0, -7), end.AddDate(0, 0, -7), sign).Scan(&result.Driver, &result.DriverDelta)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
	}
	return result, err
}

type TrafficAlertRule struct {
	Enabled bool `json:"enabled"`
	Email   bool `json:"notify_email"`
	Webhook bool `json:"notify_webhook"`
	Spike   bool `json:"spike_enabled"`
	Drop    bool `json:"drop_enabled"`
	Outage  bool `json:"outage_enabled"`
}

func (s *Store) GetTrafficAlertRule(ctx context.Context, id uuid.UUID) (TrafficAlertRule, error) {
	r := TrafficAlertRule{}
	err := s.db.QueryRowContext(ctx, `SELECT enabled,notify_email,notify_webhook,spike_enabled,drop_enabled,outage_enabled FROM site_alert_rules WHERE site_id=?`, id).Scan(&r.Enabled, &r.Email, &r.Webhook, &r.Spike, &r.Drop, &r.Outage)
	if errors.Is(err, sql.ErrNoRows) {
		return TrafficAlertRule{Email: true, Spike: true, Drop: true, Outage: true}, nil
	}
	return r, err
}

var ErrInvalidTrafficAlertPatch = errors.New("invalid traffic alert settings")

func (s *Store) SetTrafficAlertRule(ctx context.Context, id uuid.UUID, r TrafficAlertRule) error {
	return s.PatchTrafficAlertRule(ctx, id, map[string]*bool{
		"enabled": &r.Enabled, "notify_email": &r.Email, "notify_webhook": &r.Webhook,
		"spike_enabled": &r.Spike, "drop_enabled": &r.Drop, "outage_enabled": &r.Outage,
	})
}

// PatchTrafficAlertRule updates only the supplied switches. An omitted switch
// keeps its current value, or the site's default on first use.
func (s *Store) PatchTrafficAlertRule(ctx context.Context, id uuid.UUID, changes map[string]*bool) error {
	if len(changes) == 0 {
		return ErrInvalidTrafficAlertPatch
	}
	for key, value := range changes {
		if value == nil {
			return ErrInvalidTrafficAlertPatch
		}
		switch key {
		case "enabled", "notify_email", "notify_webhook", "spike_enabled", "drop_enabled", "outage_enabled":
		default:
			return ErrInvalidTrafficAlertPatch
		}
	}

	// Serialize first inserts as well as edits through the shared control store.
	mu := &s.siteAlertMu[int(id[15])%len(s.siteAlertMu)]
	mu.Lock()
	defer mu.Unlock()
	return s.Exec(ctx, `
		INSERT INTO site_alert_rules(site_id, enabled, notify_email, notify_webhook, spike_enabled, drop_enabled, outage_enabled)
		VALUES ($1, coalesce($2, false), coalesce($3, true), coalesce($4, false), coalesce($5, true), coalesce($6, true), coalesce($7, true))
		ON CONFLICT(site_id) DO UPDATE SET
		    enabled = coalesce($2, site_alert_rules.enabled),
		    notify_email = coalesce($3, site_alert_rules.notify_email),
		    notify_webhook = coalesce($4, site_alert_rules.notify_webhook),
		    spike_enabled = coalesce($5, site_alert_rules.spike_enabled),
		    drop_enabled = coalesce($6, site_alert_rules.drop_enabled),
		    outage_enabled = coalesce($7, site_alert_rules.outage_enabled),
		    updated_at = excluded.updated_at
	`, id, changes["enabled"], changes["notify_email"], changes["notify_webhook"], changes["spike_enabled"], changes["drop_enabled"], changes["outage_enabled"])
}
