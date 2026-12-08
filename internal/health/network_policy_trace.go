package health

import "slices"

type PolicyStage struct {
	Layer        string `json:"layer"`
	Status       string `json:"status"`
	Message      string `json:"message"`
	Origin       string `json:"origin"`
	MatchingRule string `json:"matchingRule,omitempty"`
}

type policyTrace []PolicyStage

const (
	traceSource = iota
	traceProtected
	traceDeployment
	traceDeny
	traceAllow
	traceInherited
	traceDefault
	traceLocal
	traceManaged
	tracePublic
	traceDNS
)

func newPolicyTrace() policyTrace {
	return policyTrace{
		{Layer: "Execution source constraints", Status: "Not reached", Origin: "Core"},
		{Layer: "Protected destinations", Status: "Not reached", Origin: "System"},
		{Layer: "Deployment network boundary", Status: "Not reached", Origin: "Deployment"},
		{Layer: "Explicit Deny rules", Status: "Not reached", Origin: "Network policies"},
		{Layer: "Explicit Allow rules", Status: "Not reached", Origin: "Network policies"},
		{Layer: "Inherited deployment grants", Status: "Not reached", Origin: "Deployment"},
		{Layer: "Default network policy", Status: "Not reached", Origin: "Application"},
		{Layer: "Installed executor restrictions", Status: "Not reached", Origin: "Executor deployment"},
		{Layer: "Managed network eligibility", Status: "Not reached", Origin: "Application"},
		{Layer: "Explicit public hostname eligibility", Status: "Not reached", Origin: "Application"},
		{Layer: "Runtime DNS evidence", Status: "Not reached", Origin: "System"},
	}
}

func (trace policyTrace) set(stage int, status, message, rule string) {
	if trace != nil {
		trace[stage].Status, trace[stage].Message, trace[stage].MatchingRule = status, message, rule
	}
}

type NetworkBoundary struct {
	AllowedPorts      []int    `json:"allowedPorts"`
	CeilingConfigured bool     `json:"ceilingConfigured"`
	Status            string   `json:"status"`
	Origin            string   `json:"origin"`
	Key               string   `json:"key"`
	Networks          []string `json:"networks"`
	BoundaryOnly      bool     `json:"boundaryOnly"`
	Source            string   `json:"executionSource"`
}

func (e *Executor) NetworkBoundary() NetworkBoundary {
	b := NetworkBoundary{Status: "Enforced", Origin: "Core deployment configuration", Key: "health.allowedNetworks",
		CeilingConfigured: true, Networks: []string{}, BoundaryOnly: e.boundaryOnly, Source: "Core and Agent preflight"}
	if e.networkDeployment != nil && e.networkDeployment.ManagementMode == RuntimeManaged {
		for port := range e.ports {
			b.AllowedPorts = append(b.AllowedPorts, port)
		}
		slices.Sort(b.AllowedPorts)
		b.CeilingConfigured = e.networkDeployment.CeilingEnabled
		b.Key = "networkSecurity.deploymentCeiling"
		b.BoundaryOnly = true
		if !e.networkDeployment.CeilingEnabled {
			b.Status = "Not configured"
			if len(b.AllowedPorts) > 0 {
				b.Status = "Port restrictions only"
			}
		} else {
			for _, p := range e.ceilingPrefixes {
				b.Networks = append(b.Networks, p.String())
			}
			if len(b.Networks) == 0 {
				b.Status = "Explicitly empty ceiling"
			}
		}
		if e.invalidPolicy {
			b.Status = "Invalid configuration"
		}
		return b
	}
	for port := range e.ports {
		b.AllowedPorts = append(b.AllowedPorts, port)
	}
	slices.Sort(b.AllowedPorts)
	for _, prefix := range e.prefixes {
		b.Networks = append(b.Networks, prefix.String())
	}
	slices.Sort(b.Networks)
	b.Networks = slices.Compact(b.Networks)
	switch {
	case e.invalidPolicy:
		b.Status = "Invalid configuration"
	case len(b.Networks) == 0:
		b.Status = "No networks authorized"
	}
	return b
}

// networkResolution describes the authoritative blocking restriction before
// considering near matches. Presentation clients never infer authorization here.
func networkResolution(d NetworkDecision) string {
	if d.ReasonCode == "ResolverOnly" {
		return "Run the authorized DNS question through the system resolver. Answers are observations and do not authorize an application connection."
	}
	if d.Decision == "Denied" && (d.Origin == "System" || d.Origin == "Deployment") {
		if d.Setting != "" {
			return d.Message + " Review " + d.Setting + "."
		}
		return d.Message
	}
	if d.ReasonCode == "ExplicitDenyRule" {
		return "Review the applicable Deny rule and its scope. An Allow cannot override it."
	}
	if d.Decision == "Allowed" {
		return "Run the configured check or provider test; policy admission alone does not establish connectivity or TLS success."
	}
	for _, rule := range d.RuleDiagnostics {
		if rule.Matched {
			continue
		}
		for _, a := range rule.Attributes {
			if a.Status == "Mismatch" {
				return "Review candidate " + rule.RuleName + ": " + a.Attribute + " expects " + a.Expected + "; requested " + a.Requested + ". " + d.Message
			}
		}
	}
	if d.ReasonCode == "ManagedNetworkDenied" || d.ReasonCode == "PublicHostnameAuthorizationDisabled" {
		return d.Message + " An exact public hostname grant requires explicit protocol and execution source, and public hostname eligibility enabled."
	}
	if d.Decision == "Denied" {
		return d.Message + " Review the exact purpose, destination, port, protocol, service, environment and execution source."
	}
	return "Run the configured check or provider test to obtain runtime evidence. Every resolved address, current policy, connected peer and applicable TLS identity must pass; static evaluation does not test connectivity."
}
