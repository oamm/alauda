package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/company/service-registry/internal/storage"
	"github.com/company/service-registry/internal/testutil"
)

func TestIngressRequiresTrustProtectedSettingsAndBoundRedirect(t *testing.T) {
	status := 401
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/settings" {
			w.WriteHeader(status)
		}
	}))
	defer server.Close()
	roots := x509.NewCertPool()
	roots.AddCert(server.Certificate())
	secure := &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	if ingress(t.Context(), server.URL, "", 1, &tls.Config{MinVersion: tls.VersionTLS12}, io.Discard) == nil {
		t.Fatal("accepted untrusted certificate")
	}
	target := server.URL + "/healthz"
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target, 308) }))
	defer plain.Close()
	if err := ingress(t.Context(), server.URL, plain.URL, 1, secure, io.Discard); err != nil {
		t.Fatal(err)
	}
	target = "https://elsewhere.invalid/healthz"
	if ingress(t.Context(), server.URL, plain.URL, 1, secure, io.Discard) == nil {
		t.Fatal("accepted wrong redirect")
	}
	status = 200
	if ingress(t.Context(), server.URL, "", 1, secure, io.Discard) == nil {
		t.Fatal("accepted anonymous settings")
	}
}

func TestEgressUsesOneControlledListener(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := egress(ctx, listener.Addr().String(), "connect", io.Discard); err != nil {
		t.Fatal(err)
	}
	if egress(ctx, listener.Addr().String(), "timeout", io.Discard) == nil {
		t.Fatal("reported a reachable port as filtered")
	}
	if egress(ctx, "169.254.169.254:80", "connect", io.Discard) == nil {
		t.Fatal("accepted protected target")
	}
}

func TestRestoreSQLiteChecksRepresentativeDataWithoutChangingBackup(t *testing.T) {
	path := testutil.DatabasePath(t)
	db, err := storage.NewDatabase(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.RunMigrations(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO environments(id,key,name,created_at,updated_at) VALUES('env','staging','staging','2026','2026')",
		"INSERT INTO services(id,name,display_name,created_at,updated_at) VALUES('svc','synthetic','Synthetic','2026','2026')",
		"INSERT INTO service_deployments(id,environment_id,service_id,created_at,updated_at) VALUES('dep','env','svc','2026','2026')",
	} {
		if _, err = db.Exec(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	backup := path + ".snapshot"
	if _, err = db.Exec(t.Context(), "VACUUM INTO ?", backup); err != nil {
		t.Fatal(err)
	}
	file, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(file)
	digest := hex.EncodeToString(sum[:])
	var output bytes.Buffer
	if err = restoreSQLite(t.Context(), backup, digest, "synthetic", "staging", &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "synthetic") || !strings.Contains(output.String(), "integrity") {
		t.Fatal("unexpected restore output")
	}
	if restoreSQLite(t.Context(), backup, digest, "missing", "staging", io.Discard) == nil || restoreSQLite(t.Context(), backup, strings.Repeat("0", 64), "synthetic", "staging", io.Discard) == nil {
		t.Fatal("unexpected recovery success")
	}
	// A completed migration journal alone cannot prove the schema was restored.
	if _, err = db.Exec(t.Context(), "DROP INDEX idx_service_deployments_environment"); err != nil {
		t.Fatal(err)
	}
	incomplete := path + ".incomplete"
	if _, err = db.Exec(t.Context(), "VACUUM INTO ?", incomplete); err != nil {
		t.Fatal(err)
	}
	damaged, err := os.ReadFile(incomplete)
	if err != nil {
		t.Fatal(err)
	}
	badSum := sha256.Sum256(damaged)
	if err = restoreSQLite(t.Context(), incomplete, hex.EncodeToString(badSum[:]), "synthetic", "staging", io.Discard); err == nil || !strings.Contains(err.Error(), "schema") {
		t.Fatal("partial schema was accepted", err)
	}
	unchanged, err := os.ReadFile(backup)
	if err != nil || !bytes.Equal(file, unchanged) {
		t.Fatal("source backup changed")
	}
}
