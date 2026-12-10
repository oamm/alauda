// Package httpaccess implements admission for the unencrypted registry listener.
// It does not authenticate callers or authorize registry resources.
package httpaccess

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/company/service-registry/internal/servertls"
)

type Policy struct {
	Revision  int64    `json:"revision"`
	AllowHTTP bool     `json:"allowHttp" yaml:"allowHttp"`
	Mode      string   `json:"sourceNetworkMode" yaml:"sourceNetworkMode"`
	Networks  []string `json:"allowedHttpNetworks" yaml:"allowedHttpNetworks"`
}

const (
	PrivateOnly      = "private-only"
	PrivateAndShared = "private-and-shared"
	privateIPv4      = "Private IPv4"
	uniqueLocalIPv6  = "Unique local IPv6"
	sharedIPv4       = "Shared IPv4"
)

var sourceRanges = []struct {
	prefix         netip.Prefix
	classification string
}{
	{netip.MustParsePrefix("10.0.0.0/8"), privateIPv4},
	{netip.MustParsePrefix("172.16.0.0/12"), privateIPv4},
	{netip.MustParsePrefix("192.168.0.0/16"), privateIPv4},
	{netip.MustParsePrefix("fc00::/7"), uniqueLocalIPv6},
	{netip.MustParsePrefix("100.64.0.0/10"), sharedIPv4},
}

func classify(p netip.Prefix) string {
	for _, boundary := range sourceRanges {
		if p.Bits() >= boundary.prefix.Bits() && boundary.prefix.Contains(p.Addr()) {
			return boundary.classification
		}
	}
	return ""
}

func (p Policy) Canonical() (Policy, error) {
	if p.Mode == "" {
		p.Mode = PrivateOnly
	}
	networks, err := Normalize(p.Networks, p.Mode)
	p.Networks = networks
	return p, err
}

// Normalize checks that each complete prefix fits an eligible range.
func Normalize(values []string, mode string) ([]string, error) {
	if mode != PrivateOnly && mode != PrivateAndShared {
		return nil, errors.New("Choose private-only or private-and-shared for the source network mode.")
	}
	if len(values) > 64 {
		return nil, errors.New("At most 64 source networks are supported.")
	}
	out := make([]string, 0, len(values))
	seen := map[string]bool{}
	for _, value := range values {
		raw := strings.TrimSpace(value)
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			ip, e := netip.ParseAddr(raw)
			if e != nil || ip.Zone() != "" {
				return nil, errors.New("Enter a valid IP address or CIDR network.")
			}
			ip = ip.Unmap()
			p = netip.PrefixFrom(ip, ip.BitLen())
		} else if p.Addr().Is4In6() {
			if p.Bits() < 96 {
				return nil, errors.New("An IPv4-mapped network must identify an IPv4 subnet.")
			}
			p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
		}
		p = p.Masked()
		switch classify(p) {
		case "":
			return nil, errors.New("The entire CIDR must be within a supported private or shared range. Use HTTPS for clients outside those ranges.")
		case sharedIPv4:
			if mode != PrivateAndShared {
				return nil, errors.New("This network belongs to RFC6598 shared IPv4 space. Select Private and shared networks or remove the shared CIDR.")
			}
		}
		canonical := p.String()
		if seen[canonical] {
			return nil, fmt.Errorf("Duplicate source network: %s.", canonical)
		}
		seen[canonical] = true
		out = append(out, canonical)
	}
	return out, nil
}

type SourceNetwork struct {
	CIDR           string `json:"cidr"`
	Classification string `json:"classification"`
}

// SourceNetworks describes the canonical CIDRs returned by the policy API.
func (p Policy) SourceNetworks() []SourceNetwork {
	out := make([]SourceNetwork, 0, len(p.Networks))
	for _, cidr := range p.Networks {
		prefix, err := netip.ParsePrefix(cidr)
		if err == nil {
			out = append(out, SourceNetwork{CIDR: cidr, Classification: classify(prefix)})
		}
	}
	return out
}

func (p Policy) Permits(ip netip.Addr) bool {
	return p.denial(ip) == ""
}

func (p Policy) denial(ip netip.Addr) string {
	if !p.AllowHTTP {
		return "http_disabled"
	}
	if p.Mode != "" && p.Mode != PrivateOnly && p.Mode != PrivateAndShared {
		return "policy_unavailable"
	}
	if !ip.IsValid() || ip.Zone() != "" {
		return "source"
	}
	ip = ip.Unmap()
	switch classify(netip.PrefixFrom(ip, ip.BitLen())) {
	case "":
		return "unsupported_source_classification"
	case sharedIPv4:
		if p.Mode != PrivateAndShared {
			return "shared_source_disabled"
		}
	}
	for _, raw := range p.Networks {
		prefix, err := netip.ParsePrefix(raw)
		if err == nil && prefix.Contains(ip) {
			return ""
		}
	}
	return "source_not_authorized"
}

var key = `[A-Za-z0-9_.-]{1,128}`
var readRoutes = regexp.MustCompile(`^/api/v1/(services(?:/` + key + `(?:/instances(?:/` + key + `(?:/endpoints)?)?)?)?|environments(?:/` + key + `(?:/services(?:/` + key + `)?)?)?|discovery/` + key + `(?:/resolve)?|health/status)$`)
var registerRoute = regexp.MustCompile(`^/api/v1/services/` + key + `/instances$`)
var deregisterRoute = regexp.MustCompile(`^/api/v1/services/` + key + `/instances/` + key + `$`)

// Eligible is an operation allowlist, not a prefix exemption.
func Eligible(r *http.Request) bool {
	if r.URL.RawPath != "" || strings.ContainsAny(r.URL.Path, "%\\") {
		return false
	}
	switch r.Method {
	case http.MethodGet:
		return readRoutes.MatchString(r.URL.Path)
	case http.MethodPost:
		return registerRoute.MatchString(r.URL.Path) || r.URL.Path == "/api/v1/health/reports"
	case http.MethodDelete:
		return deregisterRoute.MatchString(r.URL.Path)
	}
	return false
}

type SourceResolver struct{ proxies []netip.Prefix }

func NewSourceResolver(proxies []string) (SourceResolver, error) {
	if len(proxies) == 0 {
		return SourceResolver{}, nil
	}
	parsed, err := servertls.ParseTrustedProxies(proxies)
	return SourceResolver{proxies: parsed}, err
}
func (s SourceResolver) trusted(ip netip.Addr) bool {
	for _, p := range s.proxies {
		if p.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}
func (s SourceResolver) Source(r *http.Request) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || peer.Zone() != "" || peer.IsUnspecified() || peer.IsMulticast() {
		return netip.Addr{}, false
	}
	peer = peer.Unmap()
	if !s.trusted(peer) {
		return peer, true
	} // Untrusted forwarding headers are ignored.
	// This listener only admits original HTTP, never asserts verified external HTTPS.
	proto := r.Header.Values("X-Forwarded-Proto")
	chain := r.Header.Values("X-Forwarded-For")
	if len(proto) != 1 || proto[0] != "http" || len(chain) != 1 || len(chain[0]) > 4096 ||
		len(r.Header.Values("Forwarded")) != 0 || len(r.Header.Values("X-Real-IP")) != 0 {
		return netip.Addr{}, false
	}
	parts := strings.Split(chain[0], ",")
	if len(parts) == 0 || len(parts) > 32 {
		return netip.Addr{}, false
	}
	ips := make([]netip.Addr, len(parts))
	for j, part := range parts {
		ip, e := netip.ParseAddr(strings.TrimSpace(part))
		if e != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
			return netip.Addr{}, false
		}
		ips[j] = ip.Unmap()
	}
	for j := len(ips) - 1; j >= 0; j-- {
		if !s.trusted(peer) {
			return peer, true
		}
		peer = ips[j]
	}
	if s.trusted(peer) {
		return netip.Addr{}, false
	} // No independent client evidence.
	return peer, true
}

// Wrap reads the committed policy on every eligible request, including keep-alive.
// A persistence outage denies access instead of using a stale permissive cache.
func (s SourceResolver) Wrap(next http.Handler, load func(context.Context) (Policy, error), denied func(netip.Addr, int64, string)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		source, valid := s.Source(r)
		var revision int64
		reject := func(reason string) {
			if denied != nil {
				denied(source, revision, reason)
			}
			http.Error(w, "HTTP registry API access is denied.", http.StatusForbidden)
		}
		if !Eligible(r) {
			reject("route")
			return
		}
		if !valid {
			reject("source")
			return
		}
		read, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		policy, err := load(read)
		cancel()
		if err != nil {
			reject("policy_unavailable")
			return
		}
		revision = policy.Revision
		if reason := policy.denial(source); reason != "" {
			reject(reason)
			return
		}
		r = r.Clone(r.Context())
		r.Header.Del("Cookie")
		r.RemoteAddr = net.JoinHostPort(source.String(), "0")
		next.ServeHTTP(w, r)
	})
}
