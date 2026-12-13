-- A reset, transfer or rename must invalidate even a lookup still in flight.
-- Keep one generation per site, independent of the paid-request audit trail.
CREATE TABLE IF NOT EXISTS dataforseo_citation_scopes (
    site_id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL,
    generation UUID NOT NULL
);

CREATE TABLE IF NOT EXISTS dataforseo_citation_snapshots (
    site_id UUID NOT NULL,
    tenant_id UUID NOT NULL,
    revision UUID NOT NULL,
    request_id UUID NOT NULL,
    domain VARCHAR NOT NULL,
    captured_at TIMESTAMPTZ NOT NULL,
    platform VARCHAR NOT NULL CHECK (platform IN ('google', 'chat_gpt')),
    location_code INTEGER NOT NULL CHECK (location_code > 0),
    language_code VARCHAR NOT NULL,
    -- A validated response with no rows has no measurable counts.
    mentions BIGINT CHECK (mentions BETWEEN 0 AND 9007199254740991),
    ai_search_volume BIGINT CHECK (ai_search_volume BETWEEN 0 AND 9007199254740991),
    CHECK ((mentions IS NULL) = (ai_search_volume IS NULL)),
    CHECK (mentions > 0 OR ai_search_volume = 0),
    PRIMARY KEY (tenant_id, request_id)
);
