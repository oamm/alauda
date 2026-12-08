package health

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"

	"github.com/company/service-registry/internal/address"
	"github.com/company/service-registry/internal/secrets"
)

func TestProviderAddressClassificationBoundaries(t *testing.T) {
	for _, tc := range []struct {
		ip                                    string
		carrier, private, loopback, protected bool
	}{
		{"44.213.29.96", false, false, false, false},
		{"100.61.160.33", false, false, false, false},
		{"100.63.255.255", false, false, false, false},
		{"100.64.0.0", true, false, false, false},
		{"100.127.255.255", true, false, false, false},
		{"100.128.0.0", false, false, false, false},
		{"127.0.0.1", false, false, true, false},
		{"169.254.169.254", false, false, false, true},
		{"192.168.0.109", false, true, false, false},
		{"100.100.100.200", true, false, false, true},
		{"0.0.0.0", false, false, false, true},
		{"224.0.0.1", false, false, false, true},
		{"::", false, false, false, true},
		{"::1", false, false, true, false},
		{"fe80::1", false, false, false, true},
		{"ff02::1", false, false, false, true},
		{"fd00:ec2::254", false, true, false, true},
		{"fd00::1", false, true, false, false},
		{"2606:4700:4700::1111", false, false, false, false},
		{"::ffff:169.254.169.254", false, false, false, true},
	} {
		t.Run(tc.ip, func(t *testing.T) {
			ip := netip.MustParseAddr(tc.ip)
			if carrierRange.Contains(ip) != tc.carrier || ip.IsPrivate() != tc.private || ip.IsLoopback() != tc.loopback || (address.ProtectedAddressReason(ip) != "") != tc.protected {
				t.Fatalf("classification carrier=%v private=%v loopback=%v protected=%q", carrierRange.Contains(ip), ip.IsPrivate(), ip.IsLoopback(), address.ProtectedAddressReason(ip))
			}
			// Classification is not permission. The real engine must still apply
			// the deployment ceiling, including after IPv4-mapped normalization.
			e := NewPolicyExecutor(TargetPolicy{Provider: &testPolicyProvider{}, Networks: []string{"192.168.0.109/32"}, BoundaryOnly: true})
			d, err := e.ExplainPolicy(t.Context(), ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: tc.ip, Port: 443, Protocol: "https"}, EnvironmentID: "dev", ServiceID: "service", Source: "Core"})
			if err != nil || d.Decision != "Denied" {
				t.Fatalf("classification granted authorization: %+v %v", d, err)
			}
		})
	}
}

type connectivityResolver struct {
	addresses []netip.Addr
	err       error
	calls     int
}

func (r *connectivityResolver) LookupNetIP(_ context.Context, network, host string) ([]netip.Addr, error) {
	r.calls++
	if network != "ip" || host != "us.infisical.com." {
		return nil, errors.New("unexpected resolver question")
	}
	return r.addresses, r.err
}

// Only this isolated fixture substitutes a socket's peer address. The production
// DialPinned implementation still verifies the claimed address and port.
type connectivityPeer struct {
	net.Conn
	peer *net.TCPAddr
}

func (c connectivityPeer) RemoteAddr() net.Addr { return c.peer }

func TestProviderHostnameStaticAndRuntimeEvidence(t *testing.T) {
	fixture := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "us.infisical.com" || r.TLS.ServerName != "us.infisical.com" {
			t.Error("lost hostname or TLS SNI")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	// Sign a fixture-only certificate for the requested origin using the
	// standard httptest key. No production trust store or policy is changed.
	seed := httptest.NewTLSServer(http.NotFoundHandler())
	template := *seed.Certificate()
	template.DNSNames = []string{"us.infisical.com"}
	key := seed.TLS.Certificates[0].PrivateKey
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, template.PublicKey, key)
	seed.Close()
	if err != nil {
		t.Fatal(err)
	}
	fixture.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	fixture.StartTLS()
	defer fixture.Close()
	roots := x509.NewCertPool()
	roots.AddCert(fixture.Certificate())
	base := NetworkRule{ID: "infisical", Name: "Infisical", Action: "Allow", DestinationType: "Hostname", Destination: "us.infisical.com", Ports: "443", Protocol: "secret-provider-https", EnvironmentID: All, ServiceID: All, Source: "Core", Enabled: true}
	public := []string{"44.213.29.96/32", "100.61.160.33/32"}
	for _, tc := range []struct {
		name                  string
		runtimeMode           bool
		publicHostnames       bool
		environment           string
		deny                  bool
		ips                   []string
		networks              []string
		modify                func(*NetworkRule)
		static, reason, stage string
		dnsError              bool
		allowed               bool
	}{
		{name: "runtime exact public hostname", runtimeMode: true, publicHostnames: true, ips: []string{"100.61.160.33"}, static: "Indeterminate", allowed: true},
		{name: "runtime public hostname disabled", runtimeMode: true, static: "Denied", reason: "PublicHostnameAuthorizationDisabled", stage: "Security policy"},
		{name: "runtime mixed protected DNS", runtimeMode: true, publicHostnames: true, ips: []string{"100.61.160.33", "169.254.169.254"}, static: "Indeterminate", reason: "ExplicitDenyRule", stage: "Security policy"},
		{name: "runtime unauthorized private DNS", runtimeMode: true, publicHostnames: true, ips: []string{"192.168.0.109"}, static: "Indeterminate", reason: "ManagedNetworkDenied", stage: "Security policy"},
		{name: "runtime shared DNS", runtimeMode: true, publicHostnames: true, ips: []string{"100.64.0.0"}, static: "Indeterminate", reason: "ManagedNetworkDenied", stage: "Security policy"},
		{name: "Global rule in unscoped context", environment: All, ips: []string{"44.213.29.96"}, networks: public, static: "Indeterminate", allowed: true},
		{name: "environment rule in unscoped context", environment: All, networks: public, modify: func(r *NetworkRule) { r.EnvironmentID = "dev" }, static: "Denied", reason: "NoMatchingAllowRule", stage: "Security policy"},
		{name: "explicit generic HTTPS Deny", deny: true, networks: public, static: "Denied", reason: "ExplicitDenyRule", stage: "Security policy"},
		{name: "one public IP", ips: []string{"100.61.160.33"}, networks: public, static: "Indeterminate", allowed: true},
		{name: "multiple public IPs", ips: []string{"44.213.29.96", "100.61.160.33"}, networks: public, static: "Indeterminate", allowed: true},
		{name: "production ceiling", ips: []string{"44.213.29.96", "100.61.160.33"}, networks: []string{"192.168.0.109/32"}, static: "Indeterminate", reason: "DeploymentNetworkDenied", stage: "Security policy"},
		{name: "mixed protected answer", ips: []string{"44.213.29.96", "169.254.169.254"}, networks: public, static: "Indeterminate", reason: "ExplicitDenyRule", stage: "Security policy"},
		{name: "mapped protected answer", ips: []string{"::ffff:169.254.169.254"}, networks: public, static: "Indeterminate", reason: "ExplicitDenyRule", stage: "Security policy"},
		{name: "DNS failure", networks: public, static: "Indeterminate", dnsError: true, stage: "DNS resolution"},
		{name: "empty DNS answer", networks: public, static: "Indeterminate", stage: "DNS resolution"},
		{name: "generic HTTPS is insufficient", networks: public, modify: func(r *NetworkRule) { r.Protocol = "https" }, static: "Denied", reason: "NoMatchingAllowRule", stage: "Security policy"},
		{name: "disabled", networks: public, modify: func(r *NetworkRule) { r.Enabled = false }, static: "Denied", reason: "NoMatchingAllowRule", stage: "Security policy"},
		{name: "expired", networks: public, modify: func(r *NetworkRule) { past := time.Now().Add(-time.Hour); r.ExpiresAt = &past }, static: "Denied", reason: "NoMatchingAllowRule", stage: "Security policy"},
		{name: "wrong port", networks: public, modify: func(r *NetworkRule) { r.Ports = "8443" }, static: "Denied", reason: "NoMatchingAllowRule", stage: "Security policy"},
		{name: "agent source", networks: public, modify: func(r *NetworkRule) { r.Source = "Agent" }, static: "Denied", reason: "NoMatchingAllowRule", stage: "Security policy"},
		{name: "service scoped", networks: public, modify: func(r *NetworkRule) { r.ServiceID = "unrelated" }, static: "Denied", reason: "NoMatchingAllowRule", stage: "Security policy"},
		{name: "environment mismatch", networks: public, modify: func(r *NetworkRule) { r.EnvironmentID = "prod" }, static: "Denied", reason: "NoMatchingAllowRule", stage: "Security policy"},
		{name: "environment matches", ips: []string{"44.213.29.96"}, networks: public, modify: func(r *NetworkRule) { r.EnvironmentID = "dev" }, static: "Indeterminate", allowed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := base
			if tc.modify != nil {
				tc.modify(&rule)
			}
			policies := &testPolicyProvider{rules: []NetworkRule{rule}}
			if tc.deny {
				deny := base
				deny.ID = "deny"
				deny.Action = "Deny"
				deny.Protocol = "https"
				policies.rules = append(policies.rules, deny)
			}
			policy := TargetPolicy{Provider: policies, Networks: tc.networks, TrustedRoots: roots}
			if tc.runtimeMode {
				policy.NetworkSecurity = &NetworkDeployment{ManagementMode: RuntimeManaged}
				policies.authorization = &NetworkAuthorization{ManagementMode: RuntimeManaged, Networks: []ManagedNetwork{}, AllowPublicHostnames: tc.publicHostnames}
			}
			e := NewPolicyExecutor(policy)
			resolver := &connectivityResolver{}
			for _, ip := range tc.ips {
				resolver.addresses = append(resolver.addresses, netip.MustParseAddr(ip))
			}
			if tc.dnsError {
				resolver.err = errors.New("controlled DNS failure")
			}
			e.resolver = resolver
			dials := 0
			e.dialContext = func(ctx context.Context, network, endpoint string) (net.Conn, error) {
				dials++
				if !tc.allowed {
					t.Fatal("denied destination reached the dialer")
				}
				if endpoint != net.JoinHostPort(tc.ips[0], "443") {
					t.Fatalf("unvalidated dial target %q", endpoint)
				}
				conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", fixture.Listener.Addr().String())
				return connectivityPeer{conn, &net.TCPAddr{IP: net.ParseIP(tc.ips[0]), Port: 443}}, err
			}
			environment := tc.environment
			if environment == "" {
				environment = "dev"
			}
			p := secrets.Provider{Profile: secrets.RuntimeProfileID, Endpoint: "https://us.infisical.com", Environment: environment}
			before, err := e.ExplainProviderPolicy(t.Context(), p)
			if err != nil || before.Decision != tc.static || resolver.calls != 0 || dials != 0 {
				t.Fatalf("static evaluation did I/O or diverged: %+v %v", before, err)
			}
			ctx, trace := secrets.NewConnectionTrace(t.Context())
			request, _ := http.NewRequestWithContext(ctx, http.MethodGet, p.Endpoint, nil)
			client := e.ProviderClient(ctx, p)
			response, err := client.Do(request)
			if response != nil {
				io.Copy(io.Discard, response.Body)
				response.Body.Close()
			}
			if tc.allowed {
				if err != nil || response.StatusCode != 204 || dials != 1 {
					t.Fatalf("authorized pinned HTTPS failed: %v", err)
				}
				resolved := e.evaluate(secretProviderScope(p, request.URL), resolver.addresses[0], PolicySnapshot{Version: "42", Rules: policies.rules, Authorization: policies.authorization}, time.Now())
				if resolved.Decision != "Allowed" || resolved.MatchedRuleID != base.ID {
					t.Fatalf("resolved decision: %+v", resolved)
				}
				data, _ := json.Marshal(resolved)
				t.Logf("runtime decision %s", data)
			} else {
				if err == nil || dials != 0 {
					t.Fatal("missing runtime denial")
				}
				if tc.reason != "" {
					d := trace.ProviderPolicy()
					if d == nil || d.Reason != tc.reason {
						t.Fatalf("actual policy reason: %+v", d)
					}
				}
				found := false
				for _, stage := range trace.Stages() {
					if stage.Name == tc.stage && (stage.Status == "Blocked" || stage.Status == "Failed") {
						found = true
					}
				}
				if !found {
					t.Fatalf("failure stage: %+v", trace.Stages())
				}
			}
			data, _ := json.Marshal(struct {
				Static NetworkDecision
				Policy *secrets.ProviderPolicyDiagnostic
				Stages []secrets.ConnectionStage
			}{before, trace.ProviderPolicy(), trace.Stages()})
			t.Logf("evidence %s", data)
			if tc.allowed {
				// Disabling public eligibility revokes a reused client before the next dial.
				if tc.runtimeMode {
					policies.authorization.AllowPublicHostnames = false
					response, err = client.Do(request)
					if response != nil {
						response.Body.Close()
					}
					if err == nil || dials != 1 {
						t.Fatal("disabled public eligibility retained authorization")
					}
					policies.authorization.AllowPublicHostnames = true
				}
				// A policy update must invalidate authorization even on a reused client.
				policies.rules = nil
				response, err = client.Do(request)
				if response != nil {
					response.Body.Close()
				}
				if err == nil || dials != 1 {
					t.Fatal("revoked grant retained authorization")
				}
				policies.rules = []NetworkRule{rule}
				// The same client must resolve again and fail closed after rebinding.
				resolver.addresses = []netip.Addr{netip.MustParseAddr("169.254.169.254")}
				response, err = client.Do(request)
				if response != nil {
					response.Body.Close()
				}
				if err == nil || dials != 1 || resolver.calls != 2 {
					t.Fatal("DNS rebinding reused old authorization")
				}
			}
		})
	}
}
