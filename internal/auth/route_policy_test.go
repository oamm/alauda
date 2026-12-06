package auth

import (
	"net/http/httptest"
	"testing"
)

func TestRoleReductionConstrainsExistingBearerGrants(t *testing.T) {
	scopes := intersectRoleScopes([]Scope{ScopeAdmin}, RoleScopes(RoleViewer))
	if HasScope(scopes, ScopeRegistryWrite) || HasScope(scopes, ScopeAdmin) || !HasScope(scopes, ScopeRegistryRead) {
		t.Fatal("personal token exceeded current role")
	}
	scopes = intersectRoleScopes([]Scope{ScopeDiscoveryRead}, RoleScopes(RoleAdministrator))
	if HasScope(scopes, ScopeRegistryWrite) || !HasScope(scopes, ScopeDiscoveryRead) {
		t.Fatal("role expanded narrow token")
	}
}
func TestResourceNamesCannotSelectAuthorizationOperation(t *testing.T) {
	for _, name := range []string{"GetBilling", "ListJobs", "WatchWorker", "health-api", "IncidentService", "AlertService", "EventService"} {
		path := "/api/v1/services/" + name + "/instances"
		if RequiredScope("POST", path) != ScopeRegistryWrite || RequiredScope("DELETE", path+"/one") != ScopeRegistryWrite || RequiredScope("GET", path) != ScopeRegistryRead {
			t.Fatal(name)
		}
	}
	if RequiredScope("GET", "/registry.v1.EndpointService/UpdateEndpoint") != ScopeRegistryWrite {
		t.Fatal("RPC method confused with REST read")
	}
	req := httptest.NewRequest("GET", "/", nil)
	req.RemoteAddr = "10.1.2.3:321"
	req.Header.Set("X-Forwarded-For", "invalid.test")
	if clientIP(req) != "10.1.2.3" {
		t.Fatal("audit source did not match socket peer")
	}
}
