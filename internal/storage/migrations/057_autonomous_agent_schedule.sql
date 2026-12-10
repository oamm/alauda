-- Up
ALTER TABLE monitoring_agents ADD COLUMN local_destinations TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agents ADD COLUMN autonomous BOOLEAN NOT NULL DEFAULT FALSE;
ALTER TABLE monitoring_agents ADD COLUMN sync_status TEXT NOT NULL DEFAULT '';
ALTER TABLE health_checks ADD COLUMN agent_owner_id TEXT NOT NULL DEFAULT '';
ALTER TABLE health_checks ADD COLUMN agent_authorized_until BIGINT NOT NULL DEFAULT 0;
ALTER TABLE monitoring_agent_jobs ADD COLUMN schedule_grant TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agent_jobs ADD COLUMN leased_definition TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agent_jobs ADD COLUMN lease_execution_until BIGINT NOT NULL DEFAULT 0;
CREATE TABLE monitoring_agent_schedule_snapshots (
 agent_id TEXT NOT NULL REFERENCES monitoring_agents(id), revision TEXT NOT NULL,
 local_policy TEXT NOT NULL, checks_json TEXT NOT NULL, PRIMARY KEY(agent_id,revision)
);
CREATE TABLE monitoring_agent_schedule_grants (
 id TEXT PRIMARY KEY, agent_id TEXT NOT NULL, revision TEXT NOT NULL,
 issued BIGINT NOT NULL, expires BIGINT NOT NULL,
 FOREIGN KEY(agent_id,revision) REFERENCES monitoring_agent_schedule_snapshots(agent_id,revision)
);
CREATE INDEX monitoring_agent_schedule_expiry ON monitoring_agent_schedule_grants(agent_id,expires);
CREATE INDEX monitoring_agent_schedule_revision ON monitoring_agent_schedule_grants(agent_id,revision);
CREATE INDEX monitoring_agent_scheduled_results ON monitoring_agent_jobs(agent_id,deadline) WHERE schedule_grant<>'';
