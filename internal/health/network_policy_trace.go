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
	traceDefault
	traceLocal
	traceDNS
)

func newPolicyTrace() policyTrace {
	return policyTrace{
		{Layer: "Execution source constraints", Status: "Not reached", Origin: "Core"},
		{Layer: "Protected destinations", Status: "Not reached", Origin: "System"},
		{Layer: "Deployment network boundary", Status: "Not reached", Origin: "Deployment"},
		{Layer: "Explicit Deny rules", Status: "Not reached", Origin: "Network policies"},
		{Layer: "Explicit Allow rules", Status: "Not reached", Origin: "Network policies"},
		{Layer: "Default network policy", Status: "Not reached", Origin: "Application"},
		{Layer: "Installed executor restrictions", Status: "Not reached", Origin: "Executor deployment"},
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
	Source            string   `json:"executionSource"`
}

func (e *Executor) NetworkBoundary() NetworkBoundary {
	b := NetworkBoundary{Status: "Enforced", Origin: "Core deployment configuration", Key: "health.allowedNetworks",
		CeilingConfigured: true, Networks: []string{}, Source: "Core and Agent preflight"}
	for port := range e.ports {
		b.AllowedPorts = append(b.AllowedPorts, port)
	}
	slices.Sort(b.AllowedPorts)
	if e.networkDeployment != nil {
		b.CeilingConfigured = e.networkDeployment.CeilingEnabled
		b.Key = "networkSecurity.deploymentCeiling"
		for _, prefix := range e.ceilingPrefixes {
			b.Networks = append(b.Networks, prefix.String())
		}
	} else {
		b.CeilingConfigured = len(e.prefixes) > 0
		b.Key = "installed executor boundary"
		for _, prefix := range e.prefixes {
			b.Networks = append(b.Networks, prefix.String())
		}
	}
	switch {
	case e.invalidPolicy:
		b.Status = "Invalid configuration"
	case b.CeilingConfigured && len(b.Networks) == 0:
		b.Status = "Explicitly empty ceiling"
	case !b.CeilingConfigured && len(b.AllowedPorts) > 0:
		b.Status = "Port restrictions only"
	case !b.CeilingConfigured:
		b.Status = "Not configured"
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
	if d.Decision == "Denied" {
		return d.Message + " Review the exact purpose, destination, port, protocol, service, environment and execution source."
	}
	return "Run the configured check or provider test to obtain runtime evidence. Every resolved address, current policy, connected peer and applicable TLS identity must pass; static evaluation does not test connectivity."
}
