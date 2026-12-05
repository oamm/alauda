package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

var ErrHealthReporterBinding = errors.New("health reporter is not authorized for this identity")
var ErrHealthReportRate = errors.New("health reports are limited to one batch every ten seconds")

type Observation struct {
	Name             string `json:"name"`
	TargetService    string `json:"targetService"`
	Status           string `json:"status"`
	ReasonCode       string `json:"reasonCode"`
	DurationMS       int    `json:"durationMs"`
	EvidenceLevel    string `json:"verificationLevel,omitempty"`
	TargetInstanceID string `json:"targetInstanceId,omitempty"`
	TargetEndpointID string `json:"targetEndpointId,omitempty"`
}

type ReportedObservation struct {
	Observation
	ReporterService   string    `json:"reporterService"`
	ReporterInstance  string    `json:"reporterInstance"`
	Environment       string    `json:"environment"`
	ObservedAt        time.Time `json:"observedAt"`
	ReceivedAt        time.Time `json:"receivedAt"`
	ExpiresAt         time.Time `json:"expiresAt"`
	Expired           bool      `json:"expired"`
	ExecutionSource   string    `json:"executionSource"`
	EvidenceSource    string    `json:"evidenceSource"`
	OperationalHealth string    `json:"operationalHealth"`
	Freshness         string    `json:"freshness"`
	DiagnosticMessage string    `json:"diagnosticMessage"`
}

func (r *HealthRepository) BindReporter(ctx context.Context, key, instance string, targets []string, ttl int) error {
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var environment string
	err = tx.QueryRowContext(ctx, `SELECT d.environment_id FROM application_keys k CROSS JOIN service_instances i
 JOIN service_deployments d ON d.id=i.deployment_id AND d.deleted_at IS NULL
 WHERE k.id=? AND k.enabled=TRUE AND i.id=? AND i.deleted_at IS NULL AND i.enabled=TRUE`, key, instance).Scan(&environment)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrHealthReporterBinding
	}
	if err != nil {
		return err
	}
	targets = append([]string{}, targets...)
	slices.Sort(targets)
	targets = slices.Compact(targets)
	for _, target := range targets {
		var registered bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM service_deployments d JOIN services s ON s.id=d.service_id AND s.deleted_at IS NULL
  WHERE d.service_id=? AND d.environment_id=? AND d.deleted_at IS NULL)`, target, environment).Scan(&registered); err != nil {
			return err
		}
		if !registered {
			return ErrHealthReporterBinding
		}
	}
	raw, err := json.Marshal(targets)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO health_reporter_bindings(application_key_id,instance_id,target_service_ids,evidence_ttl_seconds)
 VALUES(?,?,?,?) ON CONFLICT(application_key_id) DO UPDATE SET instance_id=excluded.instance_id,
 target_service_ids=excluded.target_service_ids,evidence_ttl_seconds=excluded.evidence_ttl_seconds
 WHERE health_reporter_bindings.instance_id<>excluded.instance_id OR health_reporter_bindings.target_service_ids IS NULL
 OR health_reporter_bindings.target_service_ids<>excluded.target_service_ids OR health_reporter_bindings.evidence_ttl_seconds<>excluded.evidence_ttl_seconds`, key, instance, string(raw), ttl)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n > 0 {
		now := time.Now().UTC().UnixMicro()
		if _, err = tx.ExecContext(ctx, "UPDATE reported_health SET expires_at_us=? WHERE application_key_id=? AND expires_at_us>?", now, key, now); err != nil {
			return err
		}
	}
	return tx.Commit()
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
	var reporter, envID, reporterServiceID string
	var targetScope sql.NullString
	var ttl int
	var previousObserved, previousReceived int64
	query := `SELECT i.id, env.id,d.service_id,b.target_service_ids,b.evidence_ttl_seconds,b.latest_report_us,b.latest_received_us FROM health_reporter_bindings b
		JOIN application_keys k ON k.id=b.application_key_id AND k.enabled=TRUE
		JOIN service_instances i ON i.id=b.instance_id AND i.deleted_at IS NULL AND i.enabled=TRUE
		JOIN service_deployments d ON d.id=i.deployment_id AND d.deleted_at IS NULL
		JOIN services s ON s.id=d.service_id AND s.deleted_at IS NULL
		JOIN environments env ON env.id=d.environment_id AND env.deleted_at IS NULL AND env.enabled=TRUE
		WHERE b.application_key_id=? AND i.name=? AND s.name=? AND env.key=?`
	query, args := appendEnvironmentAccess(ctx, query, "env.id", []any{key, instance, source, environment})
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&reporter, &envID, &reporterServiceID, &targetScope, &ttl, &previousObserved, &previousReceived); err != nil {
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
	var targets []string
	if targetScope.Valid && json.Unmarshal([]byte(targetScope.String), &targets) != nil {
		return 0, ErrHealthReporterBinding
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
		if serviceID != reporterServiceID && (targetScope.Valid && !slices.Contains(targets, serviceID) || !targetScope.Valid && check.EvidenceLevel != "") {
			return 0, ErrHealthReporterBinding
		}
		if check.TargetInstanceID != "" {
			var valid bool
			query := `SELECT EXISTS(SELECT 1 FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id AND d.deleted_at IS NULL
			 WHERE i.id=? AND i.enabled=TRUE AND i.deleted_at IS NULL AND d.service_id=? AND d.environment_id=?
			 AND (?='' OR EXISTS(SELECT 1 FROM endpoints e WHERE e.id=? AND e.instance_id=i.id AND e.enabled=TRUE AND e.deleted_at IS NULL)))`
			if err = tx.QueryRowContext(ctx, query, check.TargetInstanceID, serviceID, envID, check.TargetEndpointID, check.TargetEndpointID).Scan(&valid); err != nil {
				return 0, err
			}
			if !valid {
				return 0, ErrHealthReporterBinding
			}
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO reported_health
			(application_key_id, reporter_instance_id, target_service_id, environment_id, check_name, status, reason_code, duration_ms, observed_at_us, received_at_us, expires_at_us,evidence_level,target_instance_id,target_endpoint_id)
			SELECT ?,?,?,?,?,?,?,?,?,?,?,?,?,?
			WHERE (SELECT COUNT(*) FROM reported_health WHERE application_key_id=?)<128
			   OR EXISTS(SELECT 1 FROM reported_health WHERE application_key_id=? AND reporter_instance_id=? AND target_service_id=? AND check_name=?)
			ON CONFLICT(application_key_id,reporter_instance_id,target_service_id,check_name) DO UPDATE SET
				status=excluded.status, reason_code=excluded.reason_code, duration_ms=excluded.duration_ms, observed_at_us=excluded.observed_at_us,
				received_at_us=excluded.received_at_us, expires_at_us=excluded.expires_at_us,evidence_level=excluded.evidence_level,
				target_instance_id=excluded.target_instance_id,target_endpoint_id=excluded.target_endpoint_id
			WHERE excluded.observed_at_us > reported_health.observed_at_us`,
			key, reporter, serviceID, envID, check.Name, check.Status, check.ReasonCode, check.DurationMS,
			observed.UnixMicro(), received.UnixMicro(), observed.Add(time.Duration(ttl)*time.Second).UnixMicro(), check.EvidenceLevel, check.TargetInstanceID, check.TargetEndpointID, key, key, reporter, serviceID, check.Name)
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

func (r *HealthRepository) ReportedObservations(ctx context.Context, serviceID, environmentID string, now time.Time) ([]ReportedObservation, error) {
	query := `SELECT h.check_name,t.name,h.status,h.reason_code,h.duration_ms,s.name,i.name,env.key,h.observed_at_us,h.received_at_us,h.expires_at_us,h.evidence_level,h.target_instance_id,h.target_endpoint_id
		FROM reported_health h JOIN application_keys k ON k.id=h.application_key_id AND k.enabled=TRUE JOIN services t ON t.id=h.target_service_id AND t.deleted_at IS NULL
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
		if err := rows.Scan(&item.Name, &item.TargetService, &item.Status, &item.ReasonCode, &item.DurationMS, &item.ReporterService, &item.ReporterInstance, &item.Environment, &observed, &received, &expires, &item.EvidenceLevel, &item.TargetInstanceID, &item.TargetEndpointID); err != nil {
			return nil, err
		}
		item.ObservedAt, item.ReceivedAt, item.ExpiresAt = time.UnixMicro(observed).UTC(), time.UnixMicro(received).UTC(), time.UnixMicro(expires).UTC()
		item.Expired, item.ExecutionSource = !now.Before(item.ExpiresAt), "Reported"
		item.EvidenceSource, item.Freshness = "Application", "Fresh"
		if item.Expired {
			item.Status, item.ReasonCode, item.Freshness = "Unknown", "ResultExpired", "Stale"
		}
		item.OperationalHealth = item.Status
		item.DiagnosticMessage = reportedDiagnosticMessage(item.ReasonCode)
		result = append(result, item)
	}
	return result, rows.Err()
}

func reportedDiagnosticMessage(reason string) string {
	switch reason {
	case "Success":
		return "The application reported a successful operational check."
	case "ReportedFailure":
		return "The application reported a failed operational check."
	case "ReportedDegradation":
		return "The application reported degraded operational health."
	case "ResultExpired":
		return "The application observation has expired."
	case "NoObservation":
		return "The application reported insufficient operational evidence."
	default:
		return "The application reported an operational observation with the specified diagnostic code."
	}
}
