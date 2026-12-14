-- These tenant-local tables are read by site and time range. Maintaining
-- extra ART indexes for each catalog costs memory and rewrites indexed
-- timestamps on every flush. Keep the primary and foreign key indexes.
DROP INDEX IF EXISTS site_activity_summary_tenant_idx;
DROP INDEX IF EXISTS site_activity_summary_last_hit_idx;
DROP INDEX IF EXISTS site_activity_summary_last_event_idx;
DROP INDEX IF EXISTS site_activity_hourly_counts_tenant_bucket_idx;
DROP INDEX IF EXISTS rollup_dirty_buckets_site_updated_idx;
