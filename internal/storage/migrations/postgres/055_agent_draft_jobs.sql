-- Up
ALTER TABLE monitoring_agent_jobs ALTER COLUMN check_id DROP NOT NULL;
ALTER TABLE monitoring_agent_jobs ADD COLUMN draft TEXT;
ALTER TABLE monitoring_agent_jobs ADD CONSTRAINT monitoring_jobs_target CHECK ((check_id IS NULL) <> (draft IS NULL));
