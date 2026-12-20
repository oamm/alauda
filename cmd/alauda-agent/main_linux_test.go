//go:build linux

package main

import (
	"context"
	"encoding/json"
	"encoding/pem"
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

// All path overrides live in tests. The shipped CLI accepts no path, executable or trust overrides from jobs.
func paths(t *testing.T) {
	t.Helper()
	s, i, p, b := state, identity, policy, binary
	t.Cleanup(func() { state, identity, policy, binary = s, i, p, b })
	state = t.TempDir()
	identity = filepath.Join(t.TempDir(), "core.json")
	policy = filepath.Join(t.TempDir(), "policy.json")
	binary = filepath.Join(t.TempDir(), "missing-executor")
}
func input(t *testing.T, value string) {
	t.Helper()
	f, e := os.CreateTemp(t.TempDir(), "input")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.WriteString(value + "\n"); e != nil {
		t.Fatal(e)
	}
	if _, e = f.Seek(0, 0); e != nil {
		t.Fatal(e)
	}
	old := os.Stdin
	os.Stdin = f
	t.Cleanup(func() { os.Stdin = old; f.Close() })
}

func TestControlRejectionRetainsIdentityAndReportsReason(t *testing.T) {
	for _, tc := range []struct {
		status int
		reason string
	}{{http.StatusUnauthorized, agentwire.IdentityRejected}, {http.StatusGone, agentwire.AgentRevoked}} {
		t.Run(tc.reason, func(t *testing.T) {
			paths(t)
			var attempts atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != agentwire.Prefix+"auth/token" {
					t.Errorf("unexpected control request %q", r.URL.Path)
				}
				attempts.Add(1)
				w.WriteHeader(tc.status)
			}))
			defer server.Close()
			certFile := filepath.Join(t.TempDir(), "ca.pem")
			if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("SSL_CERT_FILE", certFile)
			id := localIdentity{Identity: agentwire.Identity{ID: uuid.NewString(), Core: server.URL, Name: "fixture", Credential: "sr_" + strings.Repeat("m", 43)}}
			if err := save(identity, id, true); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- run(ctx) }()
			// Production startup jitter can delay the first request by three seconds.
			deadline := time.Now().Add(6 * time.Second)
			var status live
			for time.Now().Before(deadline) {
				if readFile(state+"/status.json", false, &status) == nil && status.Reason == tc.reason {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			var stored localIdentity
			if status.Reason != tc.reason || attempts.Load() != 1 || readFile(identity, false, &stored) != nil || stored != id {
				t.Fatalf("expected a classified failure without immediate retry or local credential removal; got %q with %d attempts", status.Reason, attempts.Load())
			}
		})
	}
}

func TestDuplicateAgentProcessCannotShareState(t *testing.T) {
	paths(t)
	lock, err := lockFile(state + "/run.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := run(t.Context()); err == nil {
		t.Fatal("second Agent acquired the existing runtime volume lock")
	}
}
func TestWorkerPollingIdentityAndOutage(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("service commands require an unprivileged test user")
	}
	paths(t)
	access := "sr_" + strings.Repeat("s", 43)
	cred := "sr_" + strings.Repeat("m", 43)
	invitation := "sr_" + strings.Repeat("i", 43)
	id := agentwire.Identity{ID: uuid.NewString(), Environment: uuid.NewString(), Name: "fixture", Credential: cred}
	var revokedAtCore atomic.Bool
	var heartbeat, poll, completed atomic.Int32
	jobID := uuid.NewString()
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Alauda-Protocol") != "1" {
			t.Error("missing protocol version")
		}
		switch r.URL.Path {
		case "/agent/v1/enroll":
			if r.Header.Get("Authorization") != "Bearer "+invitation {
				t.Error("bad invitation")
			}
			json.NewEncoder(w).Encode(id)
		case "/agent/v1/auth/token":
			if revokedAtCore.Load() {
				w.WriteHeader(410)
				return
			}
			json.NewEncoder(w).Encode(agentwire.Session{Token: access, Expires: time.Now().Unix() + 120})
		case "/agent/v1/auth/status":
			w.WriteHeader(204)
		case "/agent/v1/heartbeat":
			if r.Header.Get("Authorization") != "Bearer "+access {
				t.Error("bad session")
			}
			var b agentwire.Beat
			json.NewDecoder(r.Body).Decode(&b)
			if b.Readiness == "Ready" {
				t.Error("missing policy ready")
			}
			heartbeat.Add(1)
			w.WriteHeader(204)
		case "/agent/v1/jobs/poll":
			if poll.Add(1) == 1 {
				_ = json.NewEncoder(w).Encode(agentwire.Job{
					Agent: id.ID, Environment: id.Environment, Issued: time.Now(),
					Request: health.LocalRequest{ID: jobID, Deadline: time.Now().Add(time.Second)},
				})
				return
			}
			w.WriteHeader(204)
		case "/agent/v1/jobs/complete":
			var report agentwire.Report
			if err := json.NewDecoder(r.Body).Decode(&report); err != nil || report.ID != jobID || report.Code != "AgentLocalPolicyDenied" || report.Outcome != "Blocked" {
				t.Error("worker did not report the missing local policy")
			}
			completed.Add(1)
			w.WriteHeader(204)
		case "/agent/v1/leave":
			revokedAtCore.Store(true)
			w.WriteHeader(204)
		default:
			t.Error("unexpected control operation")
			w.WriteHeader(404)
		}
	}))
	defer s.Close()
	certfile := filepath.Join(t.TempDir(), "ca.pem")
	if e := os.WriteFile(certfile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: s.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	t.Setenv("SSL_CERT_FILE", certfile)
	ctx := t.Context()
	if e := cli(ctx, []string{"status"}); e != nil {
		t.Fatal(e)
	}
	input(t, invitation)
	if e := cli(ctx, []string{"join", "--core", s.URL, "--token-stdin"}); e != nil {
		t.Fatal(e)
	}
	if e := cli(ctx, []string{"join", "--core", s.URL, "--token-stdin"}); e == nil {
		t.Fatal("identity replaced")
	}
	var stored agentwire.Identity
	if readFile(identity, false, &stored) != nil || stored.ID != id.ID {
		t.Fatal("identity not persisted")
	}
	if e := cli(ctx, []string{"policy", "validate"}); e == nil {
		t.Fatal("missing policy valid")
	}
	if e := cli(ctx, []string{"doctor"}); e == nil {
		t.Fatal("missing policy ready")
	}
	runOnce := func() {
		next := poll.Load() + 1
		runctx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- run(runctx) }()
		// Startup jitter can take almost three seconds before any HTTP request.
		deadline := time.Now().Add(10 * time.Second)
		for (poll.Load() < next || completed.Load() == 0) && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
		if e := <-done; e != nil || poll.Load() < next || completed.Load() != 1 {
			t.Fatal("worker failed to poll", e)
		}
	}
	runOnce()
	runOnce()
	if heartbeat.Load() != 2 {
		t.Fatal("restart did not reconnect")
	}
	if e := cli(ctx, []string{"status"}); e != nil {
		t.Fatal(e)
	}
	if e := cli(ctx, []string{"leave"}); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(identity); !os.IsNotExist(e) {
		t.Fatal("credential retained")
	}
	if e := save(identity, stored, true); e != nil {
		t.Fatal(e)
	}
	runctx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- run(runctx) }()
	deadline := time.Now().Add(3 * time.Second)
	var revokedStatus live
	for time.Now().Before(deadline) {
		if readFile(state+"/status.json", false, &revokedStatus) == nil && revokedStatus.Reason == agentwire.AgentRevoked {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	if e := <-done; e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(identity); e != nil || revokedStatus.Reason != agentwire.AgentRevoked {
		t.Fatal("expected revoked identity retained for controlled recovery")
	}
	if e := cli(ctx, []string{"status"}); e != nil {
		t.Fatal(e)
	}
	s.Close()
	c, e := newChannel(s.URL)
	if e != nil {
		t.Fatal(e)
	}
	if err := c.auth(ctx, id); err == nil || controlReason(err) != agentwire.CoreUnreachable {
		t.Fatal("outage mistaken for revocation")
	}
}
func TestAgentFilesystemAndProtocolGuards(t *testing.T) {
	paths(t)
	ctx := t.Context()
	if e := cli(ctx, []string{"version"}); e != nil {
		t.Fatal(e)
	}
	if e := save(identity, map[string]string{"status": "ok"}, true); e != nil {
		t.Fatal(e)
	}
	if e := save(identity, 0, true); e == nil {
		t.Fatal("overwrote identity")
	}
	var v map[string]string
	if e := readFile(identity, false, &v); e != nil || v["status"] != "ok" {
		t.Fatal(e)
	}
	if e := os.Chmod(identity, 0644); e != nil {
		t.Fatal(e)
	}
	if readFile(identity, false, &v) == nil {
		t.Fatal("world-readable identity accepted")
	}
	link := filepath.Join(state, "link")
	if e := os.Symlink(identity, link); e != nil {
		t.Fatal(e)
	}
	if readFile(link, false, &v) == nil {
		t.Fatal("followed symlink")
	}
	if e := os.WriteFile(policy, []byte(strings.Repeat("x", 16385)), 0600); e != nil {
		t.Fatal(e)
	}
	if readFile(policy, true, &v) == nil {
		t.Fatal("oversized policy")
	}
	if strict([]byte(`{"extra":true}`), &agentwire.Job{}) == nil || strict([]byte("{}{}"), &agentwire.Job{}) == nil {
		t.Fatal("unexpected job contents accepted")
	}
	a := agentwire.Identity{ID: uuid.NewString(), Environment: uuid.NewString()}
	r := execute(ctx, a, agentwire.Job{Agent: uuid.NewString(), Environment: a.Environment, Request: health.LocalRequest{ID: uuid.NewString()}})
	if r.Outcome != "Blocked" {
		t.Fatal("wrong agent executed")
	}
	var b limitedBuffer
	if _, err := b.Write([]byte(strings.Repeat("x", 32769))); err == nil {
		t.Fatal("unbounded diagnostic")
	}
	if _, err := b.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	lock, e := lockFile(state + "/lock")
	if e != nil {
		t.Fatal(e)
	}
	defer lock.Close()
	if _, e = lockFile(state + "/lock"); e == nil {
		t.Fatal("concurrent worker")
	}
	input(t, "short")
	if _, e = tokenInput(true); e == nil {
		t.Fatal("invalid enrollment input")
	}
	if _, e = newChannel("http://core.invalid"); e == nil {
		t.Fatal("plaintext control channel")
	}
}
func TestInlineEnrollmentTokenInput(t *testing.T) {
	fixture := "sr_" + strings.Repeat("a", 43)
	if got, err := enrollmentToken(fixture, true, false); err != nil || got != fixture {
		t.Fatal("valid inline token not accepted", err)
	}
	for _, input := range []string{"", fixture + "x", "bad" + fixture[3:], fixture[:45] + "\n"} {
		if _, err := enrollmentToken(input, true, false); err == nil || err.Error() != "Invalid enrollment token" {
			t.Fatal("invalid inline token did not produce a sanitized error")
		}
	}
}
