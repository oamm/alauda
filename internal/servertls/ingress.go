package servertls

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/company/service-registry/internal/address"
)

// Ingress holds deployment-authorized public metadata. It never alters r.TLS.
type Ingress struct {
	origin  string
	host    string
	proxies []netip.Prefix
}

func NewIngress(mode, baseURL string, trustedProxies []string) (Ingress, error) {
	var ingress Ingress
	if baseURL != "" {
		parsed, err := url.Parse(baseURL)
		if err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") ||
			parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") ||
			strings.ContainsAny(baseURL, "?#\\%") {
			return ingress, errors.New("server.publicBaseURL must be an HTTP or HTTPS origin without a path, query or credentials")
		}
		host, ok := canonicalAuthority(parsed, parsed.Scheme)
		if !ok || (mode == External && parsed.Scheme != "https") {
			return ingress, errors.New("server.publicBaseURL must specify a valid host and use HTTPS in external mode")
		}
		ingress.host = host
		ingress.origin = parsed.Scheme + "://" + host
	}
	if mode != External {
		return ingress, nil
	}
	if ingress.origin == "" {
		return ingress, errors.New("external TLS requires an HTTPS public endpoint")
	}
	var err error
	ingress.proxies, err = ParseTrustedProxies(trustedProxies)
	return ingress, err
}

// ParseTrustedProxies validates the operator-owned proxy boundary shared by ingress listeners.
func ParseTrustedProxies(trustedProxies []string) ([]netip.Prefix, error) {
	var proxies []netip.Prefix
	if len(trustedProxies) == 0 || len(trustedProxies) > 64 {
		return nil, errors.New("external TLS requires 1 to 64 server.trustedProxies addresses or CIDRs")
	}
	for _, candidate := range trustedProxies {
		value := strings.TrimSpace(candidate)
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			ip, parseErr := netip.ParseAddr(value)
			if parseErr != nil || ip.Zone() != "" {
				return nil, errors.New("server.trustedProxies must contain valid proxy IP addresses or CIDRs")
			}
			ip = ip.Unmap()
			prefix = netip.PrefixFrom(ip, ip.BitLen())
		}
		if prefix.Bits() == 0 || prefix.Addr().Is4In6() || prefix.Addr().IsUnspecified() || prefix.Addr().IsMulticast() {
			return nil, errors.New("server.trustedProxies must name specific proxy addresses or networks")
		}
		proxies = append(proxies, prefix.Masked())
	}
	return proxies, nil
}

func canonicalAuthority(u *url.URL, scheme string) (string, bool) {
	host := strings.ToLower(u.Hostname())
	if address.ValidateHost(host) != nil || strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		host = ip.String()
	}
	if port := u.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return "", false
		}
		if (scheme != "https" || number != 443) && (scheme != "http" || number != 80) {
			return net.JoinHostPort(host, strconv.Itoa(number)), true
		}
	}
	if strings.Contains(host, ":") {
		return "[" + host + "]", true
	}
	return host, true
}

func (i Ingress) PublicBaseURL() string { return i.origin }

// HTTPHost only returns the authority of a deployment's explicit HTTP origin.
func (i Ingress) HTTPHost() string {
	if strings.HasPrefix(i.origin, "http://") {
		return i.host
	}
	return ""
}

func (i Ingress) TrustedProxies() []string {
	proxies := make([]string, 0, len(i.proxies))
	for _, prefix := range i.proxies {
		proxies = append(proxies, prefix.String())
	}
	return proxies
}

func (i Ingress) trustedPeer(remote string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || ip.Zone() != "" {
		return false
	}
	for _, prefix := range i.proxies {
		if prefix.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}

type externalIngressKey struct{}

func ExternalIngressVerified(ctx context.Context) bool {
	verified, _ := ctx.Value(externalIngressKey{}).(bool)
	return verified
}

func (i Ingress) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) &&
			(r.URL.Path == "/readyz" || r.URL.Path == "/healthz") {
			next.ServeHTTP(w, r)
			return
		}
		protocol := singletonHeader(r, "X-Forwarded-Proto")
		forwardedHost := singletonHeader(r, "X-Forwarded-Host")
		if !i.trustedPeer(r.RemoteAddr) || protocol != "https" || !i.matchesHost(forwardedHost) {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, "External TLS requires the configured HTTPS ingress.", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions &&
			len(r.Header.Values("Origin")) != 0 && singletonHeader(r, "Origin") != i.origin {
			http.Error(w, "Request origin does not match the configured HTTPS ingress.", http.StatusForbidden)
			return
		}
		r = r.WithContext(context.WithValue(r.Context(), externalIngressKey{}, true))
		r.Host = i.host
		if len(r.Header.Values("X-Forwarded-For")) != 0 {
			ip, err := netip.ParseAddr(singletonHeader(r, "X-Forwarded-For"))
			if err != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() {
				http.Error(w, "Invalid client address from HTTPS ingress.", http.StatusBadRequest)
				return
			}
			r.RemoteAddr = net.JoinHostPort(ip.Unmap().String(), "0")
		}
		next.ServeHTTP(w, r)
	})
}

func (i Ingress) matchesHost(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, "/?#\\@%") {
		return false
	}
	parsed, err := url.Parse("https://" + raw)
	if err != nil {
		return false
	}
	host, ok := canonicalAuthority(parsed, "https")
	return ok && host == i.host
}

func singletonHeader(r *http.Request, name string) string {
	values := r.Header.Values(name)
	if len(values) != 1 || strings.Contains(values[0], ",") {
		return ""
	}
	return strings.TrimSpace(values[0])
}
