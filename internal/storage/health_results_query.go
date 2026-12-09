package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type HealthResultsQuery struct {
	Outcome                                                                                   string
	ExecutionSource                                                                           string
	From, To, Search, ServiceID, EnvironmentID, InstanceID, EndpointID, CheckID, Type, Status string
	Port, PageSize, Offset                                                                    int
	Oldest                                                                                    bool
	AllowedEnvironmentIDs                                                                     []string
	EvidenceChecks                                                                            []string
}

type HealthResultRecord struct {
	ID              string            `json:"id"`
	Timestamp       string            `json:"timestamp"`
	ServiceID       string            `json:"serviceId"`
	Service         string            `json:"service"`
	EnvironmentID   string            `json:"environmentId"`
	Environment     string            `json:"environment"`
	InstanceID      string            `json:"instanceId"`
	Instance        string            `json:"instance"`
	EndpointID      string            `json:"endpointId"`
	Endpoint        string            `json:"endpoint"`
	Kind            int32             `json:"kind"`
	Port            int32             `json:"port"`
	Address         string            `json:"address"`
	CheckID         string            `json:"checkId"`
	Check           string            `json:"check"`
	Type            string            `json:"type"`
	Path            string            `json:"path"`
	ExpectedStatus  string            `json:"expectedStatus"`
	Success         bool              `json:"success"`
	LatencyMS       *int32            `json:"latencyMs"`
	StatusCode      *int32            `json:"statusCode"`
	ErrorType       string            `json:"errorType"`
	ErrorMessage    string            `json:"errorMessage"`
	Metadata        map[string]string `json:"metadata,omitempty"`
	ExecutionSource string            `json:"executionSource,omitempty"`
	Outcome         string            `json:"outcome"`
}

func (r *HealthRepository) QueryHealthResults(ctx context.Context, q HealthResultsQuery) ([]HealthResultRecord, string, error) {
	return r.queryHealthResults(ctx, q, nil)
}

func (r *HealthRepository) HealthResultsWithSummary(ctx context.Context, q HealthResultsQuery) ([]HealthResultRecord, string, OutcomeCounts, error) {
	var counts OutcomeCounts
	items, next, err := r.queryHealthResults(ctx, q, &counts)
	return items, next, counts, err
}

func (r *HealthRepository) queryHealthResults(ctx context.Context, q HealthResultsQuery, counts *OutcomeCounts) ([]HealthResultRecord, string, error) {
	const address = `COALESCE(json_extract(hr.metadata,'$.registryTargetAddress'),si.address,'')`
	const port = `COALESCE(CAST(json_extract(hr.metadata,'$.registryTargetPort') AS INTEGER),e.port,si.port,0)`
	where := []string{"1 = 1"}
	args := []any{}
	for _, filter := range []struct{ column, value string }{
		{"d.service_id", q.ServiceID}, {"env.id", q.EnvironmentID}, {"hr.instance_id", q.InstanceID},
		{"e.id", q.EndpointID}, {"hr.health_check_id", q.CheckID}, {"hc.type", q.Type},
	} {
		if filter.value != "" {
			where = append(where, filter.column+" = ?")
			args = append(args, filter.value)
		}
	}
	if q.Search != "" {
		term := "%" + strings.ToLower(q.Search) + "%"
		where = append(where, `(LOWER(s.name) LIKE ? OR LOWER(s.display_name) LIKE ? OR LOWER(env.name) LIKE ? OR LOWER(si.name) LIKE ? OR LOWER(`+address+`) LIKE ? OR LOWER(e.name) LIKE ? OR LOWER(hc.name) LIKE ? OR LOWER(COALESCE(hr.error_message, '')) LIKE ? OR CAST(`+port+` AS TEXT) LIKE ?)`)
		for range 9 {
			args = append(args, term)
		}
	}
	if q.From != "" {
		from, err := time.Parse(time.RFC3339Nano, q.From)
		if err != nil {
			return nil, "", err
		}
		where = append(where, "julianday(hr.timestamp) >= julianday(?)", evidenceTimeSQL("hr.timestamp")+" >= ?")
		args = append(args, from.UTC().Format(time.RFC3339Nano), evidenceTimeKey(from))
	}
	if q.To != "" {
		to, err := time.Parse(time.RFC3339Nano, q.To)
		if err != nil {
			return nil, "", err
		}
		where = append(where, "julianday(hr.timestamp) <= julianday(?)", evidenceTimeSQL("hr.timestamp")+" < ?")
		args = append(args, to.UTC().Format(time.RFC3339Nano), evidenceTimeKey(to))
	}
	if q.Port > 0 {
		where = append(where, port+" = ?")
		args = append(args, q.Port)
	}
	if q.Outcome != "" {
		where = append(where, monitoringOutcomeSQL+" = ?")
		args = append(args, q.Outcome)
	}
	const executionSource = "NULLIF(json_extract(hr.metadata,'$.executionSource'),'')"
	if q.ExecutionSource != "" {
		where = append(where, executionSource+" = ?")
		args = append(args, q.ExecutionSource)
	}
	if q.Status != "" {
		where = append(where, healthResultStatusSQL+" = ?")
		args = append(args, q.Status)
	}
	if len(q.AllowedEnvironmentIDs) > 0 {
		marks := make([]string, len(q.AllowedEnvironmentIDs))
		for i, id := range q.AllowedEnvironmentIDs {
			marks[i] = "?"
			args = append(args, id)
		}
		where = append(where, "env.id IN ("+strings.Join(marks, ",")+")")
	}
	if len(q.EvidenceChecks) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(q.EvidenceChecks)), ",")
		where = append(where, "hc.id IN ("+marks+")", completedEvidenceSQL, statusMeasurementSQL("hc.measurement_started_at"),
			statusPublicationSQL(evidencePublishedAtSQL))
		for _, id := range q.EvidenceChecks {
			args = append(args, id)
		}
	}
	order := "DESC"
	if q.Oldest {
		order = "ASC"
	}
	if q.PageSize < 1 || q.PageSize > 100 {
		q.PageSize = 25
	}
	if q.Offset < 0 {
		q.Offset = 0
	}
	filtered := ` FROM health_results hr JOIN health_checks hc ON hc.id=hr.health_check_id
	 LEFT JOIN service_instances si ON si.id=hr.instance_id LEFT JOIN service_deployments d ON d.id=si.deployment_id
	 LEFT JOIN services s ON s.id=COALESCE(json_extract(hr.metadata,'$.registryServiceId'),d.service_id)
	 JOIN environments env ON env.id=COALESCE(NULLIF(json_extract(hr.metadata,'$.registryEnvironmentId'),''),d.environment_id)
	 LEFT JOIN endpoints e ON e.id=COALESCE(json_extract(hr.metadata,'$.registryEndpointId'),CASE WHEN hc.measurement_started_at IS NULL THEN hc.endpoint_id END)
	 WHERE ` + strings.Join(where, " AND ")
	if counts != nil {
		rows, err := r.db.Query(ctx, `SELECT (`+monitoringOutcomeSQL+`) AS outcome, COUNT(*)`+filtered+` GROUP BY outcome`, args...)
		if err != nil {
			return nil, "", err
		}
		for rows.Next() {
			var outcome string
			var count int
			if err := rows.Scan(&outcome, &count); err != nil {
				rows.Close()
				return nil, "", err
			}
			switch outcome {
			case "Passed":
				counts.Passed = count
			case "Failed":
				counts.Failed = count
			case "Blocked":
				counts.Blocked = count
			case "NotExecuted":
				counts.NotExecuted = count
			default:
				counts.Unknown = count
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, "", err
		}
	}
	query := `SELECT hr.id, hr.timestamp, COALESCE(s.id,''), COALESCE(NULLIF(s.display_name,''),s.name,''), env.id, env.name,
	 COALESCE(si.id,''), COALESCE(si.name,''), COALESCE(e.id,''), COALESCE(e.name,''), COALESCE(e.kind,0), ` + port + `, ` + address + `,
	 hc.id, hc.name, hc.type, CASE WHEN hc.measurement_started_at IS NULL THEN hc.metadata ELSE '{}' END,
	 COALESCE(json_extract(hr.metadata,'$.registryTargetPath'),e.path,''), hr.success, hr.latency_ms, hr.status_code, COALESCE(hr.error_type,''), COALESCE(hr.error_message,''), hr.metadata, ` + monitoringOutcomeSQL + filtered +
		" ORDER BY julianday(hr.timestamp) " + order + ", " + evidenceTimeSQL("hr.timestamp") + " " + order + ", hr.id " + order + " LIMIT ? OFFSET ?"
	args = append(args, q.PageSize+1, q.Offset)
	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	items := []HealthResultRecord{}
	for rows.Next() {
		var item HealthResultRecord
		var metadata, resultMetadata string
		var latency, status sql.NullInt32
		if err := rows.Scan(&item.ID, &item.Timestamp, &item.ServiceID, &item.Service, &item.EnvironmentID, &item.Environment, &item.InstanceID, &item.Instance, &item.EndpointID, &item.Endpoint, &item.Kind, &item.Port, &item.Address, &item.CheckID, &item.Check, &item.Type, &metadata, &item.Path, &item.Success, &latency, &status, &item.ErrorType, &item.ErrorMessage, &resultMetadata, &item.Outcome); err != nil {
			return nil, "", err
		}
		if latency.Valid {
			item.LatencyMS = &latency.Int32
		}
		if status.Valid {
			item.StatusCode = &status.Int32
		}
		var fields map[string]string
		_ = json.Unmarshal([]byte(metadata), &fields)
		_ = json.Unmarshal([]byte(resultMetadata), &item.Metadata)
		if source := item.Metadata["executionSource"]; source == "Core" || source == "Agent" {
			item.ExecutionSource = source
		}
		if _, recorded := item.Metadata["registryTargetPath"]; !recorded && fields["path"] != "" {
			item.Path = fields["path"]
		}
		if expected, recorded := item.Metadata["registryTargetExpectedStatus"]; recorded {
			item.ExpectedStatus = expected
		} else {
			item.ExpectedStatus = fields["expectedStatus"]
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	next := ""
	if len(items) > q.PageSize {
		items = items[:q.PageSize]
		next = fmt.Sprint(q.Offset + q.PageSize)
	}
	return items, next, nil
}
