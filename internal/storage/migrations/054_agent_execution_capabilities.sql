-- Up
ALTER TABLE monitoring_agents ADD COLUMN local_dns_name TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agents ADD COLUMN local_environment TEXT NOT NULL DEFAULT '';
ALTER TABLE monitoring_agents ADD COLUMN http_supported BOOLEAN NOT NULL DEFAULT FALSE;
