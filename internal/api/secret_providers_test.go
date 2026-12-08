package api

import (
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSecretAdministrationRequiresExplicitIdentityAndScope(t *testing.T) {
	mux := http.NewServeMux()
	registerSecretAdministration(mux, nil, &health.CredentialRuntime{Profiles: map[string]secrets.Profile{"safe": {ID: "safe", ClientSecretEnv: "ALAUDA_INFISICAL_CANARY_SECRET"}}}, nil, nil, false, providerCustody{}, nil)
	for _, route := range []struct {
		path, method string
		scope        auth.Scope
	}{{providersPath, "POST", "secrets.providers.manage"}, {referencesPath, "POST", "secrets.references.manage"}, {referencesPath + "/id/approve", "POST", "secrets.bindings.approve"}, {bindingsPath + "/id", "PUT", "secrets.use"}, {providersPath + "/profiles", "GET", "secrets.read"}, {secretGroupsPath, "POST", auth.ScopeAdmin}, {secretGroupsPath, "GET", auth.ScopeAdmin}, {secretGroupsPath + "/id/test", "POST", auth.ScopeAdmin}} {
		if scope := auth.RequiredScope(route.method, route.path); scope != route.scope {
			t.Fatal(route.path, scope)
		}
		for _, p := range []*auth.Principal{nil, {UserID: "operator", Scopes: []auth.Scope{auth.ScopeWrite, auth.ScopeRead}}, {UserID: "scoped", Scopes: []auth.Scope{auth.ScopeAdmin}, EnvironmentIDs: []string{"other"}}} {
			req := httptest.NewRequest(route.method, route.path, strings.NewReader(`{"clientSecret":"test-canary"}`))
			if p != nil {
				req = req.WithContext(auth.WithPrincipal(req.Context(), p))
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != 403 || strings.Contains(w.Body.String(), "test-canary") {
				t.Fatal("unsafe admin response", route.path, w.Code)
			}
		}
	}
	req := httptest.NewRequest("GET", providersPath+"/profiles", nil)
	req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: "admin", Scopes: []auth.Scope{auth.ScopeAdmin}}))
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != 200 || strings.Contains(w.Body.String(), "CANARY") {
		t.Fatal("unsafe profile serialization")
	}
}
