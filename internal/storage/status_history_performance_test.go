package storage

import (
	"context"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

func TestPostgresServiceStatusHistoryWithinRequestDeadline(t *testing.T) {
	ctx := t.Context()
	db := postgresContractDB(t, ctx)
	instance := createTestHealthInstance(t, ctx, db)
	repo := NewHealthRepository(db)
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	const records = 12000
	for _, check := range []struct {
		name string
		kind v1.HealthCheckType
	}{
		{"PostgreSQL", v1.HealthCheckType_HEALTH_CHECK_TYPE_POSTGRES},
		{"Redis", v1.HealthCheckType_HEALTH_CHECK_TYPE_REDIS},
	} {
		check, err := repo.CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{
			InstanceId: instance.Id, Name: check.name, Type: check.kind, Enabled: true, IntervalSeconds: 40, TimeoutSeconds: 3,
		})
		if err != nil {
			t.Fatal(err)
		}
		// Reproduce a mix of pre-upgrade evidence and newer observations with cadence.
		if _, err := db.Exec(ctx, `INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success,metadata)
			SELECT check_id || '-' || n,check_id,instance_id,
			to_char((CAST(? AS TIMESTAMP)-n*INTERVAL '40 seconds'),'YYYY-MM-DD"T"HH24:MI:SS"Z"'),
			(n<=2160 OR n%8<>0),
			jsonb_build_object('operationalHealth',CASE WHEN n<=2160 OR n%8<>0 THEN 'Healthy' ELSE 'Unknown' END,
			'checkOutcome',CASE WHEN n<=2160 OR n%8<>0 THEN 'Passed' ELSE 'Blocked' END,
			'monitorIntervalSeconds',CASE WHEN n<=1080 THEN '40' ELSE NULL END,
			'diagnostics',repeat(md5(check_id || n),96))::text
			FROM (SELECT CAST(? AS TEXT) AS check_id,CAST(? AS TEXT) AS instance_id) scope
			CROSS JOIN generate_series(1,CAST(? AS INTEGER)) n`, now.Format(time.RFC3339Nano), check.Id, instance.Id, records); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(ctx, `ANALYZE health_results`); err != nil {
		t.Fatal(err)
	}
	// Exercise PostgreSQL's expensive compilation path even when fixture statistics
	// keep the estimated query cost below the default JIT thresholds.
	db.db.SetMaxOpenConns(1)
	for _, setting := range []string{
		"SET jit = on", "SET jit_above_cost = 0", "SET jit_inline_above_cost = 0", "SET jit_optimize_above_cost = 0",
	} {
		if _, err := db.Exec(ctx, setting); err != nil {
			t.Fatal(err)
		}
	}
	for _, window := range []struct {
		key     string
		buckets int
		records int
	}{
		{"24h", 24, 2160}, {"30d", 30, records},
	} {
		t.Run(window.key, func(t *testing.T) {
			started := time.Now()
			queryCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			defer cancel()
			items, limited, err := db.ServiceStatus(queryCtx, StatusFilter{AllMonitored: true, Range: window.key}, now)
			t.Logf("PostgreSQL %s history query took %s", window.key, time.Since(started).Round(time.Millisecond))
			if err != nil || limited || len(items) != 2 {
				t.Fatalf("history snapshot items=%d limited=%v err=%v", len(items), limited, err)
			}
			for _, item := range items {
				if item.Status != StatusOperational || len(item.Days) != window.buckets || item.RecordedResults != window.records ||
					item.ConclusiveResults == 0 || item.CheckSuccessRate == nil || *item.CheckSuccessRate != 100 {
					t.Fatalf("%s: status=%s buckets=%d recorded=%d conclusive=%d success=%v", item.Name, item.Status, len(item.Days), item.RecordedResults, item.ConclusiveResults, item.CheckSuccessRate)
				}
			}
		})
	}
	var jit string
	if err := db.QueryRow(ctx, "SHOW jit").Scan(&jit); err != nil || jit != "on" {
		t.Fatalf("history query changed the pooled session's JIT setting: %q, %v", jit, err)
	}
}
