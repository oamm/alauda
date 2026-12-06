package health

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/secrets"
	"github.com/jackc/pgx/v5/pgproto3"
)

func TestFixedPostgresOperationOverTLS(t *testing.T) {
	cert := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer cert.Close()
	addr := evidenceListener(t, nil, func(raw net.Conn) {
		backend := pgproto3.NewBackend(raw, raw)
		m, err := backend.ReceiveStartupMessage()
		if err != nil {
			return
		}
		if _, ok := m.(*pgproto3.SSLRequest); !ok {
			t.Error("expected PostgreSQL TLS negotiation")
			return
		}
		raw.Write([]byte("S"))
		stream := tls.Server(raw, &tls.Config{Certificates: cert.TLS.Certificates, MinVersion: tls.VersionTLS12})
		defer stream.Close()
		backend = pgproto3.NewBackend(stream, stream)
		m, err = backend.ReceiveStartupMessage()
		if err != nil {
			return
		}
		start, ok := m.(*pgproto3.StartupMessage)
		if !ok || start.Parameters["user"] != "monitor" || start.Parameters["database"] != "readiness" {
			t.Error("unexpected startup")
			return
		}
		backend.Send(&pgproto3.AuthenticationCleartextPassword{})
		backend.SetAuthType(pgproto3.AuthTypeCleartextPassword)
		backend.Flush()
		msg, err := backend.Receive()
		if err != nil {
			return
		}
		password, ok := msg.(*pgproto3.PasswordMessage)
		if !ok || password.Password != "fixture-only" {
			t.Error("unexpected service authentication")
			return
		}
		backend.Send(&pgproto3.AuthenticationOk{})
		backend.Send(&pgproto3.BackendKeyData{ProcessID: 1, SecretKey: []byte{0, 0, 0, 1}})
		backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		backend.Flush()
		msg, err = backend.Receive()
		if err != nil {
			return
		}
		query, ok := msg.(*pgproto3.Query)
		if !ok || query.String != "SELECT 1" {
			t.Error("unexpected query")
			return
		}
		backend.Send(&pgproto3.RowDescription{Fields: []pgproto3.FieldDescription{{Name: []byte("?column?"), DataTypeOID: 23, DataTypeSize: 4}}})
		backend.Send(&pgproto3.DataRow{Values: [][]byte{[]byte("1")}})
		backend.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")})
		backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		backend.Flush()
		backend.Receive()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	raw, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	if err = postgresTLSRequest(raw); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert.Certificate())
	c := tls.Client(raw, &tls.Config{ServerName: "127.0.0.1", RootCAs: roots})
	if err = c.HandshakeContext(ctx); err != nil {
		t.Fatal(err)
	}
	x := execution{ip: netip.MustParseAddr("127.0.0.1"), Target: Target{Port: int32(raw.RemoteAddr().(*net.TCPAddr).Port)}}
	authenticated := false
	err = runCredentialOperation(ctx, x, c, secrets.Destination{Protocol: "postgres", Database: "readiness"}, []byte("monitor"), []byte("fixture-only"), func() { authenticated = true })
	if err != nil || !authenticated {
		t.Fatalf("operation: %v", err)
	}
}
func TestFixedHTTPSOperationsAndRedirects(t *testing.T) {
	var redirected atomic.Int32
	next := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { redirected.Add(1) }))
	defer next.Close()
	for _, op := range []string{"HttpsBasic", "HttpsBearer", "HttpsApiKey"} {
		t.Run(op, func(t *testing.T) {
			for _, code := range []int{200, 302, 401, 403, 503} {
				srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != "GET" || r.URL.Path != "/healthz" {
						t.Error("unexpected operation")
					}
					switch op {
					case "HttpsBearer":
						if r.Header.Get("Authorization") != "Bearer fixture-only" {
							t.Error("missing bearer")
						}
					case "HttpsBasic":
						u, p, ok := r.BasicAuth()
						if !ok || u != "monitor" || p != "fixture-only" {
							t.Error("missing basic credentials")
						}
					case "HttpsApiKey":
						if r.Header.Get("X-API-Key") != "fixture-only" {
							t.Error("missing key")
						}
					}
					w.Header().Set("Location", next.URL)
					w.WriteHeader(code)
					io.WriteString(w, "fixture-response-canary")
				}))
				roots := x509.NewCertPool()
				roots.AddCert(srv.Certificate())
				conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{RootCAs: roots, ServerName: "127.0.0.1"})
				if err != nil {
					t.Fatal(err)
				}
				diag := newDiagnostic(&v1.HealthResult{})
				x := execution{diag: diag, Target: Target{Check: &v1.HealthCheck{}}}
				err = runCredentialOperation(context.Background(), x, conn, secrets.Destination{Protocol: "https", Host: "127.0.0.1", Port: srv.Listener.Addr().(*net.TCPAddr).Port, Path: "/healthz", Operation: op}, []byte("monitor"), []byte("fixture-only"), func() {})
				conn.Close()
				srv.Close()
				if code == 200 && err != nil || code != 200 && err == nil || code == 401 && !errors.Is(err, secrets.Code("CredentialRejected")) || code == 503 && diag.operationalState != "Unhealthy" {
					t.Fatalf("status %d: %v", code, err)
				}
				if err != nil && strings.Contains(err.Error(), "fixture") {
					t.Fatal("unsafe diagnostic")
				}
			}
		})
	}
	if redirected.Load() != 0 {
		t.Fatal("authenticated redirect followed")
	}
}
