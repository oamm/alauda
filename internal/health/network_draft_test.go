package health

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestDraftPolicyUsesOneSnapshotWithoutNetwork(t *testing.T) {
	scope := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: "192.168.0.42", Port: 5432, Protocol: "postgres"}, EnvironmentID: "dev", ServiceID: "postgres", Source: "Core"}
	candidate := testRule()
	candidate.Version = 2
	saved := candidate
	saved.Action = "Deny"
	unrelated := saved
	unrelated.ID = "different-deny"
	expired := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		name, replaceID, outcome, matchedID string
		rules                               []NetworkRule
		change                              func(*NetworkRule, *ConnectionScope)
		draftMatches                        bool
	}{
		{name: "add Allow", outcome: "MatchingAllow", matchedID: "draft:rule", draftMatches: true},
		{name: "add Deny", outcome: "ExplicitDeny", matchedID: "draft:rule", draftMatches: true, change: func(r *NetworkRule, _ *ConnectionScope) { r.Action = "Deny" }},
		{name: "replace Deny", replaceID: saved.ID, rules: []NetworkRule{saved}, outcome: "MatchingAllow", matchedID: saved.ID, draftMatches: true},
		{name: "other Deny wins", replaceID: saved.ID, rules: []NetworkRule{saved, unrelated}, outcome: "ExplicitDeny", matchedID: unrelated.ID},
		{name: "disabled", outcome: "NoMatchingAllow", change: func(r *NetworkRule, _ *ConnectionScope) { r.Enabled = false }},
		{name: "expired", outcome: "NoMatchingAllow", change: func(r *NetworkRule, _ *ConnectionScope) { r.ExpiresAt = &expired }},
		{name: "protected", outcome: "ProtectedDestination", matchedID: "system:protected", change: func(r *NetworkRule, c *ConnectionScope) {
			c.Host = "169.254.169.254"
			r.DestinationType, r.Destination = "IP", c.Host
		}},
		{name: "hostname Allow", outcome: "MatchingAllow", draftMatches: true, change: func(r *NetworkRule, c *ConnectionScope) {
			c.Host = "draft.example.test"
			r.DestinationType, r.Destination = "Hostname", c.Host
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rule := scope, candidate
			if tc.change != nil {
				tc.change(&rule, &c)
			}
			provider := &testPolicyProvider{rules: tc.rules}
			executor := NewPolicyExecutor(TargetPolicy{Provider: provider})
			resolver := &staticResolver{}
			executor.resolver = resolver
			executor.dialContext = func(context.Context, string, string) (net.Conn, error) {
				t.Fatal("draft evaluation opened a socket")
				return nil, nil
			}
			got, err := executor.ExplainDraftPolicy(t.Context(), c, NetworkRuleDraft{Rule: rule, ReplaceID: tc.replaceID})
			if err != nil || got.StaticOutcome != tc.outcome || got.MatchedRuleID != tc.matchedID || got.DraftMatched != tc.draftMatches ||
				!got.Hypothetical || got.Version != "42" || got.EvaluatedAt == nil || got.Phase != "Static" || got.Connectivity != "NotTested" || got.ResolvedAddress != "" ||
				provider.calls != 1 || resolver.calls != 0 {
				t.Fatalf("draft evidence %+v, error %v, snapshot reads %d, DNS calls %d", got, err, provider.calls, resolver.calls)
			}
			if len(provider.rules) > 0 && provider.rules[0].Action != saved.Action {
				t.Fatal("draft changed the published rule")
			}
		})
	}
}

func TestDraftPolicyPreservesAddressScopeAndRequiresConcreteContext(t *testing.T) {
	rule := testRule()
	rule.Version, rule.LegacyPublicOnly = 3, true
	rule.DestinationType, rule.Destination = "Hostname", "legacy.example.test"
	target := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: rule.Destination, Protocol: rule.Protocol, Port: 5432}, EnvironmentID: rule.EnvironmentID, ServiceID: rule.ServiceID, Source: rule.Source}
	snapshot := PolicySnapshot{Rules: []NetworkRule{rule}}
	candidate := rule
	candidate.LegacyPublicOnly = false
	draft := NetworkRuleDraft{Rule: candidate, ReplaceID: rule.ID}
	got, _, err := snapshot.withDraft(draft, target, netip.Addr{}, time.Now())
	if err != nil || !got.Rules[0].LegacyPublicOnly {
		t.Fatalf("migrated address scope lost: %+v %v", got.Rules, err)
	}
	draft.ReplaceID = ""
	got, _, err = snapshot.withDraft(NetworkRuleDraft{Rule: rule}, target, netip.Addr{}, time.Now())
	if err != nil || len(got.Rules) != 2 || got.Rules[1].LegacyPublicOnly {
		t.Fatalf("a new candidate selected a client-provided restriction: %+v %v", got.Rules, err)
	}
	draft.ReplaceID = rule.ID
	draft.Rule.Version--
	if _, _, err := snapshot.withDraft(draft, target, netip.Addr{}, time.Now()); !errors.Is(err, ErrDraftRuleChanged) {
		t.Fatalf("stale edit accepted: %v", err)
	}
	if _, _, err := snapshot.withDraft(NetworkRuleDraft{Rule: rule, ReplaceID: "system:protected"}, target, netip.Addr{}, time.Now()); !errors.Is(err, ErrDraftRuleChanged) {
		t.Fatalf("protected target accepted for replacement: %v", err)
	}
	broad := testRule()
	broad.EnvironmentID, broad.ServiceID = All, All
	target.Host = "192.168.0.12"
	ip := netip.MustParseAddr(target.Host)
	for _, change := range []func(*ConnectionScope){
		func(c *ConnectionScope) { c.EnvironmentID = All },
		func(c *ConnectionScope) { c.ServiceID = All },
		func(c *ConnectionScope) { c.Port = 5433 },
		func(c *ConnectionScope) { c.Protocol = "redis" },
		func(c *ConnectionScope) { c.Host = "192.168.1.42" },
	} {
		c := target
		change(&c)
		if _, _, err := snapshot.withDraft(NetworkRuleDraft{Rule: broad}, c, netip.MustParseAddr(c.Host), time.Now()); err == nil {
			t.Fatalf("out-of-scope context accepted: %+v", c)
		}
	}
	if _, _, err := snapshot.withDraft(NetworkRuleDraft{Rule: broad}, target, ip, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestStaticHostnameDistinguishesAddressEvidenceFromNoAuthorization(t *testing.T) {
	rule := testRule()
	c := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: "database.example.test", Port: 5432, Protocol: "postgres"}, EnvironmentID: rule.EnvironmentID, ServiceID: rule.ServiceID, Source: rule.Source}
	provider := &testPolicyProvider{rules: []NetworkRule{rule}}
	e := NewPolicyExecutor(TargetPolicy{Provider: provider})
	got, err := e.ExplainPolicy(t.Context(), c)
	if err != nil || got.StaticOutcome != "AddressEvidenceRequired" || got.CandidateRuleID != "" || policyStageByLayer(got.Trace, newPolicyTrace()[traceAllow].Layer).Status != "Indeterminate" {
		t.Fatalf("address-dependent evaluation: %+v %v", got, err)
	}
	c.Port++
	got, err = e.ExplainPolicy(t.Context(), c)
	if err != nil || got.StaticOutcome != "NoMatchingAllow" || got.Decision != "Denied" || len(got.Pending) != 0 {
		t.Fatalf("definitive denial: %+v %v", got, err)
	}
}
