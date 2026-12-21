package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

func readDirectHealthState(ctx context.Context, tx transaction, checkID string) (*v1.HealthStateView, error) {
	var status string
	state := &v1.HealthStateView{}
	err := tx.QueryRowContext(ctx, "SELECT status,failures,successes FROM health_check_evaluations WHERE check_id=?", checkID).
		Scan(&status, &state.ConsecutiveFailures, &state.ConsecutiveSuccesses)
	if err != nil {
		return nil, err
	}
	switch status {
	case "Healthy":
		state.CurrentState = v1.HealthState_HEALTH_STATE_HEALTHY
	case "Degraded":
		state.CurrentState = v1.HealthState_HEALTH_STATE_DEGRADED
	case "Unhealthy":
		state.CurrentState = v1.HealthState_HEALTH_STATE_UNHEALTHY
	default:
		state.CurrentState = v1.HealthState_HEALTH_STATE_UNKNOWN
	}
	return state, nil
}

// Both source assignment and Core claiming lock the same check on PostgreSQL.
// SQLite serializes the conditional writes at the database level.
func lockCheckSource(ctx context.Context, tx *Tx, id string) error {
	if tx.provider != "postgres" {
		return nil
	}
	var locked string
	return tx.QueryRowContext(ctx, "SELECT id FROM health_checks WHERE id=? FOR UPDATE", id).Scan(&locked)
}

func (r *HealthRepository) IsAgentCheck(ctx context.Context, checkID string) (bool, error) {
	id, err := r.db.CheckAgent(ctx, checkID)
	return id != "", err
}

// ClaimHealthCheck serializes execution across workers and Core replicas.
func (r *HealthRepository) ClaimHealthCheck(ctx context.Context, check *v1.HealthCheck, scheduled bool) (func(), bool, error) {
	now := time.Now().UTC()
	token := uuid.NewString()
	query := `INSERT INTO health_check_leases(check_id,holder,expires_at_us)
		SELECT id,?,? FROM health_checks hc WHERE id=? AND hc.enabled=TRUE AND hc.deleted_at IS NULL AND hc.execution_agent_id IS NULL AND hc.agent_authorized_until<=?`
	args := []any{token, now.Add(time.Duration(max(5, check.TimeoutSeconds))*time.Second + 30*time.Second).UnixMicro(), check.Id, now.UnixMilli()}
	if revision := check.Metadata["_registryRevision"]; revision != "" {
		query += " AND hc.updated_at=?"
		args = append(args, revision)
	}
	if scheduled {
		query += ` AND NOT EXISTS (SELECT 1 FROM health_results result WHERE result.health_check_id=hc.id AND julianday(result.timestamp)>julianday(?)
		 AND (hc.measurement_started_at IS NULL OR julianday(result.timestamp)>=julianday(hc.measurement_started_at)))`
		args = append(args, now.Add(-health.ScheduleDelay(check)).Format(time.RFC3339Nano))
	}
	query += ` ON CONFLICT(check_id) DO UPDATE SET holder=excluded.holder,expires_at_us=excluded.expires_at_us WHERE health_check_leases.expires_at_us<=?`
	args = append(args, now.UnixMicro())
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	if err = lockCheckSource(ctx, tx, check.Id); errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return nil, false, err
	}
	n, err := res.RowsAffected()
	if err != nil || n == 0 {
		return nil, false, err
	}
	if err = tx.Commit(); err != nil {
		return nil, false, err
	}
	return func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_, _ = r.db.Exec(cleanup, "DELETE FROM health_check_leases WHERE check_id=? AND holder=?", check.Id, token)
	}, true, nil
}

func updateHealthEvaluation(ctx context.Context, tx transaction, check *v1.HealthCheck, result *v1.HealthResult) error {
	status := result.Metadata["operationalHealth"]
	if status == "" {
		if check.DirectTarget == nil {
			return nil
		}
		status = "Unhealthy"
		if result.GetSuccess() {
			status = "Healthy"
		}
		if result.GetMetadata()["status"] == "Unknown" {
			status = "Unknown"
		}
	}
	prior := "Unknown"
	var failures, successes int32
	err := tx.QueryRowContext(ctx, "SELECT status, failures, successes FROM health_check_evaluations WHERE check_id=?", check.Id).Scan(&prior, &failures, &successes)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	switch status {
	case "Healthy":
		failures = 0
		successes = min(successes+1, max(1, check.SuccessesBeforeHealthy))
		if prior == "Unknown" || successes >= max(1, check.SuccessesBeforeHealthy) {
			prior = "Healthy"
		}
	case "Unknown":
		prior = "Unknown"
		failures, successes = 0, 0
	default:
		successes = 0
		failures = min(failures+1, max(1, check.FailuresBeforeUnhealthy))
		if failures >= max(1, check.FailuresBeforeUnhealthy) {
			prior = status
			if check.Metadata["impact"] == "warning" && prior == "Unhealthy" {
				prior = "Degraded"
			}
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO health_check_evaluations(check_id,status,failures,successes) VALUES(?,?,?,?)
		ON CONFLICT(check_id) DO UPDATE SET status=excluded.status,failures=excluded.failures,successes=excluded.successes
		WHERE health_check_evaluations.status IS DISTINCT FROM excluded.status
		   OR health_check_evaluations.failures IS DISTINCT FROM excluded.failures
		   OR health_check_evaluations.successes IS DISTINCT FROM excluded.successes`,
		check.Id, prior, failures, successes)
	return err
}
