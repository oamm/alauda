package api

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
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
	request("POST", referencesPath, input, false, true, 403)
	var ref secrets.Reference
	if err := json.Unmarshal(request("POST", referencesPath, input, true, true, 200), &ref); err != nil || ref.ID == "" {
		t.Fatal("missing local secret identity", err)
	}
	idPath := referencesPath + "/" + ref.ID
	test := func(revision int64, result string) {
		t.Helper()
		response := request("POST", idPath+"/test", map[string]any{"revision": revision}, true, true, 200)
		var status map[string]string
		if err := json.Unmarshal(response, &status); err != nil || status["result"] != result {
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
	for _, name := range []string{"First group", "Another group"} {
		request("POST", secretGroupsPath, map[string]any{"name": name, "enabled": true,
			"references": []map[string]string{{"id": ref.ID, "alias": "password"}}}, true, true, 200)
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
