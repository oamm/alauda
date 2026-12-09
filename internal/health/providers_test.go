package health

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"

	"github.com/jackc/pgx/v5/pgproto3"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestProviderCatalogueAndConfiguration(t *testing.T) {
	seen := map[string]bool{}
	for _, item := range Definitions() {
		typ := ParseProviderType(item.ID)
		if typ == v1.HealthCheckType_HEALTH_CHECK_TYPE_UNSPECIFIED || seen[item.ID] {
			t.Fatalf("invalid provider definition %+v", item)
		}
		seen[item.ID] = true
		if _, ok := providerFor(typ); !ok {
			t.Fatalf("no executor for %s", item.ID)
		}
		if err := ValidateConfiguration(typ, map[string]string{"password": "secret"}); err == nil {
			t.Fatalf("%s accepted a credential property", item.ID)
		}
	}
	if err := ValidateConfiguration(ParseProviderType("tcp"), map[string]string{"path": "/ready"}); err == nil {
		t.Fatal("TCP accepted an HTTP property")
	}
	if err := ValidateConfiguration(ParseProviderType("https"), map[string]string{"path": "/ready?token=secret"}); err == nil {
		t.Fatal("HTTPS accepted a query")
	}
	if err := ValidateAnnotations("server=db;password=secret", nil); err == nil {
		t.Fatal("a credential assignment was accepted as a description")
	}
	if err := ValidateAnnotations("", map[string]string{"api-key": "a secret value"}); err == nil {
		t.Fatal("a credential field was accepted as a tag")
	}
}

func executeFixture(t *testing.T, executor *Executor, typ, endpoint string, metadata map[string]string) *v1.HealthResult {
	t.Helper()
	host, p, err := net.SplitHostPort(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(p)
	if err != nil {
		t.Fatal(err)
	}
	check := &v1.HealthCheck{Type: ParseProviderType(typ), TimeoutSeconds: 2, Metadata: metadata}
	return executor.Execute(context.Background(), Target{Check: check, Address: host, Port: int32(port)})
}

func testProtocol(t *testing.T, typ string, metadata map[string]string, peer func(net.Conn)) *v1.HealthResult {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		peer(conn)
	}()
	result := executeFixture(t, NewExecutor(nil), typ, listener.Addr().String(), metadata)
	_ = listener.Close()
	<-done
	return result
}

func TestNativeAvailabilityProviders(t *testing.T) {
	for _, response := range []struct{ wire, reason, state string }{
		{"+PONG\r\n", "Success", "Healthy"},
		{"-NOAUTH Authentication required.\r\n", "AuthenticationRequired", "Unknown"},
		{"+NOT_PONG\r\n", "ProtocolError", "Unknown"},
	} {
		t.Run(response.reason, func(t *testing.T) {
			got := testProtocol(t, "redis", map[string]string{TLSModeKey: TLSDisabled}, func(conn net.Conn) {
				req := make([]byte, len("*1\r\n$4\r\nPING\r\n"))
				if _, err := io.ReadFull(conn, req); err != nil || string(req) != "*1\r\n$4\r\nPING\r\n" {
					t.Errorf("unexpected redis command %q %v", req, err)
				}
				_, _ = io.WriteString(conn, response.wire)
			})
			if got.Metadata["status"] != response.state || got.Metadata["reasonCode"] != response.reason {
				t.Fatalf("result: %v", got)
			}
		})
	}
	postgres := testProtocol(t, "postgres", map[string]string{TLSModeKey: TLSDisabled}, func(conn net.Conn) {
		peer := pgproto3.NewBackend(conn, conn)
		message, err := peer.ReceiveStartupMessage()
		if startup, ok := message.(*pgproto3.StartupMessage); err != nil || !ok || startup.Parameters["database"] != "postgres" {
			t.Errorf("unexpected PostgreSQL startup: %T %v", message, err)
			return
		}
		peer.Send(&pgproto3.AuthenticationCleartextPassword{})
		_ = peer.Flush()
	})
	if !postgres.Success || postgres.Metadata["verificationLevel"] != "Protocol" {
		t.Fatal(postgres)
	}
	mysql := testProtocol(t, "mysql", nil, func(conn net.Conn) {
		payload := "\x0a8.4.0\x00" + strings.Repeat("\x00", 24)
		_, _ = conn.Write(append([]byte{byte(len(payload)), 0, 0, 0}, []byte(payload)...))
	})
	if !mysql.Success || mysql.Metadata["verificationLevel"] != "Protocol" {
		t.Fatal(mysql)
	}
	network := testProtocol(t, "mongodb", nil, func(net.Conn) {})
	if !network.Success || network.Metadata["verificationLevel"] != "TCP" {
		t.Fatal(network)
	}
}

type staticResolver struct {
	addresses []netip.Addr
	calls     int
}

func (r *staticResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	r.calls++
	return r.addresses, nil
}

func TestDestinationPolicyPinsResolutionAndBlocksRedirectTLSBypass(t *testing.T) {
	var redirected atomic.Int32
	redirectTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer redirectTarget.Close()
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, redirectTarget.URL, http.StatusFound)
	}))
	defer endpoint.Close()
	got := executeFixture(t, NewExecutor(nil), "http", strings.TrimPrefix(endpoint.URL, "http://"), nil)
	if redirected.Load() != 0 || got.Metadata["reasonCode"] != "UnexpectedHttpStatus" {
		t.Fatal(got)
	}
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(endpoint.URL, "http://"))
	e := NewExecutor(nil)
	resolver := &staticResolver{addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
	e.resolver = resolver
	got = executeFixture(t, e, "http", "test.example:"+port, nil)
	if resolver.calls != 1 || got.Metadata["reasonCode"] != "UnexpectedHttpStatus" {
		t.Fatal(got)
	}
	resolver.addresses = append(resolver.addresses, netip.MustParseAddr("169.254.169.254"))
	got = executeFixture(t, e, "http", "test.example:"+port, nil)
	if got.Metadata["reasonCode"] != "PolicyDenied" {
		t.Fatal(got)
	}
	secure := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer secure.Close()
	got = executeFixture(t, NewExecutor(nil), "tls", strings.TrimPrefix(secure.URL, "https://"), nil)
	if got.Success || got.Metadata["reasonCode"] != "TlsValidationFailed" {
		t.Fatal(got)
	}
}

func TestGRPCProtocolAndCanceledExecution(t *testing.T) {
	server := httptest.NewUnstartedServer(connect.NewUnaryHandler(
		"/grpc.health.v1.Health/Check",
		func(_ context.Context, req *connect.Request[wrapperspb.StringValue]) (*connect.Response[wrapperspb.Int32Value], error) {
			if req.Msg.Value != "readiness" {
				return nil, connect.NewError(connect.CodeNotFound, errors.New("not ready"))
			}
			return connect.NewResponse(wrapperspb.Int32(1)), nil
		},
	))
	server.Config.Protocols = new(http.Protocols)
	server.Config.Protocols.SetUnencryptedHTTP2(true)
	server.Start()
	defer server.Close()
	got := executeFixture(t, NewExecutor(nil), "grpc", server.Listener.Addr().String(), map[string]string{TLSModeKey: TLSDisabled, "serviceName": "readiness"})
	if !got.Success || got.Metadata["verificationLevel"] != "Operational" {
		t.Fatal(got)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	got = NewExecutor(nil).Execute(canceled, Target{Check: &v1.HealthCheck{Type: ParseProviderType("tcp")}, Address: "127.0.0.1", Port: 1})
	if got.Success || got.Metadata["status"] != "Unknown" {
		t.Fatal(got)
	}
}

func TestNativeReadDeadline(t *testing.T) {
	result := testProtocol(t, "redis", map[string]string{TLSModeKey: TLSDisabled}, func(conn net.Conn) {
		// Block until the timeout closes the socket.
		_, _ = io.Copy(io.Discard, bufio.NewReader(conn))
	})
	if result.Success || result.Metadata["reasonCode"] != "ConnectionTimeout" {
		t.Fatal(result)
	}
}

func TestDNSProviderReturnsExpectedLocalAddress(t *testing.T) {
	executor := NewPolicyExecutor(TargetPolicy{DNSNames: []string{"localhost"}})
	resolver := &staticResolver{addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
	executor.resolver = resolver
	got := executor.Execute(context.Background(), Target{
		Address: "localhost",
		Check: &v1.HealthCheck{Type: ParseProviderType("dns"), TimeoutSeconds: 2, Metadata: map[string]string{
			"recordName": "localhost", "recordType": "A", "expectedValue": "127.0.0.1",
		}},
	})
	if !got.Success || got.Metadata["verificationLevel"] != "DNS" || resolver.calls != 1 {
		t.Fatal(got)
	}
}
