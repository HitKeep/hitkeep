-- Only a separate tenant catalog can require cleanup after a transfer.
-- A prepared move points to the destination. Committing ownership switches
-- this row to the source, in the same transaction as the transfer audits.
CREATE TABLE IF NOT EXISTS site_transfer_cleanup (
    site_id     UUID PRIMARY KEY,
    tenant_id   UUID NOT NULL,
    table_names VARCHAR NOT NULL
);
