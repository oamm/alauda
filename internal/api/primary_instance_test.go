package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/storage"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestPrimaryInstanceDiscovery(t *testing.T) {
	f := newPublicFixture(t)
	ctx := t.Context()
	stage := f.environmentID
	prod, err := storage.NewEnvironmentRepository(f.db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "prod", Name: "Production"})
	if err != nil {
		t.Fatal(err)
	}
	register := func(instance string, extra string) publicRegistrationResponse {
		t.Helper()
		return requireRegistration(t, f.request("POST", registerRoute, fmt.Sprintf(
			`{"environment":"stg",%s"instance":{"name":%q,"address":"host.example"},"endpoints":[{"name":"default","kind":"http","port":81},{"name":"preferred","kind":"http","port":82,"primary":true}]}`, extra, instance)))
	}
	defaultInstance := register("default", "")
	primary := register("canary", `"environments":["stg","prod"],`)
	if primary.Instance.Primary || defaultInstance.Instance.Primary {
		t.Fatal("legacy registration inferred a primary instance")
	}
	resolvePath := "/api/v1/discovery/Authentication.Grpc/resolve?environment="
	resolve := func(query, instance, endpoint string, isPrimary bool) {
		t.Helper()
		w := f.request("GET", resolvePath+query, "")
		var response publicResolveResponse
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &response) != nil ||
			response.Instance.Name != instance || response.Endpoint.Name != endpoint || response.Instance.Primary != isPrimary {
			t.Fatalf("resolve %s: %d %s", query, w.Code, w.Body.String())
		}
	}
	reject := func(query, code string, status int) {
		t.Helper()
		w := f.request("GET", resolvePath+query, "")
		if w.Code != status || !strings.Contains(w.Body.String(), `"code":"`+code+`"`) {
			t.Fatalf("resolve %s: %d %s", query, w.Code, w.Body.String())
		}
	}
	changePrimary := func(instanceID, environmentID string, enabled bool, status int) {
		t.Helper()
		w := f.request("POST", "/registry.v1.InstanceService/UpdateInstance", fmt.Sprintf(
			`{"id":%q,"primary":{"environmentId":%q,"enabled":%v}}`, instanceID, environmentID, enabled))
		if w.Code != status {
			t.Fatalf("primary assignment: %d %s", w.Code, w.Body.String())
		}
	}
	resolve("stg", "default", "preferred", false)
	changePrimary(primary.Instance.ID, stage, true, 200)
	replica := register("aaa", "")
	resolve("stg", "canary", "preferred", true)
	resolve("prod", "canary", "preferred", false)
	registration := requireRegistration(t, f.request("POST", registerRoute,
		`{"environment":"prod","instance":{"name":"prod-api","address":"prod.example","primary":true},"endpoints":[{"name":"default","kind":"http","port":80}]}`))
	if !registration.Instance.Primary {
		t.Fatal("registration did not return the new primary assignment")
	}
	resolve("prod", "prod-api", "default", true)
	resolve("stg", "canary", "preferred", true)
	resolve("stg&instance=default", "default", "preferred", false)
	resolve("stg&instance=canary&endpoint=default", "canary", "default", true)
	reject("prod&instance=default", "instance_not_found", 404)
	reject("stg&instance=preferred", "instance_not_found", 404)
	reject("stg&instance=canary&instance=default", "validation_failed", 400)
	reject("stg&instance=%ZZ", "validation_failed", 400)
	changePrimary(defaultInstance.Instance.ID, prod.Id, true, 400)

	health := storage.NewHealthRepository(f.db)
	check, err := health.CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{
		InstanceId: primary.Instance.ID, EndpointId: primary.Endpoints[0].ID, ExecutionEnvironmentId: stage,
		Name: "fixture", Type: v1.HealthCheckType_HEALTH_CHECK_TYPE_HTTP,
		Enabled: true, IntervalSeconds: 30, TimeoutSeconds: 5, FailuresBeforeUnhealthy: 1, SuccessesBeforeHealthy: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := health.RecordHealthResult(ctx, check, &v1.HealthResult{
		Timestamp: timestamppb.Now(), Metadata: map[string]string{"status": "Unhealthy", "operationalHealth": "Unhealthy"},
	}); err != nil {
		t.Fatal(err)
	}
	reject("stg", "primary_instance_unavailable", 404)
	resolve("stg&health=all", "canary", "preferred", true)
	resolve("stg&instance=default", "default", "preferred", false)
	list := f.request("GET", "/api/v1/discovery/Authentication.Grpc?environment=stg", "")
	var candidates publicDiscoveryResponse
	if list.Code != 200 || json.Unmarshal(list.Body.Bytes(), &candidates) != nil ||
		len(candidates.Instances) != 2 || candidates.Selection == nil || candidates.Selection.ErrorCode != "primary_instance_unavailable" {
		t.Fatalf("unavailable primary hid replicas or allowed SDK failover: %d %s", list.Code, list.Body.String())
	}
	changePrimary(defaultInstance.Instance.ID, stage, true, 200)
	resolve("stg", "default", "preferred", true)
	changePrimary(defaultInstance.Instance.ID, stage, false, 200)
	resolve("stg", "default", "preferred", false)
	changePrimary(replica.Instance.ID, stage, true, 200)
	if w := f.request("DELETE", registerRoute+"/aaa?environment=stg", ""); w.Code != 204 {
		t.Fatalf("deregister primary: %d %s", w.Code, w.Body.String())
	}
	reject("stg", "primary_instance_unavailable", 404)
	resolve("stg&instance=default", "default", "preferred", false)
	if restored := register("aaa", ""); restored.Instance.ID != replica.Instance.ID || !restored.Instance.Primary {
		t.Fatal("re-registration did not restore the designated identity")
	}
	resolve("stg", "aaa", "preferred", true)
}

func TestInstancePrimaryRequiresAdministrator(t *testing.T) {
	f := newPublicFixture(t)
	registered := requireRegistration(t, f.request("POST", registerRoute, initialRegistration))
	ctx := t.Context()
	repo := auth.NewRepository(f.db)
	user, err := repo.CreateUser(ctx, auth.CreateUserInput{Username: "writer", Password: "fixture-only-password", Role: auth.RoleOperator})
	if err != nil {
		t.Fatal(err)
	}
	token, err := repo.CreateToken(ctx, auth.CreateTokenInput{UserID: user.ID, Name: "registry", Scopes: []auth.Scope{auth.ScopeRegistryWrite}})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{registerRoute, "/registry.v1.InstanceService/UpdateInstance"} {
		body := fmt.Sprintf(`{"id":%q,"primary":{"environmentId":%q,"enabled":true}}`, registered.Instance.ID, f.environmentID)
		if path == registerRoute {
			body = `{"environment":"stg","instance":{"name":"auth-01","primary":true}}`
		}
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token.Secret)
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestPrimaryInstanceRegistrationAcrossEnvironments(t *testing.T) {
	f := newPublicFixture(t)
	prod, err := storage.NewEnvironmentRepository(f.db).Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "prod", Name: "Production"})
	if err != nil {
		t.Fatal(err)
	}
	requireRegistration(t, f.request("POST", registerRoute,
		`{"environment":"prod","instance":{"name":"incumbent","address":"older.example","primary":true}}`))
	registered := requireRegistration(t, f.request("POST", registerRoute,
		`{"environment":"stg","environments":["stg","prod"],"instance":{"name":"shared","address":"host.example","primary":true,"primaryAllEnvironments":true},"endpoints":[{"name":"ready","kind":"http","port":8080}]}`))
	if len(registered.Endpoints) != 1 || !registered.Instance.Primary {
		t.Fatalf("registration response = %v", registered)
	}
	repo := storage.NewInstanceRepository(f.db)
	got, err := repo.Get(t.Context(), registered.Instance.ID)
	if err != nil || len(got.GetPrimaryEnvironmentIds()) != 2 {
		t.Fatalf("registration did not claim both environments: %v (%v)", got, err)
	}
	w := f.request("POST", "/registry.v1.InstanceService/UpdateInstance", fmt.Sprintf(
		`{"id":%q,"name":"renamed","primary":{"allEnvironments":true,"enabled":false}}`, registered.Instance.ID))
	if w.Code != 200 {
		t.Fatalf("rename and clear: %d %s", w.Code, w.Body.String())
	}
	got, err = repo.Get(t.Context(), registered.Instance.ID)
	if err != nil || got.GetName() != "renamed" || got.GetAddress() != "host.example" || len(got.GetPrimaryEnvironmentIds()) != 0 {
		t.Fatalf("rename and clear lost registration state: %v (%v)", got, err)
	}
	list, _, err := repo.ListScoped(t.Context(), "", prod.Id, 50, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, instance := range list {
		if len(instance.GetPrimaryEnvironmentIds()) > 0 {
			t.Fatalf("an old assignment was restored: %v", instance)
		}
	}
	w = f.request("POST", registerRoute,
		`{"environment":"stg","instance":{"name":"invalid","address":"host.example","primaryAllEnvironments":true}}`)
	if w.Code != 400 {
		t.Fatalf("missing primary state: %d %s", w.Code, w.Body.String())
	}
}
