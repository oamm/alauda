package storage

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"embed"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/telemetry/perf"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	_ "github.com/mattn/go-sqlite3"
)

//go:embed migrations
var migrations embed.FS

type Database struct {
	db        *sql.DB
	provider  string
	runtimeMu sync.Mutex
}

// Tx keeps dialect details inside storage while preserving database/sql transaction behavior.
type Tx struct {
	tx       *sql.Tx
	provider string
}

func NewDatabase(ctx context.Context, dbPath string) (*Database, error) {
	return NewStorage(ctx, "sqlite", dbPath)
}

func Open(ctx context.Context, cfg config.StorageConfig) (*Database, error) {
	if cfg.Provider == "postgres" {
		return openPostgres(ctx, cfg.Connection)
	}
	return newStorage(ctx, cfg.Provider, cfg.Connection, cfg.BusyTimeout)
}

func openPostgres(ctx context.Context, connection string) (*Database, error) {
	u, err := url.Parse(connection)
	if err != nil || u.Hostname() == "" || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		return nil, errors.New("invalid PostgreSQL connection URL")
	}
	q, err := url.ParseQuery(u.RawQuery)
	mode := q.Get("sslmode")
	if err != nil || len(q["sslmode"]) != 1 || (mode != "disable" && mode != "require" && mode != "verify-ca" && mode != "verify-full") {
		return nil, errors.New("PostgreSQL requires an explicit, non-opportunistic sslmode")
	}
	if mode == "disable" {
		// pgx processes CA options even when sslmode is disable. An explicit
		// empty value prevents ambient PGSSL* settings from loading files.
		for _, key := range []string{"sslrootcert", "sslcert", "sslkey", "sslpassword", "sslnegotiation"} {
			q.Set(key, "")
		}
		u.RawQuery = q.Encode()
	}
	options, err := pgx.ParseConfig(u.String())
	if err != nil {
		return nil, errors.New("invalid PostgreSQL connection or certificate configuration")
	}
	encrypted := mode != "disable"
	if (options.TLSConfig != nil) != encrypted {
		return nil, errors.New("PostgreSQL driver transport does not match sslmode")
	}
	for _, fallback := range options.Fallbacks {
		if (fallback.TLSConfig != nil) != encrypted {
			return nil, errors.New("PostgreSQL fallback violates sslmode")
		}
	}
	db := stdlib.OpenDB(*options)
	configurePostgresPool(db)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, errors.New("PostgreSQL connection failed; verify the server, certificates and identity")
	}
	return &Database{db: db, provider: "postgres"}, nil
}

func NewStorage(ctx context.Context, provider, connection string) (*Database, error) {
	return newStorage(ctx, provider, connection, 0)
}

func newStorage(ctx context.Context, provider, connection string, busyTimeout time.Duration) (*Database, error) {
	var driver, dsn string
	switch provider {
	case "postgres":
		driver, dsn = "pgx", connection
	case "sqlite":
		var err error
		dsn, err = sqliteDSN(connection, busyTimeout)
		if err != nil {
			return nil, err
		}
		driver = "sqlite3"
	default:
		return nil, fmt.Errorf("unsupported storage provider %q; supported values: postgres, sqlite", provider)
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s database: %w", provider, err)
	}
	if provider == "sqlite" {
		// A small pool allows callers to read while an iterator remains open; WAL and
		// busy_timeout serialize the few concurrent writes without pool starvation.
		db.SetMaxOpenConns(4)
		db.SetMaxIdleConns(4)
	} else {
		configurePostgresPool(db)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping %s database: %w", provider, err)
	}
	return &Database{db: db, provider: provider}, nil
}

const postgresIdleConnections = 12

func configurePostgresPool(db *sql.DB) {
	// Keep sessions across short request bursts without increasing active
	// concurrency. Release idle capacity after the burst has subsided.
	db.SetMaxIdleConns(postgresIdleConnections)
	db.SetConnMaxIdleTime(time.Minute)
}

func sqliteDSN(path string, busyTimeout time.Duration) (string, error) {
	if path == "" {
		return "", errors.New("SQLite database path is required")
	}
	if path == ":memory:" {
		path = "file:alauda-" + uuid.NewString() + "?mode=memory&cache=shared"
	}
	name, rawQuery, _ := strings.Cut(path, "?")
	options, err := url.ParseQuery(rawQuery)
	if err != nil {
		return "", errors.New("invalid SQLite connection options")
	}
	memory := name == "file::memory:" || options.Get("mode") == "memory"
	readOnly := options.Get("mode") == "ro" || options.Get("immutable") == "1"
	if !memory && !readOnly && options.Get("mode") != "rw" {
		filename := name
		if strings.HasPrefix(name, "file:") {
			u, err := url.Parse(name)
			if err != nil || (u.Host != "" && u.Host != "localhost") {
				return "", errors.New("invalid SQLite file URI")
			}
			filename = u.Path
			if u.Opaque != "" {
				filename, err = url.PathUnescape(u.Opaque)
				if err != nil {
					return "", errors.New("invalid SQLite file URI")
				}
			}
		}
		if err := prepareSQLiteFile(filename); err != nil {
			return "", err
		}
	}

	if busyTimeout <= 0 {
		busyTimeout = 5 * time.Second
	}
	// Set connection-local options for every pool connection. BEGIN IMMEDIATE
	// makes disk-backed writers wait before reading a snapshot they must update.
	options.Del("_fk")
	options.Set("_foreign_keys", "on")
	options.Del("_timeout")
	options.Set("_busy_timeout", fmt.Sprint(max(1, busyTimeout.Milliseconds())))
	if !memory && !readOnly {
		options.Del("_journal")
		options.Set("_journal_mode", "WAL")
		options.Set("_txlock", "immediate")
	}
	return name + "?" + options.Encode(), nil
}

func prepareSQLiteFile(filename string) error {
	// File URIs can use /C:/ on Windows as well as drive-letter paths.
	if len(filename) >= 3 && filename[0] == '/' && filename[2] == ':' {
		filename = filename[1:]
	}
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		return fmt.Errorf("create SQLite data directory: %w", err)
	}
	f, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create private SQLite database: %w", err)
	}
	return f.Close()
}

func (d *Database) Provider() string { return d.provider }
func (d *Database) Close() error     { return d.db.Close() }
func (d *Database) GetDB() *sql.DB   { return d.db }
func (d *Database) Ready(ctx context.Context) error {
	if err := d.db.PingContext(ctx); err != nil {
		return err
	}
	if d.provider == "sqlite" {
		var value int
		return d.db.QueryRowContext(ctx, "SELECT 1").Scan(&value)
	}
	return nil
}

func (d *Database) RunMigrations(ctx context.Context) error { return RunMigrations(ctx, d) }

func RunMigrations(ctx context.Context, d *Database) error {
	if err := runMigrationsBefore(ctx, d, ""); err != nil {
		return err
	}
	// Initialize the additive composition document once, retaining existing approvals.
	return d.initializeStatusComposition(ctx)
}

func runMigrationsBefore(ctx context.Context, d *Database, before string) error {
	create := `CREATE TABLE IF NOT EXISTS migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`
	if d.provider == "postgres" {
		create = `CREATE TABLE IF NOT EXISTS migrations (name TEXT PRIMARY KEY, applied_at TEXT NOT NULL)`
	}
	if _, err := d.db.ExecContext(ctx, create); err != nil {
		return fmt.Errorf("create migrations table: %w", err)
	}
	entries, err := migrations.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		if before != "" && entry.Name() >= before {
			break
		}
		var applied bool
		if err := d.QueryRow(ctx, "SELECT COUNT(*) > 0 FROM migrations WHERE name = ?", entry.Name()).Scan(&applied); err != nil {
			return fmt.Errorf("check migration %s: %w", entry.Name(), err)
		}
		if applied {
			continue
		}
		migrationPath := "migrations/" + entry.Name()
		if d.provider == "postgres" {
			providerPath := "migrations/postgres/" + entry.Name()
			if _, statErr := migrations.ReadFile(providerPath); statErr == nil {
				migrationPath = providerPath
			}
		}
		content, err := migrations.ReadFile(migrationPath)
		if err != nil {
			return err
		}
		parts := strings.SplitN(string(content), "-- Up", 2)
		if len(parts) < 2 {
			continue
		}
		up := strings.TrimSpace(strings.SplitN(parts[1], "-- Down", 2)[0])
		rebuild := d.provider == "sqlite" && strings.Contains(parts[0], "-- SQLite: rebuild table")
		if err := d.applyMigration(ctx, entry.Name(), up, rebuild); err != nil {
			return fmt.Errorf("apply migration %s: %w", entry.Name(), err)
		}
		slog.Info("Migration completed", slog.String("name", entry.Name()), slog.String("provider", d.provider))
	}
	return nil
}

func (d *Database) applyMigration(ctx context.Context, name, up string, rebuild bool) (err error) {
	begin := d.db.BeginTx
	if rebuild {
		// SQLite requires changing foreign key enforcement outside the rebuild transaction.
		conn, connErr := d.db.Conn(ctx)
		if connErr != nil {
			return connErr
		}
		defer conn.Close()
		defer func() {
			if _, restoreErr := conn.ExecContext(context.WithoutCancel(ctx), "PRAGMA foreign_keys = ON"); restoreErr != nil {
				_ = conn.Raw(func(any) error { return driver.ErrBadConn })
				err = errors.Join(err, fmt.Errorf("restore SQLite foreign key enforcement: %w", restoreErr))
			}
		}()
		if _, err := conn.ExecContext(ctx, "PRAGMA foreign_keys = OFF"); err != nil {
			return err
		}
		begin = conn.BeginTx
	}

	sqlTx, err := begin(ctx, nil)
	if err != nil {
		return err
	}
	tx := &Tx{tx: sqlTx, provider: d.provider}
	defer tx.Rollback()
	if name == "046_health_operations.sql" || name == "047_status_history_default.sql" || name == "048_independent_health_checks.sql" ||
		name == "049_registered_secrets.sql" || name == "050_secret_cache.sql" || name == "051_instance_environments.sql" ||
		name == "052_secret_environment_scope.sql" || name == "053_agent_host_pin.sql" || name == "054_agent_execution_capabilities.sql" || name == "055_agent_draft_jobs.sql" || name == "056_agent_monitor_dispatch.sql" || name == "057_autonomous_agent_schedule.sql" || name == "058_agent_execution_requests.sql" ||
		name == "059_agent_network_policy.sql" || name == "060_primary_instances.sql" || name == "061_backfill_primary_instances.sql" ||
		name == "062_event_stream_position.sql" {
		// Recheck after obtaining the migration lock. Other startup attempts
		// may have completed the upgrade after the initial check.
		if d.provider == "postgres" {
			lock := "LOCK TABLE migrations IN SHARE ROW EXCLUSIVE MODE"
			if name == "046_health_operations.sql" {
				lock = `LOCK TABLE migrations,environments,services,service_deployments,
					service_instances,endpoints,health_checks,health_secret_bindings,scoped_health_policies IN SHARE ROW EXCLUSIVE MODE`
			}
			if _, err := tx.ExecContext(ctx, lock); err != nil {
				return err
			}
		}
		var applied bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM migrations WHERE name=?)", name).Scan(&applied); err != nil {
			return err
		}
		if applied {
			return nil
		}
	}
	if name == "061_backfill_primary_instances.sql" {
		// Keep the membership count and assignment consistent with concurrent registry writes.
		if err := lockHealthAssociations(ctx, tx); err != nil {
			return err
		}
	}
	if d.provider == "sqlite" && name == "025_endpoint_kind.sql" {
		if err := migrateSQLiteEndpointKind(ctx, tx); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, up); err != nil {
		return err
	}
	if name == "051_instance_environments.sql" || name == "052_secret_environment_scope.sql" {
		if err := freezeInstanceResultEnvironments(ctx, tx, "", ""); err != nil {
			return err
		}
	}
	if name == "041_secret_environment_mappings.sql" {
		if err := migrateSecretMappings(ctx, tx); err != nil {
			return err
		}
	}
	if name == "046_health_operations.sql" {
		if err := migrateHealthOperations(ctx, tx); err != nil {
			return err
		}
	}
	var categoryReport ClassificationReport
	if name == categoryMigration {
		categoryReport, err = finishCategoryMigration(ctx, tx)
		if err != nil {
			return err
		}
	}
	if rebuild {
		var invalid bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pragma_foreign_key_check)").Scan(&invalid); err != nil {
			return err
		}
		if invalid {
			return errors.New("SQLite foreign key check failed after table rebuild")
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO migrations (name, applied_at) VALUES (?, ?)", name, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if name == categoryMigration {
		logCategoryMigration(categoryReport)
	}
	return nil
}

func migrateSQLiteEndpointKind(ctx context.Context, tx *Tx) error {
	var legacy bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM pragma_table_info('endpoints') WHERE name = 'protocol')").Scan(&legacy); err != nil || !legacy {
		return err
	}
	// Older SQLite versions of Alauda stored protocol numbers in a TEXT column.
	_, err := tx.ExecContext(ctx, `
		DROP INDEX IF EXISTS idx_endpoints_protocol;
		ALTER TABLE endpoints ADD COLUMN kind INTEGER NOT NULL DEFAULT 0;
		UPDATE endpoints SET kind = CAST(protocol AS INTEGER);
		ALTER TABLE endpoints DROP COLUMN protocol;
	`)
	return err
}

func (d *Database) QueryRow(ctx context.Context, q string, args ...any) *sql.Row {
	return d.db.QueryRowContext(ctx, d.query(q), args...)
}
func (d *Database) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	return d.Query(ctx, q, args...)
}
func (d *Database) Query(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	started := time.Now()
	defer func() { perf.Phase["sql_query"].Observe(time.Since(started)) }()
	return d.db.QueryContext(ctx, d.query(q), args...)
}
func (d *Database) Exec(ctx context.Context, q string, args ...any) (sql.Result, error) {
	started := time.Now()
	defer func() { perf.Phase["sql_execute"].Observe(time.Since(started)) }()
	return d.db.ExecContext(ctx, d.query(q), args...)
}
func (d *Database) BeginTx(ctx context.Context) (*Tx, error) {
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	return &Tx{tx: tx, provider: d.provider}, nil
}

// LockRegistrationScope serializes read-then-write registrations for the same deployment.
func (d *Database) LockRegistrationScope(ctx context.Context, tx *Tx, deploymentID string) error {
	if d.provider != "postgres" {
		return nil
	}
	var id string
	return tx.QueryRowContext(ctx, "SELECT id FROM service_deployments WHERE id = ? FOR UPDATE", deploymentID).Scan(&id)
}

func (d *Database) AcquireRegistrationLock() func() {
	if d.provider != "sqlite" {
		return func() {}
	}
	d.runtimeMu.Lock()
	return d.runtimeMu.Unlock
}

func (d *Database) query(q string) string { return dialectQuery(q, d.provider) }
func (t *Tx) QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row {
	return t.tx.QueryRowContext(ctx, dialectQuery(q, t.provider), args...)
}
func (t *Tx) QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error) {
	started := time.Now()
	defer func() { perf.Phase["sql_query"].Observe(time.Since(started)) }()
	return t.tx.QueryContext(ctx, dialectQuery(q, t.provider), args...)
}
func (t *Tx) ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error) {
	started := time.Now()
	defer func() { perf.Phase["sql_execute"].Observe(time.Since(started)) }()
	return t.tx.ExecContext(ctx, dialectQuery(q, t.provider), args...)
}
func (t *Tx) Commit() error   { return t.tx.Commit() }
func (t *Tx) Rollback() error { return t.tx.Rollback() }

type transaction interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func dialectQuery(query, provider string) string {
	if provider != "postgres" {
		return query
	}
	query = strings.ReplaceAll(query, "julianday(latest.timestamp) <= julianday('now') - (CAST(hc.interval_seconds AS REAL) / 86400.0)", "latest.timestamp::timestamptz <= now() - (hc.interval_seconds * INTERVAL '1 second')")
	query = strings.ReplaceAll(query, "julianday(latest.timestamp) <= julianday(?) - (CAST(hc.interval_seconds AS REAL) / 86400.0)", "latest.timestamp::timestamptz <= ?::timestamptz - (hc.interval_seconds * INTERVAL '1 second')")
	query = strings.ReplaceAll(query, "CAST((julianday(?) - julianday(opened_at)) * 86400 AS INTEGER)", "CAST(EXTRACT(EPOCH FROM (?::timestamptz - opened_at::timestamptz)) AS INTEGER)")
	query = strings.ReplaceAll(query, "julianday(COALESCE(resolved_at, ?))", "COALESCE(resolved_at::timestamptz, ?::timestamptz)")
	query = strings.ReplaceAll(query, "julianday(COALESCE(latest.timestamp, hc.created_at))", "COALESCE(latest.timestamp::timestamptz, hc.created_at::timestamptz)")
	ignoreConflicts := strings.Contains(query, "INSERT OR IGNORE INTO")
	query = strings.ReplaceAll(query, "INSERT OR IGNORE INTO", "INSERT INTO")
	if ignoreConflicts {
		query += " ON CONFLICT DO NOTHING"
	}
	query = strings.ReplaceAll(query, " COLLATE NOCASE", "")
	query = strings.ReplaceAll(query, "julianday(hr.timestamp)", "alauda_admin_time(hr.timestamp)")
	query = strings.ReplaceAll(query, "strftime('%s',hr.timestamp)", "FLOOR(EXTRACT(EPOCH FROM alauda_admin_time(hr.timestamp)))")
	query = strings.ReplaceAll(query, "strftime('%s','now')", "FLOOR(EXTRACT(EPOCH FROM now()))")
	query = strings.ReplaceAll(query, "julianday(latest.timestamp)", "alauda_admin_time(latest.timestamp)")
	query = strings.ReplaceAll(query, "julianday(hr.resolved_at)", "alauda_admin_time(hr.resolved_at)")
	query = strings.ReplaceAll(query, "julianday(?)", "?::timestamptz")
	query = strings.ReplaceAll(query, "julianday('now')", "now()")
	query = regexp.MustCompile(`julianday\(([a-zA-Z_][a-zA-Z0-9_.]*)\)`).ReplaceAllString(query, "$1::timestamptz")
	query = regexp.MustCompile(`ORDER BY ((?:[a-zA-Z_][a-zA-Z0-9_]*\.)?(?:timestamp|[a-zA-Z_]+_at))(\s+(?:ASC|DESC))`).ReplaceAllString(query, "ORDER BY $1::timestamptz$2")
	// PostgreSQL requires ORDER BY expressions of a SELECT DISTINCT query to
	// appear in its projection. created_at is already selected, so sort by the
	// stored timestamp text as SQLite does for this service-list query.
	if strings.Contains(query, "SELECT DISTINCT s.id, s.name") {
		query = strings.ReplaceAll(query, "ORDER BY s.created_at::timestamptz", "ORDER BY s.created_at")
	}
	query = strings.ReplaceAll(query, "COALESCE(json_extract(hc.metadata, '$.path'), '')", "COALESCE(hc.metadata::jsonb ->> 'path', '')")
	query = strings.ReplaceAll(query, "COALESCE(json_extract(hc.metadata, '$.expectedStatus'), '')", "COALESCE(hc.metadata::jsonb ->> 'expectedStatus', '')")
	query = strings.ReplaceAll(query, "json_extract(hr.metadata, '$.status')", "(hr.metadata::jsonb ->> 'status')")
	query = strings.ReplaceAll(query, "json_extract(hr.metadata, '$.reasonCode')", "(hr.metadata::jsonb ->> 'reasonCode')")
	query = strings.ReplaceAll(query, "json_extract(hr.metadata, '$.checkOutcome')", "(hr.metadata::jsonb ->> 'checkOutcome')")
	query = strings.ReplaceAll(query, "metadata = json_set(metadata, '$.resolution_reason', ?)", "metadata = jsonb_set(metadata::jsonb, '{resolution_reason}', to_jsonb(?::text))::text")
	query = regexp.MustCompile(`\b(enabled|health_enabled|alerts_enabled|success|primary_endpoint|must_change_password)\s*=\s*1\b`).ReplaceAllString(query, "$1 = TRUE")
	query = regexp.MustCompile(`\b(enabled|health_enabled|alerts_enabled|success|primary_endpoint|must_change_password)\s*=\s*0\b`).ReplaceAllString(query, "$1 = FALSE")
	query = regexp.MustCompile(`json_extract\(([a-zA-Z_][a-zA-Z0-9_.]*),\s*'\$\.(registry[A-Za-z]+|portOverride|path|health_check_id|jitterSeconds|alias|groupId|operationalHealth|executionSource|checkOutcome|reasonCode|monitorIntervalSeconds|impact)'\)`).ReplaceAllString(query, "($1::jsonb ->> '$2')")
	var out strings.Builder
	quoted := byte(0)
	n := 0
	for i := 0; i < len(query); i++ {
		c := query[i]
		if quoted != 0 {
			out.WriteByte(c)
			if c == quoted {
				quoted = 0
			}
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			quoted = c
			out.WriteByte(c)
			continue
		}
		if c == '?' {
			n++
			fmt.Fprintf(&out, "$%d", n)
		} else {
			out.WriteByte(c)
		}
	}
	return out.String()
}
