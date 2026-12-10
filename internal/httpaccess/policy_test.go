package httpaccess

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"testing"
)

func TestNormalizePrivateNetworks(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"192.168.0.109", "192.168.0.109/32"}, {"192.168.0.109/24", "192.168.0.0/24"},
		{"10.10.0.0/16", "10.10.0.0/16"}, {"172.16.0.25", "172.16.0.25/32"},
		{"fd00:1234::10", "fd00:1234::10/128"}, {"fd00:1234::10/64", "fd00:1234::/64"},
		{"::ffff:192.168.0.1", "192.168.0.1/32"}, {"::ffff:192.168.0.1/120", "192.168.0.0/24"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			got, err := Normalize([]string{tc.input}, PrivateOnly)
			if err != nil || !reflect.DeepEqual(got, []string{tc.want}) {
				t.Fatal(got, err)
			}
		})
	}
	for _, value := range []string{"0.0.0.0/0", "::/0", "8.8.8.8", "100.61.160.33", "100.64.0.0/10", "172.16.0.0/11", "192.168.0.0/15", "10.0.0.0/7", "fc00::/6", "2001:4860::/32", "127.0.0.1", "169.254.0.0/16", "fe80::/10", "ff00::/8", "fd00::1%eth0", "::ffff:10.0.0.1/80", "192.168.1.1:80", "010.0.0.1", "bad", "10.0.0.0/33"} {
		if _, err := Normalize([]string{value}, PrivateOnly); err == nil {
			t.Errorf("accepted %q", value)
		}
	}
	if _, err := Normalize([]string{"192.168.0.2/24", "192.168.0.1/24"}, PrivateOnly); err == nil {
		t.Fatal("canonical duplicates accepted")
	}
	if _, err := Normalize([]string{"192.168.0.0/24", "192.168.0.2/32"}, PrivateOnly); err != nil {
		t.Fatal("safe overlap rejected", err)
	}
}

func TestSharedNetworksRequireModeAndExplicitCIDRs(t *testing.T) {
	for _, value := range []string{"100.64.0.0/9", "100.128.0.1", "100.63.255.255", "::ffff:100.107.180.164/105", "::ffff:100.107.180.164/95", "0.0.0.0/0", "::/0", "127.0.0.1", "169.254.0.1", "224.0.0.1", "2001:db8::1", "8.8.8.8"} {
		if _, err := Normalize([]string{value}, PrivateAndShared); err == nil {
			t.Errorf("accepted %s", value)
		}
	}
	if _, err := Normalize([]string{"100.107.180.164"}, PrivateOnly); err == nil {
		t.Fatal("accepted shared source without opt-in")
	}
	p, err := (Policy{AllowHTTP: true, Mode: PrivateAndShared, Networks: []string{"::ffff:100.107.180.164", "100.64.5.1/24", "fd00::1"}}).Canonical()
	if err != nil || !reflect.DeepEqual(p.Networks, []string{"100.107.180.164/32", "100.64.5.0/24", "fd00::1/128"}) {
		t.Fatal(p, err)
	}
	if p.SourceNetworks()[0].Classification != sharedIPv4 || p.SourceNetworks()[2].Classification != uniqueLocalIPv6 {
		t.Fatal(p.SourceNetworks())
	}
	for ip, want := range map[string]string{"100.107.180.164": "", "::ffff:100.107.180.164": "", "100.64.5.4": "", "100.64.5.70": "", "100.107.180.165": "source_not_authorized", "8.8.8.8": "unsupported_source_classification"} {
		if got := p.denial(netip.MustParseAddr(ip)); got != want {
			t.Errorf("%s: got %s, want %s", ip, got, want)
		}
	}
	p.Mode = PrivateOnly
	if got := p.denial(netip.MustParseAddr("::ffff:100.107.180.164")); got != "shared_source_disabled" {
		t.Fatal("mapped peer bypassed mode", got)
	}
	p.AllowHTTP = false
	if got := p.denial(netip.MustParseAddr("100.107.180.164")); got != "http_disabled" {
		t.Fatal(got)
	}
}
func TestSourcePolicyBoundaries(t *testing.T) {
	p := Policy{AllowHTTP: true, Networks: []string{"192.168.0.0/24", "fd00:1234::/64", "172.16.0.25/32"}}
	for _, tc := range []struct {
		ip   string
		want bool
	}{{"192.168.0.0", true}, {"192.168.0.255", true}, {"192.168.1.0", false}, {"::ffff:192.168.0.42", true}, {"fd00:1234::1", true}, {"fd00:1235::1", false}, {"172.16.0.25", true}, {"172.16.0.26", false}, {"8.8.8.8", false}} {
		if got := p.Permits(netip.MustParseAddr(tc.ip)); got != tc.want {
			t.Error(tc.ip, got)
		}
	}
	p.AllowHTTP = false
	if p.Permits(netip.MustParseAddr("192.168.0.1")) {
		t.Fatal("disabled policy admitted")
	}
	p.AllowHTTP = true
	p.Networks = nil
	if p.Permits(netip.MustParseAddr("192.168.0.1")) {
		t.Fatal("empty allowlist admitted")
	}
}
func TestForwardingTrust(t *testing.T) {
	resolver, err := NewSourceResolver([]string{"10.1.0.0/24", "127.0.0.1/32"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, peer, xff, proto, want string }{
		{"direct ignores spoof", "203.0.113.4:50", "192.168.0.2", "https", "203.0.113.4"},
		{"direct ignores shared spoof", "203.0.113.4:50", "100.107.180.164", "http", "203.0.113.4"},
		{"direct private", "192.168.0.2:50", "8.8.8.8", "https", "192.168.0.2"},
		{"trusted proxy source", "127.0.0.1:50", "192.168.0.2", "http", "192.168.0.2"},
		{"trusted chain", "127.0.0.1:50", "192.168.0.2, 10.1.0.4", "http", "192.168.0.2"},
		{"first untrusted stops chain", "127.0.0.1:50", "192.168.0.2, 203.0.113.4", "http", "203.0.113.4"},
		{"proxy itself not client", "127.0.0.1:50", "", "http", ""},
		{"https cannot bypass", "127.0.0.1:50", "192.168.0.2", "https", ""},
		{"ambiguous scheme", "127.0.0.1:50", "192.168.0.2", "http,https", ""},
		{"ambiguous client", "127.0.0.1:50", "garbage", "http", ""},
		{"all proxies", "127.0.0.1:50", "10.1.0.4", "http", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "/api/v1/services", nil)
			r.RemoteAddr = tc.peer
			r.Header.Set("X-Forwarded-For", tc.xff)
			r.Header.Set("X-Forwarded-Proto", tc.proto)
			got, ok := resolver.Source(r)
			if tc.want == "" {
				if ok {
					t.Fatal("uncertain source accepted", got)
				}
			} else if !ok || got.String() != tc.want {
				t.Fatal(got, ok)
			}
		})
	}
	r := httptest.NewRequest("GET", "/api/v1/services", nil)
	r.RemoteAddr = "127.0.0.1:40"
	r.Header.Set("X-Forwarded-Proto", "http")
	r.Header.Add("X-Forwarded-For", "192.168.0.1")
	r.Header.Add("X-Forwarded-For", "192.168.0.2")
	if _, ok := resolver.Source(r); ok {
		t.Fatal("duplicate forwarding headers accepted")
	}
	r.Header.Set("X-Forwarded-For", "192.168.0.1")
	r.Header.Set("Forwarded", "for=192.168.0.1")
	if _, ok := resolver.Source(r); ok {
		t.Fatal("ambiguous forwarding formats accepted")
	}
}
func TestOperationIsolationAndFailClosed(t *testing.T) {
	resolver, _ := NewSourceResolver(nil)
	policy := Policy{AllowHTTP: true, Networks: []string{"192.168.0.0/24"}}
	unavailable := false
	called := false
	handler := resolver.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.Header.Get("Cookie") != "" {
			t.Error("browser cookie reached API")
		}
		w.WriteHeader(204)
	}), func(context.Context) (Policy, error) {
		if unavailable {
			return Policy{}, errors.New("fixture")
		}
		return policy, nil
	}, nil)
	for _, tc := range []struct {
		method, path string
		want         int
	}{
		{"GET", "/api/v1/services", 204}, {"GET", "/api/v1/environments/dev/services/api", 204},
		{"GET", "/api/v1/discovery/api/resolve", 204}, {"POST", "/api/v1/services/api/instances", 204},
		{"DELETE", "/api/v1/services/api/instances/one", 204}, {"POST", "/api/v1/health/reports", 204},
		{"GET", "/", 403}, {"GET", "/version", 403}, {"GET", "/status", 403}, {"GET", "/api/v1/settings/tls", 403},
		{"POST", "/api/v1/auth/login", 403}, {"GET", "/api/v1/settings/secret-groups", 403},
		{"POST", "/api/v1/agents/enroll", 403}, {"POST", "/api/v1/services", 403},
		{"GET", "/api/v1/environments/source/deletion", 403}, {"POST", "/api/v1/environments/source/delete", 403}, {"POST", "/api/v1/environments", 403}, {"POST", "/api/v1/services/api/instances/one/health-checks/check/run", 403},
		{"GET", "/api/v1/services/api/health-results", 403}, {"GET", "/api/v1/services/api/../settings", 403},
		{"GET", "/api/v1/discovery/a%2Fb", 403}, {"POST", "/registry.v1.RegistryService/Register", 403},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) {
			called = false
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.RemoteAddr = "192.168.0.1:45"
			r.Header.Set("Cookie", "session=fixture")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.want || (tc.want == 403 && called) {
				t.Fatal(w.Code, called)
			}
			if w.Header().Get("Location") != "" {
				t.Fatal("HTTP redirected")
			}
		})
	}
	// Same handler and unchanged connection context must see revocation and outages.
	policy.AllowHTTP = false
	r := httptest.NewRequest("GET", "/api/v1/services", nil)
	r.RemoteAddr = "192.168.0.1:45"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("revocation ignored")
	}
	policy.AllowHTTP = true
	unavailable = true
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("persistence outage bypass")
	}
}
