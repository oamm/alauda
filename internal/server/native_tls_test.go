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
	"net/http/httputil"
	"net/url"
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

func TestNativeTLSApplicationTransportAPI(t *testing.T) {
	s := newTestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.Auto)
	s.cfg.Server.TLSCert, s.cfg.Server.TLSKey = "", ""
	s.cfg.Server.TLSOwnership = "application"
	s.cfg.Server.TLSHosts = []string{"127.0.0.1", "localhost"}
	origin := startTransportFixture(t, s, "https")
	authority, err := os.ReadFile(filepath.Join(s.cfg.Server.TLSDirectory, "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(authority) {
		t.Fatal("invalid fixture trust anchor")
	}
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 3 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	const settings = "/api/v1/settings/tls"
	const candidate = `{"transport":{"mode":"auto","hosts":["127.0.0.1"],"autoRenew":false}}`
	call := func(method, path, body string, headers map[string]string, want int, out any) {
		t.Helper()
		res := transportRequest(t, client, method, origin+path, body, headers, want)
		defer res.Body.Close()
		if out != nil {
			if err := json.NewDecoder(res.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	call("POST", settings+"/activation/prepare", candidate, nil, 401, nil)
	call("POST", "/api/v1/auth/login", `{"username":"transport-admin","password":"fixture-only-password"}`, nil, 200, nil)
	call("POST", settings+"/activation/prepare", candidate, map[string]string{"Origin": "https://foreign.example.test", "Sec-Fetch-Site": "cross-site"}, 403, nil)
	call("POST", settings+"/activation/prepare", `{"transport":{"mode":"external"}}`, nil, 400, nil)
	call("POST", settings+"/renew", `{"confirmed":true}`, nil, 409, nil)
	var view servertls.ActivationView
	call("POST", settings+"/activation/prepare", candidate, nil, 200, &view)
	if view.Transaction == nil || view.Transaction.Endpoint != origin || view.Transaction.State != "prepared" || view.CandidateCertificate == nil {
		t.Fatalf("missing candidate preview: %+v", view)
	}
	path := settings + "/activation/" + view.Transaction.ID
	fingerprint := view.Transaction.Candidate
	call("POST", path+"/activate", "{}", nil, 200, nil)
	for end := time.Now().Add(3 * time.Second); ; {
		call("GET", settings+"/activation", "", nil, 200, &view)
		if view.CanConfirm {
			break
		}
		if time.Now().After(end) {
			t.Fatal("TLS verification timed out")
		}
		time.Sleep(20 * time.Millisecond)
	}
	call("POST", path+"/confirm", `{"confirmed":true}`, nil, 200, nil)
	var state servertls.Status
	call("GET", settings, "", nil, 200, &state)
	if state.Certificate == nil || state.Certificate.Fingerprint != fingerprint || state.Ownership != "application" ||
		!state.CanManageTransport || !state.RuntimeSettings || state.AutoRenew || state.Origins["mode"] != "Application settings" ||
		len(state.Hosts) != 1 || state.Hosts[0] != "127.0.0.1" {
		t.Fatalf("incorrect effective application transport: %+v", state)
	}
}

func TestManagedToHTTPValidationDiagnostics(t *testing.T) {
	t.Setenv("REGISTRY_AGENTS_ENABLED", "true")
	t.Setenv("REGISTRY_AGENTS_CORE_URL", "https://127.0.0.1")
	t.Setenv("REGISTRY_TLS_MODE", "auto")
	t.Setenv("REGISTRY_TLS_HOSTS", "127.0.0.1")
	t.Setenv("REGISTRY_AUTH_ENABLED", "true")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	s := newTestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.Auto)
	s.cfg.Agents = cfg.Agents
	s.cfg.Server.TLSOrigins = cfg.Server.TLSOrigins
	s.cfg.Server.TLSCert, s.cfg.Server.TLSKey = "", ""
	s.cfg.Server.TLSHosts = []string{"127.0.0.1"}
	origin := startTransportFixture(t, s, "https")
	ca, err := os.ReadFile(filepath.Join(s.cfg.Server.TLSDirectory, "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Timeout: 3 * time.Second, Jar: jar, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	transportRequest(t, client, "POST", origin+"/api/v1/auth/login", `{"username":"transport-admin","password":"fixture-only-password"}`, nil, 200).Body.Close()
	path := origin + "/api/v1/settings/tls/activation"
	transportRequest(t, client, "POST", path+"/prepare?validateOnly=tru", `{"transport":{"mode":"auto","hosts":["127.0.0.1"]}}`, nil, 400).Body.Close()
	plain := "http" + strings.TrimPrefix(origin, "https")
	const sensitive = "fixture-secret-do-not-render"
	for _, tc := range []struct {
		name, body string
		preview    bool
		want       int
		codes      []string
	}{
		{"matching deployment", `{"transport":{"mode":"disabled","publicBaseURL":"` + plain + `"}}`, true, 200, []string{"agents_native_https"}},
		{"prepare enforces same policy", `{"transport":{"mode":"disabled","publicBaseURL":"` + plain + `"}}`, false, 409, []string{"agents_native_https"}},
		{"independent failures", `{"transport":{"mode":"external","publicBaseURL":"http://user:fixture-secret-do-not-render@example.test","trustedProxies":["bad"],"autoRenew":true}}`, true, 200, []string{"agents_native_https", "public_endpoint", "proxy_trust", "managed_renewal"}},
		{"unreadable private material", `{"transport":{"mode":"manual","hosts":["127.0.0.1"]},"certificatePem":"fixture-secret-do-not-render","keyPem":"fixture-secret-do-not-render"}`, true, 200, []string{"custom_pair"}},
		{"unknown mode", `{"transport":{"mode":"fixture-secret-do-not-render"}}`, false, 409, []string{"transport_mode"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := path + "/prepare"
			if tc.preview {
				endpoint += "?validateOnly=true"
			}
			res := transportRequest(t, client, "POST", endpoint, tc.body, nil, tc.want)
			defer res.Body.Close()
			var raw json.RawMessage
			if err := json.NewDecoder(res.Body).Decode(&raw); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), sensitive) {
				t.Fatal("sensitive candidate echoed")
			}
			var result struct{ Validation servertls.TransportValidation }
			if err := json.Unmarshal(raw, &result); err != nil {
				t.Fatal(err)
			}
			blockers := map[string]bool{}
			for _, row := range result.Validation.Requirements {
				if row.Status == "Blocking" {
					blockers[row.Code] = true
					if row.Action == "" || row.Source == "" || row.Actual == "" || row.Expected == "" {
						t.Fatal("incomplete diagnostic", row.Code)
					}
				}
				if row.Code == "agents_native_https" && (row.Property != "agents.enabled" || row.Actual != "agents.enabled = true" || !strings.Contains(row.Source, "REGISTRY_AGENTS_ENABLED")) {
					t.Fatal("incorrect Agent provenance", row)
				}
			}
			if len(blockers) != len(tc.codes) {
				t.Fatal("unexpected blocking requirements", blockers)
			}
			for _, code := range tc.codes {
				if !blockers[code] {
					t.Fatal("missing blocker", code)
				}
			}
		})
	}
	res := transportRequest(t, client, "GET", path, "", nil, 200)
	defer res.Body.Close()
	var view servertls.ActivationView
	if err := json.NewDecoder(res.Body).Decode(&view); err != nil || view.Transaction != nil {
		t.Fatal("validation changed the transaction", err)
	}
}

func TestListenerTransportRoundTrip(t *testing.T) {
	s := newTestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.Auto)
	s.cfg.Server.TLSCert, s.cfg.Server.TLSKey = "", ""
	s.cfg.Server.TLSHosts = []string{"127.0.0.1"}
	secure := "https://" + net.JoinHostPort(s.cfg.Server.Address, strconv.Itoa(s.cfg.Server.Port))
	plain := "http" + strings.TrimPrefix(secure, "https")
	backend, _ := url.Parse(plain)
	proxy := httptest.NewTLSServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(backend); r.SetXForwarded() }})
	defer proxy.Close()
	proxyClient := proxy.Client()
	proxyClient.Jar, _ = cookiejar.New(nil)
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 3 * time.Second}
	const login = `{"username":"transport-admin","password":"fixture-only-password"}`
	var public []byte
	const activation = "/api/v1/settings/tls/activation"
	change := func(t *testing.T, from, to, mode string, src, dst *http.Client, confirm bool) {
		t.Helper()
		settings := servertls.TransportSettings{Mode: mode, Hosts: []string{"127.0.0.1"}, PublicBaseURL: to}
		if mode == servertls.External {
			settings.TrustedProxies = []string{"127.0.0.1/32"}
		}
		body, _ := json.Marshal(map[string]any{"transport": settings})
		if mode == servertls.Disabled {
			preview := transportRequest(t, src, "POST", from+activation+"/prepare?validateOnly=true", string(body), nil, 200)
			var result struct{ Validation servertls.TransportValidation }
			if err := json.NewDecoder(preview.Body).Decode(&result); err != nil {
				t.Fatal(err)
			}
			preview.Body.Close()
			warned := false
			for _, v := range result.Validation.Requirements {
				if v.Status == "Blocking" {
					t.Fatal("supported listener transition blocked", v.Code)
				}
				warned = warned || v.Code == "explicit_http" && v.Status == "Warning"
			}
			if !warned {
				t.Fatal("explicit HTTP warning missing")
			}
		}
		res := transportRequest(t, src, "POST", from+activation+"/prepare", string(body), nil, 200)
		var view servertls.ActivationView
		if err := json.NewDecoder(res.Body).Decode(&view); err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if view.Transaction.Endpoint != to || view.TimeoutSeconds != 180 {
			t.Fatal("incorrect candidate endpoint or deadline")
		}
		path := activation + "/" + view.Transaction.ID
		transportRequest(t, src, "POST", from+path+"/activate", "{}", nil, 200).Body.Close()
		if !confirm {
			return
		}
		if mode == servertls.Disabled {
			transportRequest(t, &http.Client{Timeout: 3 * time.Second}, "POST", to+path+"/confirm", `{"confirmed":true}`, nil, 401).Body.Close()
			u, _ := url.Parse(to)
			for _, cookie := range dst.Jar.Cookies(u) {
				if cookie.Name == "alauda_session" {
					t.Fatal("HTTPS session forwarded to HTTP")
				}
			}
		}
		transportRequest(t, dst, "POST", to+"/api/v1/auth/login", login, nil, 200).Body.Close()
		for until := time.Now().Add(4 * time.Second); ; {
			r := transportRequest(t, dst, "GET", to+activation, "", nil, 200)
			err := json.NewDecoder(r.Body).Decode(&view)
			r.Body.Close()
			if err != nil {
				t.Fatal(err)
			}
			if view.CanConfirm {
				break
			}
			if time.Now().After(until) {
				t.Fatalf("candidate confirmation unavailable: %+v", view.Transaction)
			}
			time.Sleep(20 * time.Millisecond)
		}
		transportRequest(t, dst, "POST", to+path+"/confirm", `{"confirmed":true}`, nil, 200).Body.Close()
	}
	if !t.Run("confirm HTTP on same socket", func(t *testing.T) {
		startTransportFixture(t, s, "https")
		var err error
		public, err = os.ReadFile(filepath.Join(s.cfg.Server.TLSDirectory, "ca.crt"))
		if err != nil {
			t.Fatal(err)
		}
		roots := x509.NewCertPool()
		roots.AppendCertsFromPEM(public)
		client.Transport = &http.Transport{ForceAttemptHTTP2: true, DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
		transportRequest(t, client, "POST", secure+"/api/v1/auth/login", login, nil, 200).Body.Close()
		change(t, secure, plain, servertls.Disabled, client, client, true)
	}) {
		return
	}
	if !t.Run("restart then switch through trusted proxy to native HTTPS", func(t *testing.T) {
		s = New(s.db, s.cfg, s.webFS)
		startTransportFixture(t, s, "http")
		change(t, plain, proxy.URL, servertls.External, client, proxyClient, true)
		transportRequest(t, client, "GET", plain+activation, "", nil, 403).Body.Close()
		change(t, proxy.URL, secure, servertls.Auto, proxyClient, client, true)
		change(t, secure, plain, servertls.Disabled, client, client, false)
		if os.Getenv("ALAUDA_TEST_TRANSPORT_DEADLINE") == "1" {
			time.Sleep(181 * time.Second)
			transportRequest(t, client, "GET", secure+"/readyz", "", nil, 200).Body.Close()
		}
	}) {
		return
	}
	t.Run("recover confirmed HTTPS after restart", func(t *testing.T) {
		s = New(s.db, s.cfg, s.webFS)
		startTransportFixture(t, s, "https")
		transportRequest(t, client, "POST", secure+"/api/v1/auth/login", login, nil, 200).Body.Close()
		transportRequest(t, client, "GET", secure+activation, "", nil, 200).Body.Close()
		current, _ := os.ReadFile(filepath.Join(s.cfg.Server.TLSDirectory, "ca.crt"))
		if string(current) != string(public) {
			t.Fatal("CA changed")
		}
	})
}

func TestHTTPBootstrapStagesManagedTLS(t *testing.T) {
	s := newTestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.Disabled)
	s.cfg.Server.PublicBaseURL = "http://" + net.JoinHostPort(s.cfg.Server.Address, strconv.Itoa(s.cfg.Server.Port))
	plain := startTransportFixture(t, s, "http")
	secure := "https" + strings.TrimPrefix(plain, "http")
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 3 * time.Second}
	const login = `{"username":"transport-admin","password":"fixture-only-password"}`
	transportRequest(t, c, "POST", plain+"/api/v1/auth/login", login, nil, 200).Body.Close()
	const path = "/api/v1/settings/tls/activation"
	payload, _ := json.Marshal(map[string]any{"transport": servertls.TransportSettings{Mode: servertls.Auto, Hosts: []string{"127.0.0.1"}, PublicBaseURL: secure}})
	transportRequest(t, c, "POST", plain+path+"/prepare", `{"keyPem":"fixture"}`, nil, 403).Body.Close()
	res := transportRequest(t, c, "POST", plain+path+"/prepare", string(payload), nil, 200)
	var v servertls.ActivationView
	err := json.NewDecoder(res.Body).Decode(&v)
	res.Body.Close()
	if err != nil || v.Transaction == nil {
		t.Fatal("missing transaction", err)
	}
	public, _ := os.ReadFile(filepath.Join(s.cfg.Server.TLSDirectory, "ca.crt"))
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(public)
	c.Transport = &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	transportRequest(t, c, "POST", plain+path+"/"+v.Transaction.ID+"/activate", "{}", nil, 200).Body.Close()
	ready := transportRequest(t, c, "GET", secure+"/readyz", "", nil, 200)
	defer ready.Body.Close()
	if ready.ProtoMajor != 2 {
		t.Fatal("native HTTPS did not negotiate HTTP/2")
	}
}
