package health

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
)

func localTestPolicy(port int) LocalPolicy {
	return LocalPolicy{Identity: uuid.NewString(), Networks: []string{"127.0.0.1/32"}, TimeoutSeconds: 2, Definition: LocalDefinition{ID: uuid.NewString(), Environment: uuid.NewString(), Service: uuid.NewString(), Host: "127.0.0.1", Port: port, Protocol: "tcp", Objective: LocalTCPVerification}}
}
func localJob(e *LocalExecution) LocalRequest {
	return LocalRequest{LocalRevisions: e.Revisions(), ID: uuid.NewString(), ExecutorID: e.identity, ConfigurationID: e.target.Check.Id, Deadline: time.Now().Add(time.Second)}
}

func TestLocalExecutionDirectTargetUsesInstalledBoundary(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	policy := localTestPolicy(listener.Addr().(*net.TCPAddr).Port)
	policy.Definition.Service = ""
	executor, err := NewLocalExecution(policy)
	if err != nil {
		t.Fatal(err)
	}
	result, err := executor.Run(t.Context(), localJob(executor))
	if err != nil || ResultEvidence(result).Outcome != "Passed" || ResultEvidence(result).Operational != "NotApplicable" {
		t.Fatalf("standalone TCP evidence: %v %v", result, err)
	}
}

func TestLocalExecutionRejectsBeforeDial(t *testing.T) {
	policy := localTestPolicy(443)
	for _, change := range []func(*LocalPolicy){
		func(p *LocalPolicy) { p.Networks = nil }, func(p *LocalPolicy) { p.Networks = []string{"::/0"} }, func(p *LocalPolicy) { p.Definition.Protocol = "redis" },
		func(p *LocalPolicy) { p.Definition.Objective = "OperationalHealth" }, func(p *LocalPolicy) { p.Identity = "" }, func(p *LocalPolicy) { p.Definition.Host = "metadata.google.internal" },
	} {
		p := policy
		change(&p)
		if _, err := NewLocalExecution(p); err == nil {
			t.Fatal("invalid local policy accepted")
		}
	}
	e, err := NewLocalExecution(policy)
	if err != nil {
		t.Fatal(err)
	}
	e.engine.dialContext = func(context.Context, string, string) (net.Conn, error) {
		t.Fatal("unauthorized operation reached dialer")
		return nil, nil
	}
	for _, change := range []func(*LocalRequest){
		func(j *LocalRequest) { j.ExecutorID = uuid.NewString() }, func(j *LocalRequest) { j.ConfigurationID = uuid.NewString() }, func(j *LocalRequest) { j.Configuration = "stale" },
		func(j *LocalRequest) { j.Policy = "stale" }, func(j *LocalRequest) { j.Deadline = time.Now().Add(-time.Second) }, func(j *LocalRequest) { j.Deadline = time.Now().Add(time.Hour) },
	} {
		j := localJob(e)
		change(&j)
		if _, err := e.Run(t.Context(), j); err == nil {
			t.Fatal("invalid job accepted")
		}
	}
	changed := policy
	changed.Definition.Port++
	updated, err := NewLocalExecution(changed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = updated.Run(t.Context(), localJob(e)); err == nil {
		t.Fatal("old job survived target change")
	}
	outside := policy
	outside.Networks = []string{"192.168.99.0/24"}
	confined, err := NewLocalExecution(outside)
	if err != nil {
		t.Fatal(err)
	}
	confined.engine.dialContext = e.engine.dialContext
	res, err := confined.Run(t.Context(), localJob(confined))
	if err != nil || ResultEvidence(res).Outcome != "Blocked" || ResultEvidence(res).Operational != "Unknown" {
		t.Fatalf("local ceiling result %v %v", res, err)
	}
}

func TestLocalTLSCancellationAndDeadlineReleaseCapacity(t *testing.T) {
	for _, cancelEarly := range []bool{true, false} {
		func() {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			p := localTestPolicy(ln.Addr().(*net.TCPAddr).Port)
			p.Definition.Protocol = "tls"
			p.Definition.Objective = LocalTLSVerification
			e, err := NewLocalExecution(p)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			j := localJob(e)
			done := make(chan struct{})
			var outcome string
			go func() {
				defer close(done)
				res, err := e.Run(ctx, j)
				if err != nil {
					t.Error(err)
					return
				}
				outcome = ResultEvidence(res).Outcome
			}()
			ln.(*net.TCPListener).SetDeadline(time.Now().Add(2 * time.Second))
			conn, err := ln.Accept()
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if cancelEarly {
				cancel()
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("worker did not stop")
			}
			if outcome == "Passed" || len(e.engine.global) != 0 || len(e.engine.active) != 0 {
				t.Fatalf("outcome=%s capacity held", outcome)
			}
		}()
	}
}

func TestEmptyExecutorAndBroadNetworkDoNotImplicitlyGrantAccess(t *testing.T) {
	for _, tc := range []struct {
		policy TargetPolicy
		host   string
	}{
		{TargetPolicy{}, "203.0.113.5"}, {TargetPolicy{Networks: []string{"0.0.0.0/0"}}, "127.0.0.1"},
	} {
		e := NewPolicyExecutor(tc.policy)
		s := ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: tc.host, Port: 443, Protocol: "tcp"}, EnvironmentID: "env", ServiceID: "svc", Source: "Core"}
		d, err := e.EvaluatePolicy(t.Context(), s)
		if err != nil || d.Decision != "Denied" {
			t.Fatalf("unexpected authorization: %+v %v", d, err)
		}
	}
}
