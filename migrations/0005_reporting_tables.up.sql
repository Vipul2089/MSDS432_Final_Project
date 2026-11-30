-- Reporting tables for the storage and search sections of the dashboard
-- (RPT-04, RPT-05). See LLD-001 §5.2.

-- One row per day and tier. dlm upserts today's row on every plan cycle, so
-- the dashboard can show how storage and cost change over time.
CREATE TABLE obs_gold.storage_daily (
    snapshot_day date    NOT NULL,
    tier         text    NOT NULL,
    size_gb      numeric NOT NULL,
    monthly_usd  numeric NOT NULL,
    all_hot_usd  numeric NOT NULL, -- the same data priced at the HOT rate
    PRIMARY KEY (snapshot_day, tier)
);

-- Timed benchmark searches (LLD-001 §10.3), one row per search and tier.
CREATE TABLE obs_gold.benchmark_trials (
    run_id          text        NOT NULL,
    query_type      text        NOT NULL,
    tier            text        NOT NULL,
    query_id        uuid        NOT NULL REFERENCES query_audit (query_id),
    measured_at     timestamptz NOT NULL,
    data_gb_scanned numeric     NOT NULL CHECK (data_gb_scanned >= 0),
    duration_ms     numeric     NOT NULL CHECK (duration_ms >= 0),
    PRIMARY KEY (run_id, query_id, tier)
);
