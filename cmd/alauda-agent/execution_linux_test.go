package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

func TestLocalPolicyReadiness(t *testing.T) {
	if _, beat := readPolicy(filepath.Join(t.TempDir(), "missing.json")); beat.Readiness != agentwire.ExecutionPolicyUnavailable {
		t.Fatalf("missing policy readiness = %q", beat.Readiness)
	}
	p := health.LocalPolicy{}
	if got := policyReadiness(p).Readiness; got != "Restricted" {
		t.Fatalf("empty policy readiness = %q", got)
	}
	p.Identity = uuid.NewString()
	p.TimeoutSeconds = 5
	if got := policyReadiness(p); got.Readiness != "Ready" || !got.ValidReadyPolicy() || got.Check != "" {
		t.Fatalf("configured default-deny policy = %+v", got)
	}
	if _, err := health.NewLocalExecution(p); err == nil {
		t.Fatal("idle policy could execute without a definition")
	}
	p.Definition = health.LocalDefinition{Host: "127.0.0.1", ID: uuid.NewString()}
	if got := policyReadiness(p).Readiness; got != "Invalid policy" {
		t.Fatalf("loopback policy readiness = %q", got)
	}
	p.Definition.Host = "10.20.30.40"
	if got := policyReadiness(p).Readiness; got != "Invalid policy" {
		t.Fatalf("incomplete policy readiness = %q", got)
	}
}

func TestExecuteHonorsLocalAuthorizationAndSanitizesEvidence(t *testing.T) {
	paths(t)
	id := agentwire.Identity{ID: uuid.NewString(), Environment: uuid.NewString()}
	p := health.LocalPolicy{
		Identity: uuid.NewString(), Networks: []string{"10.20.30.40/32"}, TimeoutSeconds: 5,
		Definition: health.LocalDefinition{
			ID: uuid.NewString(), Environment: id.Environment, Service: uuid.NewString(),
			Host: "10.20.30.40", Port: 443, Protocol: "tls", Objective: health.LocalTLSVerification,
		},
	}
	b := policyReadiness(p)
	if b.Readiness != "Ready" || b.Executor != p.Identity || b.Check != p.Definition.ID || b.Timeout != p.TimeoutSeconds {
		t.Fatalf("local readiness: %+v", b)
	}
	job := func() agentwire.Job {
		now := time.Now()
		return agentwire.Job{
			Agent: id.ID, Environment: id.Environment, Issued: now,
			Request: health.LocalRequest{
				LocalRevisions: b.LocalRevisions, ID: uuid.NewString(), ExecutorID: b.Executor,
				ConfigurationID: b.Check, Deadline: now.Add(4 * time.Second),
			},
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*agentwire.Job)
	}{
		{"wrong environment", func(j *agentwire.Job) { j.Environment = uuid.NewString() }},
		{"stale revision", func(j *agentwire.Job) { j.Request.Policy = "old" }},
		{"expired lease", func(j *agentwire.Job) { j.Request.Deadline = j.Issued.Add(-time.Second) }},
		{"excess time budget", func(j *agentwire.Job) { j.Request.Deadline = j.Issued.Add(10 * time.Second) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := job()
			tc.change(&j)
			if got := executeLocal(t.Context(), id, j, p, b); got.Outcome != "Blocked" {
				t.Fatalf("unauthorized job outcome = %s", got.Outcome)
			}
		})
	}
	if _, err := os.Stat(filepath.Join(state, "executions.json")); !os.IsNotExist(err) {
		t.Fatal("unauthorized jobs entered the replay ledger")
	}

	// A test-only subprocess emits evidence, without opening a socket.
	install := func(t *testing.T, j agentwire.Job, ev health.Evidence, corrupt bool, stages ...health.DiagnosticStage) {
		t.Helper()
		d := health.Diagnostic{ExecutionID: j.Request.ID, DurationMS: 9, Evidence: &ev, Stages: stages}
		if corrupt {
			d.ExecutionID = uuid.NewString()
		}
		out, err := json.Marshal(struct {
			health.LocalRevisions
			ConfigurationID string            `json:"configurationId"`
			Diagnostic      health.Diagnostic `json:"diagnostic"`
		}{b.LocalRevisions, b.Check, d})
		if err != nil {
			t.Fatal(err)
		}
		script := "#!/bin/sh\ncat <<'ALAUDATEST'\n" + string(out) + "\nALAUDATEST\n"
		if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name          string
		ev            health.Evidence
		code, outcome string
		corrupt       bool
	}{
		{"verified TLS", health.Evidence{Operational: "NotApplicable", Protocol: "NotApplicable", TLSValidation: "Passed", Outcome: "Passed", Level: "TLS", Capabilities: []string{"TCP", "TLS"}, Reachability: "Reachable"}, "Verified", "Passed", false},
		{"blocked", health.Evidence{Operational: "Unknown", Protocol: "Unknown", TLSValidation: "NotExecuted", Outcome: "Blocked", Level: "None", Reachability: "Blocked"}, "SecurityPolicyDenied", "Blocked", false},
		{"certificate failure", health.Evidence{Operational: "Unknown", Protocol: "Unknown", TLSValidation: "Failed", Outcome: "Failed", Level: "TCP", Capabilities: []string{"TCP"}, Reachability: "Reachable", Code: "TlsCertificateInvalid"}, "TlsCertificateInvalid", "Failed", false},
		{"sanitize diagnostics", health.Evidence{Operational: "Unknown", Protocol: "Unknown", TLSValidation: "Failed", Outcome: "Failed", Level: "None", Reachability: "Unknown", Code: "fixture-specific-error"}, "ExecutionFailed", "Failed", false},
		{"unbound evidence", health.Evidence{}, "ExecutionFailed", "Unknown", true},
		{"unsupported operational claim", health.Evidence{Operational: "Healthy", Protocol: "Unknown", TLSValidation: "Passed", Outcome: "Passed", Level: "TLS", Capabilities: []string{"TCP", "TLS"}, Reachability: "Reachable"}, "ExecutionFailed", "Unknown", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := job()
			install(t, j, tc.ev, tc.corrupt)
			got := executeLocal(t.Context(), id, j, p, b)
			if got.Code != tc.code || got.Outcome != tc.outcome || got.ID != j.Request.ID || !got.Valid(p.Definition.Objective) {
				t.Fatalf("unexpected observation: %+v", got)
			}
			if replay := executeLocal(t.Context(), id, j, p, b); replay.Code != "AgentLocalPolicyDenied" {
				t.Fatalf("replayed lease outcome = %s", replay.Code)
			}
		})
	}

	p.Definition.Host, p.Definition.HostPin = "fixture.cluster.test", "10.20.30.40"
	p.Definition.Port, p.Definition.Protocol, p.Definition.Objective = 80, "tcp", health.LocalTCPVerification
	b = policyReadiness(p)
	for _, tc := range []struct {
		name, level, reachability, outcome, code, wireLevel string
		capabilities                                        []string
	}{
		{"DNS and TCP verified", "TCP", "Reachable", "Passed", "Verified", "TCP", []string{"DNS", "TCP"}},
		{"DNS verified and TCP refused", "DNS", "Unreachable", "Failed", "ConnectionRefused", "None", []string{"DNS"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := job()
			install(t, j, health.Evidence{Operational: "NotApplicable", Protocol: "NotApplicable", TLSValidation: "NotApplicable",
				Outcome: tc.outcome, Level: tc.level, Capabilities: tc.capabilities, Reachability: tc.reachability, Code: tc.code}, false,
				health.DiagnosticStage{Name: "DnsResolution", Status: "Passed"},
				health.DiagnosticStage{Name: "ResolvedAddressPolicy", Status: "Passed"})
			got := executeLocal(t.Context(), id, j, p, b)
			if got.Outcome != tc.outcome || got.Code != tc.code || got.Level != tc.wireLevel ||
				got.DNS != "Passed" || got.Addresses != "Passed" || !got.Valid(p.Definition.Objective) {
				t.Fatalf("unexpected pinned observation: %+v", got)
			}
		})
	}
}

func TestControlChannelRejectsRedirectAndInvalidSessions(t *testing.T) {
	var redirected atomic.Bool
	sink := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected.Store(true)
	}))
	defer sink.Close()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case agentwire.Prefix + "redirect":
			http.Redirect(w, r, sink.URL, http.StatusTemporaryRedirect)
		case agentwire.Prefix + "expired":
			w.WriteHeader(http.StatusUnauthorized)
		case agentwire.Prefix + "oversized":
			_, _ = w.Write([]byte(strings.Repeat("x", 16500)))
		case agentwire.Prefix + "auth/token":
			_ = json.NewEncoder(w).Encode(agentwire.Session{Token: "invalid", Expires: time.Now().Unix() + 60})
		}
	}))
	defer server.Close()
	c, err := newChannel(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	c.client.Transport.(*http.Transport).TLSClientConfig.RootCAs = server.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	if status, err := c.send(t.Context(), "redirect", "fixture", nil, nil); status != 307 || !errors.Is(err, unavailable) || redirected.Load() {
		t.Fatal("redirect accepted")
	}
	c.expires = time.Now().Unix() + 60
	if _, err := c.send(t.Context(), "expired", "fixture", nil, nil); !errors.Is(err, unavailable) || c.expires != 0 {
		t.Fatal("expired session was retained")
	}
	if _, err := c.send(t.Context(), "oversized", "fixture", nil, new(agentwire.Job)); !errors.Is(err, unavailable) {
		t.Fatal("oversized response accepted")
	}
	if err := c.auth(t.Context(), agentwire.Identity{Credential: "fixture"}); !errors.Is(err, unavailable) || c.token != "" {
		t.Fatal("invalid session token retained")
	}
}
