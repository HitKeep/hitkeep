CREATE TABLE IF NOT EXISTS dataforseo_cited_prompts (
    site_id UUID NOT NULL,
    tenant_id UUID NOT NULL,
    revision UUID NOT NULL,
    request_id UUID NOT NULL,
    domain VARCHAR NOT NULL,
    captured_at TIMESTAMPTZ NOT NULL,
    platform VARCHAR NOT NULL CHECK (platform IN ('google', 'chat_gpt')),
    location_code INTEGER NOT NULL CHECK (location_code > 0),
    language_code VARCHAR NOT NULL,
    rank INTEGER NOT NULL CHECK (rank > 0),
    question VARCHAR NOT NULL,
    ai_search_volume BIGINT NOT NULL CHECK (ai_search_volume BETWEEN 0 AND 9007199254740991),
    cited_url VARCHAR NOT NULL DEFAULT '',
    source_title VARCHAR NOT NULL DEFAULT '',
    PRIMARY KEY (tenant_id, request_id, rank)
);

CREATE TABLE IF NOT EXISTS dataforseo_keyword_volumes (
    site_id UUID NOT NULL,
    tenant_id UUID NOT NULL,
    revision UUID NOT NULL,
    domain VARCHAR NOT NULL,
    location_code INTEGER NOT NULL CHECK (location_code > 0),
    language_code VARCHAR NOT NULL,
    keyword VARCHAR NOT NULL,
    ai_search_volume BIGINT NOT NULL CHECK (ai_search_volume BETWEEN 0 AND 9007199254740991),
    monthly_trend VARCHAR NOT NULL DEFAULT '[]',
    captured_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (site_id, location_code, language_code, keyword)
);
