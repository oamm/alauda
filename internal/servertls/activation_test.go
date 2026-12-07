package servertls

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/company/service-registry/internal/agentwire"
)

func activationOptions(t *testing.T) Options {
	t.Helper()
	directory := filepath.Join(t.TempDir(), "tls")
	if runtime.GOOS == "windows" {
		// Windows can report a delete-pending child after all journal handles close.
		// Keep this bounded retry inside the isolated fixture and report persistent failures.
		t.Cleanup(func() {
			deadline := time.Now().Add(2 * time.Second)
			for {
				err := os.RemoveAll(directory)
				if err == nil {
					return
				}
				if !errors.Is(err, syscall.Errno(145)) || time.Now().After(deadline) {
					t.Errorf("TLS fixture cleanup: %v", err)
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
	return Options{Mode: Auto, Directory: directory, Hosts: []string{"127.0.0.1", "localhost"}}
}

func serveActivation(t *testing.T, m *Manager) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		cert := selectedCertificate(r.Context())
		if cert == nil || r.TLS.DidResume {
			http.Error(w, "untracked or resumed TLS", 409)
			return
		}
		_, _ = io.WriteString(w, agentwire.Fingerprint(cert.Leaf))
	})
	mux.HandleFunc("POST /confirm", func(w http.ResponseWriter, r *http.Request) {
		err := m.Confirm(ActivationRequest(r.Context(), r.Host), r.URL.Query().Get("id"), "owner", r.TLS.DidResume)
		if err != nil {
			http.Error(w, err.Error(), 409)
			return
		}
		w.WriteHeader(204)
	})
	server := &http.Server{Handler: mux, ConnContext: TLSConnectionContext,
		TLSConfig: &tls.Config{GetCertificate: m.GetCertificate, MinVersion: tls.VersionTLS12, SessionTicketsDisabled: true}}
	tracked := m.ActivationListener(listener, nil)
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(tracked, "", "") }()
	t.Cleanup(func() {
		_ = server.Close()
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})
	return "https://" + listener.Addr().String()
}

func activationClient(t *testing.T, ca []byte, http2 bool) *http.Client {
	t.Helper()
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(ca) {
		t.Fatal("missing fixture CA")
	}
	transport := &http.Transport{ForceAttemptHTTP2: http2,
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12,
			ClientSessionCache: tls.NewLRUClientSessionCache(4)}}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 3 * time.Second}
}

func activationRequest(t *testing.T, c *http.Client, method, url string) (*http.Response, string) {
	t.Helper()
	request, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return r, string(body)
}

func waitActivation(t *testing.T, m *Manager, state string, verifiedRestore bool) *Activation {
	t.Helper()
	limit := time.Now().Add(4 * time.Second)
	for time.Now().Before(limit) {
		v := m.ActivationView(context.Background(), "owner", false)
		if v.Transaction != nil && v.Transaction.State == state && (!verifiedRestore || v.Transaction.RestoredVerified) {
			return v.Transaction
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("wanted %s, got %+v", state, m.ActivationView(context.Background(), "owner", false).Transaction)
	return nil
}

func TestActivationNeedsFreshCertificateOnHTTP1AndHTTP2(t *testing.T) {
	for _, tc := range []struct {
		name  string
		major int
	}{{"pooled HTTP1", 1}, {"multiplexed HTTP2", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			options := activationOptions(t)
			m, _, err := Open(options, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(m.Close)
			url := serveActivation(t, m)
			previousConnection := activationClient(t, m.PublicCA(), tc.major == 2)
			fresh := activationClient(t, m.PublicCA(), tc.major == 2)
			response, previous := activationRequest(t, previousConnection, "GET", url)
			if response.ProtoMajor != tc.major || response.StatusCode != 200 {
				t.Fatalf("got %s (%d)", response.Proto, response.StatusCode)
			}
			if err := m.Prepare("owner", nil, nil); err != nil {
				t.Fatal(err)
			}
			staged := waitActivation(t, m, prepared, false)
			_, before := activationRequest(t, fresh, "GET", url)
			fresh.CloseIdleConnections()
			if before != previous || previous != staged.Previous || staged.Candidate == previous || staged.Deadline != 0 {
				t.Fatal("preparation changed the live identity or scheduled activation prematurely")
			}
			if err := m.Renew(time.Now()); !errors.Is(err, ErrActivationConflict) {
				t.Fatal("managed renewal ran during preparation")
			}
			if err := m.Activate(staged.ID, "other administrator"); !errors.Is(err, ErrActivationConflict) {
				t.Fatal("another actor activated the preparation")
			}
			if err := m.Activate(staged.ID, "owner"); err != nil {
				t.Fatal(err)
			}
			verified := waitActivation(t, m, awaiting, false)
			if verified.Deadline-verified.ActivatedAt != 180_000 || verified.VerifiedAt == 0 {
				t.Fatal("missing authoritative deadline or fresh listener verification")
			}
			if err := m.Activate(staged.ID, "owner"); err != nil || waitActivation(t, m, awaiting, false).Deadline != verified.Deadline {
				t.Fatal("replayed activation changed the deadline")
			}
			endpoint := url + "/confirm?id=" + staged.ID
			stale, body := activationRequest(t, previousConnection, "POST", endpoint)
			if stale.StatusCode != 409 || !strings.Contains(body, "fresh") {
				t.Fatal("pooled previous connection confirmed the new certificate")
			}
			active, fingerprint := activationRequest(t, fresh, "GET", url)
			if active.TLS.DidResume || fingerprint != staged.Candidate {
				t.Fatal("candidate not served on a fresh handshake")
			}
			if accepted, _ := activationRequest(t, fresh, "POST", endpoint); accepted.StatusCode != 204 {
				t.Fatal("owner could not confirm on the verified certificate generation")
			}
			waitActivation(t, m, confirmed, false)
			fresh.CloseIdleConnections()
			if r, _ := activationRequest(t, fresh, "GET", url); r.TLS.DidResume {
				t.Fatal("server accepted TLS session resumption")
			}
			m.Close()
			restarted, _, err := Open(options, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			defer restarted.Close()
			if agentwire.Fingerprint(restarted.current.Load().Leaf) != staged.Candidate {
				t.Fatal("the confirmed certificate did not persist")
			}
		})
	}
}

func TestActivationRollsBackWithoutBrowserRequests(t *testing.T) {
	options := activationOptions(t)
	options.activationTimeout = 800 * time.Millisecond
	options.ApplicationManaged = true
	options.AutoRenew = true
	ca, err := createAuthority(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	options.ActivationCAFile = filepath.Join(t.TempDir(), "approved.pem")
	if err := os.WriteFile(options.ActivationCAFile, ca.public, 0600); err != nil {
		t.Fatal(err)
	}
	m, _, err := Open(options, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	url := serveActivation(t, m)
	bundle, _, err := ca.issue(options.Hosts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer clear(bundle)
	i := bytes.Index(bundle, []byte("-----BEGIN PRIVATE KEY-----"))
	origin := ActivationRequest(t.Context(), strings.TrimPrefix(url, "https://"))
	if err := m.PrepareTransport(origin, "owner", TransportSettings{Mode: Manual, Hosts: options.Hosts}, bundle[:i], bundle[i:]); err != nil {
		t.Fatal(err)
	}
	tx := waitActivation(t, m, prepared, false)
	if err := m.ActivateFrom(origin, tx.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	waitActivation(t, m, awaiting, false)
	client := activationClient(t, m.PublicCA(), false)
	if response, err := client.Get(url); err == nil {
		response.Body.Close()
		t.Fatal("client unexpectedly trusted deployment-only CA")
	}
	// No HTTP requests participate in expiry or rollback.
	waitActivation(t, m, rolledBack, true)
	if status := m.Status(time.Now()); status.Mode != Auto || !status.AutoRenew {
		t.Fatal("automatic recovery did not restore the previous transport policy")
	}
	if _, fingerprint := activationRequest(t, client, "GET", url); fingerprint != tx.Previous {
		t.Fatal("last confirmed certificate was not restored")
	}
	data, err := os.ReadFile(filepath.Join(options.Directory, activationFile))
	if err != nil || bytes.Contains(data, []byte("candidatePem")) {
		t.Fatal("a rolled-back candidate was retained")
	}
	public, _ := json.Marshal(m.ActivationView(context.Background(), "owner", false))
	if bytes.Contains(public, []byte("candidatePem")) || bytes.Contains(public, []byte("owner")) {
		t.Fatal("public activation DTO contains internal state")
	}
}

func TestTransportActivationPersistsAndReconciles(t *testing.T) {
	options := activationOptions(t)
	options.ApplicationManaged = true
	options.AutoRenew = true
	options.Hosts = append(options.Hosts, "unused.example.test")
	options.RequiredHosts = []string{"127.0.0.1"}
	ca, err := createAuthority(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	options.ActivationCAFile = filepath.Join(t.TempDir(), "approved.pem")
	if err := os.WriteFile(options.ActivationCAFile, ca.public, 0600); err != nil {
		t.Fatal(err)
	}
	open := func() *Manager {
		t.Helper()
		manager, _, err := Open(options, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(manager.Close)
		return manager
	}
	m := open()
	managedCA := m.PublicCA()
	url := serveActivation(t, m)
	origin := ActivationRequest(t.Context(), strings.TrimPrefix(url, "https://"))
	stale := activationClient(t, managedCA, true)
	customClient := activationClient(t, ca.public, true)
	_, original := activationRequest(t, stale, "GET", url)
	hosts := options.Hosts[:2]
	custom := TransportSettings{Mode: Manual, Hosts: hosts}
	bundle, _, err := ca.issue(hosts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer clear(bundle)
	i := bytes.Index(bundle, []byte("-----BEGIN PRIVATE KEY-----"))
	for _, tc := range []struct {
		settings TransportSettings
		want     error
	}{
		{TransportSettings{Mode: Disabled}, ErrListenerChange},
		{TransportSettings{Mode: External}, ErrListenerChange},
		{TransportSettings{Mode: Auto, Hosts: []string{"localhost"}}, ErrTransportHosts},
		{TransportSettings{Mode: Auto, Hosts: []string{"127.0.0.1", "unauthorized.example.test"}}, ErrTransportHosts},
		{custom, ErrCertificatePair},
	} {
		if err := m.PrepareTransport(origin, "owner", tc.settings, nil, nil); !errors.Is(err, tc.want) {
			t.Fatalf("prepare %v = %v, want %v", tc.settings, err, tc.want)
		}
	}
	report := m.InspectTransport(origin, TransportSettings{Mode: Disabled, PublicBaseURL: "http://localhost"}, nil, nil, true)
	for _, row := range report.Requirements {
		if row.Status == "Blocking" && row.Code != "runtime_listener" {
			t.Fatalf("listener limitation reported as another failure: %+v", row)
		}
	}
	if !errors.Is(report, ErrListenerChange) {
		t.Fatal("missing listener capability diagnostic")
	}
	report = m.InspectTransport(origin, custom, bundle[:i], bundle[i:], false)
	if !errors.Is(report, ErrKeyUploadHTTPS) {
		t.Fatal("plain listener accepted a PEM upload")
	}
	for _, row := range report.Requirements {
		if row.Code == "custom_pair" {
			t.Fatal("inspected PEM over HTTP")
		}
	}
	report = m.InspectTransport(origin, custom, bundle[:i], bundle[i:], true)
	if report.failure() != nil {
		t.Fatal("valid custom pair failed inspection", report)
	}
	trustVerified := false
	for _, row := range report.Requirements {
		if row.Code == "certificate_trust" && row.Status == "Passed" {
			trustVerified = true
		}
	}
	if !trustVerified {
		t.Fatal("missing certificate trust verification")
	}
	if err := m.PrepareTransport(origin, "owner", custom, bundle[:i], bundle[i:]); err != nil {
		t.Fatal(err)
	}
	candidate := waitActivation(t, m, prepared, false)
	if candidate.Previous != original || candidate.Endpoint != url || candidate.CandidateTransport.Mode != Manual {
		t.Fatal("prepared transport did not retain its endpoint and recovery identity")
	}
	wrongOrigin := ActivationRequest(t.Context(), "localhost")
	if err := m.ActivateFrom(wrongOrigin, candidate.ID, "owner"); !errors.Is(err, ErrActivationConflict) {
		t.Fatal("a different origin activated the transaction", err)
	}
	if err := m.ActivateFrom(origin, candidate.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	waitActivation(t, m, awaiting, false)
	path := url + "/confirm?id=" + candidate.ID
	if r, _ := activationRequest(t, stale, "POST", path); r.StatusCode != 409 {
		t.Fatal("old HTTP/2 connection confirmed the candidate")
	}
	if _, fingerprint := activationRequest(t, customClient, "GET", url); fingerprint != candidate.Candidate {
		t.Fatal("listener did not serve the custom candidate")
	}
	if r, body := activationRequest(t, customClient, "POST", path); r.StatusCode != 204 {
		t.Fatalf("custom confirmation = %d %s", r.StatusCode, body)
	}
	m.Close()
	m = open()
	if status := m.Status(time.Now()); status.Mode != Manual || !status.RuntimeSettings ||
		status.AutoRenew || status.Certificate.Fingerprint != candidate.Candidate {
		t.Fatalf("confirmed Custom TLS did not survive restart: %+v", status)
	}
	url = serveActivation(t, m)
	origin = ActivationRequest(t.Context(), strings.TrimPrefix(url, "https://"))
	if err := m.PrepareTransport(origin, "owner", custom, nil, nil); err != nil {
		t.Fatal("reuse confirmed custom certificate", err)
	}
	retained := waitActivation(t, m, prepared, false)
	if retained.Candidate != candidate.Candidate {
		t.Fatal("previously confirmed custom certificate changed")
	}
	if err := m.Rollback(retained.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	if err := m.PrepareTransport(origin, "owner", TransportSettings{Mode: Auto, Hosts: hosts}, nil, nil); err != nil {
		t.Fatal(err)
	}
	back := waitActivation(t, m, prepared, false)
	if err := m.ActivateFrom(origin, back.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	waitActivation(t, m, awaiting, false)
	managedClient := activationClient(t, managedCA, false)
	if _, fingerprint := activationRequest(t, managedClient, "GET", url); fingerprint != back.Candidate {
		t.Fatal("listener did not return to the original managed CA")
	}
	m.Close()
	m = open()
	if status := m.Status(time.Now()); status.Mode != Manual || status.Certificate.Fingerprint != candidate.Candidate {
		t.Fatal("unconfirmed transport mode survived restart")
	}
	url = serveActivation(t, m)
	origin = ActivationRequest(t.Context(), strings.TrimPrefix(url, "https://"))
	if err := m.PrepareTransport(origin, "owner", TransportSettings{Mode: Auto, Hosts: hosts}, nil, nil); err != nil {
		t.Fatal(err)
	}
	back = waitActivation(t, m, prepared, false)
	if err := m.ActivateFrom(origin, back.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	waitActivation(t, m, awaiting, false)
	if r, body := activationRequest(t, managedClient, "POST", url+"/confirm?id="+back.ID); r.StatusCode != 204 {
		t.Fatalf("managed confirmation = %d %s", r.StatusCode, body)
	}
	m.Close()
	m = open()
	if status := m.Status(time.Now()); status.Mode != Auto || status.AutoRenew ||
		len(status.Hosts) != 2 || status.Certificate.Fingerprint != back.Candidate ||
		!bytes.Equal(m.PublicCA(), managedCA) {
		t.Fatal("managed SANs and renewal policy did not survive restart under the original CA")
	}
	url = serveActivation(t, m)
	origin = ActivationRequest(t.Context(), strings.TrimPrefix(url, "https://"))
	reset := TransportSettings{Mode: Auto, Hosts: hosts, UseBootstrapRenewal: true}
	if err := m.PrepareTransport(origin, "owner", reset, nil, nil); err != nil {
		t.Fatal(err)
	}
	trial := waitActivation(t, m, prepared, false)
	if !trial.CandidateTransport.AutoRenew {
		t.Fatal("reset did not inherit bootstrap renewal")
	}
	if err := m.ActivateFrom(origin, trial.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	waitActivation(t, m, awaiting, false)
	if r, body := activationRequest(t, managedClient, "POST", url+"/confirm?id="+trial.ID); r.StatusCode != 204 {
		t.Fatalf("bootstrap renewal confirmation = %d %s", r.StatusCode, body)
	}
	m.Close()
	options.AutoRenew = false
	m = open()
	if state := m.Status(time.Now()); state.AutoRenew || !state.UsesBootstrapRenewal || state.Certificate.Fingerprint != trial.Candidate {
		t.Fatal("reset did not follow the new deployment renewal policy across restart")
	}
	m.Close()
	deployment := options
	deployment.ApplicationManaged = false
	if unexpected, _, err := Open(deployment, time.Now()); err == nil {
		unexpected.Close()
		t.Fatal("Core silently ignored confirmed runtime settings when delegation was withdrawn")
	}
}

func TestActivationRestartRestoresUnconfirmedIdentity(t *testing.T) {
	for _, mode := range []string{Auto, External, Disabled} {
		t.Run(mode, func(t *testing.T) {
			verifyActivationRestart(t, mode)
		})
	}
}

func verifyActivationRestart(t *testing.T, interveningMode string) {
	t.Helper()
	options := activationOptions(t)
	m, _, err := Open(options, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	serveActivation(t, m)
	if err := m.Prepare("owner", nil, nil); err != nil {
		t.Fatal(err)
	}
	tx := waitActivation(t, m, prepared, false)
	if err := m.Activate(tx.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	m.Close()
	if interveningMode != Auto {
		inactive := options
		inactive.Mode = interveningMode
		httpMode, _, err := Open(inactive, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if state := httpMode.Status(time.Now()); state.HTTPS || state.Certificate != nil {
			t.Error("HTTP mode unexpectedly enabled an unconfirmed certificate")
		}
		httpMode.Close()
	}
	restarted, _, err := Open(options, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(restarted.Close)
	url := serveActivation(t, restarted)
	state := waitActivation(t, restarted, rolledBack, true)
	if state.ID != tx.ID || !strings.Contains(state.Reason, "restarted") {
		t.Fatal("startup did not reconcile the pending transaction")
	}
	if _, fingerprint := activationRequest(t, activationClient(t, restarted.PublicCA(), true), "GET", url); fingerprint != tx.Previous {
		t.Fatal("startup served the unconfirmed candidate")
	}
}

func TestActivationConfirmationAndRollbackRace(t *testing.T) {
	options := activationOptions(t)
	m, _, err := Open(options, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	url := serveActivation(t, m)
	if err := m.Prepare("owner", nil, nil); err != nil {
		t.Fatal(err)
	}
	tx := waitActivation(t, m, prepared, false)
	if err := m.Activate(tx.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	waitActivation(t, m, awaiting, false)
	connection := &certificateConn{}
	connection.selected.Store(m.current.Load())
	ctx := context.WithValue(context.Background(), certificateConnKey{}, connection)
	if err := m.Confirm(ctx, tx.ID, "owner", true); !errors.Is(err, ErrFreshConnection) {
		t.Fatal("resumed TLS could confirm")
	}
	if err := m.Confirm(ctx, tx.ID, "another administrator", false); !errors.Is(err, ErrActivationConflict) {
		t.Fatal("another administrator could confirm the transaction")
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() { <-start; results <- m.Rollback(tx.ID, "recovery administrator") }()
	go func() { <-start; results <- m.Confirm(ctx, tx.ID, "owner", false) }()
	close(start)
	first, second := <-results, <-results
	if first != nil || !errors.Is(second, ErrActivationConflict) {
		// Either goroutine may publish its result first after releasing the manager lock.
		if second != nil || !errors.Is(first, ErrActivationConflict) {
			t.Fatalf("expected one committed decision, got %v and %v", first, second)
		}
	}
	view := m.ActivationView(context.Background(), "owner", false)
	_, fingerprint := activationRequest(t, activationClient(t, m.PublicCA(), true), "GET", url)
	if view.Transaction.State == confirmed && fingerprint != tx.Candidate || view.Transaction.State == rolledBack && fingerprint != tx.Previous {
		t.Fatal("journal decision and served fingerprint disagree")
	}
	if err := m.Activate(tx.ID, "owner"); !errors.Is(err, ErrActivationConflict) {
		t.Fatal("terminal transaction was reactivated")
	}
}

func TestRejectedHTTPProbeRestoresConfirmedTLS(t *testing.T) {
	opts := activationOptions(t)
	opts.ApplicationManaged = true
	m, _, err := Open(opts, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	config := &tls.Config{GetCertificate: m.GetCertificate, MinVersion: tls.VersionTLS12, SessionTicketsDisabled: true}
	srv := &http.Server{ConnContext: TLSConnectionContext, Handler: m.TransportHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			w.WriteHeader(503)
		}
	}))}
	tracked := m.TransportListener(m.ActivationListener(listener, nil), config)
	go srv.Serve(tracked)
	defer srv.Close()
	origin := ActivationRequest(t.Context(), listener.Addr().String())
	https := "https://" + listener.Addr().String()
	before := m.Status(time.Now()).Certificate.Fingerprint
	settings := TransportSettings{Mode: Disabled, PublicBaseURL: "http://" + listener.Addr().String()}
	if err = m.PrepareTransport(origin, "operator", settings, nil, nil); err != nil {
		t.Fatal(err)
	}
	tx := m.ActivationView(origin, "operator", false).Transaction
	if err = m.ActivateFrom(origin, tx.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	waitActivation(t, m, rolledBack, true)
	if state := m.Status(time.Now()); !state.HTTPS || state.Certificate.Fingerprint != before {
		t.Fatal("failed probe changed confirmed TLS")
	}
	response, _ := activationRequest(t, activationClient(t, m.PublicCA(), true), "GET", https)
	if response.StatusCode != 200 {
		t.Fatal("confirmed listener not available")
	}
}
