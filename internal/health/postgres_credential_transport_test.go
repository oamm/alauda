package health

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/secrets"
)

type postgresReferenceStore struct {
	credentialFixtureStore
	username secrets.Entry
}

func (s *postgresReferenceStore) SecretEntry(_ context.Context, id string, _ ...string) (secrets.Entry, error) {
	if id == s.username.Reference.ID {
		return s.username, nil
	}
	if id == s.entry.Reference.ID {
		return s.entry, nil
	}
	return secrets.Entry{}, secrets.Code("SecretNotFound")
}

type postgresFixtureProvider struct {
	secrets.Adapter
	values map[string]string
	reads  int
}

func (p *postgresFixtureProvider) Resolve(_ context.Context, entry secrets.Entry, _ secrets.Profile) ([]byte, error) {
	p.reads++
	return []byte(p.values[entry.Reference.Role]), nil
}

func TestCredentialedPostgresTransportAgainstLocalServers(t *testing.T) {
	clear, encrypted := os.Getenv("ALAUDA_TEST_MONITOR_POSTGRES_CLEAR"), os.Getenv("ALAUDA_TEST_MONITOR_POSTGRES_TLS")
	if clear == "" || encrypted == "" {
		t.Skip("plaintext and TLS PostgreSQL fixtures are both required")
	}
	credentials, err := url.Parse(os.Getenv("ALAUDA_TEST_POSTGRES_URL"))
	if err != nil || credentials.User == nil {
		t.Fatal("fixture PostgreSQL credentials are unavailable")
	}
	password, ok := credentials.User.Password()
	if !ok || password == "" {
		t.Fatal("fixture PostgreSQL password is unavailable")
	}
	username := credentials.User.Username()
	pem, err := os.ReadFile(os.Getenv("ALAUDA_TEST_TRANSPORT_CA"))
	roots := x509.NewCertPool()
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		t.Fatal("fixture CA is unavailable")
	}

	for _, source := range []string{directAuthentication, "ExternalSecretProvider"} {
		for _, tc := range []struct {
			name, addr, mode, want   string
			wrongName, trusted, deny bool
		}{
			{name: "plaintext", addr: clear, mode: TLSDisabled, want: "DatabaseSessionAccepted"},
			{name: "encryption with untrusted cert", addr: encrypted, mode: TLSRequired, want: "DatabaseSessionAccepted", wrongName: true},
			{name: "trusted chain with different hostname", addr: encrypted, mode: TLSVerifyCA, want: "DatabaseSessionAccepted", trusted: true, wrongName: true},
			{name: "verified identity", addr: encrypted, mode: TLSVerifyFull, want: "DatabaseSessionAccepted", trusted: true},
			{name: "unknown CA", addr: encrypted, mode: TLSVerifyCA, want: "TlsValidationFailed"},
			{name: "wrong identity", addr: encrypted, mode: TLSVerifyFull, want: "TlsValidationFailed", trusted: true, wrongName: true},
			{name: "TLS declined", addr: clear, mode: TLSRequired, want: "TlsNotSupported"},
			{name: "central deny", addr: clear, mode: TLSDisabled, want: "PolicyDenied", deny: true},
		} {
			t.Run(source+"/"+tc.name, func(t *testing.T) {
				host, portText, err := net.SplitHostPort(tc.addr)
				if err != nil || host != "127.0.0.1" {
					t.Fatal("expected a loopback PostgreSQL fixture")
				}
				port, err := strconv.Atoi(portText)
				if err != nil {
					t.Fatal("invalid fixture port")
				}
				policy := &testPolicyProvider{}
				e := fixturePolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.1/32"}, Provider: policy, MonitoringRoots: x509.NewCertPool()})
				if tc.trusted {
					e.monitoringRoots = roots
				}
				if tc.wrongName {
					host = "wrong-name.example"
					e.resolver = &staticResolver{addresses: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
				}
				dials := 0
				dial := e.dialContext
				e.dialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
					dials++
					return dial(ctx, network, addr)
				}
				if tc.deny {
					policy.rules = append(policy.rules, NetworkRule{ID: "deny", Name: "Fixture denial", Action: "Deny", DestinationType: "IP", Destination: host,
						Ports: portText, Protocol: "postgres", EnvironmentID: "environment", ServiceID: "service", Source: "Core", Enabled: true})
				}
				target := Target{Check: &v1.HealthCheck{Id: "check", InstanceId: "instance", Type: ParseProviderType("postgres"), TimeoutSeconds: 4,
					Metadata: map[string]string{"authenticationMode": source, TLSModeKey: tc.mode}}, Address: host, Port: int32(port), EnvironmentID: "environment", ServiceID: "service"}
				profile := secrets.Profile{ID: "fixture", Type: "Infisical", Method: "TokenAuth", Endpoint: "https://provider.example"}
				provider := secrets.Provider{ID: "provider", Name: "Fixture", Profile: profile.ID, Endpoint: profile.Endpoint, Environment: "environment",
					Project: "project", ProviderEnvironment: "prod", Path: "/", Source: "Core", Enabled: true, Timeout: 2, Revision: 1}
				store := &postgresReferenceStore{}
				adapter := &postgresFixtureProvider{values: map[string]string{"credential": password, "username": username}}
				runtime := &CredentialRuntime{Store: store, Profiles: map[string]secrets.Profile{profile.ID: profile}, Adapters: map[string]secrets.Adapter{profile.ID: adapter}}
				e.SetCredentialRuntime(runtime)
				if source == directAuthentication {
					runtime.DirectCustody = secrets.NewCustody(base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{19}, 32)))
					envelope, err := runtime.SealDirect(target, DirectCredentials{Username: []byte(username), Secret: []byte(password)})
					if err != nil {
						t.Fatal("could not seal fixture credential", err)
					}
					runtime.DirectEnvelope = func(context.Context, string) (string, error) { adapter.reads++; return envelope, nil }
				} else {
					dest, err := runtime.ConsumptionDestination(target)
					if err != nil {
						t.Fatal("unexpected binding restriction", err)
					}
					entry := func(id, key string) secrets.Entry {
						return secrets.Entry{Provider: provider, Reference: secrets.Reference{ID: id, Name: id, ProviderID: provider.ID, GroupID: "group", Reusable: true, Path: "/", Key: key, Enabled: true, Revision: 1}}
					}
					store.entry, store.username = entry("password", "PASSWORD"), entry("username", "USERNAME")
					store.binding = secrets.Binding{CheckID: "check", Revision: "approval", GroupID: "group", UsernameGroupID: "group", Configuration: CredentialFingerprint(target), Destination: dest,
						CredentialID: store.entry.Reference.ID, UsernameID: store.username.Reference.ID,
						CredentialStamp: store.entry.DefinitionStamp(), UsernameStamp: store.username.DefinitionStamp()}
				}
				ctx := secrets.WithAuthority(t.Context(), secrets.Authority{Actor: "fixture", Execute: true})
				result := e.Execute(ctx, target)
				wantSuccess := tc.want == "DatabaseSessionAccepted"
				if result.Success != wantSuccess || result.Metadata["reasonCode"] != tc.want {
					t.Fatalf("expected %s, got %s", tc.want, result.Metadata["reasonCode"])
				}
				if !wantSuccess && adapter.reads != 0 || dials > 1 || tc.deny && dials != 0 {
					t.Fatal("execution retrieved credentials before transport authorization or attempted fallback")
				}
			})
		}
	}
}
