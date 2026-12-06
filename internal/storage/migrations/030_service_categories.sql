-- SQLite: rebuild table (foreign-key validation around ALTER ADD COLUMN)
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

ALTER TABLE services ADD COLUMN category_id TEXT NOT NULL DEFAULT 'category-uncategorized'
    REFERENCES service_categories(id) ON DELETE RESTRICT;
CREATE INDEX idx_services_category ON services(category_id);
CREATE TRIGGER service_categories_protect_update BEFORE UPDATE ON service_categories
WHEN OLD.is_system OR NEW.is_system
BEGIN SELECT RAISE(ABORT, 'protected service category'); END;
CREATE TRIGGER service_categories_protect_delete BEFORE DELETE ON service_categories
WHEN OLD.is_system
BEGIN SELECT RAISE(ABORT, 'protected service category'); END;
-- Down
DROP TRIGGER service_categories_protect_update;
DROP TRIGGER service_categories_protect_delete;
DROP INDEX idx_services_category;
ALTER TABLE services DROP COLUMN category_id;
DROP TABLE service_category_write_lock;
DROP TABLE service_categories;
