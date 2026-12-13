-- A grant can be replaced with the same account and timestamp. Keep the
-- property list's revision separate from site mappings and report history.
ALTER TABLE google_search_console_connections ADD COLUMN IF NOT EXISTS property_revision UUID DEFAULT uuid();

-- Previous refreshes stamped the entire list with one last_seen_at but
-- left older entries behind. Keep only the latest batch on the active grant.
DELETE FROM google_search_console_properties AS p
WHERE NOT EXISTS (
    SELECT 1 FROM google_search_console_connections c
    WHERE c.team_id = p.team_id AND c.connected AND p.last_seen_at >= c.connected_at
) OR p.last_seen_at < (
    SELECT max(other.last_seen_at) FROM google_search_console_properties other WHERE other.team_id = p.team_id
);
