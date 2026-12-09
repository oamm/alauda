package health

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/secrets"
	"github.com/jackc/pgx/v5/pgproto3"
)

func TestMonitoringTLSModesVerifyOnlyWhatTheyPromise(t *testing.T) {
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	var commands atomic.Int32
	addr := evidenceListener(t, &tls.Config{Certificates: fixture.TLS.Certificates}, func(c net.Conn) {
		var request [14]byte
		if _, err := io.ReadFull(c, request[:]); err == nil {
			commands.Add(1)
			_, _ = io.WriteString(c, "+PONG\r\n")
		}
	})
	_, port, _ := net.SplitHostPort(addr)
	executor := fixturePolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.1/32"}, MonitoringRoots: roots})
	executor.resolver = &staticResolver{addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
	for _, tc := range []struct {
		mode string
		want string
	}{
		{TLSVerifyFull, "Failed"},
		{TLSVerifyCA, "Passed"},
		{TLSRequired, "Passed"},
	} {
		d := executeEvidence(t, executor, "wrong-name.example:"+port, "redis", ProtocolObjective, map[string]string{TLSModeKey: tc.mode})
		if d.Evidence.Outcome != tc.want || d.Evidence.TLSMode != tc.mode || d.Evidence.Reachability != "Reachable" {
			t.Fatalf("unexpected result for %s: %+v", tc.mode, d.Evidence)
		}
	}
	if commands.Load() != 2 {
		t.Fatal("a hostname verification error must stop before PING")
	}
}

func TestPostgresCredentiallessTransportDoesNotFallBack(t *testing.T) {
	var attempts atomic.Int32
	addr := evidenceListener(t, nil, func(c net.Conn) {
		attempts.Add(1)
		server := pgproto3.NewBackend(c, c)
		server.SetMaxBodyLen(4096)
		msg, err := server.ReceiveStartupMessage()
		if err != nil {
			t.Error("invalid fixture PostgreSQL negotiation")
			return
		}
		switch m := msg.(type) {
		case *pgproto3.SSLRequest:
			_, _ = c.Write([]byte{'N'})
		case *pgproto3.StartupMessage:
			if m.Parameters["user"] != "alauda_health_probe" {
				t.Error("unexpected PostgreSQL username")
			}
			server.Send(&pgproto3.AuthenticationCleartextPassword{})
			_ = server.Flush()
		default:
			t.Error("unexpected startup message")
		}
	})
	e := NewExecutor(nil)
	clear := executeEvidence(t, e, addr, "postgres", ProtocolObjective, map[string]string{TLSModeKey: TLSDisabled})
	if clear.Evidence.Outcome != "Passed" || !clear.Evidence.AuthenticationRequired || clear.Evidence.Operational != "Unknown" {
		t.Fatal(clear.Evidence)
	}
	required := executeEvidence(t, e, addr, "postgres", SecureObjective, map[string]string{TLSModeKey: TLSRequired})
	if required.ReasonCode != "TlsNotSupported" || required.Evidence.Reachability != "Reachable" ||
		required.Evidence.Outcome != "Failed" || required.Evidence.Operational != "Unknown" || attempts.Load() != 2 {
		t.Fatalf("unexpected fallback or TLS diagnostic: %+v", required.Evidence)
	}
}

func TestMonitoringTransportDeniedBeforeDial(t *testing.T) {
	e := fixturePolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.1/32"}, MinimumTLSMode: TLSVerifyFull})
	e.dialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("policy-denied check reached the dialer")
		return nil, nil
	}
	for _, mode := range []string{TLSDisabled, TLSRequired, TLSVerifyCA} {
		d := executeEvidence(t, e, "127.0.0.1:6379", "redis", ProtocolObjective, map[string]string{TLSModeKey: mode})
		if d.Policy == nil || d.Policy.ReasonCode != "TransportPolicyDenied" || d.Evidence.Outcome != "Blocked" ||
			d.Stages[stageTCP].Status != "NotExecuted" {
			t.Fatalf("unexpected diagnostic: %+v", d)
		}
	}
}

func TestExpiredCertificateStopsProtocolChecks(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: now.Add(-2 * time.Hour), NotAfter: now.Add(-time.Hour),
		IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	addr := evidenceListener(t, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, func(c net.Conn) {
		if _, err := c.Read(make([]byte, 14)); err == nil {
			t.Error("protocol request followed an expired certificate")
		}
	})
	e := fixturePolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.1/32"}, MonitoringRoots: roots})
	d := executeEvidence(t, e, addr, "redis", ProtocolObjective, map[string]string{TLSModeKey: TLSVerifyCA})
	if d.ReasonCode != "CertificateExpired" || d.Evidence.Outcome != "Failed" ||
		d.Stages[stageProtocol].Status != "NotExecuted" || d.Evidence.Reachability != "Reachable" {
		t.Fatalf("incorrect expired certificate diagnostics: %+v", d)
	}
}

func TestCleartextCredentialGrantRequiresExactReferenceRevision(t *testing.T) {
	grant := CleartextCredentialGrant{"test", "svc", "192.168.7.3", 5432, "postgres", "db-reference", 5}
	r := &CredentialRuntime{cleartextGrants: []CleartextCredentialGrant{grant}}
	check := &v1.HealthCheck{Type: ParseProviderType("postgres"), Metadata: map[string]string{
		TLSModeKey: TLSDisabled, ObjectiveKey: OperationalObjective, "authenticationMode": "ExternalSecretProvider",
	}}
	target := Target{Check: check, Address: grant.Host, Port: grant.Port, EnvironmentID: grant.EnvironmentID, ServiceID: grant.ServiceID}
	reference := secrets.Reference{ID: grant.ReferenceID, Revision: 5, Destination: secrets.Destination{
		Environment: grant.EnvironmentID, Service: grant.ServiceID, Host: grant.Host, Port: int(grant.Port),
		Source: "Core", Protocol: "postgres", Operation: "PostgresSelectOne", Database: "postgres",
	}}
	if !grant.Valid() {
		t.Fatal("fixture grant invalid")
	}
	if _, err := r.CredentialDestination(target, reference); err != nil {
		t.Fatal(err)
	}
	reference.Revision++
	if _, err := r.CredentialDestination(target, reference); err != secrets.Code("InsecureTransportDenied") {
		t.Fatal("an edited reference must not retain its cleartext grant")
	}
	reference.Revision--
	check.Metadata[TLSModeKey] = TLSRequired
	if _, err := r.CredentialDestination(target, reference); err != secrets.Code("InsecureTransportDenied") {
		t.Fatal("the cleartext grant must not authorize TLS without identity verification")
	}
}

func TestLiveMonitoringTransports(t *testing.T) {
	ca := os.Getenv("ALAUDA_TEST_TRANSPORT_CA")
	if ca == "" {
		t.Skip("isolated transport fixture not configured")
	}
	pem, err := os.ReadFile(ca)
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		t.Fatal("invalid fixture CA")
	}
	for _, tc := range []struct{ provider, endpoint, mode string }{
		{"postgres", "ALAUDA_TEST_MONITOR_POSTGRES_CLEAR", TLSDisabled},
		{"postgres", "ALAUDA_TEST_MONITOR_POSTGRES_TLS", TLSVerifyFull},
		{"redis", "ALAUDA_TEST_MONITOR_REDIS_CLEAR", TLSDisabled},
		{"redis", "ALAUDA_TEST_MONITOR_REDIS_TLS", TLSVerifyFull},
	} {
		t.Run(tc.provider+"/"+tc.mode, func(t *testing.T) {
			addr := os.Getenv(tc.endpoint)
			if addr == "" {
				t.Skip("isolated listener not configured")
			}
			e := fixturePolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.1/32"}, MonitoringRoots: roots})
			d := executeEvidence(t, e, addr, tc.provider, ProtocolObjective, map[string]string{TLSModeKey: tc.mode})
			if d.Evidence.Outcome != "Passed" || d.Evidence.Protocol != "Detected" || d.Evidence.TLSMode != tc.mode {
				t.Fatalf("expected protocol evidence: %+v, %s", d.Evidence, d.Message)
			}
		})
	}
}
