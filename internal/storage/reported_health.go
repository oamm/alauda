package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

var ErrHealthReporterBinding = errors.New("health reporter is not authorized for this identity")
var ErrHealthReportRate = errors.New("health reports are limited to one batch every ten seconds")

type Observation struct {
	Name          string `json:"name"`
	TargetService string `json:"targetService"`
	Status        string `json:"status"`
	ReasonCode    string `json:"reasonCode"`
	DurationMS    int    `json:"durationMs"`
}

type ReportedObservation struct {
	Observation
	ReporterService  string    `json:"reporterService"`
	ReporterInstance string    `json:"reporterInstance"`
	Environment      string    `json:"environment"`
	ObservedAt       time.Time `json:"observedAt"`
	ReceivedAt       time.Time `json:"receivedAt"`
	ExpiresAt        time.Time `json:"expiresAt"`
	Expired          bool      `json:"expired"`
	ExecutionSource  string    `json:"executionSource"`
}

func (r *HealthRepository) BindReporter(ctx context.Context, key, instance string) error {
	res, err := r.db.Exec(ctx, `INSERT INTO health_reporter_bindings (application_key_id,instance_id)
		SELECT k.id,i.id FROM application_keys k CROSS JOIN service_instances i
		WHERE k.id=? AND k.enabled=TRUE AND i.id=? AND i.deleted_at IS NULL
		ON CONFLICT(application_key_id) DO UPDATE SET instance_id=excluded.instance_id,
		latest_report_us=0,latest_received_us=0
		WHERE health_reporter_bindings.instance_id<>excluded.instance_id`, key, instance)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var bound string
		err := r.db.QueryRow(ctx, "SELECT instance_id FROM health_reporter_bindings WHERE application_key_id=?", key).Scan(&bound)
		if err == nil && bound == instance {
			return nil
		}
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		return ErrHealthReporterBinding
	}
	return nil
}

func (r *HealthRepository) RecordObservations(ctx context.Context, key, source, instance, environment string, observed, received time.Time, checks []Observation) (int, error) {
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// Row lock serializes cardinality admission and binding changes for this key.
	res, err := tx.ExecContext(ctx, `UPDATE health_reporter_bindings SET instance_id=instance_id WHERE application_key_id=?`, key)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n != 1 {
		return 0, ErrHealthReporterBinding
	}
	var reporter, envID string
	var previousObserved, previousReceived int64
	query := `SELECT i.id, env.id,b.latest_report_us,b.latest_received_us FROM health_reporter_bindings b
		JOIN service_instances i ON i.id=b.instance_id AND i.deleted_at IS NULL AND i.enabled=TRUE
		JOIN service_deployments d ON d.id=i.deployment_id AND d.deleted_at IS NULL
		JOIN services s ON s.id=d.service_id AND s.deleted_at IS NULL
		JOIN environments env ON env.id=d.environment_id AND env.deleted_at IS NULL AND env.enabled=TRUE
		WHERE b.application_key_id=? AND i.name=? AND s.name=? AND env.key=?`
	query, args := appendEnvironmentAccess(ctx, query, "env.id", []any{key, instance, source, environment})
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&reporter, &envID, &previousObserved, &previousReceived); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, ErrHealthReporterBinding
		}
		return 0, err
	}
	if observed.UnixMicro() <= previousObserved {
		return 0, nil
	}
	if received.UnixMicro()-previousReceived < (10 * time.Second).Microseconds() {
		return 0, ErrHealthReportRate
	}
	accepted := 0
	for _, check := range checks {
		var serviceID string
		if err := tx.QueryRowContext(ctx, `SELECT s.id FROM services s JOIN service_deployments d ON d.service_id=s.id
			WHERE s.name=? AND s.deleted_at IS NULL AND d.environment_id=? AND d.deleted_at IS NULL`, check.TargetService, envID).Scan(&serviceID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return 0, ErrHealthReporterBinding
			}
			return 0, err
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO reported_health
			(application_key_id, reporter_instance_id, target_service_id, environment_id, check_name, status, reason_code, duration_ms, observed_at_us, received_at_us, expires_at_us)
			SELECT ?,?,?,?,?,?,?,?,?,?,?
			WHERE (SELECT COUNT(*) FROM reported_health WHERE application_key_id=?)<128
			   OR EXISTS(SELECT 1 FROM reported_health WHERE application_key_id=? AND reporter_instance_id=? AND target_service_id=? AND check_name=?)
			ON CONFLICT(application_key_id,reporter_instance_id,target_service_id,check_name) DO UPDATE SET
				status=excluded.status, reason_code=excluded.reason_code, duration_ms=excluded.duration_ms, observed_at_us=excluded.observed_at_us,
				received_at_us=excluded.received_at_us, expires_at_us=excluded.expires_at_us
			WHERE excluded.observed_at_us > reported_health.observed_at_us`,
			key, reporter, serviceID, envID, check.Name, check.Status, check.ReasonCode, check.DurationMS,
			observed.UnixMicro(), received.UnixMicro(), observed.Add(5*time.Minute).UnixMicro(), key, key, reporter, serviceID, check.Name)
		if err != nil {
			return 0, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, err
		}
		accepted += int(n)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE health_reporter_bindings SET latest_report_us=?,latest_received_us=? WHERE application_key_id=?`,
		observed.UnixMicro(), received.UnixMicro(), key); err != nil {
		return 0, err
	}
	return accepted, tx.Commit()
}

func (r *HealthRepository) PruneReportedHealth(ctx context.Context, olderThan time.Time) (int64, error) {
	result, err := r.db.Exec(ctx, "DELETE FROM reported_health WHERE received_at_us<?", olderThan.UnixMicro())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (r *HealthRepository) ReportedObservations(ctx context.Context, serviceID, environmentID string, now time.Time) ([]ReportedObservation, error) {
	query := `SELECT h.check_name,t.name,h.status,h.reason_code,h.duration_ms,s.name,i.name,env.key,h.observed_at_us,h.received_at_us,h.expires_at_us
		FROM reported_health h JOIN services t ON t.id=h.target_service_id AND t.deleted_at IS NULL
		JOIN service_instances i ON i.id=h.reporter_instance_id AND i.deleted_at IS NULL
		JOIN service_deployments d ON d.id=i.deployment_id AND d.deleted_at IS NULL AND d.environment_id=h.environment_id
		JOIN services s ON s.id=d.service_id AND s.deleted_at IS NULL
		JOIN environments env ON env.id=h.environment_id AND env.deleted_at IS NULL
		WHERE h.target_service_id=?`
	args := []any{serviceID}
	if environmentID != "" {
		query += " AND h.environment_id=?"
		args = append(args, environmentID)
	}
	query, args = appendEnvironmentAccess(ctx, query, "h.environment_id", args)
	rows, err := r.db.Query(ctx, query+" ORDER BY h.observed_at_us DESC,h.application_key_id,h.reporter_instance_id,h.check_name LIMIT 100", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ReportedObservation{}
	for rows.Next() {
		var item ReportedObservation
		var observed, received, expires int64
		if err := rows.Scan(&item.Name, &item.TargetService, &item.Status, &item.ReasonCode, &item.DurationMS, &item.ReporterService, &item.ReporterInstance, &item.Environment, &observed, &received, &expires); err != nil {
			return nil, err
		}
		item.ObservedAt, item.ReceivedAt, item.ExpiresAt = time.UnixMicro(observed).UTC(), time.UnixMicro(received).UTC(), time.UnixMicro(expires).UTC()
		item.Expired, item.ExecutionSource = !now.Before(item.ExpiresAt), "Reported"
		if item.Expired {
			item.Status, item.ReasonCode = "Unknown", "ResultExpired"
		}
		result = append(result, item)
	}
	return result, rows.Err()
}
