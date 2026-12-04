package storage

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/company/service-registry/internal/discovery"
)

// ApplyDiscoveryBatch records its receipt and all increments in the same transaction.
func (d *Database) ApplyDiscoveryBatch(ctx context.Context, batch discovery.Batch) error {
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	receipt, err := tx.ExecContext(ctx, `
		INSERT INTO discovery_insight_writers (id, last_batch, updated_at_us) VALUES (?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET last_batch=excluded.last_batch, updated_at_us=excluded.updated_at_us
		WHERE discovery_insight_writers.last_batch < excluded.last_batch
	`, batch.Writer, batch.Sequence, now.UnixMicro())
	if err != nil {
		return err
	}
	applied, err := receipt.RowsAffected()
	if err != nil || applied == 0 {
		return err
	}
	admitted, err := admitConsumers(ctx, tx, batch)
	if err != nil {
		return err
	}

	values := make([]string, 0, len(batch.Updates))
	args := make([]any, 0, 7*len(batch.Updates))
	for _, update := range batch.Updates {
		values = append(values, "(CAST(? AS TEXT), CAST(? AS TEXT), CAST(? AS BIGINT), CAST(? AS BIGINT), CAST(? AS BIGINT), CAST(? AS BIGINT), CAST(? AS BIGINT))")
		args = append(args, update.Key.ServiceID, update.Key.EnvironmentID, update.Activity.Count, update.Activity.Last.UnixMicro(),
			admitted.identified[update.Key], update.Unidentified, saturatingAdd(update.Unattributed, admitted.unattributed[update.Key]))
	}

	if len(values) != 0 {
		_, err = tx.ExecContext(ctx, `
			WITH changes(service_id, environment_id, discovery_count, last_discovered_at_us, identified_count, unidentified_count, unattributed_count) AS (VALUES `+strings.Join(values, ",")+`)
			INSERT INTO service_discovery_activity (service_id, environment_id, discovery_count, last_discovered_at_us, identified_count, unidentified_count, unattributed_count)
			SELECT c.service_id, c.environment_id, c.discovery_count, c.last_discovered_at_us, c.identified_count, c.unidentified_count, c.unattributed_count
			FROM changes c
			JOIN services s ON s.id=c.service_id
			JOIN environments e ON e.id=c.environment_id
			WHERE s.deleted_at IS NULL AND e.deleted_at IS NULL
			ON CONFLICT (service_id, environment_id) DO UPDATE SET
				discovery_count=`+addDiscoverySQL("service_discovery_activity", "discovery_count")+`,
				identified_count=`+addDiscoverySQL("service_discovery_activity", "identified_count")+`,
				unidentified_count=`+addDiscoverySQL("service_discovery_activity", "unidentified_count")+`,
				unattributed_count=`+addDiscoverySQL("service_discovery_activity", "unattributed_count")+`,
				last_discovered_at_us=CASE
					WHEN service_discovery_activity.last_discovered_at_us > excluded.last_discovered_at_us THEN service_discovery_activity.last_discovered_at_us
					ELSE excluded.last_discovered_at_us END
		`, args...)
		if err != nil {
			return err
		}
	}
	if err := persistConsumerRelationships(ctx, tx, admitted.accepted); err != nil {
		return err
	}
	// Receipts outlive the collector's one-hour retry window. A row is used per writer, not per request.
	if _, err = tx.ExecContext(ctx, "DELETE FROM discovery_insight_writers WHERE updated_at_us < ?", now.Add(-7*24*time.Hour).UnixMicro()); err != nil {
		return err
	}
	return tx.Commit()
}

func activityFrom(ctx context.Context, environmentID string) (string, []any) {
	query := ` FROM service_discovery_activity activity
		JOIN environments environment ON environment.id=activity.environment_id AND environment.deleted_at IS NULL
		WHERE 1=1`
	var args []any
	if environmentID != "" {
		query += " AND activity.environment_id=?"
		args = append(args, environmentID)
	}
	return appendEnvironmentAccess(ctx, query, "activity.environment_id", args)
}

func sumDiscoveryCount() string {
	return sumDiscoveryColumn("activity.discovery_count")
}

func sumDiscoveryColumn(column string) string {
	// Sum the 32-bit halves separately so SQLite can saturate a cross-environment
	// rollup without overflowing its signed-integer SUM or using floating point.
	const base = "4294967296"
	low := "CAST(SUM(" + column + " % " + base + ") AS BIGINT)"
	high := "(CAST(SUM(" + column + " / " + base + ") AS BIGINT) + " + low + " / " + base + ")"
	return "CASE WHEN " + high + " >= 2147483648 THEN 9223372036854775807 ELSE " + high + " * " + base + " + " + low + " % " + base + " END"
}

func (r *ServiceRepository) DiscoveryActivity(ctx context.Context, serviceID, environmentID string) (discovery.Activity, error) {
	query, args := activityFrom(ctx, environmentID)
	var last sql.NullInt64
	var count int64
	err := r.db.QueryRow(ctx, "SELECT COALESCE("+sumDiscoveryCount()+",0), MAX(activity.last_discovered_at_us)"+query+" AND activity.service_id=?", append(args, serviceID)...).Scan(&count, &last)
	return makeActivity(count, last), err
}

func makeActivity(count int64, last sql.NullInt64) discovery.Activity {
	activity := discovery.Activity{Count: count}
	if last.Valid {
		activity.Last = time.UnixMicro(last.Int64).UTC()
	}
	return activity
}
