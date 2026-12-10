-- Up
-- Older binaries must fail closed rather than ignore extended Deny scopes.
ALTER TABLE network_policy_rules RENAME COLUMN document TO policy_document;
ALTER TABLE monitoring_agents ADD COLUMN deployment_ceiling TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agent_schedule_snapshots ADD COLUMN network_revision TEXT NOT NULL DEFAULT '';
