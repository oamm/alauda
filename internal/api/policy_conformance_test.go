package api

import (
	"github.com/company/service-registry/internal/health"
	"testing"
)

func TestSavedEvaluationUsesRegisteredContext(t *testing.T) {
	f := newPublicFixture(t)
	registered := requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","instance":{"name":"redis","address":"redis.example.test"},"endpoints":[{"name":"default","kind":"redis","port":6379}]}`))
	registration := registered
	var created struct {
		Check struct {
			ID string `json:"id"`
		} `json:"healthCheck"`
	}
	adminCall(t, f, "POST", "/registry.v1.HealthService/CreateHealthCheck", map[string]any{"instanceId": registration.Instance.ID, "endpointId": registration.Endpoints[0].ID, "name": "Redis TLS", "type": "HEALTH_CHECK_TYPE_REDIS", "enabled": false, "timeoutSeconds": 2, "metadata": map[string]string{health.TLSModeKey: health.TLSVerifyFull, "portOverride": "6380"}}, 200, &created)
	if created.Check.ID == "" {
		t.Fatal("fixture check missing")
	}
	var result health.NetworkDecision
	adminCall(t, f, "POST", networkAPI+"/evaluate", map[string]string{"healthCheckId": created.Check.ID}, 200, &result)
	if result.Destination.Host != "redis.example.test" || result.Destination.Port != 6380 || result.Destination.Protocol != "redis" || result.Source != "Core" || result.ServiceID != f.serviceID || result.EnvironmentID != f.environmentID || result.Phase != "Static" || result.Connectivity != "NotTested" {
		t.Fatalf("incorrect registered context: %+v", result)
	}
	for _, override := range []string{"executionSource", "serviceId", "environmentId", "protocol", "host"} {
		adminCall(t, f, "POST", networkAPI+"/evaluate", map[string]string{"healthCheckId": created.Check.ID, override: "forged"}, 400, nil)
	}
	adminCall(t, f, "POST", networkAPI+"/evaluate", map[string]string{"healthCheckId": "missing"}, 404, nil)
	f.token = ""
	adminCall(t, f, "POST", networkAPI+"/evaluate", map[string]string{"healthCheckId": created.Check.ID}, 401, nil)
}
