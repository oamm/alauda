-- Up
-- Alauda writes ISO-8601 timestamps with an explicit offset. Keep indexed
-- comparisons independent of the database connection's display settings.
CREATE FUNCTION alauda_admin_time(value TEXT) RETURNS TIMESTAMPTZ
LANGUAGE SQL IMMUTABLE STRICT SET DateStyle = 'ISO, YMD' SET TimeZone = 'UTC'
AS 'SELECT value::timestamptz';
CREATE INDEX idx_health_results_policy_denied ON health_results(alauda_admin_time(timestamp)) WHERE error_type='policy_denied';
CREATE INDEX idx_health_results_check_time_id ON health_results(health_check_id,alauda_admin_time(timestamp) DESC,id DESC);
CREATE INDEX idx_incidents_evidence ON incidents(resolution_evidence_health_result_id);
CREATE INDEX idx_incidents_resolved_history ON incidents(alauda_admin_time(resolved_at));
CREATE INDEX idx_operational_event_history ON events(alauda_admin_time(timestamp));
CREATE INDEX idx_cleanup_executions_finished ON cleanup_executions(finished_us);

-- Down
DROP INDEX idx_cleanup_executions_finished;
DROP INDEX idx_operational_event_history;
DROP INDEX idx_incidents_resolved_history;
DROP INDEX idx_incidents_evidence;
DROP INDEX idx_health_results_check_time_id;
DROP INDEX idx_health_results_policy_denied;
DROP FUNCTION alauda_admin_time(TEXT);
