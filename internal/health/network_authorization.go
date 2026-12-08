package health

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/company/service-registry/internal/address"
)

const (
	DeploymentManaged = "deployment-managed"
	RuntimeManaged    = "runtime-managed"
)

// NetworkDeployment is immutable process configuration. It is never populated
// from an administrator's HTTP request or a distributed execution request.
type NetworkDeployment struct {
	CeilingDeclared bool     `json:"-"`
	AutomaticMode   bool     `json:"-"`
	ManagementMode  string   `json:"managementMode"`
	CeilingEnabled  bool     `json:"ceilingEnabled"`
	CeilingNetworks []string `json:"ceilingNetworks"`
}

type NetworkBootstrap struct {
	Deployment      NetworkDeployment
	LegacyNetworks  []string
	LegacyInherited bool
}

func (e *Executor) NetworkBootstrap() NetworkBootstrap {
	b := NetworkBootstrap{LegacyNetworks: []string{}, LegacyInherited: !e.boundaryOnly}
	if e.networkDeployment != nil {
		b.Deployment = *e.networkDeployment
	} else {
		b.Deployment.ManagementMode = DeploymentManaged
	}
	for _, p := range e.prefixes {
		b.LegacyNetworks = append(b.LegacyNetworks, p.String())
	}
	return b
}

type ManagedNetwork struct {
	ID          string    `json:"id"`
	Network     string    `json:"network"`
	Description string    `json:"description"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"createdAtUtc"`
	CreatedBy   string    `json:"createdBy"`
	UpdatedAt   time.Time `json:"updatedAtUtc"`
	UpdatedBy   string    `json:"updatedBy"`
}

// NetworkAuthorization is one document on the existing policy revision row.
// An absent document is uninitialized; a present empty Networks list is an
// intentional empty configuration, never an invitation to bootstrap again.
type NetworkAuthorization struct {
	OperatorCeilingRecorded bool             `json:"operatorCeilingRecorded"`
	ManagementMode          string           `json:"managementMode"`
	Networks                []ManagedNetwork `json:"networks"`
	AllowPublicHostnames    bool             `json:"allowPublicHostnames"`
	LegacyImported          bool             `json:"legacyImported"`
}

func NormalizeManagedNetworks(networks []ManagedNetwork) error {
	if len(networks) > 256 {
		return errors.New("Up to 256 managed networks are supported.")
	}
	seen := map[string]bool{}
	ids := map[string]bool{}
	for i := range networks {
		n := &networks[i]
		raw := strings.TrimSpace(n.Network)
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			ip, e := netip.ParseAddr(raw)
			if e != nil || ip.Zone() != "" || ip.Is4In6() {
				return fmt.Errorf("Network %d: enter an IPv4/IPv6 CIDR or individual address.", i+1)
			}
			p = netip.PrefixFrom(ip, ip.BitLen())
		}
		if p.Addr().Is4In6() {
			return fmt.Errorf("Network %d: use the native IPv4 representation.", i+1)
		}
		n.Network = p.Masked().String()
		n.Description = strings.TrimSpace(n.Description)
		if len(n.Description) > 1000 || seen[n.Network] || n.ID != "" && ids[n.ID] {
			return fmt.Errorf("Network %d: descriptions must be within 1,000 characters and networks and identifiers must be unique.", i+1)
		}
		seen[n.Network] = true
		if n.ID != "" {
			ids[n.ID] = true
		}
	}
	return nil
}

func ManagedNetworkWarnings(networks []ManagedNetwork) []string {
	warnings := []string{}
	for i, n := range networks {
		p, err := netip.ParsePrefix(n.Network)
		if err != nil || !n.Enabled {
			continue
		}
		if p.Addr().Is4() && p.Bits() < 24 || p.Addr().Is6() && p.Bits() < 64 {
			warnings = append(warnings, fmt.Sprintf("%s is a broad eligibility range. Explicit policies and mandatory restrictions still apply.", n.Network))
		}
		for _, other := range networks[:i] {
			q, e := netip.ParsePrefix(other.Network)
			if e == nil && other.Enabled && p.Overlaps(q) {
				warnings = append(warnings, fmt.Sprintf("%s overlaps %s. Both entries retain their configured meaning.", n.Network, other.Network))
			}
		}
	}
	return warnings
}

func (a NetworkAuthorization) Contains(ip netip.Addr) bool {
	return slices.ContainsFunc(a.Networks, func(n ManagedNetwork) bool {
		p, err := netip.ParsePrefix(n.Network)
		return err == nil && n.Enabled && p.Contains(ip.Unmap())
	})
}

func AuthorizationExpands(before, after NetworkAuthorization) bool {
	if after.AllowPublicHostnames && !before.AllowPublicHostnames {
		return true
	}
	for _, n := range after.Networks {
		if !n.Enabled {
			continue
		}
		p, _ := netip.ParsePrefix(n.Network)
		covered := slices.ContainsFunc(before.Networks, func(old ManagedNetwork) bool {
			q, err := netip.ParsePrefix(old.Network)
			return err == nil && old.Enabled && q.Bits() <= p.Bits() && q.Contains(p.Addr())
		})
		if !covered {
			return true
		}
	}
	return false
}

// A global-unicast bit alone is insufficient: shared space, documentation,
// benchmarking, transition, loopback and metadata addresses are not public
// eligibility. Network membership remains independently configurable.
var nonPublicHostnameRanges = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("3fff::/20"), netip.MustParsePrefix("fec0::/10"),
}

func publicHostnameAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsValid() && (!ip.Is6() || netip.MustParsePrefix("2000::/3").Contains(ip)) && ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback() && address.ProtectedAddressReason(ip) == "" && !slices.ContainsFunc(nonPublicHostnameRanges, func(p netip.Prefix) bool { return p.Contains(ip) })
}

func exactHostnameGrant(c ConnectionScope, r NetworkRule, now time.Time) bool {
	if _, err := netip.ParseAddr(c.Host); err == nil {
		return false
	}
	if r.Action != "Allow" || r.DestinationType != "Hostname" || r.Destination != c.Host || r.Protocol != c.Protocol || r.Source != c.Source || !r.scopeMatches(c, now) {
		return false
	}
	if _, err := normalizeHost(r.Destination); err != nil {
		return false
	}
	if c.Protocol == "secret-provider-https" {
		return providerRuleMatches(c, r, now)
	}
	return true
}

func (e *Executor) runtimeManaged(s PolicySnapshot) bool {
	return e.networkDeployment != nil && e.networkDeployment.ManagementMode == RuntimeManaged && s.Authorization != nil && s.Authorization.ManagementMode == RuntimeManaged
}

// Administration and execution observe the same validated, revisioned snapshot.
// The public error does not include persistence or deployment internals.
func (e *Executor) CurrentNetworkPolicy(ctx context.Context) (PolicySnapshot, error) {
	if e.invalidPolicy {
		return PolicySnapshot{}, ErrNetworkPolicyUnavailable
	}
	s, err := e.snapshot(ctx)
	if err != nil {
		return PolicySnapshot{}, ErrNetworkPolicyUnavailable
	}
	return s, nil
}

func (e *Executor) validateAuthorization(s PolicySnapshot) error {
	if e.networkDeployment == nil {
		return nil
	} // Installed/offline executors keep their local contract.
	if s.Authorization == nil {
		if e.networkDeployment.ManagementMode == RuntimeManaged {
			return ErrNetworkPolicyUnavailable
		}
		return nil
	}
	if s.Authorization.ManagementMode != e.networkDeployment.ManagementMode {
		return ErrNetworkPolicyUnavailable
	}
	copy := append([]ManagedNetwork{}, s.Authorization.Networks...)
	if err := NormalizeManagedNetworks(copy); err != nil {
		return ErrNetworkPolicyUnavailable
	}
	for i, n := range copy {
		if n.Network != s.Authorization.Networks[i].Network {
			return ErrNetworkPolicyUnavailable
		}
	}
	return nil
}
