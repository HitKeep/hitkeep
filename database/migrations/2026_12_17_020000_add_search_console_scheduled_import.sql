-- Existing generations belong to the manager who requested their dates.
ALTER TABLE search_console_v2_imports ADD COLUMN IF NOT EXISTS scheduled BOOLEAN DEFAULT false;
