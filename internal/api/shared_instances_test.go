package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/storage"
)

func TestSharedInstancePreviewKeepsNetworkAndCredentialScopes(t *testing.T) {
	f := newPublicFixtureWithHealth(t, config.HealthConfig{AllowedNetworks: []string{"127.0.0.1/32"}})
	var production v1.Environment
	w := f.request("POST", "/api/v1/environments", `{"key":"prod","name":"Production"}`)
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &production) != nil {
		t.Fatal(w.Body.String())
	}
	var calls atomic.Int32
	monitor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer monitor.Close()
	port := strings.TrimPrefix(monitor.URL, "http://127.0.0.1:")
	allowFixtureConnection(t, f, "http", port)
	registered := requireRegistration(t, f.request("POST", registerRoute, fmt.Sprintf(
		`{"environments":["stg","prod"],"instance":{"name":"shared","address":"127.0.0.1"},"endpoints":[{"name":"ready","kind":"http","port":%s}]}`, port)))
	const checks = registerRoute + "/shared/health-checks"
	var check publicHealthCheck
	w = f.request("POST", checks+"?environment=stg", `{"name":"readiness","endpoint":"ready","type":"http"}`)
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &check) != nil {
		t.Fatal(w.Body.String())
	}
	preview := func(environment, checkID string) *httptest.ResponseRecorder {
		return f.request("POST", "/api/v1/health/test/run", fmt.Sprintf(
			`{"instanceId":%q,"endpointId":%q,"executionEnvironmentId":%q,"checkId":%q,"type":"http","timeoutSeconds":2}`,
			registered.Instance.ID, registered.Endpoints[0].ID, environment, checkID))
	}
	if w := preview(f.environmentID, check.ID); w.Code != 200 || calls.Load() != 1 {
		t.Fatalf("authorized execution did not reach the endpoint: %d %s", w.Code, w.Body.String())
	}
	if w := preview(production.Id, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"reasonCode":"NoMatchingAllowRule"`) || calls.Load() != 1 {
		t.Fatalf("secondary execution scope inherited the staging network grant: %d %s", w.Code, w.Body.String())
	}
	if w := preview(production.Id, check.ID); w.Code != 400 || !strings.Contains(w.Body.String(), `"invalid_check"`) || calls.Load() != 1 {
		t.Fatalf("secondary execution scope reused the saved credential context: %d %s", w.Code, w.Body.String())
	}
}

func TestSharedInstanceMembershipAndExecutionScope(t *testing.T) {
	f := newPublicFixture(t)
	var production struct{ ID string }
	w := f.request("POST", "/api/v1/environments", `{"key":"prod","name":"Production"}`)
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &production) != nil {
		t.Fatal(w.Body.String())
	}
	registered := requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","environments":["stg","prod"],"instance":{"name":"shared","address":"192.0.2.8"},"endpoints":[{"name":"redis","kind":"redis","port":6379}]}`))
	if len(registered.Instance.EnvironmentIDs) != 2 {
		t.Fatal("registration omitted membership", registered.Instance)
	}
	for _, env := range []string{"stg", "prod"} {
		w := f.request("GET", registerRoute+"/shared?environment="+env, "")
		var instance publicInstance
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &instance) != nil || instance.ID != registered.Instance.ID {
			t.Fatal("instance identity differs by environment", w.Body.String())
		}
		w = f.request("GET", "/api/v1/discovery/Authentication.Grpc?environment="+env, "")
		var discovered publicDiscoveryResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &discovered) != nil || len(discovered.Instances) != 1 || discovered.Instances[0].ID != instance.ID {
			t.Fatal("shared instance missing from discovery", env, w.Code, w.Body.String())
		}
	}
	instances, _, err := storage.NewInstanceRepository(f.db).List(t.Context(), "", 20, "")
	if err != nil || len(instances) != 1 {
		t.Fatal("global list duplicated the shared instance", instances, err)
	}
	const checks = registerRoute + "/shared/health-checks"
	var check publicHealthCheck
	w = f.request("POST", checks+"?environment=stg", `{"name":"readiness","endpoint":"redis","type":"tcp"}`)
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &check) != nil {
		t.Fatal("scoped check failed", w.Code, w.Body.String())
	}
	if w = f.request("POST", checks+"/readiness/run?environment=prod", ""); w.Code != 404 {
		t.Fatal("secondary membership could execute a staging check", w.Code, w.Body.String())
	}
	if w = f.request("POST", "/registry.v1.HealthService/CreateHealthCheck", `{"instanceId":"`+registered.Instance.ID+`","name":"ambiguous","type":"HEALTH_CHECK_TYPE_TCP"}`); w.Code != 400 {
		t.Fatal("ambiguous registered target was accepted", w.Code, w.Body.String())
	}
	target, err := storage.NewHealthRepository(f.db).GetHealthCheckTarget(t.Context(), check.ID)
	if err != nil || target.EnvironmentID != f.environmentID || target.Check.InstanceId != registered.Instance.ID {
		t.Fatal("execution context drifted", target, err)
	}
	for _, test := range []struct {
		mode, body string
		code       int
	}{
		{"empty", `[]`, 400},
		{"duplicate", `["` + production.ID + `","` + production.ID + `"]`, 400},
		{"monitored", `["` + production.ID + `"]`, 400},
		{"valid", `["` + f.environmentID + `"]`, 200},
	} {
		w := f.request("POST", "/registry.v1.InstanceService/UpdateInstance", `{"id":"`+registered.Instance.ID+`","address":"192.0.2.8","enabled":true,"environments":{"environmentIds":`+test.body+`}}`)
		if w.Code != test.code {
			t.Fatalf("%s membership: %d %s", test.mode, w.Code, w.Body.String())
		}
	}
	if w := f.request("GET", registerRoute+"/shared?environment=prod", ""); w.Code != 404 {
		t.Fatal("removed member is still visible", w.Code)
	}
}

func TestSharedInstanceScopedAuthorization(t *testing.T) {
	f := newPublicFixture(t)
	var second v1.Environment
	w := f.request("POST", "/api/v1/environments", `{"key":"prod","name":"Production"}`)
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &second) != nil {
		t.Fatal(w.Body.String())
	}
	reg := requireRegistration(t, f.request("POST", registerRoute, `{"environments":["stg","prod"],"instance":{"name":"shared","address":"192.0.2.8"},"endpoints":[{"name":"redis","kind":"redis","port":6379}]}`))
	repo := auth.NewRepository(f.db)
	admin, err := repo.GetUserByUsername(t.Context(), "fixture-admin")
	if err != nil {
		t.Fatal(err)
	}
	token, err := repo.CreateToken(t.Context(), auth.CreateTokenInput{UserID: admin.ID, Name: "staging", Scopes: []auth.Scope{auth.ScopeAdmin}, EnvironmentIDs: []string{f.environmentID}})
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token.Secret)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		return w
	}
	read := request("GET", registerRoute+"/shared?environment=stg", "")
	if read.Code != 200 || strings.Contains(read.Body.String(), second.Id) {
		t.Fatal("scoped inventory leaked an unrelated membership", read.Code, read.Body.String())
	}
	for _, w := range []*httptest.ResponseRecorder{
		request("POST", registerRoute, `{"environment":"stg","instance":{"name":"shared","address":"192.0.2.100"}}`),
		request("POST", "/registry.v1.EndpointService/UpdateEndpoint", `{"id":"`+reg.Endpoints[0].ID+`","port":6380,"enabled":true}`),
		request("POST", "/registry.v1.HealthService/CreateHealthCheck", `{"instanceId":"`+reg.Instance.ID+`","executionEnvironmentId":"`+second.Id+`","name":"escape","type":"HEALTH_CHECK_TYPE_TCP"}`),
	} {
		if w.Code != 403 {
			t.Fatal("scoped credential modified another environment", w.Code, w.Body.String())
		}
	}
}
