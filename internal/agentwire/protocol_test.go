package agentwire

import (
	"testing"

	"github.com/company/service-registry/internal/health"
)

func TestCoreOrigin(t *testing.T) {
	for _, raw := range []string{"http://core.test", "https://user@core.test", "https://core.test/../token", "https://core.test/a%2Fb", "https://core.test//other", "https://core.test/#", "https://core.test/?", "https://core.test\\elsewhere", "https:///foo", "https://%"} {
		if _, e := Origin(raw); e == nil {
			t.Error("accepted invalid origin")
		}
	}
	if got, err := Origin("https://core.test:8443/alauda/"); err != nil || got != "https://core.test:8443/alauda" {
		t.Fatal("lost proxy prefix")
	}
	if u, e := Origin("https://core.test:8443/"); e != nil || u != "https://core.test:8443" {
		t.Fatal("lost deployment port")
	}
}
func TestObservationCannotAssertOperationalHealth(t *testing.T) {
	base := Report{Outcome: "Passed", Reachability: "Reachable", Level: "TLS", Capabilities: []string{"TCP", "TLS"}, Code: "Verified", Operational: "Unknown", Protocol: "Unknown", TLS: "Passed"}
	if !base.Valid(health.LocalTLSVerification) {
		t.Fatal("verified TLS rejected")
	}
	for _, change := range []func(*Report){func(r *Report) { r.Code = "canary-secret" }, func(r *Report) { r.Operational = "Healthy" }, func(r *Report) { r.Protocol = "Detected" }, func(r *Report) { r.Capabilities = []string{"TCP", "Operational"} }, func(r *Report) { r.TLS = "Failed" }, func(r *Report) { r.Outcome = "Unknown" }, func(r *Report) { v := int32(-1); r.Duration = &v }, func(r *Report) { v := int64(60000); r.Latency = &v }} {
		r := base
		change(&r)
		if r.Valid(health.LocalTLSVerification) {
			t.Fatal("accepted invalid observation")
		}
	}
	if base.Valid(health.LocalTCPVerification) {
		t.Fatal("TLS report accepted for TCP-only job")
	}
}
