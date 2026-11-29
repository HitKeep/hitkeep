CREATE TABLE cloud_dpa_agreements (
    id UUID PRIMARY KEY,
    tenant_id UUID NOT NULL UNIQUE REFERENCES tenants(id),
    version VARCHAR NOT NULL,
    language VARCHAR NOT NULL,
    company_name VARCHAR NOT NULL,
    street VARCHAR NOT NULL,
    postal_code VARCHAR NOT NULL,
    city VARCHAR NOT NULL,
    country VARCHAR NOT NULL,
    contact_name VARCHAR NOT NULL,
    contact_email VARCHAR NOT NULL,
    accepted_by_user_id UUID NOT NULL,
    accepted_by_name VARCHAR NOT NULL,
    accepted_at TIMESTAMP NOT NULL,
    updated_at TIMESTAMP NOT NULL,
    region VARCHAR NOT NULL,
    document BLOB NOT NULL
);
