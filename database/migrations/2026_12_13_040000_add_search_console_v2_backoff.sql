ALTER TABLE search_console_v2_imports ADD COLUMN IF NOT EXISTS error_category VARCHAR DEFAULT '';
ALTER TABLE search_console_v2_imports ADD COLUMN IF NOT EXISTS next_retry_at TIMESTAMPTZ;
