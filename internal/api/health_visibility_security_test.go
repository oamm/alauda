package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/health"
)

func TestPolicyDiagnosticsRequirePositiveReadAuthority(t *testing.T) {
	d := health.Diagnostic{ExecutionID: "check", ReasonCode: "PolicyDenied", Policy: &health.DiagnosticPolicy{Decision: "Denied", MatchedRuleName: "private rule", MatchedRuleID: "private id", Version: "private revision", Setting: "private setting"}}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		p    *auth.Principal
		read bool
	}{
		{"missing", nil, false}, {"service reader", &auth.Principal{}, false}, {"limited environment", &auth.Principal{EnvironmentIDs: []string{"test"}, Scopes: []auth.Scope{"security.policies.read"}}, false}, {"policy reader", &auth.Principal{Scopes: []auth.Scope{"security.policies.read"}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			if tc.p != nil {
				ctx = auth.WithPrincipal(ctx, tc.p)
			}
			result := sanitizedResult(ctx, &v1.HealthResult{Metadata: map[string]string{"diagnostics": string(raw)}})
			if strings.Contains(result.Metadata["diagnostics"], "private") != tc.read || health.ResultDiagnostic(result).ReasonCode != "PolicyDenied" {
				t.Fatal("policy visibility does not match authority")
			}
		})
	}
	invalid := sanitizedResult(t.Context(), &v1.HealthResult{Metadata: map[string]string{"diagnostics": "fixture malformed private data"}})
	if len(invalid.Metadata) != 0 {
		t.Fatal("uninterpretable private diagnostic passed through")
	}
}

func TestCleanupRejectsAbsentPrincipalBeforeHandlingPayload(t *testing.T) {
	w := httptest.NewRecorder()
	(&administration{}).queueCleanup(w, httptest.NewRequest("POST", maintenanceAPI+"/cleanup", nil))
	if w.Code != 403 {
		t.Fatalf("missing principal: %d", w.Code)
	}
}

func TestPublicPolicyProjectionPreservesReadBoundary(t *testing.T) {
	d := health.Diagnostic{ExecutionID: "fixture", Policy: &health.DiagnosticPolicy{Phase: "Runtime", Decision: "Denied", ReasonCode: "ManagedNetworkDenied", Origin: "Application", Version: "private revision", MatchedRuleID: "private id", MatchedRuleName: "private rule", Setting: "private setting"}}
	data, _ := json.Marshal(d)
	result := &v1.HealthResult{Metadata: map[string]string{"diagnostics": string(data)}}
	for _, read := range []bool{false, true} {
		ctx := t.Context()
		if read {
			ctx = auth.WithPrincipal(ctx, &auth.Principal{Scopes: []auth.Scope{"security.policies.read"}})
		}
		policy := visiblePolicy(ctx, result)
		if policy == nil || policy.ReasonCode != "ManagedNetworkDenied" || policy.Phase != "Runtime" || policy.MatchedRuleID != "" || policy.MatchedRuleName != "" || policy.Setting != "" || (policy.Version != "") != read {
			t.Fatal("public policy projection exceeded authority", policy)
		}
	}
}
