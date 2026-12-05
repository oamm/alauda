package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/storage"
)

func TestMonitoringPreviewAndInheritance(t *testing.T) {
	t.Parallel()
	f := newPublicFixture(t)
	ctx := context.Background()
	monitor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.Path != "/ready" {
			t.Errorf("unexpected probe: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(204)
	}))
	defer monitor.Close()
	registration := fmt.Sprintf(`{"environment":"stg","instance":{"name":"auth-01","address":"127.0.0.1"},"endpoints":[{"name":"ready","kind":"http","port":%s,"path":"/ready"}]}`, monitor.URL[len("http://127.0.0.1:"):])
	first := requireRegistration(t, f.request("POST", registerRoute, registration))
	assertStatus := func(expected int, method, path, body string) *httptest.ResponseRecorder {
		t.Helper()
		response := f.request(method, path, body)
		if response.Code != expected {
			t.Fatalf("%s %s = %d: %s", method, path, response.Code, response.Body.String())
		}
		return response
	}
	assertStatus(200, "GET", "/api/v1/health/providers", "")
	path := "/api/v1/health/test/run"
	body := fmt.Sprintf(`{"instanceId":%q,"endpointId":%q,"type":"http","timeoutSeconds":2,"metadata":{"httpMethod":"HEAD"}}`, first.Instance.ID, first.Endpoints[0].ID)
	out := assertStatus(200, "POST", path, body)
	var preview map[string]any
	if err := json.Unmarshal(out.Body.Bytes(), &preview); err != nil || preview["status"] != "Healthy" || preview["verificationLevel"] != "Functional" {
		t.Fatalf("preview %s", out.Body.String())
	}
	assertStatus(400, "POST", path, fmt.Sprintf(`{"instanceId":%q,"type":"tcp","timeoutSeconds":2,"metadata":{"token":"must-not-be-accepted"}}`, first.Instance.ID))
	assertStatus(400, "POST", path, fmt.Sprintf(`{"instanceId":%q,"type":"tcp","timeoutSeconds":2,"metadata":{"diagnostic":"must-not-be-audited"}}`, first.Instance.ID))
	assertStatus(400, "POST", path, fmt.Sprintf(`{"instanceId":%q,"type":"tcp","timeoutSeconds":2,"host":"127.0.0.1"}`, first.Instance.ID))
	for _, table := range []string{"health_checks", "health_results", "incidents"} {
		var rows int
		if err := f.db.QueryRow(ctx, "SELECT COUNT(*) FROM "+table).Scan(&rows); err != nil || rows != 0 {
			t.Fatalf("%s changed after test: %d %v", table, rows, err)
		}
	}
	var sensitiveAudits int
	if err := f.db.QueryRow(ctx, `SELECT COUNT(*) FROM audit_logs WHERE changes LIKE '%must-not-be-audited%'`).Scan(&sensitiveAudits); err != nil || sensitiveAudits != 0 {
		t.Fatalf("health validation persisted rejected request body: %d %v", sensitiveAudits, err)
	}
	path = "/api/v1/services/Authentication.Grpc/health-policies"
	apply := func(environment, impact string) {
		t.Helper()
		assertStatus(201, "POST", path, fmt.Sprintf(`{"instanceId":%q,"environmentId":%q,"endpointName":"ready","name":"network","type":"HEALTH_CHECK_TYPE_TCP","enabled":true,"intervalSeconds":30,"timeoutSeconds":5,"failuresBeforeUnhealthy":3,"successesBeforeHealthy":2,"metadata":{"impact":%q}}`, first.Instance.ID, environment, impact))
	}
	apply("", "critical")
	repo := storage.NewHealthRepository(f.db)
	original, err := repo.MaterializedHealthCheck(ctx, first.Instance.ID, "network")
	if err != nil || original.Metadata["policyScope"] != "Service" {
		t.Fatalf("service inheritance: %v %v", original, err)
	}
	apply(f.environmentID, "warning")
	second := requireRegistration(t, f.request("POST", registerRoute,
		`{"environment":"stg","instance":{"name":"auth-02","address":"127.0.0.1"},"endpoints":[{"name":"ready","kind":"tcp","port":80}]}`))
	if err := repo.ReconcileHealthPolicies(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first.Instance.ID, second.Instance.ID} {
		check, err := repo.MaterializedHealthCheck(ctx, id, "network")
		if err != nil || check.Metadata["policyScope"] != "Environment" || check.Metadata["impact"] != "warning" {
			t.Fatalf("environment inheritance: %v %v", check, err)
		}
		if id == first.Instance.ID && check.Id != original.Id {
			t.Fatal("policy override changed execution history identity")
		}
	}
}

func TestReportedHealthUsesBoundIdentityAndDoesNotMutateDirectHealth(t *testing.T) {
	t.Parallel()
	f := newPublicFixture(t)
	ctx := context.Background()
	source := requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","instance":{"name":"reporter","address":"registry.example"},"endpoints":[]}`))
	_, err := storage.NewServiceRepository(f.db).Create(ctx, &v1.CreateServiceRequest{Name: "database", DisplayName: "Database"})
	if err != nil {
		t.Fatal(err)
	}
	target := requireRegistration(t, f.request("POST", "/api/v1/services/database/instances", `{"environment":"stg","instance":{"name":"db","address":"database.example"},"endpoints":[]}`))
	key, err := auth.NewRepository(f.db).CreateApplicationKey(ctx, auth.CreateApplicationKeyInput{Name: "reporter", Scopes: []auth.Scope{auth.ScopeHealthReport}, EnvironmentIDs: []string{f.environmentID}, CreatedBy: "test"})
	if err != nil {
		t.Fatal(err)
	}
	reporter := *f
	reporter.token = key.Secret
	binding := f.request("POST", "/api/v1/health/reporter-bindings", fmt.Sprintf(`{"applicationKeyId":%q,"instanceId":%q}`, key.Key.ID, source.Instance.ID))
	if binding.Code != 204 {
		t.Fatalf("binding %d %s", binding.Code, binding.Body.String())
	}
	now := time.Now().UTC()
	report := func(instance, extra string) string {
		return fmt.Sprintf(`{"reporterService":"Authentication.Grpc","reporterInstance":%q,"environment":"stg","observedAt":%q,"checks":[{"name":"postgres","targetService":"database","status":"Unhealthy","reasonCode":"ConnectionTimeout","durationMs":30%s}]}`, instance, now.Format(time.RFC3339Nano), extra)
	}
	route := "/api/v1/health/reports"
	if w := reporter.request("POST", route, report("other", "")); w.Code != 403 {
		t.Fatalf("spoofed identity: %d %s", w.Code, w.Body.String())
	}
	if w := reporter.request("POST", route, report("reporter", `,"details":"secret"`)); w.Code != 400 {
		t.Fatalf("unknown field: %d %s", w.Code, w.Body.String())
	}
	for _, accepted := range []int{1, 0} {
		w := reporter.request("POST", route, report("reporter", ""))
		var receipt map[string]int
		if err := json.Unmarshal(w.Body.Bytes(), &receipt); w.Code != 202 || err != nil || receipt["accepted"] != accepted {
			t.Fatalf("report: %d %s", w.Code, w.Body.String())
		}
	}
	repo := storage.NewHealthRepository(f.db)
	status, err := repo.CurrentHealth(ctx, f.environmentID)
	if err != nil || status.Instances[target.Instance.ID] != "Unknown" {
		t.Fatalf("report altered direct health: %+v %v", status, err)
	}
	items, err := repo.ReportedObservations(ctx, f.serviceID, f.environmentID, now)
	if err != nil || len(items) != 0 {
		t.Fatalf("wrong target observations: %v %v", items, err)
	}
	svc, err := storage.NewServiceRepository(f.db).GetByName(ctx, "database")
	if err != nil {
		t.Fatal(err)
	}
	items, err = repo.ReportedObservations(ctx, svc.Id, f.environmentID, now.Add(5*time.Minute+time.Second))
	if err != nil || len(items) != 1 || items[0].Status != "Unknown" || items[0].ReasonCode != "ResultExpired" {
		t.Fatalf("expiry: %v %v", items, err)
	}
}
