-- Only catalog products and counts of rejected browser requests belong here.
CREATE TABLE IF NOT EXISTS excluded_crawlers (
    site_id UUID NOT NULL,
    day DATE NOT NULL,
    product VARCHAR NOT NULL,
    pageviews BIGINT NOT NULL CHECK (pageviews >= 0),
    events BIGINT NOT NULL CHECK (events >= 0),
    web_vitals BIGINT NOT NULL CHECK (web_vitals >= 0),
    visible_time BIGINT NOT NULL CHECK (visible_time >= 0),
    PRIMARY KEY (site_id, day, product)
);
