package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"

	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
)

// Recovery always initializes its own cluster. There is deliberately no input DSN.
type recoveryCluster struct {
	bin, work, port, password string
}

func (c recoveryCluster) database(ctx context.Context, name string) (*storage.Database, error) {
	return storage.NewStorage(ctx, "postgres", "postgres://recovery:"+c.password+"@127.0.0.1:"+c.port+"/"+name+"?sslmode=disable")
}
func (c recoveryCluster) command(ctx context.Context, name string, args ...string) error {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	cmd := exec.CommandContext(ctx, filepath.Join(c.bin, name), args...)
	cmd.Dir = c.work
	for _, key := range []string{"PATH", "SystemRoot", "WINDIR", "TEMP", "TMP", "TMPDIR", "LANG"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	cmd.Env = append(cmd.Env, "PGHOST=127.0.0.1", "PGPORT="+c.port, "PGUSER=recovery", "PGPASSWORD="+c.password, "PGDATABASE=postgres", "PGCONNECT_TIMEOUT=5", "PGSSLMODE=disable")
	// Tool stderr may quote archive SQL, connection parameters or data.
	if err := cmd.Run(); err != nil {
		return errors.New("isolated PostgreSQL tool failed: " + name)
	}
	return nil
}

func withRecoveryCluster(ctx context.Context, bin string, work func(recoveryCluster, *storage.Database) error) (result error) {
	if !filepath.IsAbs(bin) {
		return errors.New("supply an absolute trusted PostgreSQL bin directory")
	}
	dir, err := os.MkdirTemp("", "alauda-recovery-pg-")
	if err != nil {
		return errors.New("cannot allocate private cluster directory")
	}
	c := recoveryCluster{bin: bin, work: dir, password: uuid.NewString()}
	data := filepath.Join(dir, "data")
	defer func() {
		if _, err := os.Stat(filepath.Join(data, "postmaster.pid")); err == nil {
			shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if c.command(shutdown, "pg_ctl", "-D", data, "-m", "fast", "-w", "stop") != nil {
				result = errors.New("isolated cluster stop failed; retained private recovery directory")
				return
			}
		}
		if os.RemoveAll(dir) != nil {
			result = errors.New("isolated cluster directory cleanup failed")
		}
	}()
	// An occupied port causes startup failure. No connection is made until pg_ctl confirms this cluster started.
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return errors.New("cannot reserve loopback port")
	}
	c.port = strconv.Itoa(l.Addr().(*net.TCPAddr).Port)
	l.Close()
	pw := filepath.Join(dir, "bootstrap")
	if err = os.WriteFile(pw, []byte(c.password+"\n"), 0600); err != nil {
		return errors.New("cannot initialize cluster credentials")
	}
	if err = c.command(ctx, "initdb", "-D", data, "-U", "recovery", "--pwfile="+pw, "--auth=scram-sha-256", "--locale=C", "--encoding=UTF8"); err != nil {
		return err
	}
	if err = os.Remove(pw); err != nil {
		return errors.New("could not remove bootstrap file")
	}
	config := "listen_addresses='127.0.0.1'\nport=" + c.port + "\nunix_socket_directories=''\n"
	if err = os.WriteFile(filepath.Join(data, "postgresql.auto.conf"), []byte(config), 0600); err != nil {
		return errors.New("cannot confine recovery listener")
	}
	if err = c.command(ctx, "pg_ctl", "-D", data, "-l", filepath.Join(dir, "server.log"), "-w", "start"); err != nil {
		return err
	}
	db, err := c.database(ctx, "postgres")
	if err != nil {
		return errors.New("isolated cluster unavailable")
	}
	defer db.Close()
	return work(c, db)
}

func restorePostgres(ctx context.Context, bin, source, digest, service, environment string, out io.Writer) error {
	if service == "" || environment == "" {
		return errors.New("select a representative deployment")
	}
	return withRecoveryCluster(ctx, bin, func(c recoveryCluster, db *storage.Database) error {
		archive := filepath.Join(c.work, "authorized.dump")
		if err := copyBackup(ctx, source, archive, digest); err != nil {
			return err
		}
		if err := c.command(ctx, "pg_restore", "--format=custom", "--single-transaction", "--exit-on-error", "--no-owner", "--no-acl", "--dbname=postgres", archive); err != nil {
			return err
		}
		var n int
		if db.QueryRow(ctx, "SELECT COUNT(*) FROM migrations").Scan(&n) != nil || n < 1 {
			return errors.New("migration history missing")
		}
		if err := db.RunMigrations(ctx); err != nil {
			return errors.New("restored migrations failed")
		}
		if _, err := db.Exec(ctx, "CREATE DATABASE alauda_release_reference"); err != nil {
			return errors.New("cannot allocate isolated reference database")
		}
		ref, err := c.database(ctx, "alauda_release_reference")
		if err != nil {
			return errors.New("cannot open reference database")
		}
		defer ref.Close()
		if err := verifySchema(ctx, db, ref); err != nil {
			return err
		}
		// Verify physical relations and indexes in this disposable cluster only.
		if err := c.command(ctx, "pg_amcheck", "--install-missing", "--database=postgres"); err != nil {
			return err
		}
		if db.QueryRow(ctx, "SELECT COUNT(*) FROM pg_constraint WHERE contype='f' AND NOT convalidated").Scan(&n) != nil || n != 0 {
			return errors.New("unvalidated foreign keys")
		}
		if db.QueryRow(ctx, representativeDeployment, service, environment).Scan(&n) != nil || n != 1 {
			return errors.New("expected live deployment missing")
		}
		fmt.Fprintln(out, "verified PostgreSQL restore: digest, migrations, physical checks, foreign keys and representative deployment")
		return nil
	})
}
