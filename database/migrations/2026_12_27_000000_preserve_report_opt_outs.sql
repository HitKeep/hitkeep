-- Keep a report-specific match for an explicit opt-out after the address is
-- removed. The recipient's address, old delivery links and tokens stay removed.
CREATE TABLE IF NOT EXISTS removed_report_opt_outs (
    report_id UUID NOT NULL,
    tenant_id UUID NOT NULL,
    address_digest VARCHAR NOT NULL,
    opted_out_at TIMESTAMPTZ NOT NULL,
    confirmation_sent_at TIMESTAMPTZ,
    PRIMARY KEY (report_id, address_digest)
);
