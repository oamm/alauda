-- Up
ALTER TABLE monitoring_agents ADD COLUMN display_name TEXT;

-- Down
ALTER TABLE monitoring_agents DROP COLUMN display_name;
