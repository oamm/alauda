package main

import (
	"context"
	"errors"

	"github.com/company/service-registry/internal/storage"
)

// Compare release-owned objects against the actual migrator on the same engine.
// Extra operator tables are permitted. Unknown Alauda migrations require a matching release.
func verifySchema(ctx context.Context, restored, reference *storage.Database) error {
	if err := reference.RunMigrations(ctx); err != nil {
		return errors.New("could not construct reference schema")
	}
	query := `SELECT 'column', m.name, c.name, upper(c.type) FROM sqlite_schema m JOIN pragma_table_xinfo(m.name) c WHERE m.type='table' AND m.name NOT LIKE 'sqlite_%'
 UNION ALL SELECT 'index',tbl_name,name,'' FROM sqlite_schema WHERE type='index' AND name NOT LIKE 'sqlite_%'
 UNION ALL SELECT 'migration','',name,'' FROM migrations`
	if restored.Provider() == "postgres" {
		query = `SELECT 'column',table_name,column_name,udt_name FROM information_schema.columns WHERE table_schema='public'
 UNION ALL SELECT 'index',tablename,indexname,'' FROM pg_indexes WHERE schemaname='public'
 UNION ALL SELECT 'migration','',name,'' FROM migrations`
	}
	type object [4]string
	inventory := func(db *storage.Database) (map[object]bool, error) {
		rows, err := db.Query(ctx, query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		objects := map[object]bool{}
		for rows.Next() {
			var k object
			if err := rows.Scan(&k[0], &k[1], &k[2], &k[3]); err != nil {
				return nil, err
			}
			objects[k] = true
		}
		return objects, rows.Err()
	}
	want, err := inventory(reference)
	if err != nil {
		return errors.New("could not inspect reference schema")
	}
	got, err := inventory(restored)
	if err != nil {
		return errors.New("could not inspect restored schema")
	}
	for k := range want {
		if !got[k] {
			return errors.New("restored schema is missing a release column, index or migration")
		}
	}
	for k := range got {
		if k[0] == "migration" && !want[k] {
			return errors.New("backup contains migrations unknown to this release")
		}
	}
	return nil
}
