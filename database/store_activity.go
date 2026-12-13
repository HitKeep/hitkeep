package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	"hitkeep/hklog"
)

const (
	activityCountWindow  = 31 * 24 * time.Hour
	activityDormantAfter = 7 * 24 * time.Hour

	// Pruning is garbage collection only — readers already filter by bucket
	// age — so it does not need to run on every batch flush.
	activityPruneInterval = 10 * time.Minute
)

var automaticActivityEvents = map[string]struct{}{
	"outbound_click": {},
	"file_download":  {},
	"tel_click":      {},
	"mailto_click":   {},
	"form_submit":    {},
}

type trackerMetadata struct {
	source  string
	version string
}

// Match the TIMESTAMPTZ precision and tuple order in newerTrackerSQL.
// For tied observations, compare the reported strings lexically so batch
// order never decides the pair. A newer observation can clear either field.
func (m *trackerMetadata) observe(at, previous time.Time, source, version string) {
	ts, last := at.UnixMicro(), previous.UnixMicro()
	if ts < last {
		return
	}
	source, version = api.TrimTrackerField(source), api.TrimTrackerField(version)
	if ts > last || source > m.source || (source == m.source && version > m.version) {
		m.source, m.version = source, version
	}
}

// siteHitActivity accumulates one batch's hits for a site, mirroring the
// upsert semantics the per-hit path had: first = min, last = max, hostname
// follows the latest hit but empty values never overwrite earlier ones.
type siteHitActivity struct {
	firstAt  time.Time
	lastAt   time.Time
	hostname string
	trackerMetadata
}

type activityCountKey struct {
	siteID     uuid.UUID
	bucketUnix int64
}

// RecordHitActivity summarizes the batch per site and issues one summary
// upsert per site plus one count upsert per (site, hour), instead of two
// writes per hit.
func (s *Store) RecordHitActivity(ctx context.Context, hits []*api.Hit) error {
	write, err := s.prepareHitActivity(ctx, hits)
	if err != nil || write == nil {
		return err
	}
	if err := s.Transact(ctx, write); err != nil {
		return err
	}
	if s.tenantID == uuid.Nil {
		if err := s.RecordFirstHitCloudConversions(ctx, hits); err != nil {
			return err
		}
	}
	return s.maybePruneSiteActivityCounts(ctx)
}

// Resolve tenant ownership before reserving an appender connection.
func (s *Store) prepareHitActivity(ctx context.Context, hits []*api.Hit) (func(*sql.Tx) error, error) {
	summaries := make(map[uuid.UUID]*siteHitActivity)
	counts := make(map[activityCountKey]int)
	for _, hit := range hits {
		if hit == nil || hit.SiteID == uuid.Nil {
			continue
		}
		ts := hit.Timestamp.UTC()
		hostname := ""
		if hit.Hostname != nil {
			hostname = strings.TrimSpace(*hit.Hostname)
		}

		agg, ok := summaries[hit.SiteID]
		if !ok {
			agg = &siteHitActivity{firstAt: ts, lastAt: ts}
			summaries[hit.SiteID] = agg
		}
		agg.observe(ts, agg.lastAt, hit.TrackerSource, hit.TrackerVersion)
		if ts.Before(agg.firstAt) {
			agg.firstAt = ts
		}
		if !ts.Before(agg.lastAt) {
			agg.lastAt = ts
			if hostname != "" {
				agg.hostname = hostname
			}
		}

		counts[activityCountKey{siteID: hit.SiteID, bucketUnix: ts.Truncate(time.Hour).Unix()}]++
	}

	if len(summaries) == 0 {
		return nil, nil
	}
	tenants, err := s.resolveActivityTenants(ctx, summaries, nil, counts)
	if err != nil {
		return nil, err
	}
	return func(tx *sql.Tx) error {
		if err := upsertSiteHitActivitiesTx(ctx, tx, summaries, tenants); err != nil {
			return err
		}
		return flushSiteActivityCountsTx(ctx, tx, counts, tenants, true)
	}, nil
}

// RecordFirstHitCloudConversions records control-plane conversion milestones
// for a batch whose analytics rows were written to a tenant store. Keeping
// this separate from RecordHitActivity prevents tenant catalogs from trying
// to read control-only billing tables.
func (s *Store) RecordFirstHitCloudConversions(ctx context.Context, hits []*api.Hit) error {
	firstBySite := make(map[uuid.UUID]time.Time)
	for _, hit := range hits {
		if hit == nil || hit.SiteID == uuid.Nil {
			continue
		}
		at := hit.Timestamp.UTC()
		if previous, ok := firstBySite[hit.SiteID]; !ok || at.Before(previous) {
			firstBySite[hit.SiteID] = at
		}
	}
	// Several sites in one batch can share a one-time workspace milestone.
	// Choose its timestamp before the dedupe key makes the first write win.
	firstByTenant := make(map[uuid.UUID]time.Time)
	for siteID, occurredAt := range firstBySite {
		tenantID, err := s.GetSiteTenantID(ctx, siteID)
		if err != nil {
			return fmt.Errorf("resolve site tenant for first hit conversion: %w", err)
		}
		if previous, ok := firstByTenant[tenantID]; !ok || occurredAt.Before(previous) {
			firstByTenant[tenantID] = occurredAt
		}
	}
	for tenantID, occurredAt := range firstByTenant {
		if _, err := s.RecordCloudConversionEvent(ctx, CloudConversionEvent{
			TenantID:   tenantID,
			EventName:  CloudConversionFirstHitReceived,
			OccurredAt: occurredAt,
		}); err != nil {
			return fmt.Errorf("record first hit conversion: %w", err)
		}
	}
	return nil
}

// siteEventActivity accumulates one batch's events for a site; name and
// automatic-event fields follow the latest matching event.
type siteEventActivity struct {
	lastAt   time.Time
	lastName string
	autoAt   time.Time
	autoName string
	hasAuto  bool
	trackerMetadata
}

// RecordEventActivity summarizes the batch per site, mirroring
// RecordHitActivity.
func (s *Store) RecordEventActivity(ctx context.Context, events []*api.Event) error {
	write, err := s.prepareEventActivity(ctx, events)
	if err != nil || write == nil {
		return err
	}
	if err := s.Transact(ctx, write); err != nil {
		return err
	}
	return s.maybePruneSiteActivityCounts(ctx)
}

// Resolve tenant ownership before reserving an appender connection.
func (s *Store) prepareEventActivity(ctx context.Context, events []*api.Event) (func(*sql.Tx) error, error) {
	summaries := make(map[uuid.UUID]*siteEventActivity)
	counts := make(map[activityCountKey]int)
	for _, event := range events {
		if event == nil || event.SiteID == uuid.Nil {
			continue
		}
		ts := event.Timestamp.UTC()
		name := strings.TrimSpace(event.Name)
		_, isAutomatic := automaticActivityEvents[name]

		agg, ok := summaries[event.SiteID]
		if !ok {
			agg = &siteEventActivity{lastAt: ts}
			summaries[event.SiteID] = agg
		}
		agg.observe(ts, agg.lastAt, event.TrackerSource, event.TrackerVersion)
		if !ts.Before(agg.lastAt) {
			agg.lastAt = ts
			if name != "" {
				agg.lastName = name
			}
		}
		if isAutomatic && (!agg.hasAuto || !ts.Before(agg.autoAt)) {
			agg.autoAt = ts
			agg.autoName = name
			agg.hasAuto = true
		}

		counts[activityCountKey{siteID: event.SiteID, bucketUnix: ts.Truncate(time.Hour).Unix()}]++
	}

	if len(summaries) == 0 {
		return nil, nil
	}
	tenants, err := s.resolveActivityTenants(ctx, nil, summaries, counts)
	if err != nil {
		return nil, err
	}
	return func(tx *sql.Tx) error {
		if err := upsertSiteEventActivitiesTx(ctx, tx, summaries, tenants); err != nil {
			return err
		}
		return flushSiteActivityCountsTx(ctx, tx, counts, tenants, false)
	}, nil
}

func (s *Store) resolveActivityTenants(
	ctx context.Context,
	hitSummaries map[uuid.UUID]*siteHitActivity,
	eventSummaries map[uuid.UUID]*siteEventActivity,
	counts map[activityCountKey]int,
) (map[uuid.UUID]uuid.UUID, error) {
	tenants := make(map[uuid.UUID]uuid.UUID, max(len(hitSummaries), len(eventSummaries)))
	resolve := func(siteID uuid.UUID) error {
		if _, ok := tenants[siteID]; ok {
			return nil
		}
		tenantID, err := s.GetSiteTenantID(ctx, siteID)
		if err != nil {
			return fmt.Errorf("resolve site tenant for activity: %w", err)
		}
		tenants[siteID] = tenantID
		return nil
	}
	for siteID := range hitSummaries {
		if err := resolve(siteID); err != nil {
			return nil, err
		}
	}
	for siteID := range eventSummaries {
		if err := resolve(siteID); err != nil {
			return nil, err
		}
	}
	for key := range counts {
		if err := resolve(key.siteID); err != nil {
			return nil, err
		}
	}
	return tenants, nil
}

// Hits and events share one pair. Each insert supplies just one timestamp,
// while the stored pair belongs to the maximum of both activity timestamps.
const newerTrackerSQL = `
	(GREATEST(excluded.last_hit_at, excluded.last_event_at),
	 COALESCE(excluded.tracker_source, ''), COALESCE(excluded.tracker_version, ''))
	>
	(COALESCE(GREATEST(site_activity_summary.last_hit_at, site_activity_summary.last_event_at), '-infinity'::TIMESTAMPTZ),
	 COALESCE(site_activity_summary.tracker_source, ''), COALESCE(site_activity_summary.tracker_version, ''))`

const updateTrackerSQL = `
			tracker_source = CASE WHEN ` + newerTrackerSQL + ` THEN excluded.tracker_source ELSE site_activity_summary.tracker_source END,
			tracker_version = CASE WHEN ` + newerTrackerSQL + ` THEN excluded.tracker_version ELSE site_activity_summary.tracker_version END,`

func upsertSiteHitActivitiesTx(ctx context.Context, tx *sql.Tx, summaries map[uuid.UUID]*siteHitActivity, tenants map[uuid.UUID]uuid.UUID) error {
	if len(summaries) == 0 {
		return nil
	}
	now := time.Now().UTC()
	args := make([]any, 0, len(summaries)*8)
	for siteID, agg := range summaries {
		args = append(args, siteID, tenants[siteID], agg.firstAt, agg.lastAt, agg.hostname, agg.source, agg.version, now)
	}
	placeholders := strings.Repeat(", (?, ?, ?, ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), ?)", len(summaries))[2:]
	// #nosec G202 -- placeholders only repeats fixed bound-parameter tuples.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO site_activity_summary (
			site_id, tenant_id, first_hit_at, last_hit_at, last_hostname,
			tracker_source, tracker_version, updated_at
		)
		VALUES `+placeholders+`
		ON CONFLICT (site_id) DO UPDATE SET
			tenant_id = excluded.tenant_id,
			first_hit_at = CASE
				WHEN site_activity_summary.first_hit_at IS NULL OR excluded.first_hit_at < site_activity_summary.first_hit_at
					THEN excluded.first_hit_at
				ELSE site_activity_summary.first_hit_at
			END,
			last_hit_at = CASE
				WHEN site_activity_summary.last_hit_at IS NULL OR excluded.last_hit_at >= site_activity_summary.last_hit_at
					THEN excluded.last_hit_at
				ELSE site_activity_summary.last_hit_at
			END,
			last_hostname = CASE
				WHEN site_activity_summary.last_hit_at IS NULL OR excluded.last_hit_at >= site_activity_summary.last_hit_at
					THEN COALESCE(excluded.last_hostname, site_activity_summary.last_hostname)
				ELSE site_activity_summary.last_hostname
			END,
			`+updateTrackerSQL+`
			updated_at = excluded.updated_at
	`, args...); err != nil {
		return fmt.Errorf("upsert site hit activity: %w", err)
	}
	return nil
}

func upsertSiteEventActivitiesTx(ctx context.Context, tx *sql.Tx, summaries map[uuid.UUID]*siteEventActivity, tenants map[uuid.UUID]uuid.UUID) error {
	if len(summaries) == 0 {
		return nil
	}
	now := time.Now().UTC()
	args := make([]any, 0, len(summaries)*9)
	for siteID, agg := range summaries {
		var automaticAt any
		var automaticName any
		if agg.hasAuto {
			automaticAt = agg.autoAt
			automaticName = agg.autoName
		}
		args = append(args, siteID, tenants[siteID], agg.lastAt, agg.lastName, automaticAt, automaticName, agg.source, agg.version, now)
	}
	placeholders := strings.Repeat(", (?, ?, ?, NULLIF(?, ''), ?, NULLIF(?, ''), NULLIF(?, ''), NULLIF(?, ''), ?)", len(summaries))[2:]
	// #nosec G202 -- placeholders only repeats fixed bound-parameter tuples.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO site_activity_summary (
			site_id, tenant_id, last_event_at, last_event_name,
			last_automatic_event_at, last_automatic_event_name,
			tracker_source, tracker_version, updated_at
		)
		VALUES `+placeholders+`
		ON CONFLICT (site_id) DO UPDATE SET
			tenant_id = excluded.tenant_id,
			last_event_at = CASE
				WHEN site_activity_summary.last_event_at IS NULL OR excluded.last_event_at >= site_activity_summary.last_event_at
					THEN excluded.last_event_at
				ELSE site_activity_summary.last_event_at
			END,
			last_event_name = CASE
				WHEN site_activity_summary.last_event_at IS NULL OR excluded.last_event_at >= site_activity_summary.last_event_at
					THEN COALESCE(excluded.last_event_name, site_activity_summary.last_event_name)
				ELSE site_activity_summary.last_event_name
			END,
			last_automatic_event_at = CASE
				WHEN excluded.last_automatic_event_at IS NOT NULL
					AND (site_activity_summary.last_automatic_event_at IS NULL OR excluded.last_automatic_event_at >= site_activity_summary.last_automatic_event_at)
					THEN excluded.last_automatic_event_at
				ELSE site_activity_summary.last_automatic_event_at
			END,
			last_automatic_event_name = CASE
				WHEN excluded.last_automatic_event_at IS NOT NULL
					AND (site_activity_summary.last_automatic_event_at IS NULL OR excluded.last_automatic_event_at >= site_activity_summary.last_automatic_event_at)
					THEN COALESCE(excluded.last_automatic_event_name, site_activity_summary.last_automatic_event_name)
				ELSE site_activity_summary.last_automatic_event_name
			END,
			`+updateTrackerSQL+`
			updated_at = excluded.updated_at
	`, args...); err != nil {
		return fmt.Errorf("upsert site event activity: %w", err)
	}
	return nil
}

func flushSiteActivityCountsTx(ctx context.Context, tx *sql.Tx, counts map[activityCountKey]int, tenants map[uuid.UUID]uuid.UUID, asHits bool) error {
	if len(counts) == 0 {
		return nil
	}
	now := time.Now().UTC()
	args := make([]any, 0, len(counts)*6)
	for key, count := range counts {
		hits, events := count, 0
		if !asHits {
			hits, events = 0, count
		}
		args = append(args, key.siteID, tenants[key.siteID], time.Unix(key.bucketUnix, 0).UTC(), hits, events, now)
	}
	placeholders := strings.Repeat(", (?, ?, ?, ?, ?, ?)", len(counts))[2:]
	// #nosec G202 -- placeholders only repeats fixed bound-parameter tuples.
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO site_activity_hourly_counts (site_id, tenant_id, bucket, hits, events, updated_at)
		VALUES `+placeholders+`
		ON CONFLICT (site_id, bucket) DO UPDATE SET
			tenant_id = excluded.tenant_id,
			hits = site_activity_hourly_counts.hits + excluded.hits,
			events = site_activity_hourly_counts.events + excluded.events,
			updated_at = excluded.updated_at
	`, args...); err != nil {
		return fmt.Errorf("increment site activity counts: %w", err)
	}
	return nil
}

// A cleanup failure after commit must not requeue a durable ingest batch.
func (s *Store) pruneAfterIngest(ctx context.Context) {
	if err := s.maybePruneSiteActivityCounts(ctx); err != nil {
		hklog.LoggerFromContextOr(ctx, s.logger).Warn("Activity count pruning deferred", "error", err)
	}
}

// maybePruneSiteActivityCounts garbage-collects expired hourly buckets at
// most once per activityPruneInterval.
func (s *Store) maybePruneSiteActivityCounts(ctx context.Context) error {
	if !s.activityPruneMu.TryLock() {
		return nil
	}
	defer s.activityPruneMu.Unlock()
	now := time.Now().UTC()
	if now.Sub(s.lastActivityPrune) < activityPruneInterval {
		return nil
	}

	cutoff := now.Add(-activityCountWindow).Truncate(time.Hour)
	if err := s.Exec(ctx, "DELETE FROM site_activity_hourly_counts WHERE bucket < ?", cutoff); err != nil {
		return fmt.Errorf("prune site activity counts: %w", err)
	}
	if s.tenantID == uuid.Nil {
		if err := s.pruneExcludedCrawlers(ctx, now); err != nil {
			return err
		}
	}
	s.lastActivityPrune = now
	return nil
}

func (s *Store) GetSiteTrackingStatus(ctx context.Context, siteID uuid.UUID, now time.Time) (*api.SiteTrackingStatus, error) {
	var domain string
	err := s.db.QueryRowContext(ctx, "SELECT domain FROM sites WHERE id = ?", siteID).Scan(&domain)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query site metadata for tracking status: %w", err)
	}
	tenantID, err := s.GetSiteTenantID(ctx, siteID)
	if err != nil {
		return nil, err
	}

	var (
		firstHit           sql.NullTime
		lastHit            sql.NullTime
		lastEvent          sql.NullTime
		lastHostname       sql.NullString
		lastEventName      sql.NullString
		lastAutomaticEvent sql.NullTime
		lastAutomaticName  sql.NullString
		trackerSource      sql.NullString
		trackerVersion     sql.NullString
		updatedAt          sql.NullTime
	)
	err = s.QueryRowOrNil(ctx, `
		SELECT first_hit_at, last_hit_at, last_event_at, last_hostname, last_event_name,
			last_automatic_event_at, last_automatic_event_name, tracker_source, tracker_version, updated_at
		FROM site_activity_summary
		WHERE site_id = ?
	`, []any{&firstHit, &lastHit, &lastEvent, &lastHostname, &lastEventName, &lastAutomaticEvent, &lastAutomaticName, &trackerSource, &trackerVersion, &updatedAt}, siteID)
	if err != nil {
		return nil, fmt.Errorf("query site tracking status: %w", err)
	}

	status := api.TrackingStatusWaiting
	if lastHit.Valid {
		status = api.TrackingStatusLive
		if lastHostname.Valid && !sameActivationDomain(lastHostname.String, domain) {
			status = api.TrackingStatusDomainMismatch
		} else if !now.IsZero() && now.UTC().Sub(lastHit.Time.UTC()) > activityDormantAfter {
			status = api.TrackingStatusDormant
		}
	}

	return &api.SiteTrackingStatus{
		SiteID:                 siteID,
		TenantID:               tenantID,
		Status:                 status,
		FirstHitAt:             nullTimePtr(firstHit),
		LastHitAt:              nullTimePtr(lastHit),
		LastEventAt:            nullTimePtr(lastEvent),
		LastHostname:           nullStringValue(lastHostname),
		LastEventName:          nullStringValue(lastEventName),
		LastAutomaticEventAt:   nullTimePtr(lastAutomaticEvent),
		LastAutomaticEventName: nullStringValue(lastAutomaticName),
		TrackerSource:          nullStringValue(trackerSource),
		TrackerVersion:         nullStringValue(trackerVersion),
		ConfiguredDomain:       domain,
		UpdatedAt:              nullTimePtr(updatedAt),
	}, nil
}

// SiteActivityCounts returns the bounded hourly aggregates used by operator
// activation views. The method is intentionally tenant-local: callers must
// resolve the owning analytics store before reading these tables.
func (s *Store) SiteActivityCounts(ctx context.Context, siteID uuid.UUID, now time.Time) (hits24h, hits7d, events7d int, err error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	err = s.db.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN bucket >= ? THEN hits ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN bucket >= ? THEN hits ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN bucket >= ? THEN events ELSE 0 END), 0)
		FROM site_activity_hourly_counts
		WHERE site_id = ?
	`, now.UTC().Add(-24*time.Hour), now.UTC().Add(-7*24*time.Hour), now.UTC().Add(-7*24*time.Hour), siteID).
		Scan(&hits24h, &hits7d, &events7d)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("query site activity counts: %w", err)
	}
	return hits24h, hits7d, events7d, nil
}

type ActivationQuery struct {
	Status       string
	Team         string
	Domain       string
	LastSeenFrom *time.Time
	LastSeenTo   *time.Time
	Limit        int
	Offset       int
	Now          time.Time
}

func (s *Store) ListSystemActivation(ctx context.Context, q ActivationQuery) (*api.SystemActivationResponse, error) {
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 50
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	if q.Now.IsZero() {
		q.Now = time.Now().UTC()
	}

	dormantCutoff := q.Now.Add(-activityDormantAfter)
	statusFilter := strings.TrimSpace(q.Status)
	teamFilter := likeFilter(q.Team)
	domainFilter := likeFilter(q.Domain)
	var lastSeenFrom any
	if q.LastSeenFrom != nil {
		lastSeenFrom = q.LastSeenFrom.UTC()
	}
	var lastSeenTo any
	if q.LastSeenTo != nil {
		lastSeenTo = q.LastSeenTo.UTC()
	}

	var total int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM sites s
		JOIN site_tenants st ON st.site_id = s.id
		JOIN tenants t ON t.id = st.tenant_id
		LEFT JOIN tenant_archives ta ON ta.tenant_id = t.id
		LEFT JOIN site_activity_summary sas ON sas.site_id = s.id
		WHERE ta.tenant_id IS NULL
			AND (
				? = ''
				OR CASE
					WHEN sas.first_hit_at IS NULL THEN 'waiting'
					WHEN sas.last_hostname IS NOT NULL
						AND CASE WHEN starts_with(lower(sas.last_hostname), 'www.') THEN substr(lower(sas.last_hostname), 5) ELSE lower(sas.last_hostname) END
							<> CASE WHEN starts_with(lower(s.domain), 'www.') THEN substr(lower(s.domain), 5) ELSE lower(s.domain) END
						THEN 'domain_mismatch'
					WHEN sas.last_hit_at < ? THEN 'dormant'
					ELSE 'live'
				END = ?
			)
			AND (? = '' OR lower(t.name) LIKE ?)
			AND (? = '' OR lower(s.domain) LIKE ?)
			AND (? IS NULL OR sas.last_hit_at >= ?)
			AND (? IS NULL OR sas.last_hit_at <= ?)
	`, statusFilter, dormantCutoff, statusFilter, teamFilter, teamFilter, domainFilter, domainFilter, lastSeenFrom, lastSeenFrom, lastSeenTo, lastSeenTo).Scan(&total); err != nil {
		return nil, fmt.Errorf("count activation rows: %w", err)
	}

	rows, err := s.db.QueryContext(ctx, `
		WITH counts AS (
			SELECT
				site_id,
				SUM(CASE WHEN bucket >= ? THEN hits ELSE 0 END) AS hits_24h,
				SUM(CASE WHEN bucket >= ? THEN hits ELSE 0 END) AS hits_7d,
				SUM(CASE WHEN bucket >= ? THEN events ELSE 0 END) AS events_7d
			FROM site_activity_hourly_counts
			GROUP BY site_id
		),
		team_site_counts AS (
			SELECT st.tenant_id, COUNT(*) AS sites_count
			FROM site_tenants st
			JOIN sites s ON s.id = st.site_id
			GROUP BY st.tenant_id
		),
		team_active_counts AS (
			SELECT st.tenant_id, COUNT(*) AS active_sites
			FROM site_tenants st
			JOIN sites s ON s.id = st.site_id
			JOIN site_activity_summary sas ON sas.site_id = s.id
			WHERE sas.last_hit_at >= ?
				AND (
					sas.last_hostname IS NULL
					OR CASE WHEN starts_with(lower(sas.last_hostname), 'www.') THEN substr(lower(sas.last_hostname), 5) ELSE lower(sas.last_hostname) END
						= CASE WHEN starts_with(lower(s.domain), 'www.') THEN substr(lower(s.domain), 5) ELSE lower(s.domain) END
				)
			GROUP BY st.tenant_id
		),
		team_owners AS (
			SELECT tm.tenant_id, MIN(u.email) AS owner_email
			FROM tenant_members tm
			JOIN users u ON u.id = tm.user_id
			WHERE tm.role = 'owner'
			GROUP BY tm.tenant_id
		)
		SELECT
			t.id, t.name, COALESCE(team_owners.owner_email, ''),
			COALESCE(cba.plan_code, ''), COALESCE(cba.plan_name, ''),
			s.id, s.domain,
			COALESCE(team_site_counts.sites_count, 0),
			COALESCE(team_active_counts.active_sites, 0),
			CASE
				WHEN sas.first_hit_at IS NULL THEN 'waiting'
				WHEN sas.last_hostname IS NOT NULL
					AND CASE WHEN starts_with(lower(sas.last_hostname), 'www.') THEN substr(lower(sas.last_hostname), 5) ELSE lower(sas.last_hostname) END
						<> CASE WHEN starts_with(lower(s.domain), 'www.') THEN substr(lower(s.domain), 5) ELSE lower(s.domain) END
					THEN 'domain_mismatch'
				WHEN sas.last_hit_at < ? THEN 'dormant'
				ELSE 'live'
			END AS status,
			sas.first_hit_at, sas.last_hit_at, sas.last_event_at, sas.last_event_name,
			COALESCE(counts.hits_24h, 0), COALESCE(counts.hits_7d, 0), COALESCE(counts.events_7d, 0),
			COALESCE(sas.tracker_source, ''), COALESCE(sas.tracker_version, '')
		FROM sites s
		JOIN site_tenants st ON st.site_id = s.id
		JOIN tenants t ON t.id = st.tenant_id
		LEFT JOIN tenant_archives ta ON ta.tenant_id = t.id
		LEFT JOIN site_activity_summary sas ON sas.site_id = s.id
		LEFT JOIN counts ON counts.site_id = s.id
		LEFT JOIN team_site_counts ON team_site_counts.tenant_id = t.id
		LEFT JOIN team_active_counts ON team_active_counts.tenant_id = t.id
		LEFT JOIN team_owners ON team_owners.tenant_id = t.id
		LEFT JOIN cloud_billing_accounts cba ON cba.tenant_id = t.id
		WHERE ta.tenant_id IS NULL
			AND (
				? = ''
				OR CASE
					WHEN sas.first_hit_at IS NULL THEN 'waiting'
					WHEN sas.last_hostname IS NOT NULL
						AND CASE WHEN starts_with(lower(sas.last_hostname), 'www.') THEN substr(lower(sas.last_hostname), 5) ELSE lower(sas.last_hostname) END
							<> CASE WHEN starts_with(lower(s.domain), 'www.') THEN substr(lower(s.domain), 5) ELSE lower(s.domain) END
						THEN 'domain_mismatch'
					WHEN sas.last_hit_at < ? THEN 'dormant'
					ELSE 'live'
				END = ?
			)
			AND (? = '' OR lower(t.name) LIKE ?)
			AND (? = '' OR lower(s.domain) LIKE ?)
			AND (? IS NULL OR sas.last_hit_at >= ?)
			AND (? IS NULL OR sas.last_hit_at <= ?)
		ORDER BY COALESCE(sas.last_hit_at, s.created_at) DESC, s.domain ASC
		LIMIT ? OFFSET ?
	`,
		q.Now.Add(-24*time.Hour),
		q.Now.Add(-7*24*time.Hour),
		q.Now.Add(-7*24*time.Hour),
		dormantCutoff,
		dormantCutoff,
		statusFilter,
		dormantCutoff,
		statusFilter,
		teamFilter,
		teamFilter,
		domainFilter,
		domainFilter,
		lastSeenFrom,
		lastSeenFrom,
		lastSeenTo,
		lastSeenTo,
		q.Limit,
		q.Offset,
	)
	if err != nil {
		return nil, fmt.Errorf("query activation rows: %w", err)
	}
	defer rows.Close()

	resp := &api.SystemActivationResponse{
		Rows:   make([]api.SystemActivationRow, 0),
		Total:  total,
		Limit:  q.Limit,
		Offset: q.Offset,
	}
	for rows.Next() {
		var (
			row           api.SystemActivationRow
			status        string
			firstHit      sql.NullTime
			lastHit       sql.NullTime
			lastEvent     sql.NullTime
			lastEventName sql.NullString
		)
		if err := rows.Scan(
			&row.TeamID, &row.TeamName, &row.OwnerEmail, &row.PlanCode, &row.PlanName,
			&row.SiteID, &row.SiteDomain, &row.SitesCount, &row.ActiveSites, &status,
			&firstHit, &lastHit, &lastEvent, &lastEventName,
			&row.HitsLast24h, &row.HitsLast7d, &row.EventsLast7d,
			&row.TrackerSource, &row.TrackerVersion,
		); err != nil {
			return nil, fmt.Errorf("scan activation row: %w", err)
		}
		row.Status = api.TrackingStatus(status)
		row.FirstHitAt = nullTimePtr(firstHit)
		row.LastHitAt = nullTimePtr(lastHit)
		row.LastEventAt = nullTimePtr(lastEvent)
		row.LastEventName = nullStringValue(lastEventName)
		resp.Rows = append(resp.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read activation rows: %w", err)
	}
	resp.HasMore = q.Offset+len(resp.Rows) < total
	return resp, nil
}

func sameActivationDomain(a, b string) bool {
	normalize := func(value string) string {
		value = strings.ToLower(strings.TrimSpace(value))
		return strings.TrimPrefix(value, "www.")
	}
	return normalize(a) == normalize(b)
}

func likeFilter(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return ""
	}
	return "%" + value + "%"
}

func nullStringValue(value sql.NullString) string {
	if !value.Valid {
		return ""
	}
	return value.String
}
