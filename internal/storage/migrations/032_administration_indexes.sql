-- Up
CREATE INDEX idx_health_results_policy_denied ON health_results(julianday(timestamp)) WHERE error_type='policy_denied';
CREATE INDEX idx_health_results_check_time_id ON health_results(health_check_id,julianday(timestamp) DESC,id DESC);
CREATE INDEX idx_incidents_evidence ON incidents(resolution_evidence_health_result_id);
CREATE INDEX idx_incidents_resolved_history ON incidents(julianday(resolved_at));
CREATE INDEX idx_operational_event_history ON events(julianday(timestamp));
CREATE INDEX idx_cleanup_executions_finished ON cleanup_executions(finished_us);

-- Down
DROP INDEX idx_cleanup_executions_finished;
DROP INDEX idx_operational_event_history;
DROP INDEX idx_incidents_resolved_history;
DROP INDEX idx_incidents_evidence;
DROP INDEX idx_health_results_check_time_id;
DROP INDEX idx_health_results_policy_denied;
