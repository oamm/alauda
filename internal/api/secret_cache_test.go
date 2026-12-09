package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/secrets"
)

func TestSecretCacheAdministration(t *testing.T) {
	f := newPublicFixture(t)
	const path = "/api/v1/settings/secret-cache"
	request := func(method, route, token, input string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, route, strings.NewReader(input))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d, want %d: %s", method, route, w.Code, status, w.Body.String())
		}
		return w
	}
	request(http.MethodGet, path, "", "", 401)
	repo := auth.NewRepository(f.db)
	user, err := repo.GetUserByUsername(t.Context(), "fixture-admin")
	if err != nil {
		t.Fatal(err)
	}
	scoped, err := repo.CreateToken(t.Context(), auth.CreateTokenInput{UserID: user.ID, Name: "scoped", Scopes: []auth.Scope{auth.ScopeAdmin}, EnvironmentIDs: []string{f.environmentID}})
	if err != nil {
		t.Fatal(err)
	}
	machine, err := repo.CreateApplicationKey(t.Context(), auth.CreateApplicationKeyInput{Name: "machine", Scopes: []auth.Scope{auth.ScopeAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	for _, credential := range []string{scoped.Secret, machine.Secret} {
		request(http.MethodGet, path, credential, "", 403)
		request(http.MethodDelete, path, credential, "", 403)
		request(http.MethodGet, referencesPath+"/unknown/cache", credential, "", 403)
	}
	w := request(http.MethodGet, path, f.token, "", 200)
	var policy secrets.CachePolicy
	if err := json.Unmarshal(w.Body.Bytes(), &policy); err != nil || !policy.Enabled || policy.DefaultTTLSeconds != 300 || policy.MaxEntries != 1000 || !policy.RefreshOnAuthenticationFailure || policy.AllowExpiredSecrets || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("unexpected default policy", policy, err)
	}
	update := func(next secrets.CachePolicy, status int) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(next)
		if err != nil {
			t.Fatal(err)
		}
		return request(http.MethodPut, path, f.token, string(body), status)
	}
	invalid := policy
	invalid.AllowExpiredSecrets = true
	update(invalid, 400)
	invalid = policy
	invalid.MaxEntries = 10001
	update(invalid, 400)
	policy.Enabled, policy.DefaultTTLSeconds = false, 60
	update(policy, 200)
	update(policy, 409)
	var invalidated secrets.CachePolicy
	if err := json.Unmarshal(request(http.MethodDelete, path, f.token, "", 200).Body.Bytes(), &invalidated); err != nil || invalidated.Enabled || invalidated.DefaultTTLSeconds != 60 || invalidated.Revision != policy.Revision+2 {
		t.Fatal("global invalidation did not preserve the configured policy", invalidated, err)
	}
	request(http.MethodDelete, referencesPath+"/unknown/cache", f.token, "", 404)
}
