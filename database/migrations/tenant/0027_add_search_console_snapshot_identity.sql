-- A completed Web day may have zero facts. Only the writer knows the grant,
-- replacement time and expected count. Never infer these for old checkpoints.
ALTER TABLE search_console_totals_days ADD COLUMN IF NOT EXISTS mapping_revision UUID;
ALTER TABLE search_console_totals_days ADD COLUMN IF NOT EXISTS replaced_at TIMESTAMPTZ;
ALTER TABLE search_console_totals_days ADD COLUMN IF NOT EXISTS web_fact_count BIGINT;
