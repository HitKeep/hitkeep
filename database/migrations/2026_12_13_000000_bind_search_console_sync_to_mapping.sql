-- A property can be removed and re-added with the same timestamp. Give each
-- mapping its own identity without touching tenant facts or checkpoints.
ALTER TABLE google_search_console_site_mappings ADD COLUMN IF NOT EXISTS revision UUID DEFAULT uuid();

-- Legacy status was keyed only by site. Discard orphaned or inconsistent
-- progress so the current mapping is eligible for a resumable initial sync.
DELETE FROM google_search_console_sync_state AS ss
WHERE NOT EXISTS (
    SELECT 1
    FROM google_search_console_site_mappings m
    JOIN site_tenants st ON st.site_id = m.site_id AND st.tenant_id = m.team_id
    WHERE m.site_id = ss.site_id AND m.team_id = ss.team_id
      AND (COALESCE(ss.totals_backfilled_property_uri, '') = '' OR ss.totals_backfilled_property_uri = m.property_uri)
      AND ss.updated_at >= m.updated_at::TIMESTAMPTZ
      AND (ss.last_success_at IS NULL OR ss.last_success_at >= m.mapped_at::TIMESTAMPTZ)
      AND (ss.last_attempt_at IS NULL OR ss.last_attempt_at >= m.mapped_at::TIMESTAMPTZ)
);
