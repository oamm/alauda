//go:build perf_audit && sqlite_trace

package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/metrics"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/agentstate"
	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/alerts"
	"github.com/company/service-registry/internal/api"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/contract"
	"github.com/company/service-registry/internal/discovery"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
)

type auditHTTP struct {
	group  string
	status int
	took   time.Duration
	timing *auditRequestTiming
}

type auditRequestTiming struct {
	began      time.Time
	gotConn    atomic.Int64
	written    atomic.Int64
	firstByte  atomic.Int64
	entered    atomic.Int64
	serverTime atomic.Int64
	transport  atomic.Bool
	driver     storage.AuditRequest
}

type auditFixture struct {
	app      *httptest.Server
	db       *storage.Database
	probe    *storage.AuditProbe
	token    string
	env      *v1.Environment
	service  *v1.Service
	port     int
	resultMu sync.Mutex
	results  []auditHTTP
	trace    bool
	traceSeq atomic.Uint64
	inFlight sync.Map
}

func (f *auditFixture) call(ctx context.Context, group, method, path, token string, seq int, body, out any) (int, error) {
	bodyJSON, err := json.Marshal(body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, method, f.app.URL+path, bytes.NewReader(bodyJSON))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	if strings.HasPrefix(path, agentwire.Prefix) {
		req.Header.Set("Alauda-Protocol", agentwire.Protocol)
		req.Header.Set("Alauda-Sequence", strconv.Itoa(seq))
	}
	start := time.Now()
	var timing *auditRequestTiming
	if f.trace && group != "setup" {
		timing = &auditRequestTiming{began: start}
		id := strconv.FormatUint(f.traceSeq.Add(1), 10)
		f.inFlight.Store(id, timing)
		defer f.inFlight.Delete(id)
		req.Header.Set("Alauda-Audit-Request", id)
		req = req.WithContext(httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			GotConn: func(info httptrace.GotConnInfo) {
				timing.gotConn.Store(time.Since(start).Nanoseconds())
				timing.transport.Store(info.Reused)
			},
			WroteRequest:         func(httptrace.WroteRequestInfo) { timing.written.Store(time.Since(start).Nanoseconds()) },
			GotFirstResponseByte: func() { timing.firstByte.Store(time.Since(start).Nanoseconds()) },
		}))
	}
	resp, err := f.app.Client().Do(req)
	status := 0
	if err == nil {
		defer resp.Body.Close()
		status = resp.StatusCode
		if out != nil && (status == 200 || status == 201 || status == 202) {
			err = json.NewDecoder(resp.Body).Decode(out)
		} else {
			_, err = io.Copy(io.Discard, resp.Body)
		}
	}
	if ctx.Err() != nil && (status == 0 || err != nil) {
		// The harness cancels outstanding work at the measurement boundary.
		return status, err
	}
	f.resultMu.Lock()
	f.results = append(f.results, auditHTTP{group, status, time.Since(start), timing})
	f.resultMu.Unlock()
	return status, err
}

func (f *auditFixture) expect(t *testing.T, status int, method, path, token string, seq int, body, out any) {
	t.Helper()
	got, err := f.call(t.Context(), "setup", method, path, token, seq, body, out)
	if err != nil || got != status {
		t.Fatalf("fixture %s %s: got HTTP %d, want %d (%v)", method, path, got, status, err)
	}
}

func auditDB(t *testing.T, provider string) (*storage.Database, *storage.AuditProbe, string) {
	t.Helper()
	var connection string
	if provider == "sqlite" {
		connection = filepath.Join(t.TempDir(), "audit.db")
	} else {
		target, err := url.Parse(os.Getenv("ALAUDA_AUDIT_POSTGRES"))
		if err != nil || target.Hostname() != "127.0.0.1" || target.User == nil || target.User.Username() != "alauda_fixture" {
			t.Fatal("set ALAUDA_AUDIT_POSTGRES to a disposable loopback alauda_fixture database")
		}
		admin, err := sql.Open("pgx", target.String())
		if err != nil {
			t.Fatal("cannot open fixture administration connection")
		}
		schema := "perf_audit_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		if _, err := admin.ExecContext(t.Context(), "CREATE SCHEMA "+schema); err != nil {
			admin.Close()
			t.Fatal("cannot create isolated audit schema")
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_, _ = admin.ExecContext(ctx, "DROP SCHEMA "+schema+" CASCADE")
			_ = admin.Close()
		})
		params := target.Query()
		params.Set("search_path", schema)
		target.RawQuery = params.Encode()
		connection = target.String()
	}
	db, probe, err := storage.NewPerformanceAuditDB(t.Context(), provider, connection)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := db.RunMigrations(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db, probe, connection
}

func newAuditFixture(t *testing.T, provider string, monitors, history bool) (*auditFixture, *health.Monitor, *discovery.Tracker, string) {
	t.Helper()
	ctx := t.Context()
	db, probe, dbPath := auditDB(t, provider)
	f := &auditFixture{db: db, probe: probe, trace: os.Getenv("ALAUDA_AUDIT_TIMING") == "1"}
	var err error
	f.env, err = storage.NewEnvironmentRepository(db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "audit", Name: "Audit"})
	if err != nil {
		t.Fatal(err)
	}
	secondary, err := storage.NewEnvironmentRepository(db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "secondary", Name: "Secondary"})
	if err != nil {
		t.Fatal(err)
	}
	repo := auth.NewRepository(db)
	user, err := repo.CreateUser(ctx, auth.CreateUserInput{Username: "fixture-admin", Email: "fixture@example.test", Password: uuid.NewString(), Role: auth.RoleAdministrator})
	if err != nil {
		t.Fatal(err)
	}
	token, err := repo.CreateToken(ctx, auth.CreateTokenInput{UserID: user.ID, Name: "Audit fixture", Scopes: []auth.Scope{auth.ScopeAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	f.token = token.Secret
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(target.Close)
	f.port = target.Listener.Addr().(*net.TCPAddr).Port
	healthRepo := storage.NewHealthRepositoryWithAlerts(db, alerts.NewEngine(storage.NewAlertRepository(db), alerts.NewDeploymentSender(nil)))
	for i := range 24 {
		key := fmt.Sprintf("audit-%02d", i)
		svc, err := storage.NewServiceRepository(db).Create(ctx, &v1.CreateServiceRequest{Name: key, DisplayName: key})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			f.service = svc
		}
		for j := range 2 {
			instance := contract.Registration{
				Instance: contract.InstancePatch{Name: fmt.Sprintf("node-%d", j), Address: contract.Pointer("127.0.0.1")},
				Endpoints: []contract.EndpointPatch{{Name: "http", Kind: contract.Pointer("http"), Port: contract.Pointer(int32(f.port)), Primary: contract.Pointer(true)},
					{Name: "metrics", Kind: contract.Pointer("http"), Port: contract.Pointer(int32(f.port)), Path: contract.Pointer("/metrics")}},
			}
			if j == 0 {
				instance.EnvironmentIDs = []string{f.env.Id, secondary.Id}
			}
			reg, err := storage.NewRuntimeRepository(db).RegisterPublicRuntime(ctx, svc.Id, f.env.Id, instance)
			if err != nil {
				t.Fatal(err)
			}
			if (monitors || history) && i < 8 && j == 0 {
				check, err := healthRepo.CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{
					InstanceId: reg.GetInstance().Id, EndpointId: reg.GetEndpoints()[0].Id, Name: "Audit HTTP",
					Type: v1.HealthCheckType_HEALTH_CHECK_TYPE_HTTP, Enabled: true, IntervalSeconds: 10, TimeoutSeconds: 3,
					ExecutionEnvironmentId: f.env.Id, Metadata: map[string]string{"expectedStatus": "204"},
				})
				if err != nil {
					t.Fatal(err)
				}
				if history {
					seedAuditHistory(t, f, check)
				}
			}
		}
	}
	mux := http.NewServeMux()
	handler := http.Handler(mux)
	if f.trace {
		handler = f.traceRequests(mux)
	}
	f.app = httptest.NewTLSServer(handler)
	t.Cleanup(f.app.Close)
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assetRoot := filepath.Join("..", "..", "web", "dist")
		if strings.HasPrefix(r.URL.Path, "/assets/") {
			http.StripPrefix("/assets/", http.FileServer(http.Dir(filepath.Join(assetRoot, "assets")))).ServeHTTP(w, r)
		} else {
			http.ServeFile(w, r, filepath.Join(assetRoot, "index.html"))
		}
	}))
	cfg := &config.Config{
		Auth: config.AuthConfig{Enabled: true}, DiscoveryInsights: config.DefaultDiscoveryInsights(),
		Health: config.HealthConfig{AllowedNetworks: []string{"127.0.0.1/32", "10.254.117.19/32"}, AllowedPorts: []int{f.port}, PerDestination: 4},
	}
	cfg.Agents.Enabled, cfg.Agents.CoreURL = true, f.app.URL
	executor := health.NewPolicyExecutor(cfg.CorePolicy(db))
	tracker := discovery.NewTracker(db, cfg.DiscoveryInsights.FlushInterval, cfg.DiscoveryInsights.ConsumerTracking)
	api.RegisterRoutesWithDiscovery(mux, db, cfg, tracker, executor)
	if err := db.InitializeRetention(ctx, 0); err != nil {
		t.Fatal(err)
	}
	monitor := health.NewMonitor(healthStore{repo: healthRepo}, executor,
		health.MonitorConfig{WorkerCount: 4, CheckInterval: 10 * time.Second, QueueCapacity: 64, BatchSize: 64})
	return f, monitor, tracker, dbPath
}

func (f *auditFixture) traceRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if value, ok := f.inFlight.Load(r.Header.Get("Alauda-Audit-Request")); ok {
			timing := value.(*auditRequestTiming)
			entered := time.Now()
			timing.entered.Store(entered.Sub(timing.began).Nanoseconds())
			defer func() { timing.serverTime.Store(time.Since(entered).Nanoseconds()) }()
			r = r.WithContext(storage.WithAuditRequest(r.Context(), &timing.driver))
		}
		next.ServeHTTP(w, r)
	})
}

func seedAuditHistory(t *testing.T, f *auditFixture, check *v1.HealthCheck) {
	t.Helper()
	tx, err := f.db.BeginTx(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	at := time.Now().UTC()
	for n := range 500 {
		if _, err := tx.ExecContext(t.Context(), "INSERT INTO health_results(id,health_check_id,instance_id,timestamp,success,metadata) VALUES(?,?,?,?,TRUE,?)",
			uuid.NewString(), check.Id, check.InstanceId, at.Add(time.Duration(-n)*time.Minute).Format(time.RFC3339Nano), "{}"); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

type auditAgent struct {
	identity agentwire.Identity
	session  agentwire.Session
	beat     agentwire.Beat
	local    *agentstate.Store
	pool     sql.DBStats
	seq      int
	queueID  string
	revision string
}

func makeAuditAgent(t *testing.T, f *auditFixture) *auditAgent {
	t.Helper()
	agent := &auditAgent{}
	var invitation struct{ EnrollmentToken string }
	f.expect(t, 201, "POST", "/api/v1/settings/agents/enrollments", f.token, 0, map[string]any{"name": "Audit agent", "environmentId": f.env.Id}, &invitation)
	f.expect(t, 201, "POST", agentwire.Prefix+"enroll", invitation.EnrollmentToken, 0, agentwire.Enrollment{Host: "fixture", Architecture: "amd64", Version: agentwire.Version}, &agent.identity)
	f.expect(t, 200, "POST", agentwire.Prefix+"auth/token", agent.identity.Credential, 0, nil, &agent.session)
	policy := health.LocalPolicy{Identity: uuid.NewString(), Networks: []string{"10.254.117.19/32"}, TimeoutSeconds: 5,
		Definition: health.LocalDefinition{ID: uuid.NewString(), Environment: f.env.Id, Service: f.service.Id, Host: "10.254.117.19",
			Port: f.port, Protocol: "tcp", Objective: health.LocalTCPVerification}}
	revision, err := health.LocalPolicyRevisions(policy)
	if err != nil {
		t.Fatal(err)
	}
	agent.beat = agentwire.Beat{LocalRevisions: revision, Check: policy.Definition.ID, Environment: f.env.Id,
		Executor: policy.Identity, Version: agentwire.Version, Readiness: "Ready", Timeout: 5}
	agent.local, err = agentstate.Open(filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { agent.local.Close() })
	return agent
}

func (a *auditAgent) prepareQueue(t *testing.T, f *auditFixture) {
	t.Helper()
	host := "10.254.117.19"
	policy := health.LocalPolicy{Identity: a.beat.Executor, Networks: []string{host + "/32"}, TimeoutSeconds: 5,
		Destinations: []health.DeploymentDestination{{Environment: f.env.Id, Service: "*", Host: host, Ports: []int{f.port}}}}
	revisions, err := health.LocalPolicyRevisions(policy)
	if err != nil {
		t.Fatal(err)
	}
	a.beat = agentwire.Beat{LocalRevisions: revisions, Executor: policy.Identity,
		Version: agentwire.Version, Readiness: "Ready", Timeout: 5, HTTP: true, Destinations: policy.Destinations}
	a.seq++
	f.expect(t, 204, "POST", agentwire.Prefix+"heartbeat", a.session.Token, a.seq, a.beat, nil)
	f.expect(t, 201, "POST", "/api/v1/security/network-policies", f.token, 0, health.NetworkRule{
		Name: "Audit fixture Agent HTTP", Action: "Allow", Source: "Agent", Protocol: "http",
		DestinationType: "IP", Destination: host, Ports: strconv.Itoa(f.port), EnvironmentID: f.env.Id, ServiceID: "*", Enabled: true,
	}, nil)
	var saved struct{ HealthCheck struct{ ID string } }
	f.expect(t, 200, "POST", "/registry.v1.HealthService/CreateHealthCheck", f.token, 0, map[string]any{
		"name": "Audit queued monitor", "type": health.ParseProviderType("http").String(),
		"enabled": true, "agentId": a.identity.ID, "intervalSeconds": 60, "timeoutSeconds": 4,
		"metadata":     map[string]string{"expectedStatus": "204"},
		"directTarget": map[string]any{"environmentId": f.env.Id, "address": host, "port": f.port, "path": "/ready"},
	}, &saved)
	a.queueID = saved.HealthCheck.ID
	a.seq++
	var schedule agentwire.Schedule
	f.expect(t, 200, "POST", agentwire.Prefix+"schedule/sync", a.session.Token, a.seq, agentwire.ScheduleRequest{Schema: agentwire.ScheduleSchema}, &schedule)
	for _, check := range schedule.Checks {
		if check.ID == a.queueID {
			a.revision = check.Revision
		}
	}
	if a.revision == "" {
		var reason string
		_ = f.db.QueryRow(t.Context(), "SELECT reason FROM monitoring_agent_check_issues WHERE agent_id=? AND check_id=?", a.identity.ID, a.queueID).Scan(&reason)
		t.Fatalf("queued fixture monitor missing from synchronized schedule (%s)", reason)
	}
	if err := a.local.Apply(t.Context(), a.identity.ID, a.beat.Policy, schedule, time.Now()); err != nil {
		t.Fatal(err)
	}
	a.seq++
	f.expect(t, 204, "POST", agentwire.Prefix+"schedule/ack", a.session.Token, a.seq,
		agentwire.ScheduleAcknowledgement{Grant: schedule.Grant, Revision: schedule.Revision}, nil)
}

func (a *auditAgent) cycle(ctx context.Context, f *auditFixture, interval time.Duration) {
	run := func(path string, body, out any) (int, error) {
		a.seq++
		return f.call(ctx, "agent", "POST", agentwire.Prefix+path, a.session.Token, a.seq, body, out)
	}
	var heartbeat, syncAt time.Time
	auditRepeat(ctx, interval, func() {
		now := time.Now()
		if now.Sub(heartbeat) >= 15*time.Second {
			if code, _ := run("heartbeat", a.beat, nil); code == 204 {
				heartbeat = now
				_, _ = a.local.Status(ctx, a.identity.ID)
			}
		}
		if now.Sub(syncAt) >= 15*time.Second && (a.queueID == "" || !syncAt.IsZero()) {
			syncAt = now
			var schedule agentwire.Schedule
			request, _ := a.local.Status(ctx, a.identity.ID)
			request.Schema = agentwire.ScheduleSchema
			if code, _ := run("schedule/sync", request, &schedule); code == 200 {
				if err := a.local.Apply(ctx, a.identity.ID, a.beat.Policy, schedule, now); err == nil {
					_, _ = run("schedule/ack", agentwire.ScheduleAcknowledgement{Grant: schedule.Grant, Revision: schedule.Revision}, nil)
				}
			}
		}
		if syncAt.IsZero() {
			syncAt = now
		}
		_, _ = a.local.Pending(ctx, a.identity.ID, 8)
		_, _, _ = a.local.AppliedSchedule(ctx, a.identity.ID)
		var job agentwire.Job
		if a.queueID != "" {
			_, _ = f.call(ctx, "queue_submit", "POST", "/api/v1/settings/agents/"+a.identity.ID+"/test", f.token, 0,
				map[string]string{"healthCheckId": a.queueID, "requiredRevision": a.revision, "idempotencyKey": uuid.NewString()}, nil)
		}
		if code, _ := run("jobs/poll", nil, &job); code == 200 && a.queueID != "" {
			a.finishQueueFixture(ctx, run, job)
		}
	})
}

func (a *auditAgent) finishQueueFixture(ctx context.Context, run func(string, any, any) (int, error), job agentwire.Job) {
	at := time.Now()
	if err := a.local.ReserveLease(ctx, job, at); err != nil {
		return
	}
	if code, _ := run("jobs/start", map[string]string{"id": job.Request.ID}, nil); code != 204 {
		_ = a.local.ReleaseLease(ctx, job)
		return
	}
	// Deterministic fixture observation. The audit exercises queue ownership,
	// durable local delivery and Core ingestion without dialing this address.
	report := agentwire.Report{ID: job.Request.ID, Outcome: "Passed", Level: "Protocol", Reachability: "Reachable",
		Code: "Verified", Operational: "NotApplicable", Protocol: "Detected", TLS: "NotApplicable",
		Capabilities: []string{"TCP", "Protocol"}}
	if err := a.local.FinishLease(ctx, job, at, time.Now(), report); err != nil {
		return
	}
	results, err := a.local.Pending(ctx, a.identity.ID, 8)
	if err != nil {
		return
	}
	for _, result := range results {
		var ack agentwire.ResultAcknowledgement
		if code, _ := run("schedule/result", result, &ack); code == 200 {
			_ = a.local.Acknowledge(ctx, a.identity.ID, ack, time.Now())
		}
	}
}

func auditRepeat(ctx context.Context, interval time.Duration, work func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		work()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func auditCPU() float64 {
	names := []string{"/cpu/classes/user:cpu-seconds", "/cpu/classes/gc/total:cpu-seconds", "/cpu/classes/scavenge/total:cpu-seconds"}
	samples := make([]metrics.Sample, len(names))
	for i, name := range names {
		samples[i].Name = name
	}
	metrics.Read(samples)
	var total float64
	for _, sample := range samples {
		total += sample.Value.Float64()
	}
	return total
}

func auditMillis(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func auditResult(t *testing.T, f *auditFixture, provider, phase, dbPath string, start time.Time, pool sql.DBStats, peak, goroutines, cpu float64, extras map[string]any) {
	t.Helper()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	final := f.db.PerformanceAuditPool()
	sqlStats := f.probe.Capture()
	type ranked struct {
		Name string
		storage.AuditStatement
	}
	top := make([]ranked, 0, len(sqlStats))
	var reads, writes, begins, commits, busy int64
	for name, entry := range sqlStats {
		switch strings.Fields(name)[0] {
		case "TX":
			continue
		case "SELECT", "WITH":
			reads += entry.Calls
		case "UPDATE", "INSERT", "DELETE", "REPLACE":
			writes += entry.Calls
		case "BEGIN":
			begins += entry.Calls
		case "COMMIT", "END":
			commits += entry.Calls
		}
		busy += entry.Busy
		top = append(top, ranked{name, entry})
	}
	sort.Slice(top, func(i, j int) bool { return top[i].Elapsed > top[j].Elapsed })
	latencies := map[string][]float64{}
	statuses := map[string]map[int]int{}
	for _, req := range f.results {
		if req.group == "setup" {
			continue
		}
		if statuses[req.group] == nil {
			statuses[req.group] = map[int]int{}
		}
		statuses[req.group][req.status]++
		latencies[req.group] = append(latencies[req.group], auditMillis(req.took))
	}
	percentiles := map[string][]float64{}
	for group, values := range latencies {
		sort.Float64s(values)
		n := len(values)
		percentiles[group] = []float64{float64(n), values[(n*50+99)/100-1], values[(n*95+99)/100-1], values[(n*99+99)/100-1]}
	}
	output := map[string]any{"engine": provider, "phase": phase, "seconds": time.Since(start).Seconds(), "http": percentiles, "status": statuses, "top_by_driver_time": top[:min(8, len(top))],
		"reads": reads, "writes": writes, "begins": begins, "commits": commits, "sqlite_busy": busy, "pool_waits": final.WaitCount - pool.WaitCount,
		"pool_wait_ms": auditMillis(final.WaitDuration - pool.WaitDuration), "pool_open": final.OpenConnections, "pool_idle": final.Idle,
		"pool_peak_in_use": peak, "heap_mib": float64(mem.Alloc) / (1 << 20), "peak_goroutines": goroutines, "runtime_cpu_seconds": cpu}
	output["credential_touch_attempts"] = sqlStats["UPDATE api_tokens"].Calls + sqlStats["UPDATE application_keys"].Calls + sqlStats["UPDATE sessions"].Calls
	output["health_projection_sql"] = sqlStats["SELECT current_health"]
	output["event_statement_reads"] = sqlStats["SELECT events"].Calls
	output["agent_row_write_attempts"] = sqlStats["UPDATE monitoring_agents"].Calls
	if provider == "postgres" {
		output["agent_rows_affected"] = sqlStats["UPDATE monitoring_agents"].Affected
		output["db_connections"] = sqlStats["CONNECT postgres"]
		output["pool_closed_idle"] = final.MaxIdleClosed - pool.MaxIdleClosed
	}
	if f.trace {
		output["tail_timings"] = auditTailTimings(f.results, start)
	}
	for key, value := range extras {
		output[key] = value
	}
	if transaction := sqlStats["TX sqlite_immediate"]; transaction.Calls > 0 {
		output["sqlite_tx_window"] = transaction
	}
	if provider == "sqlite" {
		if wal, err := os.Stat(dbPath + "-wal"); err == nil {
			output["wal_bytes"] = wal.Size()
		}
		var mode string
		var timeout, checkpoint int
		_ = f.db.QueryRow(t.Context(), "PRAGMA journal_mode").Scan(&mode)
		_ = f.db.QueryRow(t.Context(), "PRAGMA busy_timeout").Scan(&timeout)
		_ = f.db.QueryRow(t.Context(), "PRAGMA wal_autocheckpoint").Scan(&checkpoint)
		output["sqlite_pragmas"] = []any{mode, timeout, checkpoint}
		var busy, frames, flushed int
		if err := f.db.QueryRow(t.Context(), "PRAGMA wal_checkpoint(PASSIVE)").Scan(&busy, &frames, &flushed); err == nil {
			output["sqlite_final_passive_checkpoint"] = []int{busy, frames, flushed}
		}
	}
	var results, completed, pending int
	var queueDelay float64
	_ = f.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM health_results").Scan(&results)
	_ = f.db.QueryRow(t.Context(), `SELECT COUNT(CASE WHEN state='Completed' THEN 1 END),
		COUNT(CASE WHEN state='Pending' THEN 1 END),COALESCE(AVG(CASE WHEN started>0 THEN started-requested_at END),0)
		FROM monitoring_agent_jobs WHERE request_kind<>''`).Scan(&completed, &pending, &queueDelay)
	output["observations"], output["queue_completed"], output["queue_pending"] = results, completed, pending
	output["mean_queue_start_delay_ms"] = queueDelay
	checkGaps, err := f.db.Query(t.Context(), `SELECT health_check_id,timestamp FROM health_results
		WHERE timestamp>=? ORDER BY health_check_id,timestamp`, start.UTC().Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	var gapTotal, maxGap time.Duration
	var priorCheck string
	var priorAt time.Time
	var gaps int
	for checkGaps.Next() {
		var check, value string
		if err := checkGaps.Scan(&check, &value); err != nil {
			checkGaps.Close()
			t.Fatal(err)
		}
		at, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			checkGaps.Close()
			t.Fatal(err)
		}
		if check == priorCheck {
			elapsed := at.Sub(priorAt)
			gapTotal += elapsed
			maxGap = max(maxGap, elapsed)
			gaps++
		}
		priorCheck, priorAt = check, at
	}
	err = checkGaps.Err()
	checkGaps.Close()
	if err != nil {
		t.Fatal(err)
	}
	if gaps > 0 {
		output["observed_check_gaps"] = map[string]any{"pairs": gaps, "mean_ms": auditMillis(gapTotal) / float64(gaps), "max_ms": auditMillis(maxGap)}
	}
	data, err := json.Marshal(output)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("AUDIT", string(data))
}

func auditTailTimings(requests []auditHTTP, start time.Time) map[string][]map[string]any {
	groups := make(map[string][]auditHTTP)
	for _, sample := range requests {
		if sample.timing != nil {
			groups[sample.group] = append(groups[sample.group], sample)
		}
	}
	out := make(map[string][]map[string]any, len(groups))
	for group, samples := range groups {
		sort.Slice(samples, func(i, j int) bool { return samples[i].took > samples[j].took })
		for _, s := range samples[:min(36, len(samples))] {
			t := s.timing
			queries, connections, connect := t.driver.Snapshot()
			driverTime := make(map[string]float64, len(queries))
			for key, elapsed := range queries {
				driverTime[key] = auditMillis(elapsed)
			}
			out[group] = append(out[group], map[string]any{
				"start_ms": auditMillis(t.began.Sub(start)), "http_ms": auditMillis(s.took),
				"http_conn_ms": auditMillis(time.Duration(t.gotConn.Load())), "http_write_ms": auditMillis(time.Duration(t.written.Load())),
				"first_byte_ms": auditMillis(time.Duration(t.firstByte.Load())), "entered_ms": auditMillis(time.Duration(t.entered.Load())),
				"server_ms": auditMillis(time.Duration(t.serverTime.Load())), "http_conn_reused": t.transport.Load(),
				"db_connections": connections, "db_connect_ms": auditMillis(connect), "db_query_ms": driverTime,
			})
		}
	}
	return out
}

func TestPerformanceAudit(t *testing.T) {
	if os.Getenv("ALAUDA_AUDIT") != "1" {
		t.Skip("explicit opt-in is required for the disposable audit")
	}
	logger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(logger) })
	provider := os.Getenv("ALAUDA_AUDIT_ENGINE")
	if provider != "postgres" {
		provider = "sqlite"
	}
	phases := os.Getenv("ALAUDA_AUDIT_PHASES")
	if phases == "" {
		phases = "ABCDEFGH"
	}
	for _, phase := range strings.Split(phases, "") {
		t.Run(provider+"_"+phase, func(t *testing.T) {
			f, monitor, tracker, dbPath := newAuditFixture(t, provider, strings.Contains("CDH", phase), strings.Contains("FH", phase))
			agents := []*auditAgent{}
			if strings.Contains("BDGH", phase) {
				for range 4 {
					agents = append(agents, makeAuditAgent(t, f))
				}
			}
			if strings.Contains("GH", phase) {
				agents[0].prepareQueue(t, f)
			}
			duration := 26 * time.Second
			if strings.Contains("EH", phase) {
				duration = 45 * time.Second
			}
			if short, err := time.ParseDuration(os.Getenv("ALAUDA_AUDIT_DURATION")); err == nil && short >= 4*time.Second && short <= 90*time.Second {
				duration = short
			}
			ctx, cancel := context.WithTimeout(t.Context(), duration)
			defer cancel()
			var workers sync.WaitGroup
			run := func(work func()) { workers.Go(work) }
			f.probe.Capture()
			pool, cpu := f.db.PerformanceAuditPool(), auditCPU()
			var initialMem runtime.MemStats
			runtime.ReadMemStats(&initialMem)
			extras := map[string]any{}
			if provider == "sqlite" {
				if wal, err := os.Stat(dbPath + "-wal"); err == nil {
					extras["wal_bytes_before"] = wal.Size()
				}
			}
			for _, agent := range agents {
				agent.pool = agent.local.PerformanceAuditPool()
			}
			start := time.Now()
			monitor.Start(ctx)
			tracker.Start()
			run(func() { f.db.RunRetention(ctx) })
			for i, agent := range agents {
				interval := 15 * time.Second
				if strings.Contains("GH", phase) {
					interval = 5 * time.Second
				}
				run(func() {
					select {
					case <-ctx.Done():
					case <-time.After(time.Duration(i) * 350 * time.Millisecond):
						agent.cycle(ctx, f, interval)
					}
				})
			}
			discoveryPath := "/api/v1/discovery/audit-00/resolve?environment=audit"
			clients := 1
			if strings.Contains("FH", phase) {
				clients = 8
			}
			for range clients {
				run(func() {
					auditRepeat(ctx, time.Second, func() { _, _ = f.call(ctx, "discovery", "GET", discoveryPath, f.token, 0, nil, nil) })
				})
			}
			if strings.Contains("EH", phase) {
				run(func() {
					browser := exec.CommandContext(ctx, "node", filepath.Join("..", "..", "scripts", "performance-audit-browser.mjs"))
					payload, _ := json.Marshal(map[string]string{"origin": f.app.URL, "token": f.token})
					browser.Stdin = bytes.NewReader(payload)
					browser.Stdout, browser.Stderr = os.Stdout, os.Stderr
					if err := browser.Run(); err != nil && ctx.Err() == nil {
						t.Error("fixture browser failed", err)
					}
				})
			}
			if strings.Contains("GH", phase) {
				run(func() {
					auditRepeat(ctx, time.Second, func() {
						_, _ = f.call(ctx, "queue_ui", "GET", "/api/v1/settings/execution-requests", f.token, 0, nil, nil)
					})
				})
			}
			var peak, goroutines float64
			auditRepeat(ctx, 100*time.Millisecond, func() {
				peak = max(peak, float64(f.db.PerformanceAuditPool().InUse))
				goroutines = max(goroutines, float64(runtime.NumGoroutine()))
			})
			workers.Wait()
			monitor.Stop()
			flushCtx, endFlush := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			tracker.Stop(flushCtx)
			endFlush()
			var finalMem runtime.MemStats
			runtime.ReadMemStats(&finalMem)
			extras["gc_runs"] = finalMem.NumGC - initialMem.NumGC
			extras["gc_pause_ms"] = auditMillis(time.Duration(finalMem.PauseTotalNs - initialMem.PauseTotalNs))
			var localWaits int64
			var localWaitTime time.Duration
			for _, agent := range agents {
				stats := agent.local.PerformanceAuditPool()
				localWaits += stats.WaitCount - agent.pool.WaitCount
				localWaitTime += stats.WaitDuration - agent.pool.WaitDuration
			}
			extras["agent_local_pool_waits"] = localWaits
			extras["agent_local_pool_wait_ms"] = auditMillis(localWaitTime)
			auditResult(t, f, provider, phase, dbPath, start, pool, peak, goroutines, auditCPU()-cpu, extras)
		})
	}
}

func TestPerformanceAuditCadence(t *testing.T) {
	if os.Getenv("ALAUDA_AUDIT") != "1" {
		t.Skip("explicit opt-in is required for the disposable cadence run")
	}
	provider := os.Getenv("ALAUDA_AUDIT_ENGINE")
	if provider != "postgres" {
		provider = "sqlite"
	}
	f, monitor, _, _ := newAuditFixture(t, provider, false, false)
	var instanceID, endpointID string
	if err := f.db.QueryRow(t.Context(), `SELECT i.id,e.id FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id
		JOIN endpoints e ON e.instance_id=i.id WHERE d.service_id=? AND i.name='node-0' AND e.name='http'`, f.service.Id).
		Scan(&instanceID, &endpointID); err != nil {
		t.Fatal(err)
	}
	intervals := []int32{10, 15, 30, 60}
	ids := make([]string, 0, len(intervals))
	for _, interval := range intervals {
		item, err := storage.NewHealthRepository(f.db).CreateHealthCheck(t.Context(), &v1.CreateHealthCheckRequest{
			InstanceId: instanceID, EndpointId: endpointID, Name: fmt.Sprintf("Cadence %d", interval),
			Type: v1.HealthCheckType_HEALTH_CHECK_TYPE_HTTP, Enabled: true, IntervalSeconds: interval, TimeoutSeconds: 3,
			ExecutionEnvironmentId: f.env.Id, Metadata: map[string]string{"expectedStatus": "204"},
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, item.Id)
	}
	ctx, stop := context.WithTimeout(t.Context(), 66*time.Second)
	defer stop()
	monitor.Start(ctx)
	<-ctx.Done()
	monitor.Stop()
	for i, id := range ids {
		rows, err := f.db.Query(t.Context(), "SELECT timestamp FROM health_results WHERE health_check_id=? ORDER BY timestamp", id)
		if err != nil {
			t.Fatal(err)
		}
		var times []time.Time
		for rows.Next() {
			var value string
			if err := rows.Scan(&value); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			at, err := time.Parse(time.RFC3339Nano, value)
			if err != nil {
				rows.Close()
				t.Fatal(err)
			}
			times = append(times, at)
		}
		err = rows.Err()
		rows.Close()
		if err != nil || len(times) < 2 {
			t.Fatalf("%ds cadence: got %d observations (%v)", intervals[i], len(times), err)
		}
		var gaps []float64
		for j := 1; j < len(times); j++ {
			gap := times[j].Sub(times[j-1])
			gaps = append(gaps, auditMillis(gap))
			if expected := time.Duration(intervals[i]) * time.Second; gap < expected-time.Second || gap > expected+time.Second {
				t.Errorf("%ds cadence produced a %s observation gap", intervals[i], gap)
			}
		}
		evidence, _ := json.Marshal(map[string]any{"engine": provider, "interval_seconds": intervals[i], "gaps_ms": gaps})
		fmt.Printf("CADENCE %s\n", evidence)
	}
}

func TestPerformanceAuditPlans(t *testing.T) {
	if os.Getenv("ALAUDA_AUDIT") != "1" {
		t.Skip("explicit opt-in is required for the disposable audit")
	}
	provider := os.Getenv("ALAUDA_AUDIT_ENGINE")
	if provider != "postgres" {
		provider = "sqlite"
	}
	f, _, _, _ := newAuditFixture(t, provider, false, true)
	agent := makeAuditAgent(t, f)
	agent.prepareQueue(t, f)
	f.expect(t, 200, "GET", "/api/v1/discovery/audit-00/resolve?environment=audit", f.token, 0, nil, nil)
	if _, err := storage.NewHealthRepository(f.db).ListDueHealthCheckTargets(t.Context(), 64); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.DueAgentChecks(t.Context(), agent.identity.ID); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	plans := []struct {
		name string
		args []any
	}{
		{"current-health", []any{f.env.Id, f.service.Id}},
		{"discovery", []any{f.env.Id, f.service.Id, true, "", ""}},
		{"due-health", []any{now.UnixMilli(), 64}},
		{"due-agent", []any{agent.identity.ID, now.UnixMilli(), now.Unix(), now.UnixMilli(), now.UnixMilli()}},
	}
	for _, plan := range plans {
		query := f.probe.PlanQuery(plan.name)
		if query == "" {
			t.Fatalf("fixture did not observe %s SQL", plan.name)
		}
		prefix, args := "EXPLAIN QUERY PLAN ", plan.args
		if plan.name == "due-health" && strings.Contains(query, ",latest.timestamp") {
			args = []any{now.UnixMilli(), now.UTC().Format(time.RFC3339Nano), 64}
		}
		if provider == "postgres" {
			prefix = "EXPLAIN (COSTS FALSE) "
		}
		rows, err := f.db.Query(t.Context(), prefix+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		var details []string
		for rows.Next() {
			var detail string
			var id, parent, unused int
			if provider == "postgres" {
				err = rows.Scan(&detail)
			} else {
				err = rows.Scan(&id, &parent, &unused, &detail)
			}
			if err != nil {
				rows.Close()
				t.Fatal(err)
			}
			details = append(details, auditPlanID.ReplaceAllString(detail, "<fixture-id>"))
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := json.Marshal(details)
		fmt.Printf("PLAN %s %s %s\n", provider, plan.name, data)
	}
}

var auditPlanID = regexp.MustCompile(`[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}`)
