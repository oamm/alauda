package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestMonitoringPreviewAndInheritance(t *testing.T) {
	t.Parallel()
	f := newPublicFixtureWithHealth(t, config.HealthConfig{AllowedNetworks: []string{"127.0.0.1/32"}})
	ctx := context.Background()
	monitor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.URL.Path != "/ready" {
			t.Errorf("unexpected probe: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(204)
	}))
	defer monitor.Close()
	allowFixtureConnection(t, f, "http", strings.TrimPrefix(monitor.URL, "http://127.0.0.1:"))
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
	if err := json.Unmarshal(out.Body.Bytes(), &preview); err != nil || preview["status"] != "Healthy" || preview["verificationLevel"] != "Operational" {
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

	check, err := repo.MaterializedHealthCheck(ctx, first.Instance.ID, "network")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = repo.RecordHealthResult(ctx, check, &v1.HealthResult{Timestamp: timestamppb.Now(), Success: true}); err != nil {
		t.Fatal(err)
	}
	const endpoints = "/registry.v1.EndpointService/"
	renamed := assertStatus(200, "POST", endpoints+"UpdateEndpoint",
		fmt.Sprintf(`{"id":%q,"name":"canary"}`, first.Endpoints[0].ID))
	var updated v1.UpdateEndpointResponse
	if err := protojson.Unmarshal(renamed.Body.Bytes(), &updated); err != nil ||
		updated.Endpoint.GetId() != first.Endpoints[0].ID || updated.Endpoint.GetName() != "canary" ||
		!updated.Endpoint.GetEnabled() || !updated.Endpoint.GetPrimary() || updated.Endpoint.GetPath() != "/ready" {
		t.Fatalf("name-only update lost endpoint fields: %s (%v)", renamed.Body.String(), err)
	}
	assertStatus(400, "POST", endpoints+"UpdateEndpoint", fmt.Sprintf(`{"id":%q,"name":""}`, updated.Endpoint.Id))
	create := func(instanceID, name string, status int) {
		t.Helper()
		assertStatus(status, "POST", endpoints+"CreateEndpoint",
			fmt.Sprintf(`{"instanceId":%q,"name":%q,"kind":"ENDPOINT_KIND_HTTP","port":8081,"enabled":true}`, instanceID, name))
	}
	create(first.Instance.ID, "canary", 409)
	create(second.Instance.ID, "canary", 200)
	create(first.Instance.ID, "ready", 200)
	assertStatus(409, "POST", endpoints+"UpdateEndpoint", fmt.Sprintf(`{"id":%q,"name":"ready"}`, updated.Endpoint.Id))
	if err := repo.ReconcileHealthPolicies(ctx); err != nil {
		t.Fatal(err)
	}
	// A policy update that keeps the selector must also retain the materialized binding.
	apply(f.environmentID, "critical")
	current, err := repo.MaterializedHealthCheck(ctx, first.Instance.ID, "network")
	if err != nil || current.GetId() != check.Id || current.GetEndpointId() != updated.Endpoint.Id || !current.GetEnabled() {
		t.Fatalf("rename changed the materialized check: %v (%v)", current, err)
	}
	history, _, err := repo.QueryHealthResults(ctx, storage.HealthResultsQuery{CheckID: check.Id, EndpointID: updated.Endpoint.Id})
	if err != nil || len(history) != 1 || history[0].Endpoint != "canary" || !history[0].Success {
		t.Fatalf("history lost the endpoint association: %+v (%v)", history, err)
	}
}

func TestBlockedPostgresPreviewAndHistory(t *testing.T) {
	f := newPublicFixture(t)
	registration := requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","instance":{"name":"db-01","address":"192.168.0.109"},"endpoints":[{"name":"db","kind":"postgres","port":5432}]}`))
	preview := f.request("POST", "/api/v1/health/test/run", fmt.Sprintf(`{"instanceId":%q,"endpointId":%q,"type":"postgres","timeoutSeconds":5,"intervalSeconds":30}`, registration.Instance.ID, registration.Endpoints[0].ID))
	var response struct {
		Status      string            `json:"status"`
		Diagnostics health.Diagnostic `json:"diagnostics"`
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &response); err != nil || preview.Code != http.StatusOK || response.Status != "Unknown" || response.Diagnostics.ExecutionStatus != "Blocked" || response.Diagnostics.Target.Port != 5432 || response.Diagnostics.Policy == nil || response.Diagnostics.Policy.ReasonCode != "NoMatchingAllowRule" || response.Diagnostics.NetworkLatencyMS != nil {
		t.Fatalf("preview: %d %s", preview.Code, preview.Body.String())
	}
	ctx := context.Background()
	repo := storage.NewHealthRepository(f.db)
	check, err := repo.CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{InstanceId: registration.Instance.ID, EndpointId: registration.Endpoints[0].ID, Name: "postgres-readiness", Type: health.ParseProviderType("postgres"), Enabled: true, IntervalSeconds: 30, TimeoutSeconds: 5, FailuresBeforeUnhealthy: 1, SuccessesBeforeHealthy: 1})
	if err != nil {
		t.Fatal(err)
	}
	result := health.NewPolicyExecutor(health.TargetPolicy{}).Execute(ctx, health.Target{Check: check, Address: "192.168.0.109", Port: 5432})
	if _, err := repo.RecordHealthResult(ctx, check, result); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		status string
		count  int
	}{{"unknown", 1}, {"unhealthy", 0}} {
		rows, _, err := repo.QueryHealthResults(ctx, storage.HealthResultsQuery{Status: test.status})
		if err != nil || len(rows) != test.count {
			t.Fatalf("history status %s: %v (%v)", test.status, rows, err)
		}
		if test.count > 0 && rows[0].Metadata["diagnostics"] == "" {
			t.Fatal("stored diagnostics missing")
		}
	}
	var incidents int
	if err := f.db.QueryRow(ctx, "SELECT COUNT(*) FROM incidents").Scan(&incidents); err != nil || incidents != 0 {
		t.Fatalf("blocked attempt created incidents: %d %v", incidents, err)
	}
}

func TestHealthDiagnosticDoesNotDiscloseAnUnauthorizedTarget(t *testing.T) {
	f := newPublicFixture(t)
	ctx := context.Background()
	different, err := storage.NewEnvironmentRepository(f.db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "other", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	registered := requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","instance":{"name":"db-01","address":"192.168.0.109"},"endpoints":[{"name":"db","kind":"postgres","port":5432}]}`))
	for _, test := range []struct {
		name         string
		scopes       []auth.Scope
		environments []string
	}{
		{"read-only key", []auth.Scope{auth.ScopeHealthRead}, nil},
		{"different environment", []auth.Scope{auth.ScopeHealthExecute}, []string{different.Id}},
	} {
		t.Run(test.name, func(t *testing.T) {
			key, err := auth.NewRepository(f.db).CreateApplicationKey(ctx, auth.CreateApplicationKeyInput{Name: test.name, Scopes: test.scopes, EnvironmentIDs: test.environments, CreatedBy: "test"})
			if err != nil {
				t.Fatal(err)
			}
			body := fmt.Sprintf(`{"instanceId":%q,"endpointId":%q,"type":"postgres","timeoutSeconds":5}`, registered.Instance.ID, registered.Endpoints[0].ID)
			request := httptest.NewRequest("POST", "/api/v1/health/test/run", bytes.NewBufferString(body))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("Authorization", "Bearer "+key.Secret)
			response := httptest.NewRecorder()
			f.mux.ServeHTTP(response, request)
			if response.Code != 403 && response.Code != 404 || bytes.Contains(response.Body.Bytes(), []byte("192.168.0.109")) || bytes.Contains(response.Body.Bytes(), []byte("diagnostics")) {
				t.Fatalf("unexpected diagnostic disclosure: %d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestReportedHealthUsesBoundIdentityAndDoesNotMutateDirectHealth(t *testing.T) {
	t.Parallel()
	f := newPublicFixture(t)
	ctx := context.Background()
	source := requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","instance":{"name":"reporter","address":"registry.example"},"endpoints":[]}`))
	database, err := storage.NewServiceRepository(f.db).Create(ctx, &v1.CreateServiceRequest{Name: "database", DisplayName: "Database"})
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
	binding := f.request("POST", "/api/v1/health/reporter-bindings", fmt.Sprintf(`{"applicationKeyId":%q,"instanceId":%q,"targetServiceIds":[%q]}`, key.Key.ID, source.Instance.ID, database.Id))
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
	if _, err = storage.NewServiceRepository(f.db).Create(ctx, &v1.CreateServiceRequest{Name: "outside-target-scope", DisplayName: "Outside target scope"}); err != nil {
		t.Fatal(err)
	}
	requireRegistration(t, f.request("POST", "/api/v1/services/outside-target-scope/instances", `{"environment":"stg","instance":{"name":"outside","address":"outside.example"},"endpoints":[]}`))
	for _, test := range []struct {
		body   string
		status int
	}{
		{strings.ReplaceAll(report("reporter", `,"verificationLevel":"Operational"`), `"targetService":"database"`, `"targetService":"outside-target-scope"`), 403},
		{report("reporter", `,"verificationLevel":"TCP"`), 400},
		{report("reporter", fmt.Sprintf(`,"verificationLevel":"Operational","targetInstanceId":%q`, source.Instance.ID)), 403},
	} {
		if w := reporter.request("POST", route, test.body); w.Code != test.status {
			t.Fatalf("report authorization: %d %s", w.Code, w.Body)
		}
	}
	extra := fmt.Sprintf(`,"verificationLevel":"Operational","targetInstanceId":%q`, target.Instance.ID)

	for _, accepted := range []int{1, 0} {
		w := reporter.request("POST", route, report("reporter", extra))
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
	var observations struct {
		Items []struct{ EvidenceSource, Status, TargetInstanceID string }
	}
	adminCall(t, f, "GET", "/api/v1/services/database/health-observations?environment=stg", nil, 200, &observations)
	if len(observations.Items) != 1 || observations.Items[0].EvidenceSource != "Application" || observations.Items[0].Status != "Unhealthy" || observations.Items[0].TargetInstanceID != target.Instance.ID {
		t.Fatalf("incorrect observation projection: %+v", observations)
	}
	adminCall(t, f, "GET", "/api/v1/services/database/health-observations?environment=missing", nil, 404, nil)
	adminCall(t, f, "GET", "/api/v1/services/missing/health-observations?environment=stg", nil, 404, nil)
	adminCall(t, f, "GET", "/api/v1/health/service-overview?serviceId="+database.Id+"&environmentId="+f.environmentID, nil, 200, nil)
	adminCall(t, f, "GET", "/api/v1/health/service-overview", nil, 400, nil)
	adminCall(t, f, "GET", "/api/v1/health/service-overview?serviceId=missing", nil, 404, nil)
	rejectedBinding := map[string]any{"applicationKeyId": key.Key.ID, "instanceId": source.Instance.ID, "targetServiceIds": []string{database.Id}, "evidenceTtlSeconds": -1}
	adminCall(t, f, "POST", "/api/v1/health/reporter-bindings", rejectedBinding, 400, nil)
	rejectedBinding["evidenceTtlSeconds"] = 300
	rejectedBinding["targetServiceIds"] = []string{"invalid target"}
	adminCall(t, f, "POST", "/api/v1/health/reporter-bindings", rejectedBinding, 400, nil)
	items, err := repo.ReportedObservations(ctx, f.serviceID, f.environmentID, now)
	if err != nil || len(items) != 0 {
		t.Fatalf("wrong target observations: %v %v", items, err)
	}
	svc, err := storage.NewServiceRepository(f.db).GetByName(ctx, "database")
	if err != nil {
		t.Fatal(err)
	}
	items, err = repo.ReportedObservations(ctx, svc.Id, f.environmentID, now.Add(5*time.Minute+time.Second))
	if err != nil || len(items) != 1 || items[0].Status != "Unknown" || items[0].ReasonCode != "ResultExpired" || items[0].Freshness != "Stale" || items[0].EvidenceSource != "Application" || items[0].EvidenceLevel != "Operational" || items[0].TargetInstanceID != target.Instance.ID {
		t.Fatalf("expiry: %v %v", items, err)
	}
}
