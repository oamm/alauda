package health

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNormalizeNetworkAdministrationInputs(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*NetworkRule)
	}{
		{"empty name", func(r *NetworkRule) { r.Name = " " }},
		{"oversized justification", func(r *NetworkRule) { r.Justification = strings.Repeat("x", 1001) }},
		{"unrecognized action", func(r *NetworkRule) { r.Action = "Pass" }},
		{"agent unsupported", func(r *NetworkRule) { r.Source = "Agent" }},
		{"implicit environment", func(r *NetworkRule) { r.EnvironmentID = "" }},
		{"implicit service", func(r *NetworkRule) { r.ServiceID = "" }},
		{"universal v6", func(r *NetworkRule) { r.Destination = "::/0" }},
		{"mapped subnet", func(r *NetworkRule) { r.Destination = "::ffff:10.0.0.0/112" }},
		{"unknown type", func(r *NetworkRule) { r.DestinationType = "URL" }},
		{"zoned address", func(r *NetworkRule) { r.DestinationType = "IP"; r.Destination = "fe80::1%eth0" }},
		{"numeric hostname", func(r *NetworkRule) { r.DestinationType = "Hostname"; r.Destination = "127.0.0.1" }},
		{"ambiguous number", func(r *NetworkRule) { r.DestinationType = "Hostname"; r.Destination = "123456" }},
		{"full URL", func(r *NetworkRule) { r.DestinationType = "Hostname"; r.Destination = "https://example.invalid/" }},
		{"port overflow", func(r *NetworkRule) { r.Ports = "65536" }},
		{"inverted range", func(r *NetworkRule) { r.Ports = "200-100" }},
		{"unsupported protocol", func(r *NetworkRule) { r.Protocol = "custom" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := testRule()
			tc.change(&r)
			if NormalizeNetworkRule(&r) == nil {
				t.Fatal("unsafe input accepted")
			}
		})
	}
	for _, tc := range []struct{ kind, raw, want string }{{"IP", "::ffff:192.168.0.1", "192.168.0.1"}, {"Hostname", "Db.Example", "db.example"}, {"CIDR", "192.168.1.3/26", "192.168.1.0/26"}} {
		r := testRule()
		r.DestinationType = tc.kind
		r.Destination = tc.raw
		expiry := time.Now().In(time.FixedZone("fixture", -7*3600))
		r.ExpiresAt = &expiry
		if err := NormalizeNetworkRule(&r); err != nil || r.Destination != tc.want || r.ExpiresAt.Location() != time.UTC {
			t.Fatalf("normalization: %+v %v", r, err)
		}
	}
}

func TestPolicyPreviewReportsApplicableConflicts(t *testing.T) {
	candidate := testRule()
	candidate.ID = "proposed"
	candidate.Ports = "5300-5500"
	duplicate := candidate
	duplicate.ID = "existing"
	deny := duplicate
	deny.ID = "block"
	deny.Name = "Protected subset"
	deny.DestinationType = "IP"
	deny.Destination = "192.168.0.1"
	deny.Action = "Deny"
	deny.Ports = "5432"
	disjoint := deny
	disjoint.ID = "unrelated"
	disjoint.Name = "Different ports"
	disjoint.Ports = "42"
	provider := &testPolicyProvider{rules: []NetworkRule{duplicate, deny, disjoint}}
	e := NewPolicyExecutor(TargetPolicy{Provider: provider})
	warnings, err := e.PreviewNetworkRule(t.Context(), candidate)
	if err != nil || !slices.Contains(warnings, "Duplicate authorization: "+duplicate.Name) || !slices.Contains(warnings, "Overlapping deny rule: "+deny.Name) || strings.Contains(strings.Join(warnings, " "), disjoint.Name) {
		t.Fatalf("preview: %v %v", warnings, err)
	}
	protected := NetworkRule{ID: "system:protected"}
	if !protected.MatchesDestination("metadata.google.internal") || !protected.MatchesDestination("127.0.0.1") || protected.MatchesDestination("unprotected.example") || protected.MatchesDestination("not a host") {
		t.Fatal("protected destination filter")
	}
}
