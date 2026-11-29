CREATE TABLE IF NOT EXISTS obs_gold.phase2_storage_daily (
 snapshot_day date NOT NULL, tier text NOT NULL, size_gb numeric NOT NULL,
 monthly_usd numeric NOT NULL, all_hot_usd numeric NOT NULL, PRIMARY KEY(snapshot_day,tier)
);
CREATE TABLE IF NOT EXISTS obs_gold.phase2_benchmark_trials (
 run_id text NOT NULL, query_type text NOT NULL, tier text NOT NULL,
 query_id uuid NOT NULL REFERENCES query_audit(query_id), measured_at timestamptz NOT NULL,
 data_gb_scanned numeric NOT NULL CHECK(data_gb_scanned>=0), duration_ms numeric NOT NULL CHECK(duration_ms>=0),
 PRIMARY KEY(run_id,query_id,tier)
);
INSERT INTO obs_gold.phase2_storage_daily
SELECT (now() AT TIME ZONE 'UTC')::date,t.tier,coalesce(sum(p.size_bytes),0)/1e9,
 coalesce(sum(p.size_bytes),0)/1e9*t.usd_per_gb_month,
 coalesce(sum(p.size_bytes),0)/1e9*(SELECT usd_per_gb_month FROM tier_prices WHERE tier='HOT')
FROM tier_prices t LEFT JOIN data_partitions p ON p.tier=t.tier AND p.state<>'DELETED'
GROUP BY t.tier,t.usd_per_gb_month
ON CONFLICT(snapshot_day,tier) DO UPDATE SET size_gb=excluded.size_gb,monthly_usd=excluded.monthly_usd,all_hot_usd=excluded.all_hot_usd;
