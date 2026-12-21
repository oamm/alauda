package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"strconv"
	"strings"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type HealthRepository struct {
	db              *Database
	alertDispatcher AlertDispatcher
}

type HealthCheckTarget struct {
	DueAt         time.Time
	EnvironmentID string
	ServiceID     string
	Check         *registryv1.HealthCheck
	Address       string
	Port          int32
	Path          string
}

func NewHealthRepository(db *Database) *HealthRepository {
	return &HealthRepository{db: db}
}

func NewHealthRepositoryWithAlerts(db *Database, dispatcher AlertDispatcher) *HealthRepository {
	return &HealthRepository{db: db, alertDispatcher: dispatcher}
}

func (r *HealthRepository) CreateHealthCheck(ctx context.Context, req *registryv1.CreateHealthCheckRequest) (*registryv1.HealthCheck, error) {
	if health.UsesCredentials(&registryv1.HealthCheck{Metadata: req.GetMetadata()}) && !secrets.ExecutionAuthority(ctx).Execute {
		return nil, ErrAdminPermission
	}
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockHealthAssociations(ctx, tx); err != nil {
		return nil, err
	}
	target, err := resolveHealthTarget(ctx, tx.QueryRowContext, &registryv1.HealthCheck{InstanceId: req.InstanceId, EndpointId: req.EndpointId,
		DirectTarget: req.DirectTarget, Type: req.Type, Metadata: req.Metadata, ExecutionEnvironmentId: req.ExecutionEnvironmentId}, false)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	id := uuid.NewString()
	tagsJSON, err := json.Marshal(req.GetTags())
	if err != nil {
		return nil, err
	}
	metadataJSON, err := json.Marshal(req.GetMetadata())
	if err != nil {
		return nil, err
	}

	env, host, port, path := directTargetValues(req.DirectTarget)
	var executionEnvironment any
	if req.DirectTarget == nil {
		executionEnvironment = target.EnvironmentID
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO health_checks (
			id, instance_id, endpoint_id, name, type, enabled, interval_seconds, timeout_seconds,
			failures_before_unhealthy, successes_before_healthy, description, tags, metadata, created_at, updated_at,
			direct_environment_id,direct_address,direct_port,direct_path,execution_environment_id
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		id,
		nullIfEmpty(req.GetInstanceId()),
		nullIfEmpty(req.GetEndpointId()),
		req.GetName(),
		req.GetType().String(),
		req.GetEnabled(),
		req.GetIntervalSeconds(),
		req.GetTimeoutSeconds(),
		req.GetFailuresBeforeUnhealthy(),
		req.GetSuccessesBeforeHealthy(),
		req.GetDescription(),
		string(tagsJSON),
		string(metadataJSON),
		now.Format(time.RFC3339Nano),
		now.Format(time.RFC3339Nano),
		env, host, port, path, executionEnvironment,
	)
	if err != nil {
		if req.DirectTarget != nil || req.GetAgentId() != "" {
			return nil, err
		}
		if rollbackErr := tx.Rollback(); rollbackErr != nil {
			return nil, rollbackErr
		}
		if restored, restoreErr := r.restoreDeletedHealthCheck(ctx, req, string(tagsJSON), string(metadataJSON), now); restoreErr != nil {
			return nil, restoreErr
		} else if restored != nil {
			return restored, nil
		}
		return nil, err
	}
	if req.GetAgentId() != "" {
		if err = configureCheckAgent(ctx, tx, id, "", req.GetAgentId(), target); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}

	return r.GetHealthCheck(ctx, id)
}

func (r *HealthRepository) restoreDeletedHealthCheck(ctx context.Context, req *registryv1.CreateHealthCheckRequest, tagsJSON, metadataJSON string, now time.Time) (*registryv1.HealthCheck, error) {
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockHealthAssociations(ctx, tx); err != nil {
		return nil, err
	}
	target, err := resolveHealthTarget(ctx, tx.QueryRowContext, &registryv1.HealthCheck{
		InstanceId: req.InstanceId, EndpointId: req.EndpointId, Type: req.Type, Metadata: req.Metadata, ExecutionEnvironmentId: req.ExecutionEnvironmentId,
	}, false)
	if err != nil {
		return nil, err
	}
	var id string
	err = tx.QueryRowContext(ctx, `
		SELECT id
		FROM health_checks
		WHERE instance_id = ? AND name = ? AND deleted_at IS NOT NULL
	`, req.GetInstanceId(), req.GetName()).Scan(&id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE health_checks
		SET endpoint_id = ?, execution_environment_id=?, type = ?, enabled = ?, interval_seconds = ?, timeout_seconds = ?,
		    failures_before_unhealthy = ?, successes_before_healthy = ?, description = ?,
		    tags = ?, metadata = ?, direct_credential_envelope='', deleted_at = NULL, updated_at = ?, measurement_started_at=?,
		    status_visibility='hidden', status_name='', status_description='', status_public_category='',
		    status_affects_overall=TRUE, status_revision=status_revision+1, status_published_at=NULL, status_published_revision=NULL
		WHERE id = ?
	`,
		nullIfEmpty(req.GetEndpointId()),
		target.EnvironmentID,
		req.GetType().String(),
		req.GetEnabled(),
		req.GetIntervalSeconds(),
		req.GetTimeoutSeconds(),
		req.GetFailuresBeforeUnhealthy(),
		req.GetSuccessesBeforeHealthy(),
		req.GetDescription(),
		tagsJSON,
		metadataJSON,
		now.Format(time.RFC3339Nano),
		now.Format(time.RFC3339Nano),
		id,
	)
	if err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return r.GetHealthCheck(ctx, id)
}

func (r *HealthRepository) GetHealthCheck(ctx context.Context, id string) (*registryv1.HealthCheck, error) {
	query, args := appendEnvironmentAccess(ctx, `SELECT `+healthCheckFields+directCheckFields+`
		FROM health_checks hc JOIN health_check_scope scope ON scope.check_id=hc.id WHERE hc.id=?`, "scope.environment_id", []any{id})
	row := r.db.QueryRow(ctx, query, args...)
	return scanHealthCheck(row)
}

func (r *HealthRepository) ListHealthChecks(ctx context.Context, filter *registryv1.ListHealthChecksRequest, pageSize int, pageToken string) ([]*registryv1.HealthCheck, string, error) {
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	offset := 0
	if pageToken != "" {
		parsed, err := strconv.Atoi(pageToken)
		if err == nil && parsed >= 0 {
			offset = parsed
		}
	}

	query := `SELECT ` + healthCheckFields + directCheckFields + `
		FROM health_checks hc JOIN health_check_scope scope ON scope.check_id=hc.id WHERE 1=1`
	args := make([]any, 0, 4)
	if instanceID := filter.GetInstanceId(); instanceID != "" {
		query += ` AND hc.instance_id = ?`
		args = append(args, instanceID)
	}
	if environmentID := filter.GetEnvironmentId(); environmentID != "" {
		query += " AND scope.environment_id=?"
		args = append(args, environmentID)
	}
	switch filter.GetTargetSource() {
	case "direct":
		query += " AND scope.direct"
	case "registered":
		query += " AND NOT scope.direct"
	case "":
	default:
		return nil, "", ErrAdminInvalid
	}
	if !filter.GetIncludeDisabled() {
		query += ` AND hc.enabled = 1`
	}
	query, args = appendEnvironmentAccess(ctx, query, "scope.environment_id", args)
	query += ` ORDER BY hc.name ASC,hc.id ASC LIMIT ? OFFSET ?`
	args = append(args, pageSize, offset)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	items := make([]*registryv1.HealthCheck, 0, pageSize)
	for rows.Next() {
		item, err := scanHealthCheck(rows)
		if err != nil {
			return nil, "", err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	nextToken := ""
	if len(items) == pageSize {
		nextToken = strconv.Itoa(offset + len(items))
	}
	return items, nextToken, nil
}

func (r *HealthRepository) UpdateHealthCheck(ctx context.Context, req *registryv1.UpdateHealthCheckRequest) (*registryv1.HealthCheck, error) {
	var configuration any
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if req.DirectTarget != nil || req.InstanceId != "" || req.EndpointId != "" || req.ExecutionEnvironmentId != "" {
		if err = lockHealthAssociations(ctx, tx); err != nil {
			return nil, err
		}
	}
	// Serialize changes with credential replacement/removal on both stores.
	if err := lockCheckSource(ctx, tx, req.GetId()); err != nil {
		return nil, err
	}
	query, args := appendEnvironmentAccess(ctx, `SELECT `+healthCheckFields+directCheckFields+`
		FROM health_checks hc JOIN health_check_scope scope ON scope.check_id=hc.id WHERE hc.id=?`, "scope.environment_id", []any{req.GetId()})
	current, err := scanHealthCheck(tx.QueryRowContext(ctx, query, args...))
	if err != nil {
		return nil, err
	}
	if (health.UsesCredentials(current) || health.UsesCredentials(&registryv1.HealthCheck{Metadata: req.GetMetadata()})) && !secrets.ExecutionAuthority(ctx).Execute {
		return nil, ErrAdminPermission
	}
	options := current.GetMetadata()
	if options["reconfigurationRequired"] != "" && req.GetEnabled() && !req.GetReplaceConfiguration() {
		return nil, ErrAdminConflict
	}
	if req.GetReplaceConfiguration() {
		options = req.GetMetadata()
		if err := health.ValidateConfiguration(current.GetType(), options); err != nil {
			return nil, err
		}
	}
	if req.GetReplaceConfiguration() || options["policyScope"] != "" {
		delete(options, "policyScope")
		metadata, err := json.Marshal(options)
		if err != nil {
			return nil, err
		}
		configuration = string(metadata)
	}
	instance, endpoint, direct := current.InstanceId, current.EndpointId, current.DirectTarget
	if req.DirectTarget != nil || req.InstanceId != "" || req.EndpointId != "" {
		instance, endpoint, direct = req.InstanceId, req.EndpointId, req.DirectTarget
	}
	executionEnvironment := current.ExecutionEnvironmentId
	if instance != current.InstanceId || direct != nil {
		executionEnvironment = ""
	}
	if req.ExecutionEnvironmentId != "" {
		executionEnvironment = req.ExecutionEnvironmentId
	}
	changedTarget := instance != current.InstanceId || endpoint != current.EndpointId || !proto.Equal(direct, current.DirectTarget) || executionEnvironment != current.ExecutionEnvironmentId
	var previousAgent string
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE(execution_agent_id,'') FROM health_checks WHERE id=?", req.Id).Scan(&previousAgent); err != nil {
		return nil, err
	}
	selectedAgent := previousAgent
	if req.AgentId != nil {
		selectedAgent = *req.AgentId
	}
	changedSource := selectedAgent != previousAgent
	changedConfiguration := changedTarget || req.GetReplaceConfiguration() && !maps.Equal(current.Metadata, options)
	var target HealthCheckTarget
	if changedTarget || direct != nil || selectedAgent != "" && (changedConfiguration || changedSource) {
		target, err = resolveHealthTarget(ctx, tx.QueryRowContext, &registryv1.HealthCheck{InstanceId: instance, EndpointId: endpoint, DirectTarget: direct,
			Type: current.Type, Metadata: options, ExecutionEnvironmentId: executionEnvironment}, false)
		if err != nil {
			return nil, err
		}
		if direct == nil {
			executionEnvironment = target.EnvironmentID
		}
	}
	if changedConfiguration || changedSource || previousAgent != "" && current.TimeoutSeconds != req.TimeoutSeconds {
		busy, err := agentCheckBusy(ctx, tx, req.Id)
		if err != nil {
			return nil, err
		}
		if busy {
			return nil, ErrHealthCheckExecutionActive
		}
		if _, err = tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled',finished=? WHERE check_id=? AND state='Pending'", time.Now().UnixMilli(), req.Id); err != nil {
			return nil, err
		}
	}
	if changedSource || selectedAgent != "" && changedConfiguration {
		if err = configureCheckAgent(ctx, tx, req.Id, previousAgent, selectedAgent, target); err != nil {
			return nil, err
		}
	}
	var previousRevision string
	if err = tx.QueryRowContext(ctx, "SELECT updated_at FROM health_checks WHERE id=?", req.Id).Scan(&previousRevision); err != nil {
		return nil, err
	}
	nowAt := time.Now().UTC()
	if previous, err := time.Parse(time.RFC3339Nano, previousRevision); err == nil && !nowAt.After(previous) {
		nowAt = previous.Add(time.Nanosecond)
	}
	now := nowAt.Format(time.RFC3339Nano)
	var boundary any
	if changedConfiguration || changedSource {
		boundary = now
		if _, err = tx.ExecContext(ctx, "DELETE FROM health_check_evaluations WHERE check_id=?", req.Id); err != nil {
			return nil, err
		}
		if current.DirectTarget != nil {
			var incidentID string
			err = tx.QueryRowContext(ctx, "SELECT id FROM incidents WHERE health_check_id=? AND instance_id IS NULL AND state=? LIMIT 1",
				req.Id, registryv1.IncidentState_INCIDENT_STATE_OPEN.String()).Scan(&incidentID)
			if err == nil {
				_, err = resolveIncidentTx(ctx, tx, incidentID, "Monitoring configuration changed", "ConfigurationChanged", "",
					secrets.ExecutionAuthority(ctx).Actor, "Incident closed at the end of its measurement period", time.Now().UTC())
			}
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
	}
	clearDirect := changedTarget || current.Metadata["authenticationMode"] == "Direct" && health.DirectCredentialSettings(current.Metadata) != health.DirectCredentialSettings(options)
	env, host, port, path := directTargetValues(direct)
	_, err = tx.ExecContext(ctx, `
		UPDATE health_checks
		SET direct_credential_envelope=CASE WHEN CAST(? AS BOOLEAN) THEN '' ELSE direct_credential_envelope END,
		    instance_id=?,endpoint_id=?,execution_environment_id=?,direct_environment_id=?,direct_address=?,direct_port=?,direct_path=?,
		    measurement_started_at=COALESCE(CAST(? AS TEXT),measurement_started_at),
		    enabled = ?, interval_seconds = ?, timeout_seconds = ?, failures_before_unhealthy = ?,
		    successes_before_healthy = ?, description = ?, updated_at = ?, metadata = COALESCE(CAST(? AS TEXT), metadata), inherited_policy_id = NULL
		WHERE id = ? AND deleted_at IS NULL
	`,
		clearDirect,
		nullIfEmpty(instance), nullIfEmpty(endpoint), nullIfEmpty(executionEnvironment), env, host, port, path, boundary,
		req.GetEnabled(),
		req.GetIntervalSeconds(),
		req.GetTimeoutSeconds(),
		req.GetFailuresBeforeUnhealthy(),
		req.GetSuccessesBeforeHealthy(),
		req.GetDescription(),
		now,
		configuration,
		req.GetId(),
	)
	if err != nil {
		return nil, err
	}
	if changedTarget {
		if err = adminAudit(ctx, tx, AdminActor{Name: secrets.ExecutionAuthority(ctx).Actor}, "health.target.change", "health_check", req.Id, "", "success", nil, nil); err != nil {
			return nil, err
		}
	}
	if clearDirect {
		if err = adminAudit(ctx, tx, AdminActor{Name: secrets.ExecutionAuthority(ctx).Actor}, "health.direct.remove", "health_check", req.GetId(), "", "success", nil, nil); err != nil {
			return nil, err
		}
	}
	if changedTarget || current.Metadata["authenticationMode"] == "ExternalSecretProvider" && options["authenticationMode"] != "ExternalSecretProvider" {
		res, err := tx.ExecContext(ctx, "DELETE FROM health_secret_bindings WHERE check_id=?", req.GetId())
		if err != nil {
			return nil, err
		}
		count, err := res.RowsAffected()
		if err != nil {
			return nil, err
		}
		if count > 0 {
			if err = adminAudit(ctx, tx, AdminActor{Name: secrets.ExecutionAuthority(ctx).Actor}, "credential_binding.detach", "health_check", req.GetId(), "Credential source changed.", "success", nil, nil); err != nil {
				return nil, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.GetHealthCheck(ctx, req.GetId())
}

func (r *HealthRepository) DeleteHealthCheck(ctx context.Context, id string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := lockCheckSource(ctx, tx, id); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	var direct string
	err = tx.QueryRowContext(ctx, "SELECT direct_credential_envelope FROM health_checks WHERE id=? AND deleted_at IS NULL", id).Scan(&direct)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if direct != "" && !secrets.ExecutionAuthority(ctx).Execute {
		return ErrAdminPermission
	}
	if _, err = tx.ExecContext(ctx, "UPDATE health_checks SET direct_credential_envelope='',execution_agent_id=NULL,agent_next_due=0,deleted_at=?,updated_at=? WHERE id=? AND deleted_at IS NULL", now, now, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state='Cancelled',finished=? WHERE check_id=? AND state='Pending'", time.Now().UnixMilli(), id); err != nil {
		return err
	}
	removed, err := tx.ExecContext(ctx, "DELETE FROM health_secret_bindings WHERE check_id=?", id)
	if err != nil {
		return err
	}
	n, err := removed.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		authority := secrets.ExecutionAuthority(ctx)
		if !authority.Execute {
			return ErrAdminPermission
		}
		if err = adminAudit(ctx, tx, AdminActor{Name: authority.Actor}, "credential_binding.detach", "health_check", id, "Bound check deleted.", "success", nil, nil); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *HealthRepository) GetInstanceHealthState(ctx context.Context, instanceID string) (*registryv1.HealthStateView, error) {
	snapshot, err := r.CurrentHealth(ctx, "")
	if err != nil {
		return nil, err
	}
	status, exists := snapshot.Instances[instanceID]
	if !exists {
		return nil, sql.ErrNoRows
	}
	if len(environmentAccess(ctx)) > 0 {
		return &registryv1.HealthStateView{InstanceId: instanceID, CurrentState: parseHealthState("HEALTH_STATE_" + strings.ToUpper(status))}, nil
	}
	row := r.db.QueryRow(ctx, `
		SELECT instance_id, current_state, consecutive_successes, consecutive_failures, last_transition_time, last_check_time
		FROM health_states
		WHERE instance_id = ?
	`, instanceID)

	var (
		id              string
		currentStateRaw string
		successes       int32
		failures        int32
		transitionRaw   string
		checkRaw        sql.NullString
	)
	if err := row.Scan(&id, &currentStateRaw, &successes, &failures, &transitionRaw, &checkRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return &registryv1.HealthStateView{InstanceId: instanceID, CurrentState: parseHealthState("HEALTH_STATE_" + strings.ToUpper(status))}, nil
		}
		return nil, err
	}

	transitionAt := timestamppb.Now()
	if t, err := time.Parse(time.RFC3339Nano, transitionRaw); err == nil {
		transitionAt = timestamppb.New(t)
	}
	var checkAt *timestamppb.Timestamp
	if checkRaw.Valid {
		if t, err := time.Parse(time.RFC3339Nano, checkRaw.String); err == nil {
			checkAt = timestamppb.New(t)
		}
	}

	return &registryv1.HealthStateView{
		InstanceId:           id,
		CurrentState:         parseHealthState("HEALTH_STATE_" + strings.ToUpper(status)),
		ConsecutiveSuccesses: successes,
		ConsecutiveFailures:  failures,
		LastTransitionTime:   transitionAt,
		LastCheckTime:        checkAt,
	}, nil
}

func (r *HealthRepository) ListHealthResults(ctx context.Context, healthCheckID, instanceID string, pageSize int, pageToken string) ([]*registryv1.HealthResult, string, error) {
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	offset := 0
	if pageToken != "" {
		parsed, err := strconv.Atoi(pageToken)
		if err == nil && parsed >= 0 {
			offset = parsed
		}
	}

	query := `
		SELECT id, health_check_id, COALESCE(instance_id,''), timestamp, success, latency_ms, status_code, error_type, error_message, metadata
		FROM health_results
		WHERE 1 = 1
	`
	args := make([]any, 0, 4)
	if healthCheckID != "" {
		query += ` AND health_check_id = ?`
		args = append(args, healthCheckID)
	}
	if instanceID != "" {
		query += ` AND instance_id = ?`
		args = append(args, instanceID)
	}
	query, args = appendEnvironmentAccess(ctx, query, "COALESCE(NULLIF(json_extract(health_results.metadata,'$.registryEnvironmentId'),''),(SELECT d.environment_id FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id WHERE i.id=health_results.instance_id))", args)
	query += ` ORDER BY julianday(timestamp) DESC LIMIT ? OFFSET ?`
	args = append(args, pageSize, offset)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	items := make([]*registryv1.HealthResult, 0, pageSize)
	for rows.Next() {
		var (
			id           string
			hcID         string
			instID       string
			timeRaw      string
			success      bool
			latencyMS    sql.NullInt32
			statusCode   sql.NullInt32
			errorType    sql.NullString
			errorMessage sql.NullString
			metadataRaw  string
		)
		if err := rows.Scan(&id, &hcID, &instID, &timeRaw, &success, &latencyMS, &statusCode, &errorType, &errorMessage, &metadataRaw); err != nil {
			return nil, "", err
		}

		metadata := map[string]string{}
		if metadataRaw != "" {
			_ = json.Unmarshal([]byte(metadataRaw), &metadata)
		}
		timestamp := timestamppb.Now()
		if t, err := time.Parse(time.RFC3339Nano, timeRaw); err == nil {
			timestamp = timestamppb.New(t)
		}

		item := &registryv1.HealthResult{
			Id:            id,
			HealthCheckId: hcID,
			InstanceId:    instID,
			Timestamp:     timestamp,
			Success:       success,
			Metadata:      metadata,
		}
		if latencyMS.Valid {
			item.LatencyMs = latencyMS.Int32
		}
		if statusCode.Valid {
			item.StatusCode = statusCode.Int32
		}
		if errorType.Valid {
			item.ErrorType = errorType.String
		}
		if errorMessage.Valid {
			item.ErrorMessage = errorMessage.String
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	nextToken := ""
	if len(items) == pageSize {
		nextToken = strconv.Itoa(offset + len(items))
	}
	return items, nextToken, nil
}

func (r *HealthRepository) ListDueHealthCheckTargets(ctx context.Context, limit int) ([]HealthCheckTarget, error) {
	return r.ListHealthCheckSchedule(ctx, time.Now().UTC(), limit)
}

func (r *HealthRepository) ListHealthCheckSchedule(ctx context.Context, through time.Time, limit int) ([]HealthCheckTarget, error) {
	if limit <= 0 || limit > 1000 {
		limit = 100
	}

	rows, err := r.db.Query(ctx, `SELECT `+healthCheckTargetFields+`,latest.timestamp
		FROM health_checks hc JOIN health_check_scope scope ON scope.check_id=hc.id
		LEFT JOIN health_results latest ON latest.id = (
			SELECT hr.id FROM health_results hr WHERE hr.health_check_id = hc.id AND COALESCE(NULLIF(json_extract(hr.metadata,'$.registryEnvironmentId'),''),scope.environment_id)=scope.environment_id
			 AND (hc.measurement_started_at IS NULL OR julianday(hr.timestamp)>=julianday(hc.measurement_started_at))
			ORDER BY julianday(hr.timestamp) DESC, hr.id DESC LIMIT 1
		)
		WHERE scope.target_enabled AND scope.scheduling_enabled
		  AND hc.enabled = 1
          AND hc.execution_agent_id IS NULL AND hc.agent_authorized_until<=?
		  AND (
			latest.timestamp IS NULL
			OR julianday(latest.timestamp) <= julianday(?) - (CAST(hc.interval_seconds AS REAL) / 86400.0)
		  )
		ORDER BY julianday(COALESCE(latest.timestamp, hc.created_at)) ASC
		LIMIT ?
	`, time.Now().UnixMilli(), through.UTC().Format(time.RFC3339Nano), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	targets := make([]HealthCheckTarget, 0, limit)
	for rows.Next() {
		var last sql.NullString
		target, err := scanHealthCheckTarget(scheduledTargetScanner{rows, &last})
		if err != nil {
			return nil, err
		}
		target.DueAt = time.Now().UTC()
		if last.Valid {
			observed, err := time.Parse(time.RFC3339Nano, last.String)
			if err != nil {
				return nil, err
			}
			target.DueAt = observed.Add(health.ScheduleDelay(target.Check))
			if target.DueAt.After(through) {
				continue
			}
		}
		targets = append(targets, target)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return targets, nil
}

type scheduledTargetScanner struct {
	scanner
	latest *sql.NullString
}

func (s scheduledTargetScanner) Scan(dest ...any) error {
	return s.scanner.Scan(append(dest, s.latest)...)
}

func (r *HealthRepository) GetHealthCheckTarget(ctx context.Context, id string) (HealthCheckTarget, error) {
	return r.checkTarget(ctx, id, true)
}

// CredentialConfigurationTarget also includes paused checks so bindings can be managed while paused.
func (r *HealthRepository) CredentialConfigurationTarget(ctx context.Context, id string) (HealthCheckTarget, error) {
	return r.checkTarget(ctx, id, false)
}
func (r *HealthRepository) checkTarget(ctx context.Context, id string, enabledOnly bool) (HealthCheckTarget, error) {
	return readCheckTarget(ctx, r.db.QueryRow, id, enabledOnly, false)
}
func readCheckTarget(ctx context.Context, lookup func(context.Context, string, ...any) *sql.Row, id string, enabledOnly, scheduled bool) (HealthCheckTarget, error) {
	filter := ""
	if enabledOnly {
		filter = " AND hc.enabled=1"
	}
	if scheduled {
		filter += " AND scope.scheduling_enabled"
	}
	query, args := appendEnvironmentAccess(ctx, `SELECT `+healthCheckTargetFields+`
		FROM health_checks hc JOIN health_check_scope scope ON scope.check_id=hc.id
		WHERE hc.id=? AND scope.target_enabled`+filter, "scope.environment_id", []any{id})
	row := lookup(ctx, query, args...)

	target, err := scanHealthCheckTarget(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return HealthCheckTarget{}, sql.ErrNoRows
		}
		return HealthCheckTarget{}, err
	}
	return target, nil
}

func (r *HealthRepository) RecordHealthResult(ctx context.Context, check *registryv1.HealthCheck, result *registryv1.HealthResult) (*registryv1.HealthStateView, error) {
	return r.recordHealthResult(ctx, check, result, "")
}

// RecordHealthResultForIncident records a verification result and resolves only
// the requested incident when that result proves recovery.
func (r *HealthRepository) RecordHealthResultForIncident(ctx context.Context, check *registryv1.HealthCheck, result *registryv1.HealthResult, incidentID string) (*registryv1.HealthStateView, error) {
	return r.recordHealthResult(ctx, check, result, incidentID)
}

func (r *HealthRepository) recordHealthResult(ctx context.Context, check *registryv1.HealthCheck, result *registryv1.HealthResult, incidentID string) (*registryv1.HealthStateView, error) {
	if check == nil {
		return nil, errors.New("health check is required")
	}
	if result == nil {
		return nil, errors.New("health result is required")
	}

	now := time.Now().UTC()
	resultID := result.GetId()
	if resultID == "" {
		resultID = uuid.NewString()
		result.Id = resultID
	}
	timestamp := now
	if result.GetTimestamp() != nil {
		timestamp = result.GetTimestamp().AsTime().UTC()
	}
	result.HealthCheckId = check.GetId()
	result.InstanceId = check.GetInstanceId()

	if result.ErrorType == "policy_denied" {
		if result.Metadata == nil {
			result.Metadata = map[string]string{}
		}
		result.Success = false
		result.Metadata["status"], result.Metadata["operationalHealth"], result.Metadata["checkOutcome"] = "Unknown", "Unknown", "Blocked"
	}

	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = lockCheckSource(ctx, tx, check.Id); err != nil {
		return nil, err
	}
	live, err := readCheckTarget(ctx, tx.QueryRowContext, check.Id, false, false)
	if err != nil {
		return nil, err
	}
	boundary, _ := time.Parse(time.RFC3339Nano, live.Check.MeasurementStartedAt)
	if revision := check.Metadata["_registryRevision"]; revision != "" && revision != live.Check.Metadata["_registryRevision"] ||
		check.InstanceId != live.Check.InstanceId || check.EndpointId != live.Check.EndpointId || !proto.Equal(check.DirectTarget, live.Check.DirectTarget) ||
		timestamp.Before(boundary) {
		return nil, ErrAdminConflict
	}
	metadata := make(map[string]string, len(result.Metadata)+8)
	maps.Copy(metadata, result.Metadata)
	scope, _ := health.HealthConnectionScope(health.Target{
		Check: live.Check, Address: live.Address, Port: live.Port, Path: live.Path,
		EnvironmentID: live.EnvironmentID, ServiceID: live.ServiceID, Source: "Core",
	})
	port, path := live.Port, live.Path
	if value, err := strconv.Atoi(live.Check.Metadata["portOverride"]); err == nil && value > 0 {
		port = int32(value)
	}
	if override := live.Check.Metadata["path"]; override != "" {
		path = override
	}
	if scope.Protocol == "http" || scope.Protocol == "https" {
		path = health.EffectiveHTTPPath(live.Check.Metadata, live.Path)
	}
	metadata["registryEnvironmentId"] = live.EnvironmentID
	metadata["monitorIntervalSeconds"] = strconv.Itoa(int(live.Check.IntervalSeconds))
	metadata["registryServiceId"] = live.ServiceID
	metadata["registryEndpointId"] = live.Check.EndpointId
	metadata["registryTargetAddress"] = scope.Host
	if scope.Host == "" {
		metadata["registryTargetAddress"] = live.Address
	}
	if diagnostic := health.ResultDiagnostic(result); diagnostic != nil && diagnostic.Target.Host != "" {
		if diagnostic.EnvironmentID != "" && diagnostic.EnvironmentID != live.EnvironmentID || diagnostic.ServiceID != "" && diagnostic.ServiceID != live.ServiceID {
			return nil, ErrAdminConflict
		}
		metadata["registryTargetAddress"] = diagnostic.Target.Host
		port = diagnostic.Target.Port
	}
	metadata["registryTargetPort"] = strconv.Itoa(int(port))
	metadata["registryTargetPath"] = path
	metadata["registryTargetExpectedStatus"] = live.Check.Metadata["expectedStatus"]
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}

	_, err = tx.ExecContext(ctx, `
        INSERT INTO health_results (
			id, health_check_id, instance_id, timestamp, success, latency_ms, status_code,
			error_type, error_message, metadata
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`,
		resultID,
		result.GetHealthCheckId(),
		nullIfEmpty(result.GetInstanceId()),
		timestamp.Format(time.RFC3339Nano),
		result.GetSuccess(),
		nullInt32(result.GetLatencyMs()),
		nullInt32(result.GetStatusCode()),
		nullIfEmpty(result.GetErrorType()),
		nullIfEmpty(result.GetErrorMessage()),
		string(metadataJSON),
	)
	if err != nil {
		return nil, err
	}

	direct := live.Check.DirectTarget != nil
	var current *registryv1.HealthStateView
	if direct {
		current, err = readDirectHealthState(ctx, tx, check.Id)
	} else {
		current, err = getHealthStateForUpdate(ctx, tx, check.GetInstanceId())
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	next := transitionState(current, check, result, timestamp)
	if err := updateHealthEvaluation(ctx, tx, check, result); err != nil {
		return nil, err
	}
	var currentStatus string
	if direct {
		next.HealthCheckId = check.Id
		var evaluation *registryv1.HealthStateView
		evaluation, err = readDirectHealthState(ctx, tx, check.Id)
		if err == nil {
			currentStatus = evaluation.CurrentState.String()
			next.ConsecutiveFailures = evaluation.ConsecutiveFailures
			next.ConsecutiveSuccesses = evaluation.ConsecutiveSuccesses
		}
	} else {
		currentStatus, err = currentInstanceHealthTx(ctx, tx, check.GetInstanceId())
	}
	if err != nil {
		return nil, err
	}
	next.CurrentState = parseHealthState("HEALTH_STATE_" + strings.TrimPrefix(strings.ToUpper(currentStatus), "HEALTH_STATE_"))
	previousState := registryv1.HealthState_HEALTH_STATE_UNKNOWN
	if current != nil {
		previousState = current.GetCurrentState()
	}
	if next.GetCurrentState() != previousState {
		next.LastTransitionTime = timestamppb.New(timestamp)
	}
	if direct {
		// Direct checks keep threshold state in health_check_evaluations.
	} else if current == nil {
		_, err = tx.ExecContext(ctx, `
			INSERT INTO health_states (
				id, instance_id, current_state, consecutive_successes, consecutive_failures,
				last_transition_time, last_check_time, metadata, updated_at
			)
			VALUES (?, ?, ?, ?, ?, ?, ?, '{}', ?)
		`,
			uuid.NewString(),
			next.GetInstanceId(),
			next.GetCurrentState().String(),
			next.GetConsecutiveSuccesses(),
			next.GetConsecutiveFailures(),
			next.GetLastTransitionTime().AsTime().UTC().Format(time.RFC3339Nano),
			timestamp.Format(time.RFC3339Nano),
			now.Format(time.RFC3339Nano),
		)
	} else {
		_, err = tx.ExecContext(ctx, `
			UPDATE health_states
			SET current_state = ?, consecutive_successes = ?, consecutive_failures = ?,
			    last_transition_time = ?, last_check_time = ?, updated_at = ?
			WHERE instance_id = ?
		`,
			next.GetCurrentState().String(),
			next.GetConsecutiveSuccesses(),
			next.GetConsecutiveFailures(),
			next.GetLastTransitionTime().AsTime().UTC().Format(time.RFC3339Nano),
			timestamp.Format(time.RFC3339Nano),
			now.Format(time.RFC3339Nano),
			next.GetInstanceId(),
		)
	}
	if err != nil {
		return nil, err
	}

	type alertNotification struct {
		incidentID       string
		notificationType string
		notificationTime time.Time
	}
	notifications := make([]alertNotification, 0)
	verifiedRecovery := result.Success && (result.Metadata["operationalHealth"] == "Healthy" || result.Metadata["operationalHealth"] == "" && result.Metadata["status"] != "Unknown")
	if next.GetCurrentState() != previousState && result.GetMetadata()["status"] != "Unknown" {
		switch next.GetCurrentState() {
		case registryv1.HealthState_HEALTH_STATE_UNHEALTHY, registryv1.HealthState_HEALTH_STATE_DEGRADED:
			incidentID, err := openHealthIncidentTx(ctx, tx, live, result, timestamp)
			if err != nil {
				return nil, err
			}
			if incidentID != "" {
				notifications = append(notifications, alertNotification{incidentID: incidentID, notificationType: "unhealthy", notificationTime: timestamp})
			}
		case registryv1.HealthState_HEALTH_STATE_HEALTHY:
			if incidentID == "" && verifiedRecovery {
				incidentIDs, err := resolveHealthIncidentsTx(ctx, tx, live, "health check recovered", result.GetId(), timestamp)
				if err != nil {
					return nil, err
				}
				for _, incidentID := range incidentIDs {
					notifications = append(notifications, alertNotification{incidentID: incidentID, notificationType: "recovered", notificationTime: timestamp})
				}
			}
		}
	}
	if incidentID != "" && next.GetCurrentState() == registryv1.HealthState_HEALTH_STATE_HEALTHY && verifiedRecovery {
		resolved, err := resolveIncidentTx(ctx, tx, incidentID, "health check recovery verified", "VerifiedRecovery", result.GetId(), "operator", "Incident resolved after recovery verification", timestamp)
		if err != nil {
			return nil, err
		}
		if resolved {
			notifications = append(notifications, alertNotification{incidentID: incidentID, notificationType: "recovered", notificationTime: timestamp})
		}
	}
	if next.GetCurrentState() != previousState {
		var deploymentID string
		if err := tx.QueryRowContext(ctx, "SELECT deployment_id FROM health_check_scope WHERE check_id=?", check.Id).Scan(&deploymentID); err != nil {
			return nil, err
		}
		if err := createEventTx(ctx, tx, &registryv1.Event{
			Type: "health.changed", Timestamp: timestamppb.New(now),
			ResourceType: "health_check", ResourceId: check.GetId(),
			EnvironmentId: live.EnvironmentID, ServiceId: live.ServiceID, DeploymentId: deploymentID, InstanceId: check.GetInstanceId(),
			Actor: "health-monitor", Message: "Current health state changed",
			Metadata: map[string]string{"previous_health_state": previousState.String(), "health_state": next.GetCurrentState().String(), "health_result_id": result.GetId()},
		}); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	for _, notification := range notifications {
		r.dispatchAlert(ctx, notification.incidentID, notification.notificationType, notification.notificationTime)
	}
	return next, nil
}

func (r *HealthRepository) dispatchAlert(ctx context.Context, incidentID, notificationType string, at time.Time) {
	if r.alertDispatcher == nil || incidentID == "" {
		return
	}
	incident, err := NewIncidentRepository(r.db).Get(ctx, incidentID)
	if err != nil {
		slog.Warn("failed to load incident for alert notification", slog.String("incident_id", incidentID), slog.Any("error", err))
		return
	}
	if err := r.alertDispatcher.ProcessIncident(ctx, incident, notificationType, at); err != nil {
		slog.Warn("failed to process alert notification", slog.String("incident_id", incidentID), slog.String("notification_type", notificationType), slog.Any("error", err))
	}
}

func scanHealthCheck(row scanner) (*registryv1.HealthCheck, error) {
	var (
		id                                   string
		instanceID                           string
		endpointID                           sql.NullString
		name                                 string
		typeRaw                              string
		enabled                              bool
		intervalSeconds                      int32
		timeoutSeconds                       int32
		failuresBeforeUnhealthy              int32
		successesBeforeHealthy               int32
		description                          string
		tagsRaw                              string
		metadataRaw                          string
		directEnv, directAddress, directPath sql.NullString
		directPort                           sql.NullInt32
		measurement, executionEnvironment    string
	)

	if err := row.Scan(
		&id,
		&instanceID,
		&endpointID,
		&name,
		&typeRaw,
		&enabled,
		&intervalSeconds,
		&timeoutSeconds,
		&failuresBeforeUnhealthy,
		&successesBeforeHealthy,
		&description,
		&tagsRaw,
		&metadataRaw,
		&directEnv, &directAddress, &directPort, &directPath, &measurement, &executionEnvironment,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, err
	}

	tags := map[string]string{}
	if tagsRaw != "" {
		_ = json.Unmarshal([]byte(tagsRaw), &tags)
	}
	metadata := map[string]string{}
	if metadataRaw != "" {
		_ = json.Unmarshal([]byte(metadataRaw), &metadata)
	}

	item := &registryv1.HealthCheck{
		Id:                      id,
		InstanceId:              instanceID,
		Name:                    name,
		Type:                    parseHealthCheckType(typeRaw),
		Enabled:                 enabled,
		IntervalSeconds:         intervalSeconds,
		TimeoutSeconds:          timeoutSeconds,
		FailuresBeforeUnhealthy: failuresBeforeUnhealthy,
		SuccessesBeforeHealthy:  successesBeforeHealthy,
		Description:             description,
		Tags:                    tags,
		Metadata:                metadata,
		MeasurementStartedAt:    measurement,
		ExecutionEnvironmentId:  executionEnvironment,
	}
	if directEnv.Valid {
		item.DirectTarget = &registryv1.DirectHealthTarget{EnvironmentId: directEnv.String, Address: directAddress.String, Port: directPort.Int32, Path: directPath.String}
	}
	if endpointID.Valid {
		item.EndpointId = endpointID.String
	}
	return item, nil
}

func scanHealthCheckTarget(row scanner) (HealthCheckTarget, error) {
	var (
		updatedRaw                           string
		id                                   string
		instanceID                           string
		endpointID                           sql.NullString
		name                                 string
		typeRaw                              string
		enabled                              bool
		intervalSeconds                      int32
		timeoutSeconds                       int32
		failuresBeforeUnhealthy              int32
		successesBeforeHealthy               int32
		description                          string
		tagsRaw                              string
		metadataRaw                          string
		address                              string
		serviceID                            string
		environmentID                        string
		port                                 int32
		path                                 string
		directEnv, directAddress, directPath sql.NullString
		directPort                           sql.NullInt32
		measurement, executionEnvironment    string
	)

	if err := row.Scan(
		&id,
		&instanceID,
		&endpointID,
		&name,
		&typeRaw,
		&enabled,
		&intervalSeconds,
		&timeoutSeconds,
		&failuresBeforeUnhealthy,
		&successesBeforeHealthy,
		&description,
		&tagsRaw,
		&metadataRaw,
		&directEnv, &directAddress, &directPort, &directPath, &measurement, &executionEnvironment,
		&serviceID,
		&environmentID,
		&address,
		&port,
		&path,
		&updatedRaw,
	); err != nil {
		return HealthCheckTarget{}, err
	}

	check := &registryv1.HealthCheck{
		Id:                      id,
		InstanceId:              instanceID,
		Name:                    name,
		Type:                    parseHealthCheckType(typeRaw),
		Enabled:                 enabled,
		IntervalSeconds:         intervalSeconds,
		TimeoutSeconds:          timeoutSeconds,
		FailuresBeforeUnhealthy: failuresBeforeUnhealthy,
		SuccessesBeforeHealthy:  successesBeforeHealthy,
		Description:             description,
		Tags:                    map[string]string{},
		Metadata:                map[string]string{},
		MeasurementStartedAt:    measurement,
		ExecutionEnvironmentId:  executionEnvironment,
	}
	if directEnv.Valid {
		check.DirectTarget = &registryv1.DirectHealthTarget{EnvironmentId: directEnv.String, Address: directAddress.String, Port: directPort.Int32, Path: directPath.String}
	}
	if endpointID.Valid {
		check.EndpointId = endpointID.String
	}
	if tagsRaw != "" {
		_ = json.Unmarshal([]byte(tagsRaw), &check.Tags)
	}
	if metadataRaw != "" {
		_ = json.Unmarshal([]byte(metadataRaw), &check.Metadata)
	}

	if check.Metadata == nil {
		check.Metadata = map[string]string{}
	}
	check.Metadata["_registryRevision"] = updatedRaw
	return HealthCheckTarget{
		ServiceID:     serviceID,
		EnvironmentID: environmentID,
		Check:         check,
		Address:       address,
		Port:          port,
		Path:          path,
	}, nil
}

func parseHealthCheckType(v string) registryv1.HealthCheckType {
	if enumValue, ok := registryv1.HealthCheckType_value[strings.ToUpper(v)]; ok {
		return registryv1.HealthCheckType(enumValue)
	}
	return registryv1.HealthCheckType_HEALTH_CHECK_TYPE_UNSPECIFIED
}

func parseHealthState(v string) registryv1.HealthState {
	if enumValue, ok := registryv1.HealthState_value[strings.ToUpper(v)]; ok {
		return registryv1.HealthState(enumValue)
	}
	return registryv1.HealthState_HEALTH_STATE_UNSPECIFIED
}

func nullIfEmpty(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func nullInt32(v int32) any {
	if v == 0 {
		return nil
	}
	return v
}

func getHealthStateForUpdate(ctx context.Context, tx transaction, instanceID string) (*registryv1.HealthStateView, error) {
	row := tx.QueryRowContext(ctx, `
		SELECT instance_id, current_state, consecutive_successes, consecutive_failures, last_transition_time, last_check_time
		FROM health_states
		WHERE instance_id = ?
	`, instanceID)

	var (
		id              string
		currentStateRaw string
		successes       int32
		failures        int32
		transitionRaw   string
		checkRaw        sql.NullString
	)
	if err := row.Scan(&id, &currentStateRaw, &successes, &failures, &transitionRaw, &checkRaw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, err
	}

	transitionAt := timestamppb.Now()
	if t, err := time.Parse(time.RFC3339Nano, transitionRaw); err == nil {
		transitionAt = timestamppb.New(t)
	}
	var checkAt *timestamppb.Timestamp
	if checkRaw.Valid {
		if t, err := time.Parse(time.RFC3339Nano, checkRaw.String); err == nil {
			checkAt = timestamppb.New(t)
		}
	}

	return &registryv1.HealthStateView{
		InstanceId:           id,
		CurrentState:         parseHealthState(currentStateRaw),
		ConsecutiveSuccesses: successes,
		ConsecutiveFailures:  failures,
		LastTransitionTime:   transitionAt,
		LastCheckTime:        checkAt,
	}, nil
}

func transitionState(current *registryv1.HealthStateView, check *registryv1.HealthCheck, result *registryv1.HealthResult, timestamp time.Time) *registryv1.HealthStateView {
	previousState := registryv1.HealthState_HEALTH_STATE_UNKNOWN
	successes := int32(0)
	failures := int32(0)
	transitionTime := timestamp
	if current != nil {
		previousState = current.GetCurrentState()
		successes = current.GetConsecutiveSuccesses()
		failures = current.GetConsecutiveFailures()
		if current.GetLastTransitionTime() != nil {
			transitionTime = current.GetLastTransitionTime().AsTime().UTC()
		}
	}

	nextState := previousState
	if result.GetMetadata()["status"] == "Unknown" {
		successes, failures = 0, 0
		nextState = registryv1.HealthState_HEALTH_STATE_UNKNOWN
	} else if result.GetMetadata()["operationalHealth"] == "Healthy" || result.GetMetadata()["operationalHealth"] == "" && result.GetSuccess() {
		successes++
		failures = 0
		nextState = registryv1.HealthState_HEALTH_STATE_HEALTHY
	} else {
		failures++
		successes = 0
		nextState = registryv1.HealthState_HEALTH_STATE_UNHEALTHY
	}

	if nextState != previousState {
		transitionTime = timestamp
	}

	return &registryv1.HealthStateView{
		InstanceId:           check.GetInstanceId(),
		CurrentState:         nextState,
		ConsecutiveSuccesses: successes,
		ConsecutiveFailures:  failures,
		LastTransitionTime:   timestamppb.New(transitionTime),
		LastCheckTime:        timestamppb.New(timestamp),
	}
}
