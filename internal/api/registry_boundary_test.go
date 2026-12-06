package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/company/service-registry/gen/go/api/registry/v1/registryv1connect"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/discovery"
)

func TestReadOnlyConsumerCannotChangeRegistryWithDeclaredIdentity(t *testing.T) {
	f := newPublicFixture(t)
	reg := requireRegistration(t, f.request("POST", registerRoute, initialRegistration))
	repo := auth.NewRepository(f.db)
	key, err := repo.CreateApplicationKey(t.Context(), auth.CreateApplicationKeyInput{Name: "read-only", Scopes: []auth.Scope{auth.ScopeRegistryRead}, EnvironmentIDs: []string{f.environmentID}, CreatedBy: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{registerRoute, registryv1connect.CatalogServiceUpdateServiceProcedure, registryv1connect.CatalogServiceDeleteServiceProcedure, registryv1connect.EndpointServiceCreateEndpointProcedure, registryv1connect.EndpointServiceUpdateEndpointProcedure, registryv1connect.DeploymentServiceCreateDeploymentProcedure} {
		t.Run(route, func(t *testing.T) {
			req := httptest.NewRequest("POST", route, strings.NewReader(initialRegistration))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+key.Secret)
			req.Header.Set(discovery.ConsumerHeader, "registry-admin")
			w := httptest.NewRecorder()
			f.mux.ServeHTTP(w, req)
			if w.Code != 403 {
				t.Fatalf("read-only identity returned %d", w.Code)
			}
		})
	}
	var port int
	if err := f.db.QueryRow(t.Context(), "SELECT port FROM endpoints WHERE id=? AND deleted_at IS NULL", reg.Endpoints[0].ID).Scan(&port); err != nil || port != int(reg.Endpoints[0].Port) {
		t.Fatal("unauthorized request altered endpoint", err)
	}
}
