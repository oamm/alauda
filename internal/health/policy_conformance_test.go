package health

import (
	"context"
	"crypto/x509"
	"encoding/json"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"testing"
	"time"
)

func TestSharedPolicyConformance(t *testing.T) {
	data, err := os.ReadFile("../../tests/fixtures/network-policy-conformance.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		DNSNames                               []string
		Name                                   string
		Context                                ConnectionScope
		Rules                                  []NetworkRule
		Authorization                          NetworkAuthorization
		Addresses                              []string
		Ceiling                                []string
		DefaultAction                          string
		Static, Reason, Runtime, RuntimeReason string
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, v := range cases {
		t.Run(v.Name, func(t *testing.T) {
			for i := range v.Rules {
				if err := NormalizeNetworkRule(&v.Rules[i]); err != nil {
					t.Fatal(err)
				}
			}
			snap := PolicySnapshot{Version: "conformance-1", DefaultAction: v.DefaultAction, Rules: v.Rules, Authorization: &v.Authorization}
			provider := &runtimePolicyFixture{snapshot: snap}
			deployment := &NetworkDeployment{ManagementMode: PolicyOnly, CeilingEnabled: v.Ceiling != nil, CeilingNetworks: v.Ceiling}
			e := NewPolicyExecutor(TargetPolicy{Provider: provider, NetworkSecurity: deployment, DNSNames: v.DNSNames})
			dns := &staticResolver{}
			e.resolver = dns
			explained, err := e.ExplainPolicy(t.Context(), v.Context)
			if err != nil {
				t.Fatal(err)
			}
			preflight, err := e.EvaluatePolicy(t.Context(), v.Context)
			if err != nil {
				t.Fatal(err)
			}
			if explained.Decision != v.Static || explained.ReasonCode != v.Reason || explained.DiagnosticPolicy != preflight.DiagnosticPolicy || dns.calls != 0 {
				t.Fatalf("static mismatch: %+v / %+v", explained, preflight)
			}
			ips := []netip.Addr{}
			for _, raw := range v.Addresses {
				ips = append(ips, netip.MustParseAddr(raw))
			}
			runtime := e.evaluateAddresses(v.Context, ips, snap, time.Now())
			if v.Context.Protocol == "dns" {
				runtime = e.evaluate(v.Context, netip.Addr{}, snap, time.Now())
			}
			if runtime.Decision != v.Runtime || runtime.ReasonCode != v.RuntimeReason || runtime.Version != snap.Version {
				t.Fatalf("runtime mismatch: %+v", runtime)
			}
			// The common evidence gate is used at initial admission, pre-dial and credential guards.
			for _, ips := range [][]netip.Addr{nil, {netip.Addr{}}} {
				if e.evaluateAddresses(v.Context, ips, snap, time.Now()).Decision != "Denied" {
					t.Fatal("missing evidence accepted")
				}
			}
		})
	}
}

func TestCoreAndInstalledExecutorConformance(t *testing.T) {
	for _, v := range []struct {
		name                                         string
		outside, peerMismatch, mixed, tls, untrusted bool
	}{
		{name: "permitted TCP"}, {name: "local network ceiling", outside: true}, {name: "peer substitution", peerMismatch: true}, {name: "mixed DNS", mixed: true}, {name: "trusted TLS", tls: true}, {name: "untrusted TLS", tls: true, untrusted: true},
	} {
		t.Run(v.name, func(t *testing.T) {
			policy := localTestPolicy(443)
			policy.Definition.Host = "fixture.example.test"
			if v.tls {
				policy.Definition.Host = "127.0.0.1"
				policy.Definition.Protocol = "tls"
				policy.Definition.Objective = LocalTLSVerification
			}
			local, err := NewLocalExecution(policy)
			if err != nil {
				t.Fatal(err)
			}
			if v.outside {
				policy.Networks = []string{"192.168.0.0/24"}
				local, err = NewLocalExecution(policy)
				if err != nil {
					t.Fatal(err)
				}
			}
			def := policy.Definition
			rule := NetworkRule{ID: def.ID, Name: "Installed local check", Action: "Allow", DestinationType: "Hostname", Destination: def.Host, Ports: "443", Protocol: def.Protocol, EnvironmentID: def.Environment, ServiceID: def.Service, Source: "Core", Enabled: true, Origin: "Deployment"}
			if _, err := netip.ParseAddr(def.Host); err == nil {
				rule.DestinationType = "IP"
			}
			provider := &runtimePolicyFixture{snapshot: PolicySnapshot{Version: local.Revisions().Policy, Rules: []NetworkRule{rule}}}
			core := NewPolicyExecutor(TargetPolicy{Networks: policy.Networks, Ports: []int{443}, BoundaryOnly: true, Provider: provider})
			calls := 0
			var fixture *httptest.Server
			if v.tls {
				fixture = httptest.NewTLSServer(http.NotFoundHandler())
				defer fixture.Close()
				if !v.untrusted {
					roots := x509.NewCertPool()
					roots.AddCert(fixture.Certificate())
					core.tlsRoots = roots
					local.engine.tlsRoots = roots
				}
			}
			dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
				calls++
				if v.outside || v.mixed {
					t.Fatal("denied destination dialed")
				}
				var c net.Conn
				if v.tls {
					var err error
					c, err = (&net.Dialer{}).DialContext(ctx, "tcp", fixture.Listener.Addr().String())
					if err != nil {
						return nil, err
					}
				} else {
					var other net.Conn
					c, other = net.Pipe()
					other.Close()
				}
				peer := net.ParseIP("127.0.0.1")
				if v.peerMismatch {
					peer = net.ParseIP("127.0.0.2")
				}
				return connectivityPeer{c, &net.TCPAddr{IP: peer, Port: 443}}, nil
			}
			ips := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
			if v.mixed {
				ips = append(ips, netip.MustParseAddr("169.254.169.254"))
			}
			core.resolver = &staticResolver{addresses: ips}
			local.engine.resolver = &staticResolver{addresses: ips}
			core.dialContext = dial
			local.engine.dialContext = dial
			target := local.target
			target.Source = "Core"
			actualCore := core.Execute(t.Context(), target)
			actualLocal, err := local.Run(t.Context(), localJob(local))
			if err != nil {
				t.Fatal(err)
			}
			var cd, ld Diagnostic
			if err = json.Unmarshal([]byte(actualCore.Metadata["diagnostics"]), &cd); err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal([]byte(actualLocal.Metadata["diagnostics"]), &ld); err != nil {
				t.Fatal(err)
			}
			if actualCore.Success != actualLocal.Success || cd.ReasonCode != ld.ReasonCode || cd.Policy == nil || ld.Policy == nil || *cd.Policy != *ld.Policy {
				t.Fatalf("Core/local divergence: %+v / %+v", cd, ld)
			}
			if cd.Policy.Version != local.Revisions().Policy {
				t.Fatal("untraceable policy")
			}
			if v.outside || v.mixed {
				if calls != 0 {
					t.Fatal("denied socket opened")
				}
			} else if calls != 2 {
				t.Fatal("permitted transports not exercised")
			}
			stale := localJob(local)
			stale.Policy = "changed"
			if _, err = local.Run(t.Context(), stale); err == nil {
				t.Fatal("stale policy accepted")
			}
		})
	}
}

func TestHealthContextKeepsApplicationProtocol(t *testing.T) {
	for _, v := range []struct {
		provider, protocol string
		config             map[string]string
	}{
		{"redis", "redis", map[string]string{TLSModeKey: TLSVerifyFull}}, {"postgres", "postgres", map[string]string{TLSModeKey: TLSVerifyFull}}, {"mysql", "mysql", nil},
		{"http", "https", map[string]string{"scheme": "https"}}, {"https", "https", nil}, {"tcp", "tcp", nil}, {"tls", "tls", nil},
		{"sql-server", "tcp", nil}, {"mongodb", "tcp", nil}, {"rabbitmq", "tcp", nil},
	} {
		t.Run(v.provider, func(t *testing.T) {
			c, err := HealthConnectionScope(Target{Check: &v1.HealthCheck{Type: ParseProviderType(v.provider), Metadata: v.config}, Address: "REDIS.EXAMPLE.TEST.", Port: 6379, Source: "Core", EnvironmentID: "env", ServiceID: "svc"})
			if err != nil || c.Protocol != v.protocol || c.Host != "redis.example.test" {
				t.Fatal("scope", c, err)
			}
		})
	}
}

// Keep an independent reference of the previous matching contract in tests only.
// This differential grid detects accidental broadening during consolidation.
func TestScopeMatchingDifferential(t *testing.T) {
	now := time.Now()
	past := now.Add(-time.Hour)
	legacy := func(r NetworkRule, c ConnectionScope) bool {
		if !r.Enabled || r.ExpiresAt != nil && !r.ExpiresAt.After(now) {
			return false
		}
		if c.Source == "Agent" && r.Action == "Allow" && r.Source != "Agent" {
			return false
		}
		if !(r.Protocol == All || r.Protocol == c.Protocol || r.Protocol == "https" && c.Protocol == "secret-provider-https" && r.Action == "Deny") || r.EnvironmentID != All && r.EnvironmentID != c.EnvironmentID || r.ServiceID != All && r.ServiceID != c.ServiceID || r.Source != All && r.Source != c.Source {
			return false
		}
		if c.Protocol == "dns" && c.Port == 0 {
			return r.Ports == All
		}
		ranges, _ := parsePorts(r.Ports)
		for _, p := range ranges {
			if int(c.Port) >= p.first && int(c.Port) <= p.last {
				return true
			}
		}
		return false
	}
	for _, action := range []string{"Allow", "Deny"} {
		for _, source := range []string{All, "Core", "Agent", localSource} {
			for _, protocol := range []string{All, "redis", "https", "secret-provider-https", "tcp", "tls", "dns"} {
				for _, port := range []string{All, "6379", "443", "6378-6380"} {
					for _, enabled := range []bool{true, false} {
						for _, expiry := range []*time.Time{nil, &past} {
							rule := NetworkRule{Action: action, Source: source, Protocol: protocol, Ports: port, Enabled: enabled, ExpiresAt: expiry, EnvironmentID: "env", ServiceID: "svc"}
							for _, cs := range []string{"Core", "Agent", localSource} {
								for _, cp := range []string{"redis", "https", "secret-provider-https", "tcp", "tls", "dns"} {
									for _, env := range []string{"env", "other"} {
										c := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Port: 6379, Protocol: cp}, EnvironmentID: env, ServiceID: "svc", Source: cs}
										if cp == "dns" {
											c.Port = 0
										}
										if rule.scopeMatches(c, now) != legacy(rule, c) || rule.scopeMatches(c, now) != rule.matchScope(c, now).matches() {
											t.Fatalf("matching drift: %+v / %+v", rule, c)
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
}

func TestSavedAndRuntimeTransportConformance(t *testing.T) {
	e := NewPolicyExecutor(TargetPolicy{Networks: []string{"192.168.0.0/24"}, MinimumTLSMode: TLSVerifyFull})
	target := Target{Address: "redis.example.test", Port: 6379, ServiceID: "svc", EnvironmentID: "env", Source: "Core", Check: &v1.HealthCheck{Type: ParseProviderType("redis"), TimeoutSeconds: 1, Metadata: map[string]string{TLSModeKey: TLSDisabled}}}
	e.resolver = &staticResolver{}
	e.dialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("transport restriction reached socket")
		return nil, nil
	}
	static, err := e.ExplainHealthPolicy(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	runtime := e.Execute(t.Context(), target)
	var actual Diagnostic
	if err = json.Unmarshal([]byte(runtime.Metadata["diagnostics"]), &actual); err != nil {
		t.Fatal(err)
	}
	if static.Decision != "Denied" || static.ReasonCode != "TransportPolicyDenied" || static.Phase != "Static" || actual.Policy == nil || actual.Policy.ReasonCode != static.ReasonCode || actual.Policy.Setting != static.Setting || actual.Policy.Phase != "Runtime" {
		t.Fatalf("transport drift %+v / %+v", static, actual)
	}
}
