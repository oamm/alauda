-- Up
ALTER TABLE monitoring_agents ADD COLUMN applied_schedule_revision TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agents ADD COLUMN applied_schedule_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN applied_schedule_issued BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN applied_schedule_until BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN schedule_error TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agents ADD COLUMN request_poll_seconds INTEGER NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN next_request_poll_ms BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN next_schedule_poll_ms BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agent_schedule_snapshots ADD COLUMN request_poll_seconds INTEGER NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agents ADD COLUMN applied_request_poll_seconds INTEGER NOT NULL DEFAULT 0;
CREATE TABLE monitoring_agent_applied_checks (
 agent_id TEXT NOT NULL REFERENCES monitoring_agents(id), check_id TEXT NOT NULL REFERENCES health_checks(id),
 revision TEXT NOT NULL, policy_revision TEXT NOT NULL, applied_at BIGINT NOT NULL, PRIMARY KEY(agent_id,check_id)
);
CREATE TABLE monitoring_agent_check_issues (
 agent_id TEXT NOT NULL REFERENCES monitoring_agents(id), check_id TEXT NOT NULL REFERENCES health_checks(id),
 revision TEXT NOT NULL, reason TEXT NOT NULL, PRIMARY KEY(agent_id,check_id)
);
ALTER TABLE monitoring_agent_jobs ADD COLUMN request_kind TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agent_jobs ADD COLUMN request_environment TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agent_jobs ADD COLUMN request_resource_name TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agent_jobs ADD COLUMN requested_by TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agent_jobs ADD COLUMN requester_id TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agent_jobs ADD COLUMN requested_at BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agent_jobs ADD COLUMN request_expires BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agent_jobs ADD COLUMN required_revision TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agent_jobs ADD COLUMN started BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agent_jobs ADD COLUMN rejection TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agent_jobs ADD COLUMN idempotency_key TEXT NOT NULL DEFAULT '';
CREATE INDEX monitoring_requests_fifo ON monitoring_agent_jobs(agent_id,state,requested_at,id) WHERE request_kind<>'';
CREATE INDEX monitoring_requests_recent ON monitoring_agent_jobs(requested_at,id) WHERE request_kind<>'';
CREATE INDEX monitoring_requests_retention ON monitoring_agent_jobs(agent_id,deadline) WHERE request_kind<>'';
CREATE UNIQUE INDEX monitoring_requests_idempotency ON monitoring_agent_jobs(requester_id,idempotency_key) WHERE idempotency_key<>'';
DROP INDEX monitoring_jobs_active;
CREATE UNIQUE INDEX monitoring_jobs_active ON monitoring_agent_jobs(agent_id) WHERE state IN ('Leased','Running') OR (state='Pending' AND request_kind='');
UPDATE monitoring_agent_jobs SET state='Cancelled' WHERE state='Pending' AND draft IS NOT NULL;
