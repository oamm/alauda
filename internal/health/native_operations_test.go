package health

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/secrets"
)

func TestTechnologyCatalogue(t *testing.T) {
	known := map[string]bool{}
	for _, provider := range Definitions() {
		for _, operation := range provider.OperationDetails {
			if operation.ID == "" || operation.Name == "" || operation.Category == "" || operation.Description == "" {
				t.Fatalf("incomplete operation for %s: %+v", provider.ID, operation)
			}
			known[operation.ID] = true
		}
	}
	seen := map[string]bool{}
	for _, technology := range Technologies() {
		if seen[technology.ID] || technology.Name == "" || technology.Category == "" {
			t.Fatalf("invalid technology: %+v", technology)
		}
		seen[technology.ID] = true
		for _, operation := range technology.Operations {
			if !known[operation] {
				t.Fatalf("nonexecutable operation %s advertised for %s", operation, technology.ID)
			}
		}
		if (technology.ID == "pulsar" || technology.ID == "ldap" || technology.ID == "s3") && len(technology.Operations) != 0 {
			t.Fatalf("classification-only technology advertises verification: %+v", technology)
		}
	}
}

func TestFixedHTTPNativeOperations(t *testing.T) {
	for _, tc := range []struct {
		id, path, body, condition string
		status                    int
		want                      bool
	}{
		{"clickhouse-http-ping", "/ping", "Ok.\n", "", 200, true},
		{"clickhouse-http-ping", "/ping", "Ok. canary", "", 200, false},
		{"clickhouse-http-ping", "/ping", "Ok." + strings.Repeat(" ", maxHTTPAssertionBody), "", 200, false},
		{"rabbitmq-management-readiness", "/api/health/checks/ready-to-serve-clients", "", "", 200, true},
		{"rabbitmq-management-readiness", "/api/health/checks/ready-to-serve-clients", "", "", 503, false},
		{"elasticsearch-cluster-health", "/_cluster/health", `{"status":"green"}`, "", 200, true},
		{"elasticsearch-cluster-health", "/_cluster/health", `{"status":"green","timed_out":true}`, "", 200, false},
		{"elasticsearch-cluster-health", "/_cluster/health", `{"status":"yellow"}`, "", 200, false},
		{"elasticsearch-cluster-health", "/_cluster/health", `{"status":"red"}`, "yellow", 200, false},
		{"opensearch-cluster-health", "/_cluster/health", `{"status":"yellow"}`, "yellow", 200, true},
		{"opensearch-cluster-health", "/_cluster/health", `{"status":17}`, "yellow", 200, false},
		{"minio-liveness", "/minio/health/live", "", "", 200, true},
		{"minio-liveness", "/minio/health/live", "", "", 401, false},
		{"minio-readiness", "/minio/health/ready", "", "", 200, true},
		{"minio-readiness", "/minio/health/ready", "", "", 204, false},
	} {
		t.Run(tc.id+"/"+strconv.Itoa(tc.status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != tc.path {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.RequestURI())
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer srv.Close()
			result := executeFixture(t, NewExecutor(nil), "http", srv.Listener.Addr().String(), map[string]string{OperationKey: tc.id, "acceptedClusterHealth": tc.condition})
			if result.Success != tc.want || strings.Contains(result.ErrorMessage, "canary") {
				t.Fatalf("unexpected result: %v", result)
			}
		})
	}
}

func TestFixedOperationsValidateAndBind(t *testing.T) {
	for key, value := range map[string]string{"path": "/elsewhere", "httpMethod": "HEAD", "expectedStatus": "503", "jsonField": "$.token", "acceptedClusterHealth": "red"} {
		if err := ValidateConfiguration(ParseProviderType("https"), map[string]string{OperationKey: "opensearch-cluster-health", key: value}); err == nil {
			t.Fatalf("accepted override %s", key)
		}
	}
	if err := ValidateConfiguration(ParseProviderType("https"), map[string]string{OperationKey: "minio-liveness", "authenticationMode": "Direct"}); err == nil {
		t.Fatal("liveness operation accepted credentials")
	}
	runtime := &CredentialRuntime{}
	metadata := map[string]string{OperationKey: "elasticsearch-cluster-health", "authenticationMode": directAuthentication}
	target := Target{Check: &v1.HealthCheck{Id: "health", Type: ParseProviderType("https"), Metadata: metadata}, Address: "search.example", Port: 9200, Path: "/other", EnvironmentID: "environment", ServiceID: "service"}
	destination, binding, err := runtime.directDestination(target)
	if err != nil || destination.Path != "/_cluster/health" {
		t.Fatalf("wrong fixed credential scope: %+v %v", destination, err)
	}
	metadata[OperationKey] = "opensearch-cluster-health"
	if _, changed, err := runtime.directDestination(target); err != nil || changed == binding {
		t.Fatal("operation change retained a direct credential binding")
	}
	metadata["authenticationMode"] = "ExternalSecretProvider"
	destination.Path = "/other"
	if _, err := runtime.CredentialDestination(target, secrets.Reference{Destination: destination}); err == nil {
		t.Fatal("operation credentials could be delivered to the registered path instead of the fixed path")
	}
}

func TestAuthenticatedFixedHTTPOperationRejectsChallenge(t *testing.T) {
	for _, status := range []int{200, 401} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RequestURI() != "/_cluster/health" || r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture-only" {
					t.Error("unexpected authenticated operation")
				}
				w.WriteHeader(status)
				_, _ = io.WriteString(w, `{"status":"yellow"}`)
			}))
			defer srv.Close()
			roots := x509.NewCertPool()
			roots.AddCert(srv.Certificate())
			conn, err := tls.Dial("tcp", srv.Listener.Addr().String(), &tls.Config{RootCAs: roots, ServerName: "127.0.0.1"})
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			x := execution{diag: newDiagnostic(&v1.HealthResult{}), Target: Target{Check: &v1.HealthCheck{Metadata: map[string]string{OperationKey: "opensearch-cluster-health", "acceptedClusterHealth": "yellow"}}}}
			d := secrets.Destination{Protocol: "https", Host: "127.0.0.1", Port: srv.Listener.Addr().(*net.TCPAddr).Port, Path: "/_cluster/health", Operation: "HttpsBearer"}
			authenticated := false
			err = runCredentialOperation(t.Context(), x, conn, d, nil, []byte("fixture-only"), func() { authenticated = true })
			if status == 200 && (err != nil || !authenticated) || status == 401 && (!errors.Is(err, secrets.Code("CredentialRejected")) || authenticated) {
				t.Fatalf("unexpected authenticated result: %v", err)
			}
		})
	}
}

func TestNATSNativeOperation(t *testing.T) {
	for _, tc := range []struct{ info, reply, outcome string }{
		{`{"server_id":"fixture","connect_urls":["private.example:4222"]}`, "PONG\r\n", "Success"},
		{`{"server_id":"fixture"}`, "-ERR 'fixture-only'\r\n", "AssertionFailed"},
		{`{"server_id":"fixture","auth_required":true}`, "", "AuthenticationRequired"},
		{`{"server_id":"fixture","tls_required":true}`, "", "TlsNotSupported"},
		{strings.Repeat("x", 5000), "", "ProtocolError"},
	} {
		t.Run(tc.outcome, func(t *testing.T) {
			result := testProtocol(t, "nats", map[string]string{TLSModeKey: TLSDisabled}, func(conn net.Conn) {
				_, _ = io.WriteString(conn, "INFO "+tc.info+"\r\n")
				if tc.reply == "" {
					if _, err := bufio.NewReader(conn).ReadByte(); err == nil {
						t.Error("unexpected traffic after rejection")
					}
					return
				}
				r := bufio.NewReader(conn)
				start, _ := r.ReadString('\n')
				ping, _ := r.ReadString('\n')
				if !strings.HasPrefix(start, "CONNECT {") || ping != "PING\r\n" {
					t.Errorf("unexpected NATS commands: %q %q", start, ping)
				}
				_, _ = io.WriteString(conn, tc.reply)
			})
			if result.Metadata["reasonCode"] != tc.outcome || strings.Contains(result.ErrorMessage, "fixture-only") {
				t.Fatalf("unexpected NATS result: %v", result)
			}
			if tc.outcome == "Success" && result.Metadata["operationalHealth"] != "Healthy" {
				t.Fatal("verified PONG did not produce healthy evidence")
			}
		})
	}
}

func TestSMTPNativeOperationAndTLS(t *testing.T) {
	seed := httptest.NewTLSServer(http.NotFoundHandler())
	defer seed.Close()
	for _, tc := range []struct{ tlsMode, transport, outcome string }{
		{TLSDisabled, "", "Success"},
		{TLSRequired, "starttls", "Success"},
		{TLSRequired, "implicit", "Success"},
		{TLSVerifyFull, "starttls", "TlsValidationFailed"},
		{TLSRequired, "missing", "TlsNotSupported"},
	} {
		t.Run(tc.tlsMode+"/"+tc.transport, func(t *testing.T) {
			metadata := map[string]string{TLSModeKey: tc.tlsMode}
			if tc.transport == "implicit" {
				metadata["smtpTransport"] = "implicit"
			}
			result := testProtocol(t, "smtp", metadata, func(conn net.Conn) {
				if tc.transport == "implicit" {
					conn = tls.Server(conn, seed.TLS)
				}
				_, _ = io.WriteString(conn, "220 mail.example ESMTP\r\n")
				r := bufio.NewReader(conn)
				line, _ := r.ReadString('\n')
				if !strings.HasPrefix(line, "EHLO [127.0.0.1]") {
					t.Errorf("unexpected greeting: %q", line)
				}
				if tc.transport == "starttls" {
					_, _ = io.WriteString(conn, "250-mail.example\r\n250 STARTTLS\r\n")
					line, _ = r.ReadString('\n')
					if line != "STARTTLS\r\n" {
						t.Errorf("unexpected STARTTLS request: %q", line)
					}
					_, _ = io.WriteString(conn, "220 ready\r\n")
					conn = tls.Server(conn, seed.TLS)
					r.Reset(conn)
					line, _ = r.ReadString('\n')
					if tc.outcome != "Success" {
						if line != "" {
							t.Error("traffic sent after failed TLS")
						}
						return
					}
					if !strings.HasPrefix(line, "EHLO ") {
						t.Errorf("missing post-TLS EHLO: %q", line)
					}
				}
				_, _ = io.WriteString(conn, "250 OK\r\n")
				line, _ = r.ReadString('\n')
				if tc.transport == "missing" {
					if line != "" {
						t.Error("plaintext fallback")
					}
					return
				}
				if line != "NOOP\r\n" {
					t.Errorf("unexpected SMTP command: %q", line)
				}
				_, _ = io.WriteString(conn, "250 accepted\r\n")
			})
			if result.Metadata["reasonCode"] != tc.outcome {
				t.Fatalf("unexpected SMTP result: %v", result)
			}
		})
	}
}

const amqpStartFrame = "\x01\x00\x00\x00\x00\x00\x1c\x00\x0a\x00\x0a\x00\x09\x00\x00\x00\x00\x00\x00\x00\x05PLAIN\x00\x00\x00\x05en_US\xce"

func TestKafkaAndAMQPFrames(t *testing.T) {
	kafkaResponse := []byte{0, 0, 0, 16, 0, 0, 0, 1, 0, 0, 0, 0, 0, 1, 0, 18, 0, 0, 0, 4}
	for _, tc := range []struct {
		provider, operation string
		request, response   []byte
	}{
		{"kafka", OperationKafka, []byte{0, 0, 0, 10, 0, 18, 0, 0, 0, 0, 0, 1, 0xff, 0xff}, kafkaResponse},
		{"rabbitmq", OperationAMQP, []byte("AMQP\x00\x00\x09\x01"), []byte(amqpStartFrame)},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			for _, valid := range []bool{true, false} {
				result := testProtocol(t, tc.provider, map[string]string{TLSModeKey: TLSDisabled, OperationKey: tc.operation}, func(conn net.Conn) {
					buf := make([]byte, len(tc.request))
					if _, err := io.ReadFull(conn, buf); err != nil || !bytes.Equal(buf, tc.request) {
						t.Errorf("unexpected request: %x %v", buf, err)
					}
					response := bytes.Clone(tc.response)
					if !valid {
						size := 0
						if tc.provider == "rabbitmq" {
							size = 3
						}
						binary.BigEndian.PutUint32(response[size:], 1<<20)
					}
					_, _ = conn.Write(response)
					if _, err := bufio.NewReader(conn).ReadByte(); err == nil {
						t.Error("unexpected second operation")
					}
				})
				if result.Success != valid {
					t.Fatalf("unexpected result: %v", result)
				}
			}
		})
	}
}

func TestAMQPSHandshake(t *testing.T) {
	fixture := httptest.NewTLSServer(http.NotFoundHandler())
	defer fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	var requests atomic.Int32
	addr := evidenceListener(t, &tls.Config{Certificates: fixture.TLS.Certificates}, func(conn net.Conn) {
		var request [8]byte
		if _, err := io.ReadFull(conn, request[:]); err != nil {
			return
		}
		if string(request[:]) != "AMQP\x00\x00\x09\x01" {
			t.Errorf("unexpected AMQP header: %x", request)
			return
		}
		requests.Add(1)
		_, _ = io.WriteString(conn, amqpStartFrame)
	})
	for _, tc := range []struct {
		name, outcome string
		roots         *x509.CertPool
	}{
		{"trusted", "Passed", roots},
		{"untrusted", "Failed", x509.NewCertPool()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			executor := fixturePolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.1/32"}, MonitoringRoots: tc.roots, MinimumTLSMode: TLSVerifyFull})
			d := executeEvidence(t, executor, addr, "rabbitmq", OperationAMQP, map[string]string{TLSModeKey: TLSVerifyFull})
			if d.Evidence.Outcome != tc.outcome || d.Evidence.TLSMode != TLSVerifyFull {
				t.Fatalf("unexpected result: %+v", d.Evidence)
			}
		})
	}
	if requests.Load() != 1 {
		t.Fatalf("AMQP requests received: %d, want 1", requests.Load())
	}
}

func TestNewOperationNetworkDenyAndUnsupportedSourceBeforeDial(t *testing.T) {
	var dialed atomic.Bool
	for _, tc := range []struct{ provider, op, protocol string }{
		{"http", "minio-liveness", "http"}, {"nats", OperationNATS, "nats"}, {"smtp", OperationSMTP, "smtp"}, {"kafka", OperationKafka, "kafka"}, {"rabbitmq", OperationAMQP, "rabbitmq"}, {"rabbitmq", OperationConnect, "tcp"},
	} {
		t.Run(tc.op, func(t *testing.T) {
			metadata := map[string]string{OperationKey: tc.op}
			if tc.provider != "http" {
				metadata[TLSModeKey] = TLSDisabled
			}
			target := Target{Address: "192.0.2.10", Port: 12345, EnvironmentID: "environment", ServiceID: "service", Check: &v1.HealthCheck{Type: ParseProviderType(tc.provider), Metadata: metadata}}
			scope, err := HealthConnectionScope(target)
			if err != nil || scope.Protocol != tc.protocol {
				t.Fatalf("wrong policy scope %+v %v", scope, err)
			}
			rule := NetworkRule{ID: "deny", Name: "Denied fixture", Action: "Deny", DestinationType: "IP", Destination: target.Address, Ports: "12345", Protocol: tc.protocol, EnvironmentID: target.EnvironmentID, ServiceID: target.ServiceID, Source: "Core", Enabled: true}
			executor := NewPolicyExecutor(TargetPolicy{NetworkSecurity: &NetworkDeployment{ManagementMode: PolicyOnly}, Provider: &testPolicyProvider{rules: []NetworkRule{rule}}})
			executor.dialContext = func(context.Context, string, string) (net.Conn, error) {
				dialed.Store(true)
				return nil, errors.New("denied dial")
			}
			if result := executor.Execute(t.Context(), target); result.ErrorType != "policy_denied" {
				t.Fatalf("expected policy denial, got %v", result)
			}
			target.Source = "Agent"
			if result := executor.Execute(t.Context(), target); result.Metadata["reasonCode"] != "AgentUnavailable" {
				t.Fatalf("expected unsupported execution source, got %v", result)
			}
		})
	}
	if dialed.Load() {
		t.Fatal("rejected operation attempted a dial")
	}
}

func TestNativeReadStopsOnCancellation(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	closed := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			closed <- err
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := io.CopyN(io.Discard, conn, 14); err != nil {
			closed <- err
			return
		}
		cancel()
		_, err = conn.Read(make([]byte, 1))
		closed <- err
	}()
	result := NewExecutor(nil).Execute(ctx, Target{Address: "127.0.0.1", Port: int32(listener.Addr().(*net.TCPAddr).Port), Check: &v1.HealthCheck{
		Type: ParseProviderType("kafka"), Metadata: map[string]string{TLSModeKey: TLSDisabled},
	}})
	if result.Metadata["reasonCode"] != "ExecutionCancelled" || !errors.Is(<-closed, io.EOF) {
		t.Fatalf("cancellation was not observed by the probe and its peer: %v", result)
	}
}

func TestSchedulerRecordsFixedHTTPOperation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/minio/health/ready" || r.Method != "GET" {
			t.Errorf("unexpected scheduled request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	check := &v1.HealthCheck{Id: "readiness", Type: ParseProviderType("http"), Enabled: true, Metadata: map[string]string{OperationKey: "minio-readiness"}}
	store := &fakeStore{targets: []Target{{Check: check, Address: "127.0.0.1", Port: int32(server.Listener.Addr().(*net.TCPAddr).Port)}}}
	executor := NewExecutor(nil)
	monitor := NewMonitor(store, executor, MonitorConfig{CheckInterval: time.Hour})
	monitor.Start(t.Context())
	defer monitor.Stop()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		store.mu.Lock()
		if len(store.records) != 0 {
			result := store.records[0]
			store.mu.Unlock()
			if !result.Success || ResultDiagnostic(result).Evidence.Operation != "minio-readiness" {
				t.Fatalf("wrong scheduled verification: %v", result)
			}
			return
		}
		store.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("scheduler did not record verification")
}
