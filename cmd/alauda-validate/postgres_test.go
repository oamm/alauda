package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/company/service-registry/internal/storage"
)

func TestRestorePostgresOfflineArchive(t *testing.T) {
	bin := os.Getenv("ALAUDA_TEST_PG_BIN")
	if bin == "" {
		t.Skip("set ALAUDA_TEST_PG_BIN to local PostgreSQL tools including pg_amcheck")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	archive := filepath.Join(t.TempDir(), "synthetic.dump")
	err := withRecoveryCluster(ctx, bin, func(c recoveryCluster, db *storage.Database) error {
		if err := db.RunMigrations(ctx); err != nil {
			return err
		}
		for _, q := range []string{
			"INSERT INTO environments(id,key,name,created_at,updated_at) VALUES('env','fixture','fixture',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)",
			"INSERT INTO services(id,name,display_name,created_at,updated_at) VALUES('svc','synthetic','fixture',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)",
			"INSERT INTO service_deployments(id,service_id,environment_id,created_at,updated_at) VALUES('dep','svc','env',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)",
		} {
			if _, err := db.Exec(ctx, q); err != nil {
				return err
			}
		}
		return c.command(ctx, "pg_dump", "--format=custom", "--file="+archive, "postgres")
	})
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err = restorePostgres(ctx, bin, archive, hex.EncodeToString(h.Sum(nil)), "synthetic", "fixture", io.Discard); err != nil {
		t.Fatal(err)
	}
}
