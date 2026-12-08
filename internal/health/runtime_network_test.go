package health

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

type runtimePolicyFixture struct {
	snapshot PolicySnapshot
	err      error
}

func (p *runtimePolicyFixture) NetworkPolicy(context.Context) (PolicySnapshot, error) {
	return p.snapshot, p.err
}

func TestRuntimeNetworkAuthorizationLayers(t *testing.T) {
	base := NetworkRule{ID: "infisical", Name: "Infisical", Action: "Allow", DestinationType: "Hostname", Destination: "us.infisical.com", Ports: "443", Protocol: "secret-provider-https", EnvironmentID: All, ServiceID: All, Source: "Core", Enabled: true}
	for _, tc := range []struct {
		name, ip, reason                                                                                                       string
		public, network, disabledNetwork, deny, ceiling, emptyCeiling, defaultAllow, noRule, health, missingState, badSnapshot bool
		modify                                                                                                                 func(*NetworkRule)
	}{
		{name: "original restriction before opt in", ip: "100.61.160.33", reason: "PublicHostnameAuthorizationDisabled"},
		{name: "exact public hostname", ip: "100.61.160.33", public: true, reason: "DestinationAllowed"},
		{name: "second public address", ip: "44.213.29.96", public: true, reason: "DestinationAllowed"},
		{name: "private without network", ip: "192.168.0.109", public: true, reason: "ManagedNetworkDenied"},
		{name: "private explicitly eligible", ip: "192.168.0.109", network: true, reason: "DestinationAllowed"},
		{name: "disabled managed network", ip: "192.168.0.109", network: true, disabledNetwork: true, reason: "ManagedNetworkDenied"},
		{name: "protected metadata", ip: "169.254.169.254", public: true, reason: "ExplicitDenyRule"},
		{name: "mapped metadata", ip: "::ffff:169.254.169.254", public: true, reason: "ExplicitDenyRule"},
		{name: "protected IPv6", ip: "fd00:ec2::254", public: true, reason: "ExplicitDenyRule"},
		{name: "loopback", ip: "127.0.0.1", public: true, reason: "AddressRangeDenied"},
		{name: "CGNAT", ip: "100.64.0.0", public: true, reason: "ManagedNetworkDenied"},
		{name: "outside CGNAT lower", ip: "100.63.255.255", public: true, reason: "DestinationAllowed"},
		{name: "inside CGNAT upper", ip: "100.127.255.255", public: true, reason: "ManagedNetworkDenied"},
		{name: "outside CGNAT upper", ip: "100.128.0.0", public: true, reason: "DestinationAllowed"},
		{name: "documentation address", ip: "192.0.2.1", public: true, reason: "ManagedNetworkDenied"},
		{name: "private IPv6", ip: "fd00::1", public: true, reason: "ManagedNetworkDenied"},
		{name: "public IPv6", ip: "2606:4700:4700::1111", public: true, reason: "DestinationAllowed"},
		{name: "Deny precedes public eligibility", ip: "100.61.160.33", public: true, deny: true, reason: "ExplicitDenyRule"},
		{name: "Deny precedes managed eligibility", ip: "192.168.0.109", network: true, deny: true, reason: "ExplicitDenyRule"},
		{name: "external ceiling", ip: "100.61.160.33", public: true, ceiling: true, reason: "ExternalDeploymentDenied"},
		{name: "explicitly empty ceiling", ip: "100.61.160.33", public: true, ceiling: true, emptyCeiling: true, reason: "ExternalDeploymentDenied"},
		{name: "no matching public Allow", ip: "100.61.160.33", public: true, noRule: true, reason: "NoMatchingAllowRule"},
		{name: "Default allow outside eligibility", ip: "100.61.160.33", health: true, defaultAllow: true, noRule: true, reason: "ManagedNetworkDenied"},
		{name: "Default allow inside eligibility", ip: "192.168.0.109", health: true, network: true, defaultAllow: true, noRule: true, reason: "DefaultAllow"},
		{name: "network membership is not permission", ip: "192.168.0.109", health: true, network: true, noRule: true, reason: "NoMatchingAllowRule"},
		{name: "empty list is not permission", ip: "192.168.0.109", health: true, defaultAllow: true, noRule: true, reason: "ManagedNetworkDenied"},
		{name: "incorrect purpose", ip: "100.61.160.33", public: true, modify: func(r *NetworkRule) { r.Protocol = "https" }, reason: "NoMatchingAllowRule"},
		{name: "incorrect port", ip: "100.61.160.33", public: true, modify: func(r *NetworkRule) { r.Ports = "8443" }, reason: "NoMatchingAllowRule"},
		{name: "incorrect environment", ip: "100.61.160.33", public: true, modify: func(r *NetworkRule) { r.EnvironmentID = "production" }, reason: "NoMatchingAllowRule"},
		{name: "service scope", ip: "100.61.160.33", public: true, modify: func(r *NetworkRule) { r.ServiceID = "unrelated" }, reason: "NoMatchingAllowRule"},
		{name: "source mismatch", ip: "100.61.160.33", public: true, modify: func(r *NetworkRule) { r.Source = "Agent" }, reason: "NoMatchingAllowRule"},
		{name: "disabled rule", ip: "100.61.160.33", public: true, modify: func(r *NetworkRule) { r.Enabled = false }, reason: "NoMatchingAllowRule"},
		{name: "expired rule", ip: "100.61.160.33", public: true, modify: func(r *NetworkRule) { past := time.Now().Add(-time.Hour); r.ExpiresAt = &past }, reason: "NoMatchingAllowRule"},
		{name: "wildcard hostname", ip: "100.61.160.33", public: true, modify: func(r *NetworkRule) { r.Destination = "*.infisical.com" }, reason: "NoMatchingAllowRule"},
		{name: "wildcard protocol is not public eligibility", ip: "100.61.160.33", public: true, health: true, modify: func(r *NetworkRule) { r.Protocol = All }, reason: "ManagedNetworkDenied"},
		{name: "wildcard source is not public eligibility", ip: "100.61.160.33", public: true, health: true, modify: func(r *NetworkRule) { r.Source = All }, reason: "ManagedNetworkDenied"},
		{name: "missing persisted configuration", ip: "100.61.160.33", public: true, missingState: true, reason: "PolicyConfigurationError"},
		{name: "invalid persisted configuration", ip: "100.61.160.33", public: true, badSnapshot: true, reason: "PolicyConfigurationError"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rule := base
			scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: base.Destination, Port: 443, Protocol: base.Protocol}, EnvironmentID: "dev", Source: "Core"}
			if tc.health {
				rule.Protocol = "https"
				scope.Protocol = "https"
				scope.ServiceID = "service"
			}
			if tc.modify != nil {
				tc.modify(&rule)
			}
			a := &NetworkAuthorization{ManagementMode: RuntimeManaged, Networks: []ManagedNetwork{}, AllowPublicHostnames: tc.public}
			if tc.network {
				a.Networks = []ManagedNetwork{{ID: "private", Network: "192.168.0.109/32", Enabled: !tc.disabledNetwork}}
			}
			if tc.badSnapshot {
				a.Networks = append(a.Networks, ManagedNetwork{Network: "bad", Enabled: true})
			}
			if tc.missingState {
				a = nil
			}
			s := PolicySnapshot{Version: "8", DefaultAction: "Deny", Authorization: a, Rules: []NetworkRule{rule}}
			if tc.noRule {
				s.Rules = nil
			}
			if tc.defaultAllow {
				s.DefaultAction = "Allow"
			}
			if tc.deny {
				deny := base
				deny.Action = "Deny"
				deny.ID = "explicit-deny"
				deny.Protocol = "https"
				s.Rules = append(s.Rules, deny)
			}
			d := &NetworkDeployment{ManagementMode: RuntimeManaged, CeilingEnabled: tc.ceiling}
			if tc.ceiling && !tc.emptyCeiling {
				d.CeilingNetworks = []string{"192.168.0.109/32"}
			}
			e := NewPolicyExecutor(TargetPolicy{Networks: []string{"192.168.0.109/32"}, NetworkSecurity: d, Provider: &runtimePolicyFixture{snapshot: s}})
			trace := newPolicyTrace()
			got := e.evaluateConnection(scope, netip.MustParseAddr(tc.ip), s, time.Now(), trace)
			got.Trace = trace
			want := "Denied"
			if tc.reason == "DestinationAllowed" || tc.reason == "DefaultAllow" {
				want = "Allowed"
			}
			if got.ReasonCode != tc.reason || got.Decision != want {
				t.Fatalf("got %+v, want %s/%s", got, want, tc.reason)
			}
			raw, _ := json.Marshal(got)
			t.Log(string(raw))
		})
	}
}

func TestRuntimeStaticCandidatesAndUnavailablePolicy(t *testing.T) {
	rule := NetworkRule{ID: "candidate", Name: "Infisical", Action: "Allow", DestinationType: "Hostname", Destination: "us.infisical.com", Ports: "443", Protocol: "secret-provider-https", EnvironmentID: All, ServiceID: All, Source: "Core", Enabled: true}
	p := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "8", Authorization: &NetworkAuthorization{ManagementMode: RuntimeManaged, Networks: []ManagedNetwork{}, AllowPublicHostnames: true}, Rules: []NetworkRule{rule}}}
	e := NewPolicyExecutor(TargetPolicy{NetworkSecurity: &NetworkDeployment{ManagementMode: RuntimeManaged}, Provider: p})
	e.resolver = &connectivityResolver{err: errors.New("static evaluation must not resolve")}
	c := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: rule.Destination, Port: 443, Protocol: rule.Protocol}, EnvironmentID: All, Source: "Core"}
	d, err := e.ExplainPolicy(t.Context(), c)
	if err != nil || d.Decision != "Indeterminate" || d.ReasonCode != "ResolutionRequired" || d.CandidateRuleID != rule.ID || d.MatchedRuleID != "" {
		t.Fatalf("candidate: %+v %v", d, err)
	}
	p.err = errors.New("controlled snapshot failure")
	if _, err = e.ExplainPolicy(t.Context(), c); !errors.Is(err, ErrNetworkPolicyUnavailable) {
		t.Fatal("snapshot failure did not fail closed", err)
	}
	p.err = nil
	c.Source = "Agent"
	if _, err = e.ExplainPolicy(t.Context(), c); err == nil {
		t.Fatal("provider through Agent accepted")
	}
}

func TestRuntimeAgentEligibilityKeepsIndependentLocalLimits(t *testing.T) {
	rule := NetworkRule{ID: "agent-grant", Name: "Agent TCP", Action: "Allow", DestinationType: "IP", Destination: "192.168.0.109", Ports: "443", Protocol: "tcp", EnvironmentID: "dev", ServiceID: All, Source: "Agent", Enabled: true}
	p := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "8", DefaultAction: "Deny", Rules: []NetworkRule{rule}, Authorization: &NetworkAuthorization{ManagementMode: RuntimeManaged, Networks: []ManagedNetwork{{ID: "private", Network: "192.168.0.109/32", Enabled: true}}}}}
	e := NewPolicyExecutor(TargetPolicy{Provider: p, NetworkSecurity: &NetworkDeployment{ManagementMode: RuntimeManaged}})
	scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: rule.Destination, Port: 443, Protocol: "tcp"}, EnvironmentID: "dev", ServiceID: "service", Source: "Agent"}
	d, err := e.ExplainPolicy(t.Context(), scope)
	if err != nil || d.Decision != "Allowed" || policyStageByLayer(d.Trace, newPolicyTrace()[traceLocal].Layer).Status != "Indeterminate" {
		t.Fatalf("central preflight incorrectly proves local authorization: %+v %v", d, err)
	}
	local := NewPolicyExecutor(TargetPolicy{Provider: &testPolicyProvider{rules: []NetworkRule{rule}}, Networks: []string{"10.0.0.0/24"}, BoundaryOnly: true})
	d, err = local.ExplainPolicy(t.Context(), scope)
	if err != nil || d.Decision != "Denied" {
		t.Fatal("Core eligibility broadened independent local limits", d, err)
	}
	p.snapshot.Authorization.Networks[0].Enabled = false
	p.snapshot.Version = "9"
	d, err = e.ExplainPolicy(t.Context(), scope)
	if err != nil || d.ReasonCode != "ManagedNetworkDenied" || d.Version != "9" {
		t.Fatal("Agent preflight retained revoked central eligibility", d, err)
	}
	p.err = errors.New("controlled unavailable revision")
	if _, err = e.ExplainPolicy(t.Context(), scope); !errors.Is(err, ErrNetworkPolicyUnavailable) {
		t.Fatal("Agent preflight accepted unavailable policy", err)
	}
}

func TestInvalidExternalDeclarationAndCanonicalFence(t *testing.T) {
	p := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "8", Authorization: &NetworkAuthorization{ManagementMode: RuntimeManaged, Networks: []ManagedNetwork{{Network: "192.168.0.0/24", Enabled: true}}}}}
	bad := NewPolicyExecutor(TargetPolicy{Provider: p, NetworkSecurity: &NetworkDeployment{ManagementMode: RuntimeManaged, CeilingEnabled: false, CeilingNetworks: []string{"192.168.0.0/24"}}})
	if _, err := bad.CurrentNetworkPolicy(t.Context()); !errors.Is(err, ErrNetworkPolicyUnavailable) {
		t.Fatal("contradictory ceiling became unrestricted", err)
	}
	a := NewPolicyExecutor(TargetPolicy{NetworkSecurity: &NetworkDeployment{ManagementMode: RuntimeManaged, CeilingEnabled: true, CeilingNetworks: []string{"192.168.0.109/24", "192.168.0.0/24"}}})
	b := NewPolicyExecutor(TargetPolicy{NetworkSecurity: &NetworkDeployment{ManagementMode: RuntimeManaged, CeilingEnabled: true, CeilingNetworks: []string{"192.168.0.0/24"}}})
	if a.DeploymentFingerprint() != b.DeploymentFingerprint() {
		t.Fatal("semantically identical ceilings have different deployment fences")
	}
}

func TestPreviewUsesEffectiveRuntimeBoundary(t *testing.T) {
	rule := NetworkRule{ID: "infisical", Name: "Infisical", Action: "Allow", DestinationType: "Hostname", Destination: "us.infisical.com", Ports: "443", Protocol: "secret-provider-https", EnvironmentID: All, ServiceID: All, Source: "Core", Enabled: true}
	for _, enabled := range []bool{false, true} {
		a := &NetworkAuthorization{ManagementMode: RuntimeManaged, Networks: []ManagedNetwork{}, AllowPublicHostnames: enabled}
		snapshot := PolicySnapshot{Version: "8", DefaultAction: "Deny", Authorization: a, Rules: []NetworkRule{rule}}
		e := NewPolicyExecutor(TargetPolicy{Networks: []string{"192.168.0.109/32"}, NetworkSecurity: &NetworkDeployment{ManagementMode: RuntimeManaged, CeilingDeclared: true}, Provider: &runtimePolicyFixture{snapshot: snapshot}})
		warnings, err := e.PreviewNetworkRule(context.Background(), rule)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, w := range warnings {
			if w == "External deployment restrictions remain enforced." {
				t.Fatal("legacy bootstrap misreported as ceiling")
			}
			if w == "This rule may authorize dynamically resolved public addresses. Mandatory protections and explicit denials remain enforced." {
				found = true
			}
		}
		if found != enabled {
			t.Fatalf("hostname preview mismatch: %v", warnings)
		}
	}
}

func TestRedisHostnameDiagnosticsAndRuntimeEligibility(t *testing.T) {
	rule := NetworkRule{ID: "redis", Name: "redis", Origin: "Custom", Action: "Allow", DestinationType: "Hostname", Destination: "creative-sunfish-19514.upstash.io", Ports: "6379", Protocol: "redis", EnvironmentID: All, ServiceID: "redis-service", Source: "Core", Enabled: true}
	for _, tc := range []struct {
		name, attribute string
		change          func(*NetworkRule)
		protocol        string
		matched         bool
	}{
		{name: "exact Redis", protocol: "redis", matched: true},
		{name: "HTTPS mismatch", protocol: "https", attribute: "Protocol"},
		{name: "port", protocol: "redis", attribute: "Port", change: func(r *NetworkRule) { r.Ports = "6380" }},
		{name: "service", protocol: "redis", attribute: "Service", change: func(r *NetworkRule) { r.ServiceID = "other" }},
		{name: "environment", protocol: "redis", attribute: "Environment", change: func(r *NetworkRule) { r.EnvironmentID = "other" }},
		{name: "source", protocol: "redis", attribute: "Execution source", change: func(r *NetworkRule) { r.Source = "Agent" }},
		{name: "disabled", protocol: "redis", attribute: "Rule status", change: func(r *NetworkRule) { r.Enabled = false }},
		{name: "expired", protocol: "redis", attribute: "Expiration", change: func(r *NetworkRule) { past := time.Now().Add(-time.Hour); r.ExpiresAt = &past }},
		{name: "legacy Core wildcard", protocol: "redis", attribute: "Public hostname grant", matched: true, change: func(r *NetworkRule) { r.Source = All }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := rule
			if tc.change != nil {
				tc.change(&r)
			}
			p := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "1", DefaultAction: "Deny", Rules: []NetworkRule{r}, Authorization: &NetworkAuthorization{ManagementMode: RuntimeManaged, AllowPublicHostnames: true}}}
			e := NewPolicyExecutor(TargetPolicy{NetworkSecurity: &NetworkDeployment{ManagementMode: RuntimeManaged}, Provider: p})
			resolver := &connectivityResolver{}
			e.resolver = resolver
			e.dialContext = func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("offline evaluation dialed")
				return nil, nil
			}
			c := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: strings.ToUpper(rule.Destination) + ".", Port: 6379, Protocol: tc.protocol}, ServiceID: rule.ServiceID, EnvironmentID: "prod", Source: "Core"}
			d, err := e.ExplainPolicy(t.Context(), c)
			if err != nil || resolver.calls != 0 || len(d.RuleDiagnostics) != 1 || d.RuleDiagnostics[0].Matched != tc.matched || d.Connectivity != "NotTested" {
				t.Fatalf("diagnostic: %+v %v", d, err)
			}
			if tc.attribute != "" {
				found := false
				for _, a := range d.RuleDiagnostics[0].Attributes {
					if a.Attribute == tc.attribute && a.Status == "Mismatch" {
						found = true
					}
				}
				if !found {
					t.Fatalf("missing mismatch: %+v", d)
				}
			}
			c.Host = rule.Destination
			runtime := e.evaluate(c, netip.MustParseAddr("44.213.29.96"), p.snapshot, time.Now())
			if tc.name == "exact Redis" {
				if d.StaticMatch != "Matched" || d.Authorization != "Pending runtime validation" || runtime.Decision != "Allowed" {
					t.Fatalf("exact hostname: %+v runtime %+v", d, runtime)
				}
			} else if runtime.Decision == "Allowed" {
				t.Fatal("mismatch broadened authorization", runtime)
			}
			p.snapshot.Version = "2"
			p.snapshot.Rules = nil
			next, err := e.ExplainPolicy(t.Context(), c)
			if err != nil || next.Version != "2" || next.StaticMatch != "Not matched" {
				t.Fatal("stale policy", next, err)
			}
		})
	}
}

func TestPublicRedisTLSUsesRedisPolicy(t *testing.T) {
	seed := httptest.NewTLSServer(http.NotFoundHandler())
	template := *seed.Certificate()
	template.DNSNames = []string{"redis.example.test"}
	key := seed.TLS.Certificates[0].PrivateKey
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, template.PublicKey, key)
	seed.Close()
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	roots := x509.NewCertPool()
	roots.AddCert(cert)
	listener := evidenceListener(t, &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}, func(c net.Conn) {
		c.SetDeadline(time.Now().Add(2 * time.Second))
		b := make([]byte, 14)
		if _, err := io.ReadFull(c, b); err == nil && string(b) == "*1\r\n$4\r\nPING\r\n" {
			io.WriteString(c, "+PONG\r\n")
		}
	})
	rule := NetworkRule{ID: "redis", Name: "Redis", Action: "Allow", DestinationType: "Hostname", Destination: "redis.example.test", Ports: "6379", Protocol: "redis", EnvironmentID: All, ServiceID: "redis", Source: "Core", Enabled: true}
	p := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: "1", DefaultAction: "Deny", Rules: []NetworkRule{rule}, Authorization: &NetworkAuthorization{ManagementMode: RuntimeManaged, AllowPublicHostnames: true}}}
	e := NewPolicyExecutor(TargetPolicy{Provider: p, NetworkSecurity: &NetworkDeployment{ManagementMode: RuntimeManaged}, TrustedRoots: roots})
	e.resolver = &staticResolver{addresses: []netip.Addr{netip.MustParseAddr("44.213.29.96")}}
	e.dialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != "44.213.29.96:6379" {
			t.Fatal("unvalidated dial", address)
		}
		c, err := (&net.Dialer{}).DialContext(ctx, "tcp", listener)
		if err != nil {
			return nil, err
		}
		return connectivityPeer{c, &net.TCPAddr{IP: net.ParseIP("44.213.29.96"), Port: 6379}}, nil
	}
	result := e.Execute(t.Context(), Target{Address: rule.Destination, Port: 6379, EnvironmentID: "prod", ServiceID: "redis", Check: &v1.HealthCheck{Id: "redis", Type: ParseProviderType("redis"), TimeoutSeconds: 2, Metadata: map[string]string{"tls": "true"}}})
	if !result.Success {
		t.Fatalf("Redis TLS failed: %s (%s)", result.ErrorMessage, result.ErrorType)
	}
}
