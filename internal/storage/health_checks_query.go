package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/company/service-registry/internal/health"
	"strings"
)

type HealthChecksQuery struct {
	Search                string
	ServiceID             string
	EnvironmentID         string
	InstanceID            string
	EndpointID            string
	Enabled               *bool
	LatestStatus          string
	TargetSource          string
	Page                  int
	PageSize              int
	AllowedEnvironmentIDs []string
}

type HealthCheckRecord struct {
	ID                      string           `json:"id"`
	Name                    string           `json:"name"`
	Enabled                 bool             `json:"enabled"`
	Type                    string           `json:"type"`
	IntervalSeconds         int32            `json:"intervalSeconds"`
	TimeoutSeconds          int32            `json:"timeoutSeconds"`
	FailuresBeforeUnhealthy int32            `json:"failuresBeforeUnhealthy"`
	SuccessesBeforeHealthy  int32            `json:"successesBeforeHealthy"`
	Description             string           `json:"description"`
	Path                    string           `json:"path"`
	ExpectedStatus          string           `json:"expectedStatus"`
	ServiceID               string           `json:"serviceId"`
	Service                 string           `json:"service"`
	EnvironmentID           string           `json:"environmentId"`
	Environment             string           `json:"environment"`
	InstanceID              string           `json:"instanceId"`
	Instance                string           `json:"instance"`
	Address                 string           `json:"address"`
	EndpointID              string           `json:"endpointId"`
	Endpoint                string           `json:"endpoint"`
	Kind                    string           `json:"kind"`
	Port                    int32            `json:"port"`
	LatestStatus            string           `json:"latestStatus"`
	LatestResultAt          string           `json:"latestResultAt"`
	LatestDurationMs        *int32           `json:"latestDurationMs"`
	LatestStatusCode        *int32           `json:"latestStatusCode"`
	LatestError             string           `json:"latestError"`
	LatestEvidence          *health.Evidence `json:"latestEvidence,omitempty"`
	LatestReasonCode        string           `json:"latestReasonCode,omitempty"`
	TargetSource            string           `json:"targetSource"`
	ExecutionSource         string           `json:"executionSource"`
}

type HealthChecksQueryResult struct {
	Items    []HealthCheckRecord `json:"items"`
	Total    int                 `json:"total"`
	Page     int                 `json:"page"`
	PageSize int                 `json:"pageSize"`
}

func (r *HealthRepository) QueryHealthChecks(ctx context.Context, q HealthChecksQuery) (HealthChecksQueryResult, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PageSize != 25 && q.PageSize != 50 && q.PageSize != 100 {
		q.PageSize = 25
	}
	base, args, err := healthChecksQuerySQL(q)
	if err != nil {
		return HealthChecksQueryResult{}, err
	}
	var total int
	if err := r.db.QueryRow(ctx, "SELECT COUNT(*) FROM ("+base+")", args...).Scan(&total); err != nil {
		return HealthChecksQueryResult{}, err
	}
	args = append(args, q.PageSize, (q.Page-1)*q.PageSize)
	rows, err := r.db.QueryContext(ctx, base+" ORDER BY hc.name COLLATE NOCASE ASC, hc.id ASC LIMIT ? OFFSET ?", args...)
	if err != nil {
		return HealthChecksQueryResult{}, err
	}
	defer rows.Close()
	items := make([]HealthCheckRecord, 0, q.PageSize)
	for rows.Next() {
		var item HealthCheckRecord
		var enabled bool
		var latestStatus, latestAt, latestError, rawMetadata sql.NullString
		var latestDuration, latestCode sql.NullInt64
		if err := rows.Scan(&item.ID, &item.Name, &enabled, &item.Type, &item.IntervalSeconds, &item.TimeoutSeconds,
			&item.FailuresBeforeUnhealthy, &item.SuccessesBeforeHealthy, &item.Description, &item.Path, &item.ExpectedStatus,
			&item.ServiceID, &item.Service, &item.EnvironmentID, &item.Environment, &item.InstanceID, &item.Instance, &item.Address,
			&item.EndpointID, &item.Endpoint, &item.Kind, &item.Port, &latestStatus, &latestAt, &latestDuration, &latestCode, &latestError, &item.LatestReasonCode, &rawMetadata,
			&item.TargetSource, &item.ExecutionSource); err != nil {
			return HealthChecksQueryResult{}, err
		}
		var metadata map[string]string
		if rawMetadata.Valid && json.Unmarshal([]byte(rawMetadata.String), &metadata) == nil {
			item.LatestEvidence = health.EvidenceFromMetadata(metadata)
		}
		item.Enabled = enabled
		item.LatestStatus = "unknown"
		if latestStatus.Valid {
			item.LatestStatus = latestStatus.String
		}
		if latestAt.Valid {
			item.LatestResultAt = latestAt.String
		}
		if latestDuration.Valid {
			v := int32(latestDuration.Int64)
			item.LatestDurationMs = &v
		}
		if latestCode.Valid {
			v := int32(latestCode.Int64)
			item.LatestStatusCode = &v
		}
		if latestError.Valid {
			item.LatestError = latestError.String
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return HealthChecksQueryResult{}, err
	}
	return HealthChecksQueryResult{Items: items, Total: total, Page: q.Page, PageSize: q.PageSize}, nil
}

const healthResultStatusSQL = `CASE WHEN hr.error_type='policy_denied' THEN 'unknown' ELSE COALESCE(NULLIF(LOWER(json_extract(hr.metadata, '$.status')), ''), CASE WHEN hr.success = 1 THEN 'healthy' WHEN hr.success = 0 THEN 'unhealthy' ELSE 'unknown' END) END`

func healthChecksQuerySQL(q HealthChecksQuery) (string, []any, error) {
	const status = `CASE WHEN hr.id IS NULL THEN 'unknown' WHEN scope.direct THEN
		CASE WHEN NOT hc.enabled OR NOT scope.target_enabled OR CAST(strftime('%s',hr.timestamp) AS BIGINT) +
			3*hc.interval_seconds + hc.timeout_seconds +
			COALESCE(CAST(NULLIF(json_extract(hc.metadata, '$.jitterSeconds'),'') AS INTEGER),0) <
			CAST(strftime('%s','now') AS BIGINT)
			THEN 'unknown' ELSE COALESCE(LOWER(evaluation.status),` + healthResultStatusSQL + `) END ELSE ` + healthResultStatusSQL + ` END`
	const effectivePort = `COALESCE(CAST(NULLIF(json_extract(hc.metadata, '$.portOverride'),'') AS INTEGER),scope.port)`
	query := `SELECT hc.id, hc.name, hc.enabled, hc.type, hc.interval_seconds, hc.timeout_seconds,
		hc.failures_before_unhealthy, hc.successes_before_healthy, COALESCE(hc.description, ''),
		COALESCE(NULLIF(json_extract(hc.metadata, '$.path'), ''),scope.path), COALESCE(json_extract(hc.metadata, '$.expectedStatus'), ''),
		scope.service_id,scope.service_name,scope.environment_id,scope.environment_name,scope.instance_id,scope.instance_name,scope.address,
		scope.endpoint_id,scope.endpoint_name,scope.endpoint_kind,` + effectivePort + `,
		` + status + `, hr.timestamp, hr.latency_ms, hr.status_code,
		COALESCE(NULLIF(hr.error_message, ''), hr.error_type), COALESCE(json_extract(hr.metadata, '$.reasonCode'), ''),hr.metadata,
		CASE WHEN scope.direct THEN 'direct' ELSE 'registered' END,
		CASE WHEN EXISTS (SELECT 1 FROM monitoring_agents ma WHERE ma.assigned_check=hc.id) THEN 'Agent' ELSE 'Core' END
		FROM health_checks hc
		JOIN health_check_scope scope ON scope.check_id=hc.id
		LEFT JOIN health_check_evaluations evaluation ON evaluation.check_id=hc.id
		LEFT JOIN health_results hr ON hr.id = (SELECT latest.id FROM health_results latest
			WHERE latest.health_check_id=hc.id AND COALESCE(latest.instance_id,'')=scope.instance_id
			  AND (hc.measurement_started_at IS NULL OR julianday(latest.timestamp)>=julianday(hc.measurement_started_at))
			  AND COALESCE(NULLIF(json_extract(latest.metadata,'$.registryEnvironmentId'),''),scope.environment_id)=scope.environment_id
			ORDER BY julianday(latest.timestamp) DESC, latest.id DESC LIMIT 1)
		WHERE hc.deleted_at IS NULL`
	args := make([]any, 0, 8)
	if q.Search != "" {
		term := "%" + strings.ToLower(q.Search) + "%"
		query += ` AND (LOWER(hc.name) LIKE ? OR LOWER(scope.service_name) LIKE ? OR LOWER(scope.environment_name) LIKE ? OR LOWER(scope.instance_name) LIKE ? OR LOWER(scope.address) LIKE ? OR LOWER(scope.endpoint_name) LIKE ? OR CAST(` + effectivePort + ` AS TEXT) LIKE ?)`
		for range 7 {
			args = append(args, term)
		}
	}
	if q.ServiceID != "" {
		query += " AND scope.service_id = ?"
		args = append(args, q.ServiceID)
	}
	if q.EnvironmentID != "" {
		query += " AND scope.environment_id = ?"
		args = append(args, q.EnvironmentID)
	}
	if q.InstanceID != "" {
		query += " AND scope.instance_id = ?"
		args = append(args, q.InstanceID)
	}
	if q.EndpointID != "" {
		query += " AND hc.endpoint_id = ?"
		args = append(args, q.EndpointID)
	}
	if q.Enabled != nil {
		query += " AND hc.enabled = ?"
		args = append(args, *q.Enabled)
	}
	switch q.TargetSource {
	case "direct":
		query += " AND scope.direct"
	case "registered":
		query += " AND NOT scope.direct"
	case "":
	default:
		return "", nil, fmt.Errorf("invalid target source")
	}
	if q.LatestStatus != "" {
		if q.LatestStatus != "healthy" && q.LatestStatus != "unhealthy" && q.LatestStatus != "unknown" && q.LatestStatus != "degraded" {
			return "", nil, fmt.Errorf("invalid latest status")
		}
		query += " AND " + status + " = ?"
		args = append(args, q.LatestStatus)
	}
	if len(q.AllowedEnvironmentIDs) > 0 {
		placeholders := make([]string, len(q.AllowedEnvironmentIDs))
		for i := range placeholders {
			placeholders[i] = "?"
			args = append(args, q.AllowedEnvironmentIDs[i])
		}
		query += " AND scope.environment_id IN (" + strings.Join(placeholders, ",") + ")"
	}
	return query, args, nil
}
