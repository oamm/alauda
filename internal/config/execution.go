package config

import "github.com/company/service-registry/internal/health"

// CorePolicy is shared by the scheduler and every API entry point.
func (h HealthConfig) CorePolicy(provider health.NetworkPolicyProvider) health.TargetPolicy {
	return health.TargetPolicy{
		DNSNames: h.AllowedDNSNames, Provider: provider, BoundaryOnly: h.AllowedNetworksAsBoundary,
		Networks: h.AllowedNetworks, Ports: h.AllowedPorts, Concurrency: h.WorkerCount, PerDestination: h.PerDestination,
		MinimumTLSMode: h.MinimumTLSMode, MonitoringRoots: h.monitoringRoots, CleartextCredentialGrants: h.CleartextCredentialGrants,
	}
}
