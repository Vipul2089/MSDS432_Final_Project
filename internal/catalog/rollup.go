package catalog

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// HourlyCount is one row of obs_gold.fact_events_hourly.
type HourlyCount struct {
	Hour             time.Time
	Source, Category string
	Events, Errors   int64
	Bytes            int64
}

// RollupCandidates returns the partitions whose hourly counts may be out of
// date: open ones, which are still changing, and sealed ones that have not
// had their final rollup. Both are still in OpenSearch.
func (c *Catalog) RollupCandidates(ctx context.Context) ([]Partition, error) {
	rows, err := c.db.Query(ctx,
		`SELECT partition_id, bucket_start, bucket_end, tier, state, location
		   FROM data_partitions
		  WHERE tier IN ('HOT', 'WARM')
		    AND (state = 'OPEN' OR (state = 'SEALED' AND gold_final_at IS NULL))
		  ORDER BY bucket_start`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Partition, error) {
		var p Partition
		err := row.Scan(&p.ID, &p.Start, &p.End, &p.Tier, &p.State, &p.Location)
		return p, err
	})
}

// SaveRollup replaces the partition's hours in fact_events_hourly. For a
// sealed partition it also sets gold_final_at, which allows the move to COLD.
func (c *Catalog) SaveRollup(ctx context.Context, p Partition, counts []HourlyCount) error {
	tx, err := c.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx,
		`DELETE FROM obs_gold.fact_events_hourly WHERE hour_start >= $1 AND hour_start < $2`,
		p.Start, p.End); err != nil {
		return err
	}
	rows := make([][]any, len(counts))
	for i, r := range counts {
		rows[i] = []any{r.Hour, r.Source, r.Category, r.Events, r.Errors, r.Bytes}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"obs_gold", "fact_events_hourly"},
		[]string{"hour_start", "source", "category", "event_count", "error_count", "bytes_total"},
		pgx.CopyFromRows(rows)); err != nil {
		return err
	}
	if p.State == "SEALED" {
		if _, err := tx.Exec(ctx,
			`UPDATE data_partitions SET gold_final_at = now() WHERE partition_id = $1 AND state = 'SEALED'`,
			p.ID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// SaveStorageSnapshot records today's size and estimated cost per tier in
// obs_gold.storage_daily, replacing any earlier snapshot from today.
func (c *Catalog) SaveStorageSnapshot(ctx context.Context) error {
	_, err := c.db.Exec(ctx,
		`INSERT INTO obs_gold.storage_daily (snapshot_day, tier, size_gb, monthly_usd, all_hot_usd)
		 SELECT (now() AT TIME ZONE 'UTC')::date, t.tier,
		        round(coalesce(sum(p.size_bytes), 0) / 1e9, 3),
		        round(coalesce(sum(p.size_bytes), 0) / 1e9 * t.usd_per_gb_month, 4),
		        round(coalesce(sum(p.size_bytes), 0) / 1e9 * (SELECT usd_per_gb_month FROM tier_prices WHERE tier = 'HOT'), 4)
		   FROM tier_prices t
		   LEFT JOIN data_partitions p ON p.tier = t.tier AND p.state <> 'DELETED'
		  GROUP BY t.tier, t.usd_per_gb_month
		 ON CONFLICT (snapshot_day, tier) DO UPDATE
		    SET size_gb = excluded.size_gb, monthly_usd = excluded.monthly_usd, all_hot_usd = excluded.all_hot_usd`)
	return err
}
