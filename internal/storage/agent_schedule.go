package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

// SynchronizeAgentSchedule issues a bounded, identity-scoped grant. The source
// monitor and central policy are checked again under the write transaction.
func (d *Database) SynchronizeAgentSchedule(ctx context.Context, executor *health.Executor, a AgentView, access string, request agentwire.ScheduleRequest, validity time.Duration) (agentwire.Schedule, error) {
	var response agentwire.Schedule
	if a.Readiness != "Ready" || !agentwire.Digest.MatchString(a.Policy) ||
		request.Schema != 0 && request.Schema != agentwire.ScheduleSchema ||
		request.Applied != "" && !agentwire.Digest.MatchString(request.Applied) ||
		request.Pending < 0 || request.Pending > 256 || request.DataGaps < 0 ||
		request.StorageBytes < 0 || request.StorageBytes > 20<<20 {
		return response, ErrAdminInvalid
	}
	if validity <= 0 {
		validity = time.Minute
	}
	validity = min(validity, agentwire.MaxOfflineGrant)
	now := time.Now()
	rows, err := d.Query(ctx, "SELECT id,updated_at FROM health_checks WHERE execution_agent_id=? AND enabled=TRUE AND deleted_at IS NULL ORDER BY id LIMIT ?", a.ID, agentwire.MaxScheduledChecks+1)
	if err != nil {
		return response, err
	}
	type candidate struct {
		id, revision string
		check        AgentCheck
	}
	var candidates []candidate
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.id, &c.revision); err != nil {
			rows.Close()
			return response, err
		}
		candidates = append(candidates, c)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return response, err
	}
	if len(candidates) > agentwire.MaxScheduledChecks {
		return response, ErrAdminInvalid
	}
	authorized := candidates[:0]
	type issue struct{ id, revision, reason string }
	var issues []issue
	for _, c := range candidates {
		c.check, err = d.AgentCheck(ctx, executor, a.ID, c.id)
		if err == nil {
			authorized = append(authorized, c)
		} else if reason := AgentCheckRejection(err); reason != "" {
			issues = append(issues, issue{c.id, c.revision, reason})
		} else {
			return response, err
		}
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return response, err
	}
	defer tx.Rollback()
	for _, c := range authorized {
		if err := lockCheckSource(ctx, tx, c.id); err != nil {
			return response, err
		}
	}
	agentLock := "SELECT autonomous FROM monitoring_agents WHERE id=? AND status='Enabled' AND access_hash=? AND policy_rev=? AND readiness='Ready' AND heartbeat>?"
	if tx.provider == "postgres" {
		agentLock += " FOR UPDATE"
	}
	var autonomous bool
	if err := tx.QueryRowContext(ctx, agentLock, a.ID, access, a.Policy, now.Unix()-agentHeartbeatWindow).Scan(&autonomous); err != nil {
		return response, err
	}
	if !autonomous {
		if _, err := tx.ExecContext(ctx, "UPDATE monitoring_agents SET autonomous=TRUE WHERE id=?", a.ID); err != nil {
			return response, err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM monitoring_agent_check_issues WHERE agent_id=?", a.ID); err != nil {
		return response, err
	}
	for _, item := range issues {
		if _, err := tx.ExecContext(ctx, `INSERT INTO monitoring_agent_check_issues(agent_id,check_id,revision,reason)
			SELECT ?,?,?,? FROM health_checks WHERE id=? AND execution_agent_id=? AND updated_at=? AND enabled=TRUE AND deleted_at IS NULL`,
			a.ID, item.id, item.revision, item.reason, item.id, a.ID, item.revision); err != nil {
			return response, err
		}
	}
	issued := time.Now()
	deadline := issued.Add(validity)
	if a.Certificate != nil && a.Certificate.ExpiresAt > 0 && time.Unix(a.Certificate.ExpiresAt, 0).Before(deadline) {
		deadline = time.Unix(a.Certificate.ExpiresAt, 0)
	}
	response = agentwire.Schedule{Agent: a.ID, Grant: uuid.NewString(), LocalPolicy: a.Policy, Issued: issued.UnixMilli(), Checks: []agentwire.ScheduledCheck{}}
	poll := 0
	if request.Schema == agentwire.ScheduleSchema {
		if err := tx.QueryRowContext(ctx, "SELECT request_poll_seconds FROM monitoring_agents WHERE id=?", a.ID).Scan(&poll); err != nil {
			return response, err
		}
		if poll == 0 {
			poll = agentwire.DefaultRequestPoll
		}
		response.Schema, response.Runtime = request.Schema, &agentwire.RuntimeSettings{RequestPollSeconds: poll}
	}
	var scopes []health.ConnectionScope
	for _, c := range authorized {
		var active bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM health_checks WHERE id=? AND updated_at=? AND execution_agent_id=?
			AND enabled=TRUE AND deleted_at IS NULL AND (agent_owner_id=? OR (agent_authorized_until<=?
			AND NOT EXISTS(SELECT 1 FROM health_check_leases WHERE check_id=? AND expires_at_us>?)
			AND NOT EXISTS(SELECT 1 FROM monitoring_agent_jobs WHERE check_id=? AND state IN ('Leased','Running') AND deadline>?))))`,
			c.id, c.revision, a.ID, a.ID, issued.UnixMilli(), c.id, issued.UnixMicro(), c.id, issued.UnixMilli()).Scan(&active); err != nil {
			return agentwire.Schedule{}, err
		}
		if !active {
			continue
		}
		if err := validateAgentGrant(ctx, tx, a.ID, c.check); err != nil {
			return agentwire.Schedule{}, err
		}
		var instance, endpoint, measurement string
		var firstDue int64
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(instance_id,''),COALESCE(endpoint_id,''),COALESCE(measurement_started_at,''),agent_next_due FROM health_checks WHERE id=?", c.id).Scan(&instance, &endpoint, &measurement, &firstDue); err != nil {
			return agentwire.Schedule{}, err
		}
		if !c.check.grantExpiresAt.IsZero() && c.check.grantExpiresAt.Before(deadline) {
			deadline = c.check.grantExpiresAt
		}
		response.Checks = append(response.Checks, agentwire.ScheduledCheck{ID: c.id, Managed: c.check.Managed, CentralPolicy: c.check.CentralPolicy, Revision: c.revision, Definition: c.check.Definition,
			Instance: instance, Endpoint: endpoint, MeasurementStart: measurement, FirstDue: firstDue * 1000,
			Policy: c.check.Central, Interval: c.check.Interval, Timeout: min(30, c.check.Timeout)})
		if c.check.CentralPolicy {
			scope := c.check.Definition.AgentScope()
			scope.AgentID = a.ID
			scopes = append(scopes, scope)
		}
	}
	var networkRevision string
	if a.CentralPolicy != nil && response.Schema == agentwire.ScheduleSchema {
		query := "SELECT CAST(version AS TEXT) FROM network_policy_revision WHERE id=1"
		if tx.provider == "postgres" {
			query += " FOR SHARE"
		}
		if err := tx.QueryRowContext(ctx, query).Scan(&networkRevision); err != nil {
			return agentwire.Schedule{}, err
		}
		current, err := readNetworkPolicy(ctx, tx.QueryContext)
		if err != nil || current.Version != networkRevision {
			return agentwire.Schedule{}, ErrAgentPolicy
		}
		network := health.AgentNetworkSnapshot{Agent: a.ID, Revision: networkRevision, Rules: current.Rules}
		if ceiling := executor.NetworkBootstrap().Deployment; ceiling.CeilingEnabled {
			network.CoreNetworks = &ceiling.CeilingNetworks
		}
		effective := network.Scope(scopes)
		response.Network = &effective
	}
	response.Until = deadline.UnixMilli()
	response.Revision = response.Digest()
	if !response.Valid(a.ID, time.Now()) {
		return agentwire.Schedule{}, ErrAgentPolicy
	}
	for _, c := range response.Checks {
		if _, err := tx.ExecContext(ctx, "UPDATE health_checks SET agent_owner_id=?,agent_authorized_until=CASE WHEN agent_authorized_until>? THEN agent_authorized_until ELSE ? END WHERE id=?",
			a.ID, response.Until, response.Until, c.ID); err != nil {
			return agentwire.Schedule{}, err
		}
	}
	data, err := json.Marshal(response.Checks)
	if err != nil {
		return agentwire.Schedule{}, err
	}
	cutoff := issued.Add(-agentwire.ResultRetention).UnixMilli()
	if _, err := tx.ExecContext(ctx, "DELETE FROM monitoring_agent_schedule_grants WHERE agent_id=? AND expires<?", a.ID, cutoff); err != nil {
		return agentwire.Schedule{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM monitoring_agent_schedule_snapshots WHERE agent_id=? AND revision<>? AND NOT EXISTS
		(SELECT 1 FROM monitoring_agent_schedule_grants WHERE agent_id=? AND revision=monitoring_agent_schedule_snapshots.revision)`, a.ID, response.Revision, a.ID); err != nil {
		return agentwire.Schedule{}, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM monitoring_agent_jobs WHERE agent_id=? AND deadline<? AND schedule_grant<>''`, a.ID, cutoff); err != nil {
		return agentwire.Schedule{}, err
	}
	if err := pruneExecutionRequests(ctx, tx, a.ID, issued); err != nil {
		return agentwire.Schedule{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO monitoring_agent_schedule_snapshots(agent_id,revision,local_policy,checks_json,request_poll_seconds,network_revision) VALUES(?,?,?,?,?,?)
		ON CONFLICT(agent_id,revision) DO NOTHING`, a.ID, response.Revision, a.Policy, string(data), poll, networkRevision); err != nil {
		return agentwire.Schedule{}, err
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO monitoring_agent_schedule_grants(id,agent_id,revision,issued,expires) VALUES(?,?,?,?,?)",
		response.Grant, a.ID, response.Revision, response.Issued, response.Until); err != nil {
		return agentwire.Schedule{}, err
	}
	status, err := json.Marshal(agentwire.ScheduleStatus{ScheduleRequest: request, Desired: response.Revision,
		At: response.Issued, Until: response.Until, Checks: len(response.Checks), DesiredNetworkRevision: networkRevision})
	if err != nil {
		return agentwire.Schedule{}, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE monitoring_agents SET sync_status=? WHERE id=?", string(status), a.ID); err != nil {
		return agentwire.Schedule{}, err
	}
	if err := tx.Commit(); err != nil {
		return agentwire.Schedule{}, err
	}
	if request.Applied == response.Revision {
		response.Unchanged, response.Checks = true, nil
		response.Network = nil
	}
	return response, nil
}

// IngestScheduledResult keeps its original observation time. Existing Agent
// history remains separate from time-sensitive Core incident evaluation.
func (d *Database) IngestScheduledResult(ctx context.Context, a AgentView, access string, result agentwire.ScheduledResult) (agentwire.ResultAcknowledgement, error) {
	ack := agentwire.ResultAcknowledgement{ID: result.Report.ID, Disposition: "Rejected"}
	if !agentwire.ID(result.Report.ID) || result.Finished > time.Now().Add(2*time.Second).UnixMilli() ||
		result.Grant != "" && (!agentwire.ID(result.Grant) || !agentwire.ID(result.Check)) {
		return ack, nil
	}
	tx, err := d.BeginTx(ctx)
	if err != nil {
		return ack, err
	}
	defer tx.Rollback()
	if err := exactlyOne(tx.ExecContext(ctx, "UPDATE monitoring_agents SET sequence_no=sequence_no WHERE id=? AND status='Enabled' AND access_hash=?", a.ID, access)); err != nil {
		return ack, err
	}
	if result.Grant == "" {
		return ingestLeasedResult(ctx, tx, a.ID, result, ack)
	}
	var raw string
	grant := agentwire.Schedule{Agent: a.ID, Grant: result.Grant}
	err = tx.QueryRowContext(ctx, `SELECT s.checks_json,s.local_policy,s.revision,g.issued,g.expires FROM monitoring_agent_schedule_grants g
		JOIN monitoring_agent_schedule_snapshots s ON s.agent_id=g.agent_id AND s.revision=g.revision WHERE g.id=? AND g.agent_id=? AND g.expires>=?`,
		result.Grant, a.ID, time.Now().Add(-agentwire.ResultRetention).UnixMilli()).Scan(&raw, &grant.LocalPolicy, &grant.Revision, &grant.Issued, &grant.Until)
	if errors.Is(err, sql.ErrNoRows) {
		return ack, nil
	}
	if err != nil {
		return ack, err
	}
	if err := json.Unmarshal([]byte(raw), &grant.Checks); err != nil {
		return ack, err
	}
	var check agentwire.ScheduledCheck
	for _, item := range grant.Checks {
		if item.ID == result.Check {
			check = item
			break
		}
	}
	if check.ID == "" || !result.Valid(grant, check) {
		return ack, nil
	}
	data, err := json.Marshal(result.Report)
	if err != nil {
		return ack, err
	}
	state := "Completed"
	if result.Report.Outcome != "Passed" {
		state = "Failed"
	}
	inserted, err := tx.ExecContext(ctx, `INSERT INTO monitoring_agent_jobs(id,agent_id,check_id,config_rev,policy_rev,central_rev,objective,issued,deadline,state,finished,report,schedule_grant)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, result.Report.ID, a.ID, check.ID,
		check.Revision, grant.LocalPolicy, check.Policy, check.Definition.Objective, result.Started, grant.Until, state, result.Finished, string(data), grant.Grant)
	if err != nil {
		return ack, err
	}
	count, err := inserted.RowsAffected()
	if err != nil {
		return ack, err
	}
	if count == 1 {
		if err := recordAgentHistory(ctx, tx, a, grant, check, result); err != nil {
			return ack, err
		}
	}
	var same bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM monitoring_agent_jobs WHERE id=? AND agent_id=?
		AND check_id=? AND schedule_grant=? AND issued=? AND finished=? AND report=?)`,
		result.Report.ID, a.ID, check.ID, grant.Grant, result.Started, result.Finished, string(data)).Scan(&same)
	if err != nil {
		return ack, fmt.Errorf("confirm scheduled Agent result: %w", err)
	}
	if !same {
		return ack, nil
	}
	if err := tx.Commit(); err != nil {
		return ack, err
	}
	ack.Disposition = "Stored"
	return ack, nil
}

func recordAgentHistory(ctx context.Context, tx *Tx, a AgentView, grant agentwire.Schedule, check agentwire.ScheduledCheck, result agentwire.ScheduledResult) error {
	r, def := result.Report, check.Definition
	status := "Unknown"
	if def.Objective == health.LocalHTTPVerification {
		if r.Outcome == "Passed" {
			status = "Healthy"
		} else if r.Outcome == "Failed" && r.Code != "AuthenticationRequired" && r.Code != "AuthorizationDenied" {
			status = "Unhealthy"
		}
	}
	source := health.DiagnosticSource{Type: "Agent", AgentID: a.ID, Name: a.Name}
	diagnostic := health.Diagnostic{RequestedExecutionSource: &source, ExecutionSource: source, ExecutionID: r.ID,
		ExecutionStatus: r.Outcome, ConfigurationRevision: check.Revision, Target: def.AgentScope().DiagnosticTarget,
		EnvironmentID: def.Environment, ServiceID: def.Service, ReasonCode: r.Code, HealthStatus: status,
		CheckedAt: time.UnixMilli(result.Finished).UTC(), NetworkReachability: r.Reachability, NetworkLatencyMS: r.Latency, VerificationLevel: r.Level,
		Evidence: &health.Evidence{Outcome: r.Outcome, Code: r.Code, Level: r.Level, Capabilities: r.Capabilities,
			Reachability: r.Reachability, TLSValidation: r.TLS, Protocol: r.Protocol, Operational: r.Operational, Operation: def.Objective}}
	if r.Code == "AgentLocalPolicyDenied" || r.Code == "ConfigurationRevisionMismatch" || r.Code == "ExecutionFailed" && r.Duration == nil {
		diagnostic.ExecutionSource = health.DiagnosticSource{Type: "None", Name: "Not executed"}
		diagnostic.ExecutionStatus, diagnostic.Evidence = "Could not start", nil
	}
	if r.Duration != nil {
		diagnostic.DurationMS = *r.Duration
	}
	for _, stage := range []health.DiagnosticStage{{Name: "DnsResolution", Status: r.DNS}, {Name: "ResolvedAddressPolicy", Status: r.Addresses}} {
		if stage.Status == "" {
			stage.Status = "NotExecuted"
		}
		diagnostic.Stages = append(diagnostic.Stages, stage)
	}
	evidence, err := json.Marshal(diagnostic)
	if err != nil {
		return err
	}
	metadata, err := json.Marshal(map[string]string{
		"diagnostics": string(evidence), "executionSource": diagnostic.ExecutionSource.Type, "status": status,
		"operationalHealth": status, "checkOutcome": r.Outcome, "reasonCode": r.Code,
		"registryEnvironmentId": def.Environment, "registryServiceId": def.Service, "registryEndpointId": check.Endpoint,
		"registryMeasurementStart": check.MeasurementStart,
		"registryTargetAddress":    def.Host, "registryTargetPort": strconv.Itoa(def.Port), "registryTargetPath": def.Path,
		"registryTargetExpectedStatus": def.Status, "monitorIntervalSeconds": strconv.Itoa(check.Interval), "agentId": a.ID,
		"agentConfigurationRevision": grant.Revision, "agentAuthorizationRevision": check.Policy,
	})
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success,latency_ms,metadata)
		VALUES(?,?,(SELECT id FROM service_instances WHERE id=?),?,?,?,?)`, r.ID, check.ID, check.Instance,
		time.UnixMilli(result.Finished).UTC().Format(time.RFC3339Nano), r.Outcome == "Passed", r.Duration, string(metadata))
	return err
}

func ingestLeasedResult(ctx context.Context, tx *Tx, agent string, result agentwire.ScheduledResult, ack agentwire.ResultAcknowledgement) (agentwire.ResultAcknowledgement, error) {
	var definition, old, state, kind string
	var issued, expires, finished, started int64
	err := tx.QueryRowContext(ctx, `SELECT leased_definition,issued,lease_execution_until,state,COALESCE(report,''),COALESCE(finished,0),request_kind,started
		FROM monitoring_agent_jobs WHERE id=? AND agent_id=? AND leased_definition<>'' AND lease_execution_until>=?`,
		result.Report.ID, agent, time.Now().Add(-agentwire.ResultRetention).UnixMilli()).Scan(&definition, &issued, &expires, &state, &old, &finished, &kind, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return ack, nil
	}
	if err != nil {
		return ack, err
	}
	var def health.LocalDefinition
	if err := json.Unmarshal([]byte(definition), &def); err != nil {
		return ack, err
	}
	if result.Check != "" || result.Revision != def.Revision() || result.Started < issued || result.Started >= expires ||
		result.Finished < result.Started || result.Finished > expires+1000 || !result.Report.ValidFor(def) {
		return ack, nil
	}
	raw, err := json.Marshal(result.Report)
	if err != nil {
		return ack, err
	}
	if old != "" {
		if old != string(raw) || finished != result.Finished {
			return ack, nil
		}
	} else {
		if kind != "" && started == 0 || state != "Running" && state != "Leased" && state != "Expired" {
			return ack, nil
		}
		state = "Failed"
		if kind != "" && result.Report.Code != "AgentLocalPolicyDenied" && result.Report.Code != "ConfigurationRevisionMismatch" &&
			(result.Report.Outcome != "Unknown" || result.Report.Duration != nil) {
			state = "Completed"
		} else if result.Report.Outcome == "Passed" {
			state = "Completed"
		} else if result.Report.Outcome == "Blocked" {
			state = "Rejected"
		}
		if _, err := tx.ExecContext(ctx, "UPDATE monitoring_agent_jobs SET state=?,report=?,finished=? WHERE id=? AND agent_id=?",
			state, string(raw), result.Finished, result.Report.ID, agent); err != nil {
			return ack, err
		}
	}
	if err := tx.Commit(); err != nil {
		return ack, err
	}
	ack.Disposition = "Stored"
	return ack, nil
}
