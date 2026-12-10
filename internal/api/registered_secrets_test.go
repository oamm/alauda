package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/storage"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/secrets"
)

func TestRegisteredLocalSecretLifecycle(t *testing.T) {
	f := newPublicFixture(t)
	t.Setenv("ALAUDA_INFISICAL_CUSTODY_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{23}, 32)))
	t.Setenv("ALAUDA_AGENT_CA_KEY", "")
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	cfg.Server.TLSCert, cfg.Server.TLSKey = "fixture.crt", "fixture.key"
	f.mux = http.NewServeMux()
	RegisterRoutesWithDiscovery(f.mux, f.db, cfg, nil)
	const first = "synthetic-first-local"
	const second = "synthetic-replacement-local"
	request := func(method, path string, body map[string]any, tls, authorized bool, want int) []byte {
		t.Helper()
		raw, _ := json.Marshal(body)
		origin := "http://core.example"
		if tls {
			origin = "https://core.example"
		}
		r := httptest.NewRequest(method, origin+path, bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		if authorized {
			r.Header.Set("Authorization", "Bearer "+f.token)
		}
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		if strings.Contains(w.Body.String(), first) || strings.Contains(w.Body.String(), second) || strings.Contains(w.Body.String(), "envelope") {
			t.Fatal("secret material appeared in an administrative response")
		}
		if w.Code != want {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.Bytes()
	}
	input := map[string]any{"name": "Fixture password", "source": "Local", "value": first, "enabled": true}
	var draft secrets.VerificationResult
	request("POST", referencesPath+"/test", input, false, true, 403)
	request("POST", referencesPath+"/test", input, true, false, 401)
	if err := json.Unmarshal(request("POST", referencesPath+"/test", input, true, true, 200), &draft); err != nil ||
		draft.Result != "Available" || draft.MaskedValue != "\u2022\u2022\u2022\u2022\u2022\u2022\u2022\u2022" || draft.Resolution != "Supplied value" {
		t.Fatalf("unexpected draft outcome: %+v %v", draft, err)
	}
	var persisted int
	if err := f.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM secret_references").Scan(&persisted); err != nil || persisted != 0 {
		t.Fatal("draft verification persisted a secret", err)
	}

	request("POST", referencesPath, input, false, true, 403)
	var ref secrets.Reference
	if err := json.Unmarshal(request("POST", referencesPath, input, true, true, 200), &ref); err != nil || ref.ID == "" {
		t.Fatal("missing local secret identity", err)
	}
	idPath := referencesPath + "/" + ref.ID
	test := func(revision int64, result string) {
		t.Helper()
		response := request("POST", idPath+"/test", map[string]any{"revision": revision}, true, true, 200)
		var status secrets.VerificationResult
		if err := json.Unmarshal(response, &status); err != nil || status.Result != result {
			t.Fatal("unexpected test result", status, err)
		}
	}
	request("GET", referencesPath, nil, true, true, 200)
	request("POST", idPath+"/test", map[string]any{"revision": ref.Revision}, true, false, 401)
	test(ref.Revision, "Available")
	var cache secrets.CacheMetadata
	if err := json.Unmarshal(request("GET", idPath+"/cache", nil, true, true, 200), &cache); err != nil || cache.Status != "Disabled" {
		t.Fatal("local custody value should bypass cache", cache, err)
	}
	request("DELETE", idPath+"/cache", nil, true, true, 204)
	test(ref.Revision, "Available")
	entry, err := f.db.SecretEntry(t.Context(), ref.ID)
	if err != nil || entry.Envelope == "" || strings.Contains(entry.Envelope, first) || entry.Provider.ID != "" {
		t.Fatal("local-only ciphertext was not persisted", err)
	}
	firstStamp := entry.DefinitionStamp()
	input["revision"], input["value"] = ref.Revision, second
	if err := json.Unmarshal(request("PUT", idPath, input, true, true, 200), &ref); err != nil {
		t.Fatal(err)
	}
	replaced, err := f.db.SecretEntry(t.Context(), ref.ID)
	if err != nil || replaced.DefinitionStamp() != firstStamp || entry.Envelope == replaced.Envelope {
		t.Fatal("replacement did not preserve binding identity", err)
	}
	test(ref.Revision, "Available")
	environments := storage.NewEnvironmentRepository(f.db)
	staging, err := environments.Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "staging-verify", Name: "Staging"})
	if err != nil {
		t.Fatal(err)
	}
	production, err := environments.Create(t.Context(), &v1.CreateEnvironmentRequest{Key: "production-verify", Name: "Production"})
	if err != nil {
		t.Fatal(err)
	}
	input["environmentIds"], input["revision"] = []string{staging.Id, f.environmentID}, ref.Revision
	if err := json.Unmarshal(request("PUT", idPath, input, true, true, 200), &ref); err != nil {
		t.Fatal(err)
	}
	for _, env := range []string{f.environmentID, staging.Id, production.Id} {
		var checked secrets.VerificationResult
		if err := json.Unmarshal(request("POST", idPath+"/test", map[string]any{"revision": ref.Revision, "environmentId": env}, true, true, 200), &checked); err != nil ||
			(checked.Result == "Available") != (env != production.Id) || env == production.Id && checked.Reason != "EnvironmentScopeMismatch" {
			t.Fatalf("unexpected scoped verification: %+v %v", checked, err)
		}
	}
	refs := []map[string]string{{"id": ref.ID, "alias": "primary"}, {"id": ref.ID, "alias": "secondary"}, {"id": "deleted", "alias": "missing"}}
	groupDraft := map[string]any{"environmentIds": input["environmentIds"], "testEnvironmentId": staging.Id, "references": refs}
	var groupResult struct {
		Resolved, Total int
		Items           []secrets.MappingVerification
	}
	if err := json.Unmarshal(request("POST", secretGroupsPath+"/test", groupDraft, true, true, 200), &groupResult); err != nil ||
		groupResult.Total != 3 || groupResult.Resolved != 2 || groupResult.Items[2].Reason != "SecretNotFound" {
		t.Fatalf("unexpected draft group verification: %+v %v", groupResult, err)
	}
	groupDraft["references"] = []map[string]string{refs[0], refs[0]}
	request("POST", secretGroupsPath+"/test", groupDraft, true, true, 400)
	request("POST", secretGroupsPath, map[string]any{"name": "Global expansion", "enabled": true, "references": refs[:1]}, true, true, 400)
	for _, name := range []string{"First group", "Another group"} {
		request("POST", secretGroupsPath, map[string]any{"name": name, "enabled": true, "environmentIds": input["environmentIds"], "references": refs[:2]}, true, true, 200)
	}
	request("DELETE", idPath, map[string]any{"revision": ref.Revision}, true, true, 409)
	delete(input, "value")
	input["revision"], input["enabled"] = ref.Revision, false
	if err := json.Unmarshal(request("PUT", idPath, input, true, true, 200), &ref); err != nil {
		t.Fatal(err)
	}
	test(ref.Revision, "Disabled")
	var leaks int
	if err := f.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM audit_logs WHERE changes LIKE ? OR changes LIKE ?", "%"+first+"%", "%"+second+"%").Scan(&leaks); err != nil || leaks != 0 {
		t.Fatal("secret material found in audit records", err)
	}
}
