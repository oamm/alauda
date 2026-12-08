package api

import (
	"encoding/json"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/storage"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEnvironmentLifecycleAPI(t *testing.T) {
	f := newPublicFixture(t)
	source := f.environmentID
	path := "/api/v1/environments/" + source
	get := func(destination string) storage.EnvironmentDeletionReview {
		t.Helper()
		w := f.request("GET", path+"/deletion?destinationId="+destination, "")
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body.String())
		}
		var review storage.EnvironmentDeletionReview
		if err := json.Unmarshal(w.Body.Bytes(), &review); err != nil {
			t.Fatal(err)
		}
		return review
	}
	review := get("")
	if review.Blocked || review.Services != 0 {
		t.Fatal(review)
	}
	// Register an unmonitored service and verify both discovery sides of transfer.
	registration := requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","instance":{"name":"redis","address":"redis.example"},"endpoints":[{"name":"default","kind":"tcp","port":6379}]}`))
	review = get("")
	if !review.Blocked || review.Instances != 1 {
		t.Fatal(review)
	}
	dest, err := storage.NewEnvironmentRepository(f.db).Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "destination", Name: "Destination"})
	if err != nil {
		t.Fatal(err)
	}
	review = get(dest.Id)
	body, _ := json.Marshal(storage.EnvironmentDeletionInput{DestinationID: dest.Id, Confirmation: "wrong", Revision: review.Revision})
	if w := f.request("POST", path+"/delete", string(body)); w.Code != 400 {
		t.Fatal(w.Code, w.Body.String())
	}
	body, _ = json.Marshal(storage.EnvironmentDeletionInput{DestinationID: dest.Id, Confirmation: review.Name, Revision: review.Revision})
	if w := f.request("POST", path+"/delete", string(body)); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := f.request("GET", "/api/v1/discovery/Authentication.Grpc/resolve?environment=destination", ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if w := f.request("GET", "/api/v1/discovery/Authentication.Grpc/resolve?environment=stg", ""); w.Code != 404 {
		t.Fatal(w.Code, w.Body.String())
	}
	target, err := storage.NewInstanceRepository(f.db).Get(t.Context(), registration.Instance.ID)
	if err != nil || target.Id != registration.Instance.ID || target.Address != "redis.example" {
		t.Fatal(target, err)
	}
}
func TestEnvironmentLifecycleRequiresUnrestrictedHumanAdministrator(t *testing.T) {
	f := newPublicFixture(t)
	mux := http.NewServeMux()
	registerEnvironmentLifecycle(mux, f.db, &config.Config{})
	for _, principal := range []*auth.Principal{
		nil, {UserID: "operator", Role: auth.RoleOperator, Scopes: []auth.Scope{auth.ScopeWrite}},
		{UserID: "admin", Role: auth.RoleAdministrator, Scopes: []auth.Scope{auth.ScopeAdmin}, EnvironmentIDs: []string{f.environmentID}},
		{ApplicationKeyID: "machine", Scopes: []auth.Scope{auth.ScopeAdmin}},
	} {
		for _, method := range []string{"GET", "POST"} {
			suffix := "/deletion"
			if method == "POST" {
				suffix = "/delete"
			}
			req := httptest.NewRequest(method, "/api/v1/environments/"+f.environmentID+suffix, nil)
			if principal != nil {
				req = req.WithContext(auth.WithPrincipal(req.Context(), principal))
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != 403 {
				t.Fatal(method, principal, w.Code, w.Body.String())
			}
		}
	}
}

func TestHistoricalIncidentScopeDoesNotAuthorizeMovedRecovery(t *testing.T) {
	f := newPublicFixture(t)
	reg := requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","instance":{"name":"node","address":"fixture.example"},"endpoints":[{"name":"default","kind":"tcp","port":1234}]}`))
	dest, err := storage.NewEnvironmentRepository(f.db).Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "dest", Name: "Destination"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.db.Exec(t.Context(), `INSERT INTO incidents(id,instance_id,deployment_id,environment_id,service_id,state,opened_at,resolved_at,reason,created_at) SELECT 'history',i.id,d.id,d.environment_id,d.service_id,'INCIDENT_STATE_RESOLVED','2026-01-01T00:00:00Z','2026-01-01T01:00:00Z','fixture','2026-01-01T00:00:00Z' FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id WHERE i.id=?`, reg.Instance.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.db.Exec(t.Context(), "UPDATE service_deployments SET environment_id=? WHERE service_id=?", dest.Id, f.serviceID); err != nil {
		t.Fatal(err)
	}
	handler := environmentAuthorization(f.db, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		operation    string
		environments []string
		status       int
	}{
		{"GetIncident", []string{f.environmentID}, 204}, {"GetIncident", []string{dest.Id}, 403}, {"VerifyIncidentRecovery", []string{f.environmentID}, 403}, {"VerifyIncidentRecovery", []string{dest.Id}, 403}, {"VerifyIncidentRecovery", []string{f.environmentID, dest.Id}, 204},
	} {
		req := httptest.NewRequest("POST", "/registry.v1.IncidentService/"+tc.operation, strings.NewReader(`{"id":"history"}`))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(auth.WithPrincipal(req.Context(), &auth.Principal{UserID: "fixture", EnvironmentIDs: tc.environments}))
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Fatal(tc, w.Code, w.Body.String())
		}
	}
}
