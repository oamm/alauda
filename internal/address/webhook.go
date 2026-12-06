package address

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// WebhookTarget binds one exact HTTPS endpoint to a deployment-selected address.
func WebhookTarget(raw, ip string) (hostport, dialAddress string, err error) {
	invalid := errors.New("alert target requires an exact HTTPS URL and a permitted canonical IP")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || strings.ContainsAny(raw, "#%\\") || u.String() != raw {
		return "", "", invalid
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return "", "", invalid
	}
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Is4In6() || !a.IsGlobalUnicast() || ProtectedAddressReason(a) != "" || a.IsLoopback() {
		return "", "", invalid
	}
	if literal, err := netip.ParseAddr(u.Hostname()); err == nil && literal != a {
		return "", "", invalid
	}
	return net.JoinHostPort(u.Hostname(), port), net.JoinHostPort(a.String(), port), nil
}
