package api

import (
	"context"
	"encoding/json"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/health"
)

func canReadPolicy(ctx context.Context) bool {
	p, ok := auth.PrincipalFromContext(ctx)
	return ok && len(p.EnvironmentIDs) == 0 && auth.HasScope(p.Scopes, "security.policies.read")
}

func visibleDiagnostic(ctx context.Context, result *v1.HealthResult) *health.Diagnostic {
	d := health.ResultDiagnostic(result)
	if d != nil && d.Policy != nil && !canReadPolicy(ctx) {
		d.Policy.MatchedRuleID, d.Policy.MatchedRuleName, d.Policy.Version, d.Policy.Setting = "", "", "", ""
	}
	return d
}

func sanitizeHealthMetadata(ctx context.Context, metadata map[string]string) {
	if canReadPolicy(ctx) || metadata["diagnostics"] == "" {
		return
	}
	d := visibleDiagnostic(ctx, &v1.HealthResult{Metadata: metadata})
	if d == nil {
		delete(metadata, "diagnostics")
		return
	}
	raw, err := json.Marshal(d)
	if err == nil {
		metadata["diagnostics"] = string(raw)
	}
}

func sanitizeHealthResult(ctx context.Context, result *v1.HealthResult) {
	sanitizeHealthMetadata(ctx, result.GetMetadata())
}

func sanitizedResult(ctx context.Context, result *v1.HealthResult) *v1.HealthResult {
	sanitizeHealthResult(ctx, result)
	return result
}

// Public health and diagnostic surfaces use the same positive read authority.
func visiblePolicy(ctx context.Context, result *v1.HealthResult) *health.DiagnosticPolicy {
	d := visibleDiagnostic(ctx, result)
	if d == nil {
		return nil
	}
	if d.Policy == nil {
		return nil
	}
	// Public registry DTOs expose the common decision, not administrative rule metadata.
	policy := *d.Policy
	policy.MatchedRuleID, policy.MatchedRuleName, policy.Setting = "", "", ""
	return &policy
}
