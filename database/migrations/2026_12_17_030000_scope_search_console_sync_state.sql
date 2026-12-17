-- Existing progress and retry deadlines belong to Overall Web. Store the
-- Google AI schedule separately, like the tenant's import checkpoints.
ALTER TABLE google_search_console_sync_state RENAME TO google_search_console_web_sync_state;

CREATE TABLE google_search_console_sync_state (
    site_id UUID NOT NULL,
    team_id UUID NOT NULL,
    scope VARCHAR NOT NULL DEFAULT 'overall' CHECK (scope IN ('overall', 'generativeAi')),
    state VARCHAR NOT NULL DEFAULT 'idle',
    imported_start_date DATE,
    imported_end_date DATE,
    last_success_at TIMESTAMPTZ,
    last_attempt_at TIMESTAMPTZ,
    last_error_category VARCHAR DEFAULT '',
    next_retry_at TIMESTAMPTZ,
    manual BOOLEAN NOT NULL DEFAULT false,
    updated_at TIMESTAMPTZ DEFAULT now(),
    totals_backfilled_property_uri VARCHAR DEFAULT '',
    PRIMARY KEY (site_id, scope)
);

INSERT INTO google_search_console_sync_state BY NAME SELECT * FROM google_search_console_web_sync_state;
DROP TABLE google_search_console_web_sync_state;
