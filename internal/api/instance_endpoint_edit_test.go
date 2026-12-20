package api

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/storage"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestInstanceEndpointEditsAreAtomicAndScoped(t *testing.T) {
	f := newPublicFixture(t)
	ctx := t.Context()
	registered := requireRegistration(t, f.request("POST", registerRoute,
		`{"environment":"stg","instance":{"name":"auth-01","address":"auth-host"},"endpoints":[{"name":"default","kind":"http","port":81,"path":"/original","primary":true},{"name":"metrics","kind":"http","port":9090}]}`))
	other := requireRegistration(t, f.request("POST", registerRoute,
		`{"environment":"stg","instance":{"name":"auth-other","address":"other.example"},"endpoints":[{"name":"ready","kind":"tcp","port":80}]}`))
	instances := storage.NewInstanceRepository(f.db)
	endpoints := storage.NewEndpointRepository(f.db)
	health := storage.NewHealthRepository(f.db)
	instanceID, endpointID := registered.Instance.ID, registered.Endpoints[0].ID
	metricsID := registered.Endpoints[1].ID
	check, err := health.CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{
		InstanceId: instanceID, EndpointId: endpointID, ExecutionEnvironmentId: f.environmentID,
		Name: "fixture", Type: v1.HealthCheckType_HEALTH_CHECK_TYPE_HTTP,
		Enabled: true, IntervalSeconds: 30, TimeoutSeconds: 5, FailuresBeforeUnhealthy: 1, SuccessesBeforeHealthy: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := health.RecordHealthResult(ctx, check, &v1.HealthResult{Timestamp: timestamppb.Now(), Success: true}); err != nil {
		t.Fatal(err)
	}
	update := func(changes string) (int, string) {
		t.Helper()
		w := f.request("POST", "/registry.v1.InstanceService/UpdateInstance", fmt.Sprintf(
			`{"id":%q,"name":"renamed-instance","primary":{"allEnvironments":true,"enabled":true},"endpointChanges":[%s]}`,
			instanceID, changes))
		return w.Code, w.Body.String()
	}
	rename := fmt.Sprintf(`{"update":{"id":%q,"name":"renamed-endpoint"}}`, endpointID)
	for name, forbidden := range map[string]string{
		"another instance's endpoint": fmt.Sprintf(`{"update":{"id":%q,"name":"cross-instance"}}`, other.Endpoints[0].ID),
		"another instance's creation": fmt.Sprintf(`{"create":{"instanceId":%q,"name":"cross-instance","kind":"ENDPOINT_KIND_TCP","port":80}}`, other.Instance.ID),
		"monitor dependency":          fmt.Sprintf(`{"remove":{"id":%q}}`, endpointID),
	} {
		t.Run(name, func(t *testing.T) {
			if status, message := update(rename + "," + forbidden); status < 400 {
				t.Fatalf("forbidden change returned %d: %s", status, message)
			}
			instance, err := instances.Get(ctx, instanceID)
			if err != nil || instance.GetName() != registered.Instance.Name || len(instance.GetPrimaryEnvironmentIds()) != 0 {
				t.Fatalf("failed save changed instance or designation: %v (%v)", instance, err)
			}
			endpoint, err := endpoints.Get(ctx, endpointID)
			if err != nil || endpoint.GetName() != "default" || !endpoint.GetPrimary() {
				t.Fatalf("failed save changed endpoint: %v (%v)", endpoint, err)
			}
		})
	}
	create := `{"create":{"name":"new","kind":"ENDPOINT_KIND_POSTGRES","port":5432,"enabled":true,"primary":true}}`
	remove := fmt.Sprintf(`{"remove":{"id":%q}}`, metricsID)
	if status, message := update(rename + "," + create + "," + remove); status != 200 {
		t.Fatalf("save returned %d: %s", status, message)
	}
	instance, err := instances.Get(ctx, instanceID)
	if err != nil || instance.GetName() != "renamed-instance" || instance.GetAddress() != "auth-host" ||
		len(instance.GetPrimaryEnvironmentIds()) != 1 {
		t.Fatalf("save changed existing properties or missed requested changes: %v (%v)", instance, err)
	}
	updated, err := endpoints.Get(ctx, endpointID)
	if err != nil || updated.GetName() != "renamed-endpoint" || updated.GetPrimary() || updated.GetPath() != "/original" {
		t.Fatalf("rename did not retain endpoint identity and configuration: %v (%v)", updated, err)
	}
	if _, err := endpoints.Get(ctx, metricsID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("deleted endpoint is still present: %v", err)
	}
	list, _, err := endpoints.List(ctx, instanceID, 50, "")
	if err != nil || len(list) != 2 || list[1].GetName() != "new" || !list[1].GetPrimary() {
		t.Fatalf("new primary endpoint missing: %v (%v)", list, err)
	}
	current, err := health.GetHealthCheck(ctx, check.Id)
	if err != nil || current.GetEndpointId() != endpointID {
		t.Fatalf("monitor binding changed: %v (%v)", current, err)
	}
	history, _, err := health.QueryHealthResults(ctx, storage.HealthResultsQuery{CheckID: check.Id, EndpointID: endpointID})
	if err != nil || len(history) != 1 || history[0].Endpoint != "renamed-endpoint" {
		t.Fatalf("monitor history changed: %v (%v)", history, err)
	}
}
