CREATE TABLE site_alert_rules (
    site_id UUID NOT NULL PRIMARY KEY REFERENCES sites(id),
    enabled BOOLEAN NOT NULL DEFAULT false,
    notify_email BOOLEAN NOT NULL DEFAULT true,
    notify_webhook BOOLEAN NOT NULL DEFAULT false,
    spike_enabled BOOLEAN NOT NULL DEFAULT true,
    drop_enabled BOOLEAN NOT NULL DEFAULT true,
    outage_enabled BOOLEAN NOT NULL DEFAULT true,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE site_alert_incidents (
    id UUID PRIMARY KEY DEFAULT uuidv7(),
    site_id UUID NOT NULL REFERENCES sites(id),
    kind VARCHAR NOT NULL,
    window_start TIMESTAMPTZ NOT NULL,
    observed BIGINT NOT NULL,
    expected BIGINT NOT NULL,
    status VARCHAR NOT NULL,
    notified_at TIMESTAMPTZ,
    resolved_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(site_id, kind, window_start)
);
