-- Keep the revision on disconnect so an old form cannot recreate a connection.
CREATE TABLE IF NOT EXISTS dataforseo_connections (
    tenant_id UUID PRIMARY KEY REFERENCES tenants (id),
    revision UUID NOT NULL,
    credentials_encrypted VARCHAR NOT NULL,
    last_checked_at TIMESTAMPTZ,
    CHECK ((credentials_encrypted = '') = (last_checked_at IS NULL))
);
