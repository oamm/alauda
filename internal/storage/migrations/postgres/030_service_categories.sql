-- Up
CREATE TABLE service_categories (
    id TEXT PRIMARY KEY,
    key TEXT NOT NULL UNIQUE,
    name TEXT NOT NULL,
    name_fold TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    icon_key TEXT NOT NULL,
    color_key TEXT NOT NULL,
    is_system BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE TABLE service_category_write_lock (id INTEGER PRIMARY KEY CHECK (id = 1));
INSERT INTO service_category_write_lock (id) VALUES (1);

ALTER TABLE services ADD COLUMN category_id TEXT REFERENCES service_categories(id) ON DELETE RESTRICT;
CREATE INDEX idx_services_category ON services(category_id);
CREATE FUNCTION protect_system_service_category() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.is_system THEN
        RAISE EXCEPTION 'protected service category' USING ERRCODE = '23514';
    END IF;
    IF TG_OP = 'DELETE' THEN RETURN OLD; END IF;
    IF NEW.is_system THEN
        RAISE EXCEPTION 'protected service category' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;
CREATE TRIGGER service_categories_protect BEFORE UPDATE OR DELETE ON service_categories
FOR EACH ROW EXECUTE FUNCTION protect_system_service_category();
-- Down
DROP TRIGGER service_categories_protect ON service_categories;
DROP FUNCTION protect_system_service_category();
DROP INDEX idx_services_category;
ALTER TABLE services DROP COLUMN category_id;
DROP TABLE service_category_write_lock;
DROP TABLE service_categories;
