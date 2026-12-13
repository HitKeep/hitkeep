-- Final Web, version 2. One resumable import per site and scope. Only
-- this small table needs an index. Every cell write updates its import,
-- serializing it against replacement, publication and cleanup.
CREATE TABLE IF NOT EXISTS search_console_v2_imports (
    site_id          UUID    NOT NULL,
    scope            VARCHAR NOT NULL,
    property_uri     VARCHAR NOT NULL,
    mapping_revision UUID    NOT NULL,
    generation       UUID    NOT NULL,
    start_date       DATE    NOT NULL,
    end_date         DATE    NOT NULL,
    writes           BIGINT  NOT NULL DEFAULT 0,
    PRIMARY KEY (site_id, scope)
);

-- One checkpoint per generation, day and dataset, including empty results.
-- Only published, non-retired cells may contribute to reports.
CREATE TABLE IF NOT EXISTS search_console_v2_cells (
    site_id          UUID        NOT NULL,
    scope            VARCHAR     NOT NULL,
    property_uri     VARCHAR     NOT NULL,
    mapping_revision UUID        NOT NULL,
    generation       UUID        NOT NULL,
    date             DATE        NOT NULL,
    dataset          VARCHAR     NOT NULL,
    aggregation_type VARCHAR     NOT NULL,
    row_count        INTEGER     NOT NULL,
    truncated        BOOLEAN     NOT NULL,
    imported_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at     TIMESTAMPTZ,
    retired_at       TIMESTAMPTZ
);

-- Facts inherit property, mapping and aggregation from their cell via
-- (site_id, scope, generation, date, dataset). No indexes on bulk data.
CREATE TABLE IF NOT EXISTS search_console_v2_facts (
    site_id     UUID    NOT NULL,
    scope       VARCHAR NOT NULL,
    generation  UUID    NOT NULL,
    date        DATE    NOT NULL,
    dataset     VARCHAR NOT NULL,
    query       VARCHAR NOT NULL,
    page        VARCHAR NOT NULL,
    country     VARCHAR NOT NULL,
    device      VARCHAR NOT NULL,
    appearance  VARCHAR NOT NULL,
    clicks      BIGINT  NOT NULL,
    impressions BIGINT  NOT NULL,
    position    DOUBLE
);
