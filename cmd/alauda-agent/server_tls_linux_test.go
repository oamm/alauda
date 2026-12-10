//go:build linux

package main

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/servertls"
)

func TestAgentChannelTrustsProvisionedManagedServerCA(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "core-tls")
	manager, _, err := servertls.Open(servertls.Options{Mode: servertls.Auto, Directory: dir, Hosts: []string{"127.0.0.1"}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	pair, err := manager.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	var seen atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer fixture-enrollment" {
			seen.Add(1)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{*pair}, ClientAuth: tls.RequestClientCert}
	server.StartTLS()
	defer server.Close()
	path := filepath.Join(t.TempDir(), "provisioned-ca.crt")
	if err := os.WriteFile(path, manager.PublicCA(), 0600); err != nil {
		t.Fatal(err)
	}

	base := localIdentity{Identity: agentwire.Identity{Core: server.URL}}
	untrusted, err := base.channel()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := untrusted.send(context.Background(), "enroll", "fixture-enrollment", nil, nil); err == nil || controlReason(err) != agentwire.CoreTLSValidationFailed || seen.Load() != 0 {
		t.Fatal("unprovisioned client CA sent a credential")
	}
	base.ServerCA = path
	trusted, err := base.channel()
	if err != nil {
		t.Fatal(err)
	}
	if code, err := trusted.send(context.Background(), "enroll", "fixture-enrollment", nil, nil); code != 204 || err != nil || seen.Load() != 1 {
		t.Fatalf("verified agent channel failed: HTTP %d, %v", code, err)
	}
	base.Core = strings.Replace(server.URL, "127.0.0.1", "localhost", 1)
	wrongName, err := base.channel()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrongName.send(context.Background(), "enroll", "fixture-enrollment", nil, nil); err == nil || controlReason(err) != agentwire.CoreTLSValidationFailed || seen.Load() != 1 {
		t.Fatal("trusted CA skipped the server name check")
	}
}
