package health

import (
	"context"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/company/service-registry/internal/address"
)

const (
	DeploymentManaged = "deployment-managed"
	RuntimeManaged    = "runtime-managed"
	PolicyOnly        = "policy-only"
)

// NetworkDeployment is immutable process configuration. It is never populated
// from an administrator's HTTP request or a distributed execution request.
type NetworkDeployment struct {
	PortsDeclared   bool     `json:"-"`
	CeilingDeclared bool     `json:"-"`
	ManagementMode  string   `json:"managementMode"`
	CeilingEnabled  bool     `json:"ceilingEnabled"`
	CeilingNetworks []string `json:"ceilingNetworks"`
}

type NetworkBootstrap struct {
	Deployment                    NetworkDeployment
	LegacyNetworks                []string
	LegacyInherited               bool
	PreviousRuntimeFingerprint    string
	PreviousDeploymentFingerprint string
	PreModeFingerprint            string
	OperatorPorts                 bool
}

func (e *Executor) NetworkBootstrap() NetworkBootstrap {
	b := NetworkBootstrap{OperatorPorts: len(e.ports) > 0, LegacyNetworks: []string{}, LegacyInherited: !e.boundaryOnly}
	if e.networkDeployment != nil {
		b.Deployment = *e.networkDeployment
		b.PreviousRuntimeFingerprint = e.fingerprintForMode(RuntimeManaged)
		b.PreviousDeploymentFingerprint = e.fingerprintForMode(DeploymentManaged)
		b.PreModeFingerprint = e.fingerprintForMode("")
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
	OperatorPortsRecorded   bool             `json:"operatorPortsRecorded,omitempty"`
	OperatorCeilingRecorded bool             `json:"operatorCeilingRecorded"`
	ManagementMode          string           `json:"managementMode"`
	Networks                []ManagedNetwork `json:"networks"`
	AllowPublicHostnames    bool             `json:"allowPublicHostnames"`
	HostnameScopesMigrated  bool             `json:"hostnameScopesMigrated,omitempty"`
	LegacyImported          bool             `json:"legacyImported"`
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
	}
	if s.Authorization == nil || s.Authorization.ManagementMode != PolicyOnly || len(s.Authorization.Networks) != 0 || s.Authorization.AllowPublicHostnames || s.DefaultAction != "Deny" {
		return ErrNetworkPolicyUnavailable
	}
	return nil
}

// ConsolidatedDestinations returns exact, narrower CIDRs for existing rules.
// A hostname/address conjunction or disjoint union cannot fit in one rule.
// Repeat the plan inside the revision transaction before writing anything.
func (s PolicySnapshot) ConsolidatedDestinations() (map[string]string, string) {
	if s.DefaultAction != "Deny" {
		return nil, "Review the inherited fallback and select Default deny before consolidation."
	}
	changes := make(map[string]string)
	old := s.Authorization
	if old == nil {
		old = &NetworkAuthorization{}
	}
	var enabled []netip.Prefix
	for _, network := range old.Networks {
		if !network.Enabled {
			continue
		}
		p, err := netip.ParsePrefix(network.Network)
		if err != nil {
			return nil, "Invalid legacy network configuration."
		}
		enabled = append(enabled, p)
	}
	now := time.Now()
	for _, r := range s.Rules {
		if r.Action == "Deny" || !r.Enabled || r.ExpiresAt != nil && !r.ExpiresAt.After(now) {
			continue
		}
		if r.DestinationType == "Hostname" {
			if old.AllowPublicHostnames && len(enabled) == 0 && r.Protocol != All && r.Source != All {
				continue
			}
		} else if dest, ok := singleNetworkIntersection(r, enabled); ok {
			if r.DestinationType == "CIDR" && dest.String() != r.Destination {
				changes[r.ID] = dest.String()
			}
			continue
		}
		return nil, fmt.Sprintf("Rule %s (%s) depends on legacy destination eligibility. Review its effective scope before consolidation.", r.Name, r.ID)
	}
	return changes, ""
}

func singleNetworkIntersection(rule NetworkRule, enabled []netip.Prefix) (netip.Prefix, bool) {
	dest, err := netip.ParsePrefix(rule.Destination)
	if ip, e := netip.ParseAddr(rule.Destination); e == nil {
		dest = netip.PrefixFrom(ip, ip.BitLen())
		err = nil
	}
	if err != nil {
		return netip.Prefix{}, false
	}
	var widest netip.Prefix
	for _, p := range enabled {
		if !p.Overlaps(dest) {
			continue
		}
		if p.Bits() <= dest.Bits() {
			return dest, true
		}
		if !widest.IsValid() || p.Bits() < widest.Bits() {
			widest = p
		}
	}
	// A single CIDR can represent the intersection if it covers every overlap.
	for _, p := range enabled {
		if p.Overlaps(dest) && !widest.Contains(p.Addr()) {
			return netip.Prefix{}, false
		}
	}
	return widest, widest.IsValid()
}
