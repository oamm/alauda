-- Up
CREATE TABLE monitoring_agents (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, environment_id TEXT NOT NULL REFERENCES environments(id),
 status TEXT NOT NULL DEFAULT 'Enabled', enrollment_hash TEXT UNIQUE, enrollment_expires BIGINT NOT NULL,
 registered BIGINT NOT NULL DEFAULT 0, revoked BIGINT NOT NULL DEFAULT 0, identity_hash TEXT UNIQUE,
 access_hash TEXT UNIQUE, access_expires BIGINT NOT NULL DEFAULT 0, sequence_no BIGINT NOT NULL DEFAULT 0,
 hostname TEXT NOT NULL DEFAULT '', architecture TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '',
 heartbeat BIGINT NOT NULL DEFAULT 0, readiness TEXT NOT NULL DEFAULT 'Restricted',
 policy_rev TEXT NOT NULL DEFAULT '', config_rev TEXT NOT NULL DEFAULT '', executor_id TEXT NOT NULL DEFAULT '',
 local_check TEXT NOT NULL DEFAULT '', local_timeout INTEGER NOT NULL DEFAULT 0,
 assigned_check TEXT UNIQUE REFERENCES health_checks(id), next_due BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX monitoring_agents_environment_idx ON monitoring_agents(environment_id,status);
CREATE TABLE monitoring_agent_jobs (
 id TEXT PRIMARY KEY, agent_id TEXT NOT NULL REFERENCES monitoring_agents(id), check_id TEXT NOT NULL REFERENCES health_checks(id),
 config_rev TEXT NOT NULL, policy_rev TEXT NOT NULL, central_rev TEXT NOT NULL, objective TEXT NOT NULL,
 issued BIGINT NOT NULL, deadline BIGINT NOT NULL, state TEXT NOT NULL, finished BIGINT, report TEXT
);
CREATE INDEX monitoring_jobs_agent_time ON monitoring_agent_jobs(agent_id,issued);
CREATE UNIQUE INDEX monitoring_jobs_active ON monitoring_agent_jobs(agent_id) WHERE state IN ('Pending','Leased');
