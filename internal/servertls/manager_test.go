package servertls

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func managedOptions(t *testing.T) Options {
	t.Helper()
	return Options{Mode: Auto, Directory: filepath.Join(t.TempDir(), "tls"), AutoRenew: true,
		Hosts: []string{"localhost", "127.0.0.1", "::1", "alauda.test"}}
}
func openForTest(t *testing.T, options Options, now time.Time) (*Manager, string) {
	t.Helper()
	m, event, err := Open(options, now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	return m, event
}

func TestCertificateStateSurvivesHTTPModes(t *testing.T) {
	options := managedOptions(t)
	now := time.Now()
	m, _ := openForTest(t, options, now)
	original := m.Status(now)
	m.Close()
	for _, mode := range []string{External, Disabled} {
		off := options
		off.Mode = mode
		off.CertFile = filepath.Join(t.TempDir(), "missing.crt")
		unused := off
		unused.Directory = filepath.Join(t.TempDir(), "unused")
		for _, configuration := range []Options{off, unused} {
			inactive, event := openForTest(t, configuration, now)
			state := inactive.Status(now)
			if state.HTTPS || state.CanRenew || state.AutoRenew || state.Certificate != nil || state.Authority != nil || event != "" {
				t.Fatalf("%s opened certificate state", mode)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
			inactive.Run(ctx, func(error) { t.Error("inactive renewal performed") })
			cancel()
			if _, err := os.Stat(unused.Directory); !os.IsNotExist(err) {
				t.Fatal("inactive mode created certificate storage", err)
			}
		}
	}
	back, _ := openForTest(t, options, now.Add(time.Minute))
	state := back.Status(now)
	if state.Authority.Fingerprint != original.Authority.Fingerprint || state.Certificate.Fingerprint != original.Certificate.Fingerprint {
		t.Fatal("returning to managed TLS replaced prior identity")
	}
}

func TestTLSIdentityPersistsAndRenews(t *testing.T) {
	options := managedOptions(t)
	now := time.Now().UTC()
	m, event := openForTest(t, options, now)
	if event != "initialized" {
		t.Fatal(event)
	}
	root := m.PublicCA()
	original := m.Status(now)
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(root) {
		t.Fatal("cannot read public server CA")
	}
	for _, host := range options.Hosts {
		leaf := m.current.Load().Leaf
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, DNSName: host, CurrentTime: now}); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.current.Load().Leaf.VerifyHostname("other.test"); err == nil {
		t.Fatal("unconfigured name accepted")
	}
	m.Close()
	m, event = openForTest(t, options, now.Add(time.Hour))
	if event != "" || m.Status(now).Certificate.Fingerprint != original.Certificate.Fingerprint ||
		!bytes.Equal(m.PublicCA(), root) {
		t.Fatal("restart changed valid certificate material")
	}
	m.Close()
	later := now.Add(61 * 24 * time.Hour)
	m, event = openForTest(t, options, later)
	renewed := m.Status(later)
	if event != "renewed" || renewed.Certificate.Fingerprint == original.Certificate.Fingerprint ||
		renewed.Certificate.ExpiresAt <= original.Certificate.ExpiresAt || !bytes.Equal(m.PublicCA(), root) {
		t.Fatal("expected leaf renewal with the same CA")
	}
	m.Close()
	options.Hosts = []string{"new.alauda.test"}
	m, event = openForTest(t, options, later)
	if event != "hosts_changed" || !bytes.Equal(m.PublicCA(), root) ||
		m.current.Load().Leaf.VerifyHostname("new.alauda.test") != nil ||
		m.current.Load().Leaf.VerifyHostname("localhost") == nil {
		t.Fatal("authorized SAN change did not replace the leaf within the same trust")
	}
}

func TestTLSHotReplacement(t *testing.T) {
	now := time.Now().UTC()
	m, _ := openForTest(t, managedOptions(t), now)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), TLSConfig: &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: m.GetCertificate, SessionTicketsDisabled: true}}
	done := make(chan error, 1)
	go func() { done <- server.ServeTLS(listener, "", "") }()
	defer func() { server.Close(); <-done }()
	url := "https://" + listener.Addr().String()
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(m.PublicCA())
	transport := &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second}
	connect := func() string {
		t.Helper()
		res, err := client.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.TLS.PeerCertificates[0].SerialNumber.String()
	}
	first := connect()
	if err := m.Renew(now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if connect() == first {
		t.Fatal("new TLS connection reused the preceding certificate")
	}
	untrusted := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: x509.NewCertPool(), MinVersion: tls.VersionTLS12}}, Timeout: 5 * time.Second}
	if res, err := untrusted.Get(url); err == nil {
		res.Body.Close()
		t.Fatal("untrusted managed CA was accepted")
	}
}

func TestTLSMissingOrInvalidMaterialCannotReplaceCA(t *testing.T) {
	for _, condition := range []string{"missing key", "missing directory", "invalid bundle", "wrong key", "expired CA", "expired leaf"} {
		t.Run(condition, func(t *testing.T) {
			options := managedOptions(t)
			now := time.Now().UTC()
			m, _ := openForTest(t, options, now)
			initial := m.PublicCA()
			m.Close()
			switch condition {
			case "missing key":
				if err := os.Remove(filepath.Join(options.Directory, "ca.key")); err != nil {
					t.Fatal(err)
				}
			case "missing directory":
				if err := os.Rename(options.Directory, options.Directory+"-recovery"); err != nil {
					t.Fatal(err)
				}
			case "invalid bundle":
				if err := os.WriteFile(filepath.Join(options.Directory, serverBundle), []byte("not a certificate"), 0600); err != nil {
					t.Fatal(err)
				}
			case "wrong key":
				other, err := createAuthority(now)
				if err != nil {
					t.Fatal(err)
				}
				key, err := encodeKey(other.key)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(options.Directory, "ca.key"), key, 0600); err != nil {
					t.Fatal(err)
				}
			case "expired CA":
				now = now.AddDate(11, 0, 0)
			case "expired leaf":
				now = now.AddDate(0, 4, 0)
				options.AutoRenew = false
			}
			if opened, _, err := Open(options, now); err == nil {
				opened.Close()
				t.Fatal("invalid certificate state started")
			}
			target := options.Directory
			if condition == "missing directory" {
				target += "-recovery"
			}
			current, err := os.ReadFile(filepath.Join(target, "ca.crt"))
			if err != nil || !bytes.Equal(initial, current) {
				t.Fatal("CA changed during failed startup")
			}
		})
	}
}

func TestConcurrentTLSInitializationAndReplacementFailure(t *testing.T) {
	options := managedOptions(t)
	now := time.Now().UTC()
	var wg sync.WaitGroup
	started := make(chan *Manager, 8)
	for range 8 {
		wg.Go(func() {
			m, _, err := Open(options, now)
			if err == nil {
				started <- m
			}
		})
	}
	wg.Wait()
	close(started)
	if len(started) != 1 {
		t.Fatalf("expected one lock holder, got %d", len(started))
	}
	m := <-started
	defer m.Close()
	first := m.Status(now).Certificate.Fingerprint
	path := filepath.Join(options.Directory, serverBundle)
	if err := os.Rename(path, path+".backup"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.Renew(now.Add(time.Second)); err == nil || m.Status(now).Certificate.Fingerprint != first {
		t.Fatal("failed replacement changed the active identity")
	}
	if !strings.Contains(m.Status(now).RenewalError, "failed") {
		t.Fatal("missing sanitized renewal diagnostic")
	}
}

func TestSANValidation(t *testing.T) {
	for _, host := range []string{"*.test", "https://alauda", "127.0.0.1:9700", "::", "fe80::1%eth0", "[::1]", "bad name"} {
		if _, err := NormalizeHosts([]string{host}); err == nil {
			t.Fatalf("accepted %q", host)
		}
	}
	if _, err := NormalizeHosts([]string{net.IPv6loopback.String(), "local.test"}); err != nil {
		t.Fatal(err)
	}
}
