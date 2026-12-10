-- SQLite: rebuild table
-- Up
CREATE TABLE monitoring_agent_jobs_draft_migration (
 id TEXT PRIMARY KEY, agent_id TEXT NOT NULL REFERENCES monitoring_agents(id), check_id TEXT REFERENCES health_checks(id),
 config_rev TEXT NOT NULL, policy_rev TEXT NOT NULL, central_rev TEXT NOT NULL, objective TEXT NOT NULL,
 issued BIGINT NOT NULL, deadline BIGINT NOT NULL, state TEXT NOT NULL, finished BIGINT, report TEXT, draft TEXT,
 CHECK ((check_id IS NULL) <> (draft IS NULL))
);
INSERT INTO monitoring_agent_jobs_draft_migration (id,agent_id,check_id,config_rev,policy_rev,central_rev,objective,issued,deadline,state,finished,report)
SELECT id,agent_id,check_id,config_rev,policy_rev,central_rev,objective,issued,deadline,state,finished,report FROM monitoring_agent_jobs;
DROP TABLE monitoring_agent_jobs;
ALTER TABLE monitoring_agent_jobs_draft_migration RENAME TO monitoring_agent_jobs;
CREATE INDEX monitoring_jobs_agent_time ON monitoring_agent_jobs(agent_id,issued);
CREATE UNIQUE INDEX monitoring_jobs_active ON monitoring_agent_jobs(agent_id) WHERE state IN ('Pending','Leased');
