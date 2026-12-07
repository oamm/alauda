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
	}
}

func (trace policyTrace) set(stage int, status, message, rule string) {
	if trace != nil {
		trace[stage].Status, trace[stage].Message, trace[stage].MatchingRule = status, message, rule
	}
}

type NetworkBoundary struct {
	Status       string   `json:"status"`
	Origin       string   `json:"origin"`
	Key          string   `json:"key"`
	Networks     []string `json:"networks"`
	BoundaryOnly bool     `json:"boundaryOnly"`
	Source       string   `json:"executionSource"`
}

func (e *Executor) NetworkBoundary() NetworkBoundary {
	b := NetworkBoundary{Status: "Enforced", Origin: "Core deployment configuration", Key: "health.allowedNetworks",
		Networks: []string{}, BoundaryOnly: e.boundaryOnly, Source: "Core and Agent preflight"}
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
