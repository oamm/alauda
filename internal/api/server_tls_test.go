package api

import (
	"context"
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
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/storage"
)

func TestServerTLSAdministration(t *testing.T) {
	f := newPublicFixture(t)
	manager, _, err := servertls.Open(servertls.Options{Mode: servertls.Auto, Directory: filepath.Join(t.TempDir(), "managed"), Hosts: []string{"localhost"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	mux := http.NewServeMux()
	RegisterServerRoutes(mux, f.db, &config.Config{Auth: config.AuthConfig{Enabled: true}}, nil, manager, nil, nil)
	call := func(method, path, token, body string, native bool, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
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
			t.Fatalf("%s %s returned %d, want %d", method, path, w.Code, want)
		}
		return w
	}
	call("GET", serverTLSAPI, "", "", true, 401)
	call("GET", serverTLSAPI+"/activation", "", "", true, 401)
	key, err := auth.NewRepository(f.db).CreateApplicationKey(context.Background(), auth.CreateApplicationKeyInput{Name: "TLS blocked reader", Scopes: []auth.Scope{auth.ScopeRead}})
	if err != nil {
		t.Fatal(err)
	}
	call("GET", serverTLSAPI, key.Secret, "", true, 403)
	call("POST", serverTLSAPI+"/activation/prepare", key.Secret, `{}`, true, 403)
	call("POST", serverTLSAPI+"/activation/prepare", f.token, `{}`, false, 403)
	call("POST", serverTLSAPI+"/activation/invalid/confirm", f.token, `{"confirmed":true}`, true, 400)
	secret := "fixture-private-key-value"
	bad := call("POST", serverTLSAPI+"/activation/prepare", f.token, `{"keyPem":"`+secret+`","extra":true}`, true, 400)
	if strings.Contains(bad.Body.String(), secret) {
		t.Fatal("invalid TLS activation payload disclosed credential material")
	}
	call("POST", serverTLSAPI+"/renew", key.Secret, `{"confirmed":true}`, true, 403)
	initial := call("GET", serverTLSAPI, f.token, "", true, 200)
	if strings.Contains(initial.Body.String(), "PRIVATE KEY") || initial.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("TLS metadata included private data or was cacheable")
	}
	call("GET", serverTLSAPI+"/ca", f.token, "", false, 403)
	call("POST", serverTLSAPI+"/renew", f.token, `{"confirmed":true}`, false, 403)
	call("POST", serverTLSAPI+"/renew", f.token, `{"confirmed":false}`, true, 400)
	state := servertls.Status{}
	if err := json.Unmarshal(initial.Body.Bytes(), &state); err != nil || !state.CanRenew || state.Authority == nil || state.Certificate == nil ||
		state.ConnectionProtocol != "https" || state.TLSVersion != "TLS 1.3" {
		t.Fatal("missing authorized TLS metadata")
	}
	plain := call("GET", serverTLSAPI, f.token, "", false, 200)
	var plainState servertls.Status
	if err := json.Unmarshal(plain.Body.Bytes(), &plainState); err != nil || plainState.ConnectionProtocol != "http" ||
		plainState.TLSVersion != "" || plainState.CanRenew {
		t.Fatal("forwarded protocol influenced Core transport metadata or renewal access")
	}
	ca := call("GET", serverTLSAPI+"/ca", f.token, "", true, 200)
	if ca.Body.String() != string(manager.PublicCA()) || strings.Contains(ca.Body.String(), "PRIVATE KEY") {
		t.Fatal("expected public CA download only")
	}
	renewed := call("POST", serverTLSAPI+"/renew", f.token, `{"confirmed":true}`, true, 200)
	var after servertls.Status
	if err := json.Unmarshal(renewed.Body.Bytes(), &after); err != nil || after.Certificate == nil || after.Authority == nil ||
		after.Certificate.Fingerprint == state.Certificate.Fingerprint || after.Authority.Fingerprint != state.Authority.Fingerprint {
		t.Fatal("renewal must replace the server leaf and preserve CA trust")
	}
	entries, _, err := storage.NewAuditRepository(f.db).List(context.Background(), storage.AuditFilters{ResourceType: "server-tls"}, 10, "")
	if err != nil || len(entries) != 1 || entries[0].Action != "tls.server.renewed" || entries[0].ActorID == "" ||
		entries[0].Metadata["correlationId"] != renewed.Header().Get("X-Correlation-ID") {
		t.Fatal("missing authorized renewal audit")
	}
}
