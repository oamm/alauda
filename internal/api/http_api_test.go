package api

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/httpaccess"
	"github.com/company/service-registry/internal/servertls"
)

func TestHTTPAPIAdministrationContract(t *testing.T) {
	f := newPublicFixture(t)
	manager, _, err := servertls.Open(servertls.Options{Mode: servertls.Auto, Directory: filepath.Join(t.TempDir(), "tls"), Hosts: []string{"localhost"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	if err = f.db.InitializeHTTPAPI(t.Context(), httpaccess.Policy{}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	capability := &HTTPAPIListener{Available: true, Address: "127.0.0.1:9701"}
	RegisterServerRoutes(mux, f.db, &config.Config{}, nil, manager, nil, capability)
	call := func(method, tail, token, body string, native bool, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, httpAPIPath+tail, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if native {
			r.TLS = &tls.ConnectionState{Version: tls.VersionTLS13}
		} else {
			r.Header.Set("X-Forwarded-Proto", "https")
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s status %d want %d: %s", method, tail, w.Code, want, w.Body.String())
		}
		return w
	}
	call("GET", "", "", "", true, 401)
	call("GET", "", f.token, "", false, 403)
	key, err := auth.NewRepository(f.db).CreateApplicationKey(t.Context(), auth.CreateApplicationKeyInput{Name: "cannot-manage-transport", Scopes: []auth.Scope{auth.ScopeAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	call("GET", "", key.Secret, "", true, 403)
	validation := call("POST", "/validate", f.token, `{"revision":1,"allowHttp":false,"allowedHttpNetworks":["192.168.0.109","fd00::1"]}`, true, 200)
	if !strings.Contains(validation.Body.String(), "192.168.0.109/32") {
		t.Fatal("not canonical")
	}
	call("POST", "/validate", f.token, `{"allowedHttpNetworks":["8.8.8.8"]}`, true, 400)
	call("PUT", "", f.token, `{"revision":1,"allowHttp":true,"allowedHttpNetworks":["10.0.0.1"]}`, true, 400)
	saved := call("PUT", "", f.token, `{"revision":1,"allowHttp":true,"allowedHttpNetworks":["10.0.0.1"],"confirmed":true}`, true, 200)
	var view httpAPIView
	if err = json.Unmarshal(saved.Body.Bytes(), &view); err != nil || view.Status != "Restricted" || view.Revision != 2 || saved.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("invalid view", view, err)
	}
	call("PUT", "", f.token, `{"revision":1,"allowHttp":false,"allowedHttpNetworks":[]}`, true, 409)
	call("PUT", "", f.token, `{"revision":2,"allowedHttpNetworks":[]}`, true, 400)
	call("PUT", "", f.token, `{"revision":2,"allowHttp":true,"allowedHttpNetworks":["::/0"],"confirmed":true}`, true, 400)
	// Persisted revision and policy match the last successful response.
	actual, _ := f.db.HTTPAPI(t.Context())
	if actual.Revision != view.Revision || actual.AllowHTTP != view.AllowHTTP {
		t.Fatal("effective policy mismatch")
	}
	if view.Mode != httpaccess.PrivateOnly {
		t.Fatal("legacy policy did not default to private-only", view)
	}
	call("POST", "/validate", f.token, `{"allowedHttpNetworks":["100.107.180.164"]}`, true, 400)
	shared := call("POST", "/validate", f.token, `{"sourceNetworkMode":"private-and-shared","allowedHttpNetworks":["::ffff:100.107.180.164"]}`, true, 200)
	if !strings.Contains(shared.Body.String(), `"cidr":"100.107.180.164/32","classification":"Shared IPv4"`) {
		t.Fatal("shared source not canonical or classified", shared.Body.String())
	}
	call("PUT", "", f.token, `{"revision":2,"allowHttp":false,"sourceNetworkMode":"private-and-shared","allowedHttpNetworks":["100.107.180.164"]}`, true, 400)
	call("PUT", "", f.token, `{"revision":2,"allowHttp":false,"sourceNetworkMode":"private-and-shared","allowedHttpNetworks":["100.107.180.164"],"confirmed":true}`, true, 200)
	call("PUT", "", f.token, `{"revision":3,"allowHttp":false,"sourceNetworkMode":"private-only","allowedHttpNetworks":["100.107.180.164"],"confirmed":true}`, true, 400)
	call("POST", "/validate", f.token, `{"allowedHttpNetworks":["100.107.180.164"]}`, true, 200)
}
