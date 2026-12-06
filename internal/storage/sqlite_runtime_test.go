package storage

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/testutil"
)

func TestSQLitePersistentRuntime(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	path := filepath.Join(filepath.Dir(testutil.DatabasePath(t)), "private", "runtime.db")
	cfg := config.StorageConfig{Provider: "sqlite", Connection: path, BusyTimeout: 3 * time.Second}
	db, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		for name, permissions := range map[string]os.FileMode{path: 0600, filepath.Dir(path): 0700} {
			info, err := os.Stat(name)
			if err != nil || info.Mode().Perm()&^permissions != 0 {
				t.Fatalf("expected private SQLite permissions on %s", name)
			}
		}
	}

	// Holding multiple connections requires every connection to enforce the same options.
	var connections []*sql.Conn
	for range 4 {
		conn, err := db.GetDB().Conn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		connections = append(connections, conn)
		t.Cleanup(func() { _ = conn.Close() })
		var journal string
		if err := conn.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journal); err != nil || journal != "wal" {
			t.Fatalf("WAL mode = %q: %v", journal, err)
		}
		for q, want := range map[string]int{"PRAGMA foreign_keys": 1, "PRAGMA busy_timeout": 3000} {
			var got int
			if err := conn.QueryRowContext(ctx, q).Scan(&got); err != nil || got != want {
				t.Fatalf("%s = %d: %v", q, got, err)
			}
		}
	}
	for _, conn := range connections {
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
	}

	if err := db.InitializeRetention(ctx, 720); err != nil {
		t.Fatal(err)
	}
	check := createTestHealthCheck(t, ctx, db)
	checks := NewHealthRepository(db)
	services := NewServiceRepository(db)
	const iterations = 16
	workers := []func(int) error{
		func(i int) error {
			_, err := services.Create(ctx, &v1.CreateServiceRequest{Name: fmt.Sprintf("concurrent-%d", i)})
			return err
		},
		func(i int) error {
			_, err := checks.RecordHealthResult(ctx, check, resultAt(true, time.Now().UTC().Add(time.Duration(i)*time.Second)))
			return err
		},
		func(_ int) error {
			_, _, err := db.cleanupStep(ctx)
			return err
		},
		func(_ int) error {
			_, err := checks.ListDueHealthCheckTargets(ctx, 50)
			return err
		},
	}
	var group sync.WaitGroup
	for _, run := range workers {
		group.Go(func() {
			for i := range iterations {
				if err := run(i); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	group.Wait()

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.RunMigrations(ctx); err != nil {
		t.Fatal(err)
	}
	for q, want := range map[string]int{
		"SELECT COUNT(*) FROM services":       iterations + 1,
		"SELECT COUNT(*) FROM health_results": iterations,
		"SELECT COUNT(*) FROM health_checks":  1,
	} {
		var got int
		if err := db.QueryRow(ctx, q).Scan(&got); err != nil || got != want {
			t.Fatalf("%s after reopen = %d, want %d: %v", q, got, want, err)
		}
	}
}

func TestSQLiteFileURIAndReadOnlyReopen(t *testing.T) {
	ctx := t.Context()
	filename := filepath.Join(filepath.Dir(testutil.DatabasePath(t)), "uri fixture", "state.db")
	path := filepath.ToSlash(filename)
	if !filepath.IsAbs(filename) {
		t.Fatal("fixture requires an absolute path")
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	dsn := (&url.URL{Scheme: "file", Path: path}).String()
	db, err := NewDatabase(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "CREATE TABLE fixture (id INTEGER PRIMARY KEY)"); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	readOnly, err := NewDatabase(ctx, dsn+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	var count int
	if err := readOnly.QueryRow(ctx, "SELECT count(*) FROM fixture").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if _, err := readOnly.Exec(ctx, "INSERT INTO fixture VALUES (1)"); err == nil {
		t.Fatal("read-only URI allowed a write")
	}
	for _, malformed := range []string{"", dsn + "?invalid=%", "file://not-local/fixture"} {
		if x, err := NewDatabase(ctx, malformed); err == nil {
			_ = x.Close()
			t.Fatal("invalid database configuration accepted")
		}
	}
}
