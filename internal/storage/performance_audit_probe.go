//go:build perf_audit && sqlite_trace

package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/mattn/go-sqlite3"
)

// AuditProbe records statement classes and elapsed time only. It is built
// exclusively into the disposable audit fixture. Output contains no SQL
// parameters or statement text.
type AuditProbe struct {
	mu      sync.Mutex
	buckets map[string]AuditStatement
	plans   map[string]string
}

func (p *AuditProbe) observe(query string) string {
	var plan string
	switch {
	case strings.Contains(query, "LEFT JOIN health_check_evaluations") && strings.Contains(query, "hc.measurement_started_at"):
		plan = "current-health"
	case strings.Contains(query, "m.primary_deployment_id=d.id") && strings.Contains(query, "LEFT JOIN endpoints e"):
		plan = "discovery"
	case strings.Contains(query, "JOIN health_check_scope scope") && strings.Contains(query, "LEFT JOIN health_results latest"):
		plan = "due-health"
	case strings.Contains(query, "ORDER BY CASE WHEN EXISTS") && strings.Contains(query, "hc.agent_next_due"):
		plan = "due-agent"
	}
	if plan != "" {
		p.mu.Lock()
		if p.plans[plan] == "" {
			p.plans[plan] = query
		}
		p.mu.Unlock()
	}
	return auditClass(query)
}

func (p *AuditProbe) PlanQuery(name string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.plans[name]
}

type AuditStatement struct {
	Calls, Errors, Busy int64
	Canceled, Deadline  int64
	Affected            int64
	Elapsed             time.Duration
}

type auditQueryKey struct{}
type auditQuery struct {
	key     string
	started time.Time
}

type auditRequestKey struct{}
type auditConnectKey struct{}

// AuditRequest records driver time attributable to one fixture HTTP request.
type AuditRequest struct {
	mu          sync.Mutex
	queries     map[string]time.Duration
	connections int
	connectTime time.Duration
}

func WithAuditRequest(ctx context.Context, request *AuditRequest) context.Context {
	return context.WithValue(ctx, auditRequestKey{}, request)
}

func (r *AuditRequest) Snapshot() (map[string]time.Duration, int, time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]time.Duration, len(r.queries))
	for key, elapsed := range r.queries {
		out[key] = elapsed
	}
	return out, r.connections, r.connectTime
}

var auditRelation = regexp.MustCompile(`(?i)\b(?:FROM|INTO|UPDATE|TABLE)\s+([a-z_][a-z_0-9]*)`)
var auditCTEBody = regexp.MustCompile(`(?i)\)\s*(SELECT|UPDATE|INSERT\s+INTO|DELETE\s+FROM)\b`)

func auditClass(query string) string {
	parts := strings.Fields(query)
	if len(parts) == 0 {
		return "OTHER"
	}
	verb := strings.ToUpper(parts[0])
	if verb == "WITH" {
		body := auditCTEBody.FindStringSubmatchIndex(query)
		if body != nil {
			return auditClass(query[body[2]:])
		}
		return "OTHER_CTE"
	}
	if strings.Contains(query, "hc.measurement_started_at") && strings.Contains(query, "LEFT JOIN health_check_evaluations") {
		return "SELECT current_health"
	}
	if verb == "EXPLAIN" {
		return "EXPLAIN"
	}
	if len(parts) > 1 {
		if match := auditRelation.FindStringSubmatch(query); len(match) > 1 {
			return verb + " " + strings.ToLower(match[1])
		}
	}
	return verb
}

func (p *AuditProbe) add(key string, elapsed time.Duration, err error, affected ...int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b := p.buckets[key]
	b.Calls++
	b.Elapsed += elapsed
	if len(affected) > 0 {
		b.Affected += affected[0]
	}
	if err != nil {
		b.Errors++
		if errors.Is(err, context.Canceled) {
			b.Canceled++
		}
		if errors.Is(err, context.DeadlineExceeded) {
			b.Deadline++
		}
		var sqlite sqlite3.Error
		if errors.As(err, &sqlite) && (sqlite.Code == sqlite3.ErrBusy || sqlite.Code == sqlite3.ErrLocked) {
			b.Busy++
		}
	}
	p.buckets[key] = b
}

func (p *AuditProbe) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, auditQueryKey{}, auditQuery{p.observe(data.SQL), time.Now()})
}

func (p *AuditProbe) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if q, ok := ctx.Value(auditQueryKey{}).(auditQuery); ok {
		err := data.Err
		if err != nil && ctx.Err() != nil {
			err = errors.Join(err, ctx.Err())
		}
		elapsed := time.Since(q.started)
		p.add(q.key, elapsed, err, data.CommandTag.RowsAffected())
		if request, ok := ctx.Value(auditRequestKey{}).(*AuditRequest); ok {
			request.mu.Lock()
			if request.queries == nil {
				request.queries = make(map[string]time.Duration, 8)
			}
			request.queries[q.key] += elapsed
			request.mu.Unlock()
		}
	}
}

func (p *AuditProbe) TraceConnectStart(ctx context.Context, _ pgx.TraceConnectStartData) context.Context {
	return context.WithValue(ctx, auditConnectKey{}, time.Now())
}

func (p *AuditProbe) TraceConnectEnd(ctx context.Context, data pgx.TraceConnectEndData) {
	started, ok := ctx.Value(auditConnectKey{}).(time.Time)
	if !ok {
		return
	}
	elapsed := time.Since(started)
	p.add("CONNECT postgres", elapsed, data.Err)
	if request, ok := ctx.Value(auditRequestKey{}).(*AuditRequest); ok {
		request.mu.Lock()
		request.connectTime += elapsed
		request.connections++
		request.mu.Unlock()
	}
}

func (p *AuditProbe) Capture() map[string]AuditStatement {
	p.mu.Lock()
	defer p.mu.Unlock()
	buckets := p.buckets
	p.buckets = map[string]AuditStatement{}
	return buckets
}

func (p *AuditProbe) sqliteTrace(conn *sqlite3.SQLiteConn) error {
	pending := map[uintptr]string{}
	var transactionStarted time.Time
	return conn.SetTrace(&sqlite3.TraceConfig{
		EventMask: sqlite3.TraceStmt | sqlite3.TraceProfile | sqlite3.TraceClose,
		Callback: func(info sqlite3.TraceInfo) int {
			switch info.EventCode {
			case sqlite3.TraceStmt:
				if !strings.HasPrefix(info.StmtOrTrigger, "--") {
					pending[info.StmtHandle] = p.observe(info.StmtOrTrigger)
				}
			case sqlite3.TraceProfile:
				if key, ok := pending[info.StmtHandle]; ok {
					delete(pending, info.StmtHandle)
					var err error
					if info.DBError.Code == sqlite3.ErrBusy || info.DBError.Code == sqlite3.ErrLocked {
						err = info.DBError
					}
					p.add(key, time.Duration(info.RunTimeNanosec), err)
					switch key {
					case "BEGIN":
						if !info.AutoCommit {
							transactionStarted = time.Now().Add(-time.Duration(info.RunTimeNanosec))
						}
					case "COMMIT", "END", "ROLLBACK":
						if info.AutoCommit && !transactionStarted.IsZero() {
							p.add("TX sqlite_immediate", time.Since(transactionStarted), err)
							transactionStarted = time.Time{}
						}
					}
				}
			}
			return 0
		},
	})
}

func NewPerformanceAuditDB(ctx context.Context, provider, connection string) (*Database, *AuditProbe, error) {
	probe := &AuditProbe{buckets: map[string]AuditStatement{}, plans: map[string]string{}}
	var db *sql.DB
	switch provider {
	case "sqlite":
		dsn, err := sqliteDSN(connection, 5*time.Second)
		if err != nil {
			return nil, nil, err
		}
		driver := "audit-" + uuid.NewString()
		sql.Register(driver, &sqlite3.SQLiteDriver{ConnectHook: probe.sqliteTrace})
		db, err = sql.Open(driver, dsn)
		if err != nil {
			return nil, nil, err
		}
		db.SetMaxOpenConns(4)
		db.SetMaxIdleConns(4)
	case "postgres":
		target, err := url.Parse(connection)
		if err != nil || target.Hostname() != "127.0.0.1" || target.User == nil || target.User.Username() != "alauda_fixture" ||
			!strings.HasPrefix(target.Query().Get("search_path"), "perf_audit_") {
			return nil, nil, errors.New("audit requires a disposable loopback PostgreSQL fixture and isolated schema")
		}
		cfg, err := pgx.ParseConfig(connection)
		if err != nil {
			return nil, nil, errors.New("cannot parse audit fixture connection")
		}
		cfg.Tracer = probe
		db = stdlib.OpenDB(*cfg)
		if os.Getenv("ALAUDA_AUDIT_POSTGRES_POOL") != "default" {
			configurePostgresPool(db)
		}
	default:
		return nil, nil, fmt.Errorf("unsupported audit provider: %s", provider)
	}
	result := &Database{db: db, provider: provider}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, nil, err
	}
	return result, probe, nil
}

func (d *Database) PerformanceAuditPool() sql.DBStats { return d.db.Stats() }
