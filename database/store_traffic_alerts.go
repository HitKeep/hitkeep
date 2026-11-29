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
func (s *Store) SetTrafficAlertRule(ctx context.Context, id uuid.UUID, r TrafficAlertRule) error {
	return s.Exec(ctx, `INSERT INTO site_alert_rules(site_id,enabled,notify_email,notify_webhook,spike_enabled,drop_enabled,outage_enabled,updated_at) VALUES (?,?,?,?,?,?,?,now()) ON CONFLICT(site_id) DO UPDATE SET enabled=excluded.enabled,notify_email=excluded.notify_email,notify_webhook=excluded.notify_webhook,spike_enabled=excluded.spike_enabled,drop_enabled=excluded.drop_enabled,outage_enabled=excluded.outage_enabled,updated_at=excluded.updated_at`, id, r.Enabled, r.Email, r.Webhook, r.Spike, r.Drop, r.Outage)
}
