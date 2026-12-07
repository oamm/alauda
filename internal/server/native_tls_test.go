package server

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/servertls"
)

func TestNativeTLSProbeAndActivationRoutes(t *testing.T) {
	s := newTestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.Auto)
	s.cfg.Server.TLSCert, s.cfg.Server.TLSKey = "", ""
	s.cfg.Server.TLSHosts = []string{"127.0.0.1"}
	origin := startTransportFixture(t, s, "https")
	publicCA, err := os.ReadFile(filepath.Join(s.cfg.Server.TLSDirectory, "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(publicCA) {
		t.Fatal("missing public CA")
	}
	transport := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	t.Cleanup(transport.CloseIdleConnections)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 3 * time.Second, Transport: transport}
	const login = `{"username":"transport-admin","password":"fixture-only-password"}`
	res := transportRequest(t, client, "POST", origin+"/api/v1/auth/login", login, nil, 200)
	res.Body.Close()
	const endpoint = "/api/v1/settings/tls/activation"
	call := func(method, path, body string, status int) servertls.ActivationView {
		t.Helper()
		res := transportRequest(t, client, method, origin+endpoint+path, body, nil, status)
		defer res.Body.Close()
		var out servertls.ActivationView
		if status == 200 && json.NewDecoder(res.Body).Decode(&out) != nil {
			t.Fatal("could not decode activation metadata")
		}
		return out
	}
	call("POST", "/prepare", `{"certificatePem":"invalid-fixture-certificate"}`, 400)
	first := call("POST", "/prepare", "{}", 200)
	if first.Transaction == nil || first.Transaction.State != "prepared" || first.TimeoutSeconds != 180 {
		t.Fatal("missing prepared transaction or deadline policy")
	}
	call("POST", "/prepare", "{}", 409)
	path := "/" + first.Transaction.ID
	call("POST", path+"/activate", "{}", 200)
	call("POST", path+"/unsupported", "{}", 404)
	call("POST", path+"/confirm", `{"confirmed":false}`, 400)
	for deadline := time.Now().Add(3 * time.Second); ; {
		pending := call("GET", "", "", 200)
		if pending.CanConfirm {
			verified := call("POST", path+"/confirm", `{"confirmed":true}`, 200)
			if verified.Transaction == nil || verified.Transaction.State != "confirmed" ||
				verified.Transaction.Candidate != first.Transaction.Candidate {
				t.Fatal("fresh verified TLS connection did not confirm candidate")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("candidate did not verify on fresh TLS")
		}
		time.Sleep(30 * time.Millisecond)
	}
	second := call("POST", "/prepare", "{}", 200)
	if second.Transaction == nil {
		t.Fatal("missing replacement transaction")
	}
	rolledBack := call("POST", "/"+second.Transaction.ID+"/rollback", "{}", 200)
	if rolledBack.Transaction == nil || rolledBack.Transaction.State != "rolled_back" {
		t.Fatal("manual rollback did not retain the confirmed certificate")
	}
}

func TestManualTLSProbeUsesProvisionedCertificate(t *testing.T) {
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/readyz" || r.TLS == nil {
			t.Error("unexpected readiness request")
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(fixture.Close)
	host, rawPort, err := net.SplitHostPort(strings.TrimPrefix(fixture.URL, "https://"))
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil {
		t.Fatal(err)
	}
	var cfg config.Config
	cfg.Server.Address, cfg.Server.Port = host, port
	cfg.Server.TLSModeSetting = servertls.Manual
	cfg.Server.TLSCert = filepath.Join(t.TempDir(), "fixture-cert.pem")
	cfg.Server.TLSKey = filepath.Join(t.TempDir(), "operator-key.pem")
	if _, err := Probe(t.Context(), &cfg); err == nil {
		t.Fatal("readiness must fail closed when its trust file is missing")
	}
	if err := os.WriteFile(cfg.Server.TLSCert, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Probe(t.Context(), &cfg); err == nil {
		t.Fatal("readiness must reject malformed trust material")
	}
	leaf := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: fixture.Certificate().Raw})
	if err := os.WriteFile(cfg.Server.TLSCert, leaf, 0600); err != nil {
		t.Fatal(err)
	}
	if origin, err := Probe(t.Context(), &cfg); err != nil || origin != fixture.URL {
		t.Fatal("manual HTTPS readiness could not verify its listener", err)
	}
}
