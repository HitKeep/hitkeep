package worker

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"

	"hitkeep/database"
	"hitkeep/entitlements"
	"hitkeep/mailables"
	"hitkeep/mailer"
	"hitkeep/webhooks"
)

func RunTrafficAlerts(ctx context.Context, m *database.TenantStoreManager, mail *mailer.Mailer, emitter webhooks.EventEmitter, limits *entitlements.Service) {
	for ctx.Err() == nil {
		now := time.Now().UTC()
		if err := scanTrafficAlerts(ctx, m, mail, emitter, limits, now); err != nil && ctx.Err() == nil {
			slog.Error("Scan traffic alerts", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(now.Truncate(time.Hour).Add(time.Hour))):
		}
	}
}

type trafficAlertSite struct {
	site, team uuid.UUID
	domain     string
}

func loadTrafficAlertSites(ctx context.Context, m *database.TenantStoreManager) ([]trafficAlertSite, error) {
	rows, err := m.Shared().DB().QueryContext(ctx, `SELECT s.id, st.tenant_id, s.domain
		FROM site_alert_rules r JOIN sites s ON s.id=r.site_id
		JOIN site_tenants st ON st.site_id=s.id
		LEFT JOIN tenant_archives a ON a.tenant_id=st.tenant_id
		WHERE r.enabled AND a.tenant_id IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var sites []trafficAlertSite
	for rows.Next() {
		var s trafficAlertSite
		if err := rows.Scan(&s.site, &s.team, &s.domain); err != nil {
			return nil, err
		}
		sites = append(sites, s)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return sites, nil
}

// Recheck the rule and creator after webhook enqueue and immediately before mailing.
func trafficAlertRecipient(ctx context.Context, control *database.Store, s trafficAlertSite, kind string) (email, locale string, err error) {
	err = control.DB().QueryRowContext(ctx, `
		SELECT u.email, coalesce(p.default_locale, 'en')
		FROM sites s JOIN site_tenants st ON st.site_id=s.id
		JOIN site_alert_rules r ON r.site_id=s.id
		JOIN tenant_members tm ON tm.tenant_id=st.tenant_id AND tm.user_id=s.user_id
		JOIN users u ON u.id=tm.user_id
		LEFT JOIN user_preferences p ON p.user_id=u.id
		WHERE s.id=? AND st.tenant_id=?
		  AND r.enabled AND r.notify_email
		  AND CASE ? WHEN 'spike' THEN r.spike_enabled
		             WHEN 'drop' THEN r.drop_enabled
		             WHEN 'outage' THEN r.outage_enabled ELSE false END
		  AND NOT EXISTS (SELECT 1 FROM tenant_archives a WHERE a.tenant_id=st.tenant_id)
	`, s.site, s.team, kind).Scan(&email, &locale)
	return
}

func scanTrafficAlerts(ctx context.Context, m *database.TenantStoreManager, mail *mailer.Mailer, emitter webhooks.EventEmitter, limits *entitlements.Service, now time.Time) error {
	sites, err := loadTrafficAlertSites(ctx, m)
	if err != nil {
		return err
	}
	var failures []error
	for _, s := range sites {
		if limits.AllowsTrafficAlerts(ctx, uuid.Nil, s.team) {
			if err := sendTrafficAlert(ctx, m, mail, emitter, s, now); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}
func sendTrafficAlert(ctx context.Context, m *database.TenantStoreManager, mail *mailer.Mailer, emitter webhooks.EventEmitter, s trafficAlertSite, now time.Time) error {
	control := m.Shared()
	store, team, err := m.ResolveSiteStore(ctx, s.site)
	if err != nil || team != s.team {
		return err
	}
	warning, err := store.TrafficWarning(ctx, s.site, now, 3, false)
	if err != nil {
		return err
	}
	if warning.Status == "insufficient_baseline" {
		return nil
	}
	if err := control.Exec(ctx, `UPDATE site_alert_incidents SET resolved_at=?,status='resolved' WHERE site_id=? AND resolved_at IS NULL AND kind<>?`, now, s.site, warning.Status); err != nil {
		return err
	}
	rule, err := control.GetTrafficAlertRule(ctx, s.site)
	if err != nil {
		return err
	}
	enabled := map[string]bool{"spike": rule.Spike, "drop": rule.Drop, "outage": rule.Outage}
	if !rule.Enabled || !enabled[warning.Status] || !(rule.Email || rule.Webhook) {
		return nil
	}
	var id uuid.UUID
	events := map[string]string{"spike": webhooks.EventTrafficSpike, "drop": webhooks.EventTrafficDrop, "outage": webhooks.EventTrackingOutage}
	// On rollback this worker cannot retry just the missing channel.
	// Scan consecutive old attempts until a completed or channel-aware result.
	// Before the new worker records anything, an interrupted email or mixed
	// failure may already have reached SMTP. A prior job can belong to any attempt.
	err = control.DB().QueryRowContext(ctx, `
		WITH history AS (
			SELECT * FROM site_alert_incidents WHERE site_id=$1 AND kind=$2
			UNION ALL BY NAME
			SELECT NULL::VARCHAR AS email_status, NULL::VARCHAR AS webhook_status WHERE false
		)
		INSERT INTO site_alert_incidents(site_id,kind,window_start,observed,expected,status,created_at)
		SELECT $1,$2,$3,$4,$5,'pending',$6
		WHERE NOT EXISTS (
			SELECT 1 FROM history WHERE created_at>$7 OR
				(kind='spike' AND resolved_at IS NULL AND notified_at IS NOT NULL)
		) AND NOT EXISTS (
			SELECT 1 FROM (
				SELECT * FROM history WHERE resolved_at IS NULL
				WINDOW newest AS (ORDER BY created_at DESC)
				QUALIFY row_number() OVER newest = 1 OR count(*) FILTER (
					WHERE status NOT IN ('delivery_failed', 'pending') OR notified_at IS NOT NULL
					   OR email_status IS NOT NULL OR webhook_status IS NOT NULL
				) OVER newest = 0
			) previous
			WHERE notified_at IS NULL AND (
				email_status IN ('accepted','pending') OR webhook_status IN ('queued','pending')
				OR (email_status IS NULL AND webhook_status IS NULL AND NOT EXISTS (
					SELECT 1 FROM site_alert_rules r
					WHERE r.site_id=$1 AND r.updated_at<=previous.created_at
					  AND (NOT r.notify_email OR (previous.status='delivery_failed' AND NOT r.notify_webhook))
				))
				OR (webhook_status IS NULL AND EXISTS (
					SELECT 1 FROM webhook_deliveries d
					WHERE d.event_id=previous.id AND d.site_id=$1 AND d.event_type=$8
				))
			)
		)
		ON CONFLICT DO NOTHING RETURNING id`,
		s.site, warning.Status, warning.Start, warning.Observed, int64(math.Round(warning.Expected)), now,
		now.Add(-6*time.Hour), events[warning.Status]).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var deliveryErr error
	if rule.Webhook {
		_, deliveryErr = emitter.Emit(ctx, webhooks.Event{ID: id, SiteID: &s.site, Type: events[warning.Status], Data: webhooks.TrafficData{
			Site: webhooks.Reference{ID: s.site}, Observed: warning.Observed, Expected: warning.Expected,
			WindowStart: warning.Start, WindowEnd: warning.End,
		}})
	}
	if rule.Email {
		alert := mailables.TrafficAlert{
			Domain: s.domain, Kind: warning.Status,
			Observed: warning.Observed, Expected: warning.Expected,
			Start: warning.Start, End: warning.End, Weeks: warning.Weeks,
		}
		if warning.Status == "spike" && mail != nil {
			addSpikeContext(ctx, store, s.site, &alert)
		}
		email, locale, err := trafficAlertRecipient(ctx, control, s, warning.Status)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			deliveryErr = errors.Join(deliveryErr, err)
		} else if mail == nil {
			deliveryErr = errors.Join(deliveryErr, errors.New("traffic alert mail unavailable"))
		} else {
			alert.LocaleCode = locale
			deliveryErr = errors.Join(deliveryErr, mail.Send(email, alert))
		}
	}
	if deliveryErr != nil {
		return errors.Join(deliveryErr, control.Exec(ctx, "UPDATE site_alert_incidents SET status='delivery_failed' WHERE id=?", id))
	}
	return control.Exec(ctx, "UPDATE site_alert_incidents SET notified_at=?,status='notified' WHERE id=?", now, id)
}

// Keep paths and identifiers in the tenant store. Late arrivals or pruned hits
// can make the raw window differ from the detector's hourly snapshot.
func addSpikeContext(ctx context.Context, store *database.Store, site uuid.UUID, alert *mailables.TrafficAlert) {
	var total, sessions, paths, peak int64
	var start time.Time
	err := store.DB().QueryRowContext(ctx, `
		WITH window_hits AS (
			SELECT session_id, path, time_bucket(INTERVAL '5 minutes', timestamp) AS bucket
			FROM hits WHERE site_id=? AND timestamp>=? AND timestamp<?
		)
		SELECT totals.*, busiest.bucket, busiest.views
		FROM (SELECT count(*), count(DISTINCT session_id), count(DISTINCT path) FROM window_hits) totals
		CROSS JOIN (
			SELECT bucket, count(*) AS views FROM window_hits
			GROUP BY bucket ORDER BY views DESC, bucket LIMIT 1
		) busiest`, site, alert.Start, alert.End).Scan(&total, &sessions, &paths, &start, &peak)
	if errors.Is(err, sql.ErrNoRows) {
		return
	}
	if err != nil {
		slog.WarnContext(ctx, "Traffic spike breakdown unavailable", "error", err)
		return
	}
	if total == alert.Observed {
		alert.Sessions, alert.Paths = sessions, paths
		alert.PeakStart, alert.PeakViews = start, peak
	}
}
