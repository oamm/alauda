-- Up
ALTER TABLE health_checks ADD COLUMN execution_agent_id TEXT REFERENCES monitoring_agents(id);
ALTER TABLE health_checks ADD COLUMN agent_next_due BIGINT NOT NULL DEFAULT 0;
UPDATE health_checks
 SET execution_agent_id=(SELECT id FROM monitoring_agents WHERE assigned_check=health_checks.id),
     agent_next_due=COALESCE((SELECT next_due FROM monitoring_agents WHERE assigned_check=health_checks.id),0)
 WHERE id IN (SELECT assigned_check FROM monitoring_agents WHERE assigned_check IS NOT NULL);
UPDATE monitoring_agents SET assigned_check=NULL,next_due=0;
CREATE INDEX health_checks_agent_due ON health_checks(execution_agent_id,agent_next_due,id);
ALTER TABLE monitoring_agents ADD COLUMN local_definitions TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agents ADD COLUMN dns_supported BOOLEAN NOT NULL DEFAULT FALSE;
