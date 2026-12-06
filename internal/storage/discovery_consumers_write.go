package storage

import (
	"context"
	"math"
	"strings"

	"github.com/company/service-registry/internal/discovery"
)

type consumerChange struct {
	key      discovery.Key
	activity discovery.ConsumerActivity
}

type consumerAdmission struct {
	accepted     []consumerChange
	identified   map[discovery.Key]int64
	unattributed map[discovery.Key]int64
}

func admitConsumers(ctx context.Context, tx *Tx, batch discovery.Batch) (consumerAdmission, error) {
	out := consumerAdmission{identified: map[discovery.Key]int64{}, unattributed: map[discovery.Key]int64{}}
	var candidates []consumerChange
	for _, update := range batch.Updates {
		for _, consumer := range update.Consumers {
			candidates = append(candidates, consumerChange{update.Key, consumer})
		}
	}
	if len(candidates) == 0 {
		return out, nil
	}

	// A single transaction-owned lock serializes admission across replicas.
	// SQLite has already acquired its writer lock when inserting the receipt.
	if _, err := tx.ExecContext(ctx, "UPDATE discovery_consumer_admission SET id=id WHERE id=1"); err != nil {
		return out, err
	}
	values := make([]string, 0, len(candidates))
	args := make([]any, 0, len(candidates)*5)
	for i, c := range candidates {
		values = append(values, "(CAST(? AS INTEGER), CAST(? AS TEXT), CAST(? AS TEXT), CAST(? AS TEXT), CAST(? AS TEXT))")
		args = append(args, i, c.key.ServiceID, c.key.EnvironmentID, c.activity.Consumer.Name, c.activity.Consumer.Namespace)
	}
	rows, err := tx.QueryContext(ctx, `
		WITH candidates(idx, service_id, environment_id, consumer_name, consumer_namespace) AS (VALUES `+strings.Join(values, ",")+`),
		counts AS (
			SELECT rel.service_id,COUNT(*) AS n FROM discovery_consumer_relationships rel
			WHERE rel.service_id IN (SELECT service_id FROM candidates) GROUP BY rel.service_id
		)
		SELECT c.idx,rel.service_id IS NOT NULL,COALESCE(counts.n,0)
		FROM candidates c
		 JOIN services s ON s.id=c.service_id AND s.deleted_at IS NULL
		 JOIN environments e ON e.id=c.environment_id AND e.deleted_at IS NULL
		 LEFT JOIN discovery_consumer_relationships rel ON rel.service_id=c.service_id AND rel.environment_id=c.environment_id
			AND rel.consumer_name=c.consumer_name AND rel.consumer_namespace=c.consumer_namespace
		 LEFT JOIN counts ON counts.service_id=c.service_id
		ORDER BY c.idx`, args...)
	if err != nil {
		return out, err
	}
	type match struct {
		idx          int
		exists       bool
		serviceCount int
	}
	matches := make([]match, 0, len(candidates))
	hasNew := false
	for rows.Next() {
		var item match
		if err := rows.Scan(&item.idx, &item.exists, &item.serviceCount); err != nil {
			rows.Close()
			return out, err
		}
		matches = append(matches, item)
		hasNew = hasNew || !item.exists
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	var total int
	if hasNew {
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM discovery_consumer_relationships").Scan(&total); err != nil {
			return out, err
		}
	}
	newForService := map[string]int{}
	for _, m := range matches {
		c := candidates[m.idx]
		if !m.exists {
			if total >= batch.ConsumerLimits.MaxConsumerRelationships || m.serviceCount+newForService[c.key.ServiceID] >= batch.ConsumerLimits.MaxConsumersPerService {
				out.unattributed[c.key] = saturatingAdd(out.unattributed[c.key], c.activity.Activity.Count)
				continue
			}
			total++
			newForService[c.key.ServiceID]++
		}
		out.accepted = append(out.accepted, c)
		out.identified[c.key] = saturatingAdd(out.identified[c.key], c.activity.Activity.Count)
	}
	return out, nil
}

func saturatingAdd(a, b int64) int64 {
	return a + min(b, math.MaxInt64-a)
}

func persistConsumerRelationships(ctx context.Context, tx *Tx, updates []consumerChange) error {
	if len(updates) == 0 {
		return nil
	}
	values := make([]string, 0, len(updates))
	args := make([]any, 0, len(updates)*7)
	for _, u := range updates {
		values = append(values, "(CAST(? AS TEXT), CAST(? AS TEXT), CAST(? AS TEXT), CAST(? AS TEXT), CAST(? AS BIGINT), CAST(? AS BIGINT), CAST(? AS BIGINT))")
		args = append(args, u.key.ServiceID, u.key.EnvironmentID, u.activity.Consumer.Name, u.activity.Consumer.Namespace,
			u.activity.Activity.First.UnixMicro(), u.activity.Activity.Last.UnixMicro(), u.activity.Activity.Count)
	}
	_, err := tx.ExecContext(ctx, `
		WITH changes(service_id, environment_id, consumer_name, consumer_namespace, first_us, last_us, discoveries) AS (VALUES `+strings.Join(values, ",")+`)
		INSERT INTO discovery_consumer_relationships
			(service_id, environment_id, consumer_name, consumer_namespace, first_discovered_at_us, last_discovered_at_us, discovery_count)
		SELECT c.service_id,c.environment_id,c.consumer_name,c.consumer_namespace,c.first_us,c.last_us,c.discoveries
		FROM changes c
		JOIN service_discovery_activity activity ON activity.service_id=c.service_id AND activity.environment_id=c.environment_id
		WHERE 1=1
		ON CONFLICT (service_id, environment_id, consumer_name, consumer_namespace) DO UPDATE SET
		first_discovered_at_us=CASE
			WHEN excluded.first_discovered_at_us < discovery_consumer_relationships.first_discovered_at_us THEN excluded.first_discovered_at_us
			ELSE discovery_consumer_relationships.first_discovered_at_us END,
		last_discovered_at_us=CASE
			WHEN excluded.last_discovered_at_us > discovery_consumer_relationships.last_discovered_at_us THEN excluded.last_discovered_at_us
			ELSE discovery_consumer_relationships.last_discovered_at_us END,
		discovery_count=`+addDiscoverySQL("discovery_consumer_relationships", "discovery_count"), args...)
	return err
}

func addDiscoverySQL(table, column string) string {
	old := table + "." + column
	next := "excluded." + column
	return "CASE WHEN " + old + " > 9223372036854775807 - " + next + " THEN 9223372036854775807 ELSE " + old + " + " + next + " END"
}
