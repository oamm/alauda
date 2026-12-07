// Package servertls owns the HTTPS listener's server identity.
package servertls

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/company/service-registry/internal/address"
)

const (
	Auto               = "auto"
	Manual             = "manual"
	External           = "external"
	Disabled           = "disabled"
	DeploymentManaged  = "deployment"
	ApplicationManaged = "application"
)

type Options struct {
	Mode, Directory, CertFile, KeyFile string
	ActivationCAFile                   string
	Hosts                              []string
	AutoRenew                          bool
	Origins                            map[string]string
	RequireNative                      bool
	DelegationIssue                    string // reason Core could not infer administration from the bootstrap identities
	ApplicationManaged                 bool
	RequiredHosts                      []string
	Ingress                            Ingress
	activationTimeout                  time.Duration // tests use a short real deadline
}

func (o Options) NativeTLS() bool { return o.Mode == Auto || o.Mode == Manual }

// NormalizeHosts accepts exact DNS names and IP addresses, without wildcard or scoped IP syntax.
func NormalizeHosts(hosts []string) ([]string, error) {
	if len(hosts) == 0 || len(hosts) > 32 {
		return nil, errors.New("server.tlsHosts requires 1 to 32 DNS names or IP addresses")
	}
	result := make([]string, 0, len(hosts))
	for _, value := range hosts {
		host, err := address.NormalizeHost(value)
		if err != nil {
			return nil, errors.New("server.tlsHosts requires exact DNS names or IP addresses without ports or path")
		}
		if ip, err := netip.ParseAddr(host); err == nil {
			ip = ip.Unmap()
			if ip.IsUnspecified() || ip.IsMulticast() {
				return nil, errors.New("server.tlsHosts requires a specific unicast IP address")
			}
			host = ip.String()
		} else {
			host = strings.ToLower(strings.TrimSuffix(host, "."))
		}
		result = append(result, host)
	}
	slices.Sort(result)
	return slices.Compact(result), nil
}
