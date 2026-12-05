package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/storage"
)

func TestServiceTopologyRoute(t *testing.T) {
	f := newPublicFixture(t)
	cfg := config.DefaultDiscoveryInsights()
	cfg.ConsumerTracking.Enabled = false
	mountInsights(f, cfg, nil)
	const path = "/api/v1/services/Authentication.Grpc/topology"
	response := httptest.NewRecorder()
	f.mux.ServeHTTP(response, httptest.NewRequest("GET", path, nil))
	if response.Code != 401 {
		t.Fatalf("anonymous response: %d", response.Code)
	}
	for _, query := range []string{"depth=4", "maxNodes=251", "direction=side", "lastObservedWithin=2d", "includeExternal=1", "depth=1&depth=2", "expand=a/b", "depth="} {
		w := f.request("GET", path+"?"+query, "")
		if w.Code != 400 {
			t.Fatalf("%s returned %d", query, w.Code)
		}
	}
	requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","instance":{"name":"one","address":"one.example.test"},"endpoints":[{"name":"default","kind":"http","port":8080}]}`))
	w := f.request("GET", path+"?environment=stg&depth=2", "")
	if w.Code != 200 {
		t.Fatalf("topology: %d %s", w.Code, w.Body)
	}
	var result struct {
		storage.ServiceTopology
		Metadata topologyMetadata
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Nodes) != 1 || len(result.Edges) != 0 || result.RootNodeID != result.Nodes[0].ServiceID ||
		result.Metadata.TrackingEnabled || result.Metadata.Depth != 2 || result.Metadata.MaxNodes != 100 || result.Metadata.ScopeLabel != "Staging" {
		t.Fatalf("unexpected empty topology: %+v", result)
	}
	token, err := auth.NewRepository(f.db).CreateApplicationKey(context.Background(), auth.CreateApplicationKeyInput{
		Name: "discovery-only-topology", Scopes: []auth.Scope{auth.ScopeDiscoveryRead}, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.token = token.Secret
	if w := f.request("GET", path, ""); w.Code != 403 || strings.Contains(w.Body.String(), "Authentication.Grpc") {
		t.Fatalf("discovery-only scope response: %d %s", w.Code, w.Body)
	}
}
