-- Control data scoped by site_id for schema-driven site cleanup.
CREATE TABLE saved_segments (
    id UUID PRIMARY KEY,
    site_id UUID NOT NULL,
    name VARCHAR NOT NULL,
    name_key VARCHAR NOT NULL,
    filters JSON NOT NULL,
    revision BIGINT NOT NULL DEFAULT 1,
    created_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    UNIQUE (site_id, name_key)
);
