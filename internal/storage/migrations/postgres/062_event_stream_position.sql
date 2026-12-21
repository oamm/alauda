-- Up
ALTER TABLE events ADD COLUMN stream_position BIGINT NOT NULL DEFAULT 0;
WITH ordered AS (
    SELECT id, ROW_NUMBER() OVER (ORDER BY timestamp::timestamptz, id) AS position FROM events
)
UPDATE events SET stream_position=ordered.position FROM ordered WHERE ordered.id=events.id;
CREATE UNIQUE INDEX idx_events_stream_position ON events(stream_position) WHERE stream_position>0;
CREATE INDEX idx_events_env_stream_position ON events(environment_id,stream_position);
CREATE TABLE event_stream_tail (id INTEGER PRIMARY KEY CHECK(id=1), position BIGINT NOT NULL);
INSERT INTO event_stream_tail SELECT 1,COALESCE(MAX(stream_position),0) FROM events;

CREATE FUNCTION assign_event_stream_position() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE event_stream_tail SET position=position+1 WHERE id=1 RETURNING position INTO NEW.stream_position;
    RETURN NEW;
END;
$$;
CREATE TRIGGER assign_event_stream_position BEFORE INSERT ON events
FOR EACH ROW EXECUTE FUNCTION assign_event_stream_position();
