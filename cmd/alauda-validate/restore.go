package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/company/service-registry/internal/storage"
)

const representativeDeployment = "SELECT COUNT(*) FROM service_deployments d JOIN services s ON d.service_id=s.id JOIN environments e ON d.environment_id=e.id WHERE s.name=? AND e.key=? AND d.deleted_at IS NULL AND s.deleted_at IS NULL AND e.deleted_at IS NULL"

func copyBackup(ctx context.Context, source, destination, expected string) error {
	digest, err := hex.DecodeString(expected)
	if err != nil || len(digest) != sha256.Size {
		return errors.New("supply the authorized SHA-256")
	}
	info, err := os.Stat(source)
	if err != nil || !info.Mode().IsRegular() {
		return errors.New("select an offline regular backup file")
	}
	src, err := os.Open(source)
	if err != nil {
		return errors.New("backup unavailable")
	}
	defer src.Close()
	dst, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("cannot create isolated copy")
	}
	defer dst.Close()
	hash := sha256.New()
	w := io.MultiWriter(hash, dst)
	buf := make([]byte, 128<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, readErr := src.Read(buf)
		if n > 0 {
			if _, err := w.Write(buf[:n]); err != nil {
				return errors.New("could not copy backup")
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return errors.New("could not read backup")
		}
	}
	if hex.EncodeToString(hash.Sum(nil)) != hex.EncodeToString(digest) {
		return errors.New("backup digest mismatch")
	}
	if err := dst.Sync(); err != nil {
		return errors.New("could not flush copy")
	}
	return nil
}

func restoreSQLite(ctx context.Context, source, digest, service, environment string, out io.Writer) (result error) {
	if service == "" || environment == "" {
		return errors.New("select a representative service and environment")
	}
	dir, err := os.MkdirTemp("", "alauda-restore-")
	if err != nil {
		return errors.New("cannot allocate private recovery directory")
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			result = errors.New("temporary recovery directory cleanup failed")
		}
	}()
	target := filepath.Join(dir, "restored.db")
	if err := copyBackup(ctx, source, target, digest); err != nil {
		return err
	}
	db, err := storage.NewDatabase(ctx, target)
	if err != nil {
		return errors.New("invalid SQLite backup")
	}
	defer db.Close()
	var count int
	if err = db.QueryRow(ctx, "SELECT COUNT(*) FROM migrations").Scan(&count); err != nil || count == 0 {
		return errors.New("Alauda migration history missing")
	}
	if err = db.RunMigrations(ctx); err != nil {
		return errors.New("restore migration failed")
	}
	ref, err := storage.NewDatabase(ctx, ":memory:")
	if err != nil {
		return errors.New("cannot allocate reference schema")
	}
	defer ref.Close()
	if err := verifySchema(ctx, db, ref); err != nil {
		return err
	}
	var verdict string
	if db.QueryRow(ctx, "PRAGMA integrity_check").Scan(&verdict) != nil || verdict != "ok" {
		return errors.New("database integrity check failed")
	}
	rows, err := db.Query(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return errors.New("foreign key check unavailable")
	}
	bad := rows.Next() || rows.Err() != nil
	rows.Close()
	if bad {
		return errors.New("foreign key integrity check failed")
	}
	if db.QueryRow(ctx, representativeDeployment, service, environment).Scan(&count) != nil || count != 1 {
		return errors.New("expected live deployment missing")
	}
	if db.QueryRow(ctx, "SELECT COUNT(*) FROM migrations").Scan(&count) != nil {
		return errors.New("migration history unavailable")
	}
	fmt.Fprintf(out, "verified restore: digest, migrations=%d, integrity, foreign keys and representative deployment\n", count)
	return nil
}
