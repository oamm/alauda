-- Up
CREATE TABLE monitoring_agent_environments (
 agent_id TEXT NOT NULL REFERENCES monitoring_agents(id),
 environment_id TEXT NOT NULL REFERENCES environments(id),
 PRIMARY KEY(agent_id, environment_id)
);
CREATE INDEX monitoring_agent_environment_lookup ON monitoring_agent_environments(environment_id, agent_id);
INSERT INTO monitoring_agent_environments(agent_id, environment_id)
 SELECT id, environment_id FROM monitoring_agents;
