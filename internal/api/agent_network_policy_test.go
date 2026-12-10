package api

import (
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/company/service-registry/internal/agentstate"
	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
)

func TestAgentSynchronizesOneNetworkPolicyForTwoHTTPMonitors(t *testing.T) {
	listener := privateAgentListener(t)
	host, _, _ := net.SplitHostPort(listener.Addr().String())
	port := listener.Addr().(*net.TCPAddr).Port
	requests := make(chan string, 2)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		requests <- r.URL.Path
		w.WriteHeader(http.StatusNoContent)
	})}
	go server.Serve(listener)
	defer server.Close()
	f := agentSetup(t, port, true)
	invite := f.invite(t)
	var identity agentwire.Identity
	var session agentwire.Session
	f.want(t, 201, "POST", agentwire.Prefix+"enroll", invite.EnrollmentToken, 0,
		agentwire.Enrollment{Host: "lynx-fixture", Architecture: "amd64", Version: agentwire.Version}, &identity)
	f.want(t, 200, "POST", agentwire.Prefix+"auth/token", identity.Credential, 0, nil, &session)
	rev, err := health.LocalPolicyRevisions(f.policy)
	if err != nil {
		t.Fatal(err)
	}
	machineSequence := 1
	machine := func(status int, path string, input, out any) {
		t.Helper()
		f.want(t, status, "POST", agentwire.Prefix+path, session.Token, machineSequence, input, out)
		machineSequence++
	}
	beat := agentwire.Beat{LocalRevisions: rev, Executor: f.policy.Identity, Check: f.check, Environment: f.environmentID,
		Timeout: 5, HTTP: true, Readiness: "Ready", Version: agentwire.Version}
	machine(204, "heartbeat", beat, nil)
	rule := health.NetworkRule{Name: "Lynx HTTP services", Action: "Allow", Enabled: true, Ports: strconv.Itoa(port), ServiceID: "*",
		Destinations: []health.NetworkDestination{{Type: "IP", Value: host}, {Type: "Wildcard", Value: "*.lynx.internal"}},
		Protocols:    []string{"http"}, EnvironmentIDs: []string{f.environmentID}, ExecutionSources: []string{identity.ID},
	}
	f.want(t, 201, "POST", networkAPI, f.token, 0, rule, &rule)
	checks := map[string]string{}
	for _, path := range []string{"/ready", "/live"} {
		var created struct{ HealthCheck struct{ ID string } }
		f.want(t, 200, "POST", "/registry.v1.HealthService/CreateHealthCheck", f.token, 0, map[string]any{
			"name": "Sentinel " + path, "type": health.ParseProviderType("http").String(), "enabled": true, "agentId": identity.ID,
			"timeoutSeconds": 4, "intervalSeconds": 60,
			"directTarget": map[string]any{"environmentId": f.environmentID, "address": host, "port": port, "path": path},
		}, &created)
		checks[created.HealthCheck.ID] = path
	}
	syncRequest := agentwire.ScheduleRequest{Schema: agentwire.ScheduleSchema}
	var blocked agentwire.Schedule
	machine(200, "schedule/sync", syncRequest, &blocked)
	var statuses []storage.AgentMonitorSync
	f.want(t, 200, "GET", agentsAPI+"/"+identity.ID+"/monitors", f.token, 0, nil, &statuses)
	for _, status := range statuses {
		if status.Reason != "AgentDeploymentRestriction" {
			t.Fatalf("TCP-only policy status: %+v", status)
		}
	}
	if len(statuses) != 2 || len(blocked.Checks) != 0 {
		t.Fatalf("unexpected legacy assignment: %+v", statuses)
	}
	policy := health.LocalPolicy{Identity: f.policy.Identity, TimeoutSeconds: 5, Networks: []string{host + "/32"},
		CentralPolicy: &health.AgentDeploymentCeiling{Ports: strconv.Itoa(port), Protocols: []string{"http"}}}
	rev, err = health.LocalPolicyRevisions(policy)
	if err != nil {
		t.Fatal(err)
	}
	ceiling := *policy.CentralPolicy
	ceiling.Networks = policy.Networks
	machine(204, "heartbeat", agentwire.Beat{LocalRevisions: rev, Executor: policy.Identity, Timeout: 5,
		HTTP: true, Readiness: "Ready", Version: agentwire.Version, CentralPolicy: &ceiling}, nil)
	time.Sleep(2100 * time.Millisecond)
	var grant agentwire.Schedule
	machine(200, "schedule/sync", syncRequest, &grant)
	if grant.Network == nil || len(grant.Network.Rules) != 1 || len(grant.Checks) != 2 {
		t.Fatalf("expected one synchronized rule and two checks: %+v", grant)
	}
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "agent.db")
	state, err := agentstate.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := state.Apply(ctx, identity.ID, rev.Policy, grant, time.Now()); err != nil {
		state.Close()
		t.Fatal(err)
	}
	state.Close()
	state, err = agentstate.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer state.Close()
	applied, suspended, err := state.AppliedSchedule(ctx, identity.ID)
	if err != nil || suspended || applied.Network == nil || applied.Network.Revision != grant.Network.Revision {
		t.Fatalf("network policy was not restored from SQLite: %+v %v", applied, err)
	}
	machine(204, "schedule/ack", agentwire.ScheduleAcknowledgement{Grant: grant.Grant, Revision: grant.Revision}, nil)
	for index, check := range grant.Checks {
		if index > 0 {
			time.Sleep(2100 * time.Millisecond)
		}
		if !check.CentralPolicy {
			t.Fatalf("check requires an independent definition: %+v", check)
		}
		var request struct{ ID string }
		f.want(t, 202, "POST", agentsAPI+"/"+identity.ID+"/test", f.token, 0, map[string]string{
			"healthCheckId": check.ID, "requiredRevision": check.Revision, "idempotencyKey": uuid.NewString(),
		}, &request)
		var job agentwire.Job
		machine(200, "jobs/poll", nil, &job)
		if !job.CentralPolicy || job.Request.Managed == nil || job.Request.Network != nil || job.Request.ID != request.ID || job.PolicyRevision != applied.Network.Revision {
			t.Fatalf("unexpected execution binding: %+v", job)
		}
		started := time.Now()
		if err := state.ReserveLease(ctx, job, started); err != nil {
			t.Fatal(err)
		}
		machine(204, "jobs/start", map[string]string{"id": job.Request.ID}, nil)
		job.Request.Network = applied.Network
		runner, err := health.CentralAgentExecution(policy, *job.Request.Managed, *job.Request.Network)
		if err != nil {
			t.Fatal(err)
		}
		result, err := runner.Run(ctx, job.Request)
		report := agentwire.ObservationReport(*job.Request.Managed, health.ResultDiagnostic(result))
		if err != nil || report.Outcome != "Passed" || report.Protocol != "Detected" {
			t.Fatalf("HTTP operation failed: %+v %v", report, err)
		}
		select {
		case observed := <-requests:
			if observed != checks[check.ID] {
				t.Fatalf("wrong path %s", observed)
			}
		default:
			t.Fatal("the HTTP request did not reach the service fixture")
		}
		if err := state.FinishLease(ctx, job, started, time.Now(), report); err != nil {
			t.Fatal(err)
		}
		buffered, err := state.Pending(ctx, identity.ID, 8)
		if err != nil || len(buffered) != 1 {
			t.Fatalf("missing request result: %v %v", buffered, err)
		}
		var ack agentwire.ResultAcknowledgement
		machine(200, "schedule/result", buffered[0], &ack)
		if err := state.Acknowledge(ctx, identity.ID, ack, time.Now()); err != nil || ack.Disposition != "Stored" {
			t.Fatalf("completion was not ingested: %+v %v", ack, err)
		}
	}
	// A Core Allow cannot override the site's operator-owned protocol ceiling.
	outside := grant.Checks[0].Definition
	outside.Protocol = "https"
	if _, err := health.CentralAgentExecution(policy, outside, *grant.Network); err == nil {
		t.Fatal("the synchronized policy bypassed the independent ceiling")
	}
	rule.Enabled = false
	f.want(t, 200, "PUT", networkAPI+"/"+rule.ID, f.token, 0, rule, nil)
	var renewed agentwire.Schedule
	syncRequest.Applied = grant.Revision
	time.Sleep(2100 * time.Millisecond)
	machine(200, "schedule/sync", syncRequest, &renewed)
	if renewed.Network == nil || renewed.Network.Revision == grant.Network.Revision || len(renewed.Checks) != 0 {
		t.Fatalf("revocation did not replace the active schedule: %+v", renewed)
	}
	if err := state.Apply(ctx, identity.ID, rev.Policy, renewed, time.Now()); err != nil {
		t.Fatal(err)
	}
	if work, err := state.Claim(ctx, identity.ID, rev.Policy, time.Now()); err != nil || work != nil {
		t.Fatalf("revoked check remained scheduled: %+v %v", work, err)
	}
}

func privateAgentListener(t *testing.T) net.Listener {
	t.Helper()
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		ip, _, err := net.ParseCIDR(address.String())
		if err == nil && ip.To4() != nil && ip.IsPrivate() && health.AgentAddress(ip.String()) {
			listener, err := net.Listen("tcp4", net.JoinHostPort(ip.String(), "0"))
			if err == nil {
				t.Cleanup(func() { _ = listener.Close() })
				return listener
			}
		}
	}
	t.Skip("isolated runner has no bindable private IPv4 interface")
	return nil
}
