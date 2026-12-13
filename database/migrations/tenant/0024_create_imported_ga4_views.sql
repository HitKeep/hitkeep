-- Property-local dates are unique per site, independent of native hits
-- and UTC traffic aggregates. Reject the entire window on any collision.
CREATE TABLE IF NOT EXISTS imported_ga4_views_daily (
    site_id   UUID NOT NULL,
    import_id UUID NOT NULL,
    date      DATE NOT NULL,
    views     BIGINT NOT NULL CHECK (views >= 0),
    PRIMARY KEY (site_id, date)
);
