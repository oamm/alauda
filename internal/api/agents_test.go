package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/agentstate"
	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const agentFixtureIP = "10.254.117.19"

type agentFixture struct {
	*publicFixture
	server *httptest.Server
	check  string
	policy health.LocalPolicy
}

func agentSetup(t *testing.T, port int, runtimeMode ...bool) *agentFixture {
	t.Helper()
	return agentSetupTarget(t, agentFixtureIP, port, runtimeMode...)
}

func agentSetupTarget(t *testing.T, host string, port int, runtimeMode ...bool) *agentFixture {
	t.Helper()
	f := newPublicFixture(t)
	ctx := context.Background()
	reg := requireRegistration(t, f.request("POST", registerRoute, fmt.Sprintf(`{"environment":"stg","instance":{"name":"agent-fixture","address":%q},"endpoints":[{"name":"probe","kind":"tcp","port":%d}]}`, host, port)))
	check, e := storage.NewHealthRepository(f.db).CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{InstanceId: reg.Instance.ID, EndpointId: reg.Endpoints[0].ID, Name: "Agent reachability", Enabled: true, Type: health.ParseProviderType("tcp"), TimeoutSeconds: 5, IntervalSeconds: 60, Metadata: map[string]string{health.OperationKey: health.OperationConnect}})
	if e != nil {
		t.Fatal(e)
	}
	f.mux = http.NewServeMux()
	s := httptest.NewTLSServer(f.mux)
	t.Cleanup(s.Close)
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}, Health: config.HealthConfig{AllowedNetworks: []string{agentFixtureIP + "/32"}, AllowedPorts: []int{port}}}
	if len(runtimeMode) > 0 && runtimeMode[0] {
		disabled := false
		cfg.NetworkSecurity = config.NetworkSecurityConfig{ManagementMode: health.PolicyOnly, DeploymentCeiling: &config.NetworkCeilingConfig{Enabled: &disabled}}
	}
	cfg.Agents.Enabled = true
	cfg.Agents.CoreURL = s.URL
	RegisterRoutesWithConfig(f.mux, f.db, cfg)
	kind, pin := "IP", ""
	if host != agentFixtureIP {
		kind, pin = "Hostname", agentFixtureIP
	}
	rule, _ := json.Marshal(health.NetworkRule{Name: "Fixture Agent TCP", Action: "Allow", Justification: "Controlled local fixture", Source: "Agent", Protocol: "tcp", DestinationType: kind, Destination: host, Ports: strconv.Itoa(port), EnvironmentID: f.environmentID, ServiceID: f.serviceID, Enabled: true})
	if r := f.request("POST", networkAPI, string(rule)); r.Code != 201 {
		t.Fatalf("fixture policy %d", r.Code)
	}
	return &agentFixture{f, s, check.Id, health.LocalPolicy{Identity: uuid.NewString(), Networks: []string{agentFixtureIP + "/32"}, TimeoutSeconds: 5, Definition: health.LocalDefinition{ID: check.Id, Environment: f.environmentID, Service: f.serviceID, Host: host, HostPin: pin, Port: port, Protocol: "tcp", Objective: health.LocalTCPVerification}}}
}
func (f *agentFixture) call(method, path, token string, seq int, body any) (int, []byte, error) {
	raw, e := json.Marshal(body)
	if e != nil {
		return 0, nil, e
	}
	r, e := http.NewRequest(method, f.server.URL+path, bytes.NewReader(raw))
	if e != nil {
		return 0, nil, e
	}
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Alauda-Protocol", agentwire.Protocol)
	r.Header.Set("Alauda-Sequence", strconv.Itoa(seq))
	resp, e := f.server.Client().Do(r)
	if e != nil {
		return 0, nil, e
	}
	defer resp.Body.Close()
	data, e := io.ReadAll(resp.Body)
	return resp.StatusCode, data, e
}
func (f *agentFixture) want(t *testing.T, code int, method, path, token string, seq int, body, out any) {
	t.Helper()
	got, data, e := f.call(method, path, token, seq, body)
	if got != code || e != nil {
		t.Fatalf("%s: HTTP %d, want %d (%v)", path, got, code, e)
	}
	if out != nil {
		if e = json.Unmarshal(data, out); e != nil {
			t.Fatal(e)
		}
	}
}

type invitation struct{ ID, EnrollmentToken string }

func (f *agentFixture) invite(t *testing.T) invitation {
	t.Helper()
	var out invitation
	f.want(t, 201, "POST", agentsAPI+"/enrollments", f.token, 0, map[string]any{"name": "Local runner", "environmentId": f.environmentID}, &out)
	return out
}

func TestAgentPinnedHostnameUsesAssignedLeaseAndReportsDNS(t *testing.T) {
	f := agentSetupTarget(t, "agent-only.invalid", 16379, true)
	const prefix = agentwire.Prefix
	invite := f.invite(t)
	var id agentwire.Identity
	f.want(t, 201, "POST", prefix+"enroll", invite.EnrollmentToken, 0, agentwire.Enrollment{Host: "pod", Architecture: "amd64", Version: agentwire.Version}, &id)
	var session agentwire.Session
	f.want(t, 200, "POST", prefix+"auth/token", id.Credential, 0, nil, &session)
	assign := agentsAPI + "/" + id.ID + "/assignment"
	selection := map[string]string{"checkId": f.check}
	f.want(t, 400, "PUT", assign, f.token, 0, selection, nil)
	revisions, err := health.LocalPolicyRevisions(f.policy)
	if err != nil {
		t.Fatal(err)
	}
	beat := agentwire.Beat{LocalRevisions: revisions, Check: f.check, Executor: f.policy.Identity, Version: agentwire.Version, Readiness: "Ready", Timeout: 5, HostPin: f.policy.Definition.HostPin, Hostname: "replacement-pod"}
	f.want(t, 204, "POST", prefix+"heartbeat", session.Token, 1, beat, nil)
	f.want(t, 200, "PUT", assign, f.token, 0, selection, nil)
	var evaluated health.NetworkDecision
	f.want(t, 200, "POST", networkAPI+"/evaluate", f.token, 0, map[string]string{"healthCheckId": f.check}, &evaluated)
	if evaluated.Source != "Agent" || evaluated.CanRunSaved || evaluated.AssignedAgent == nil || evaluated.AssignedAgent.Reason != "AgentMonitorSynchronizationRequired" || evaluated.AssignedAgent.Hostname != "replacement-pod" || evaluated.Connectivity != "NotTested" || evaluated.Decision != "Indeterminate" {
		t.Fatalf("static evaluation reported runtime evidence or blocked the assigned Agent: %+v", evaluated)
	}
	f.want(t, 409, "POST", agentsAPI+"/"+id.ID+"/test", f.token, 0, map[string]string{"healthCheckId": f.check, "requiredRevision": "unacknowledged"}, nil)
	var job agentwire.Job
	f.want(t, 200, "POST", prefix+"jobs/poll", session.Token, 2, nil, &job)
	if job.Agent != id.ID || job.Request.LocalRevisions != revisions || job.Environment != f.environmentID {
		t.Fatalf("lease does not bind the requested Agent, check and pinned configuration: %+v", job)
	}
	report := agentwire.Report{ID: job.Request.ID, Outcome: "Passed", Level: "TCP", Reachability: "Reachable", Code: "Verified", Operational: "NotApplicable", Protocol: "NotApplicable", TLS: "NotApplicable", Capabilities: []string{"TCP"}}
	f.want(t, 400, "POST", prefix+"jobs/complete", session.Token, 3, report, nil)
	report.DNS, report.Addresses = "Passed", "Passed"
	f.want(t, 204, "POST", prefix+"jobs/complete", session.Token, 4, report, nil)
	var history []storage.AgentObservation
	f.want(t, 200, "GET", agentsAPI+"/"+id.ID+"/history", f.token, 0, nil, &history)
	if len(history) != 1 || history[0].Report == nil || history[0].Report.DNS != "Passed" || history[0].Report.Addresses != "Passed" || history[0].CentralRevision == "" {
		t.Fatalf("missing stored Agent evidence: %+v", history)
	}
}
func TestAgentLifecycleTLS(t *testing.T) {
	f := agentSetup(t, 16379)
	ctx := context.Background()
	const prefix = agentwire.Prefix
	f.want(t, 401, "POST", agentsAPI+"/enrollments", "", 0, nil, nil)
	first, err := storage.NewEnvironmentRepository(f.db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "agent-home", Name: "Agent home"})
	if err != nil {
		t.Fatal(err)
	}
	var i invitation
	f.want(t, 201, "POST", agentsAPI+"/enrollments", f.token, 0, map[string]any{"name": "Shared runner", "environmentIds": []string{first.Id, f.environmentID}}, &i)
	in := agentwire.Enrollment{Host: "local", Architecture: "amd64", Version: "0.1.0"}
	// A consumed token must have exactly one winner even with two simultaneous join attempts.
	var wg sync.WaitGroup
	ch := make(chan agentwire.Identity, 2)
	for range 2 {
		wg.Go(func() {
			code, data, e := f.call("POST", prefix+"enroll", i.EnrollmentToken, 0, in)
			if e != nil {
				t.Error(e)
				return
			}
			if code == 201 {
				var id agentwire.Identity
				if e = json.Unmarshal(data, &id); e != nil {
					t.Error(e)
				}
				ch <- id
			} else if code != 401 {
				t.Errorf("enroll: %d", code)
			}
		})
	}
	wg.Wait()
	close(ch)
	if len(ch) != 1 {
		t.Fatalf("enrollment winners: %d", len(ch))
	}
	id := <-ch
	f.want(t, 401, "POST", prefix+"enroll", i.EnrollmentToken, 0, in, nil)
	other := f.invite(t)
	f.want(t, 200, "POST", agentsAPI+"/"+other.ID+"/revoke", f.token, 0, nil, nil)
	f.want(t, 401, "POST", prefix+"enroll", other.EnrollmentToken, 0, in, nil)
	expired := f.invite(t)
	if _, e := f.db.Exec(ctx, "UPDATE monitoring_agents SET enrollment_expires=1 WHERE id=?", expired.ID); e != nil {
		t.Fatal(e)
	}
	f.want(t, 401, "POST", prefix+"enroll", expired.EnrollmentToken, 0, in, nil)
	var s agentwire.Session
	f.want(t, 200, "POST", prefix+"auth/token", id.Credential, 0, nil, &s)
	f.want(t, 401, "GET", agentsAPI, s.Token, 0, nil, nil)
	f.want(t, 204, "POST", prefix+"heartbeat", s.Token, 1, agentwire.Beat{Version: agentwire.Version, Readiness: "Restricted"}, nil)
	f.want(t, 401, "POST", prefix+"jobs/poll", s.Token, 1, nil, nil)
	f.want(t, 204, "POST", prefix+"jobs/poll", s.Token, 2, nil, nil)
	x, e := health.NewLocalExecution(f.policy)
	if e != nil {
		t.Fatal(e)
	}
	beat := agentwire.Beat{LocalRevisions: x.Revisions(), Check: f.check, Executor: f.policy.Identity, Version: agentwire.Version, Readiness: "Ready", Timeout: 5}
	f.want(t, 204, "POST", prefix+"heartbeat", s.Token, 3, beat, nil)
	f.want(t, 200, "PUT", agentsAPI+"/"+id.ID+"/assignment", f.token, 0, map[string]string{"checkId": f.check}, nil)
	repo := storage.NewHealthRepository(f.db)
	check, e := repo.GetHealthCheckTarget(ctx, f.check)
	if e != nil {
		t.Fatal(e)
	}
	_, claimed, e := repo.ClaimHealthCheck(ctx, check.Check, false)
	if e != nil || claimed {
		t.Fatal("Core claimed the assigned check", e)
	}
	var evaluation health.NetworkDecision
	f.want(t, 200, "POST", networkAPI+"/evaluate", f.token, 0, map[string]string{"healthCheckId": f.check}, &evaluation)
	if evaluation.AssignedAgent == nil || evaluation.AssignedAgent.ID != id.ID || evaluation.CanRunSaved || evaluation.AssignedAgent.Reason != "AgentMonitorSynchronizationRequired" ||
		evaluation.Source != "Agent" || evaluation.Connectivity != "NotTested" || evaluation.DNSStatus != "Not applicable" {
		t.Fatalf("unexpected static Agent evaluation: %+v", evaluation)
	}
	var failure map[string]any
	f.want(t, 400, "POST", networkAPI+"/evaluate", f.token, 0, map[string]string{"healthCheckId": f.check, "mode": "validate-destination"}, &failure)
	if failure["code"] != "AgentAssignedCheckRequired" {
		t.Fatalf("unexpected result for a Core destination validation request on an Agent check: %+v", failure)
	}
	f.want(t, 409, "POST", agentsAPI+"/"+id.ID+"/test", f.token, 0, map[string]string{"healthCheckId": uuid.NewString()}, nil)
	f.want(t, 409, "POST", agentsAPI+"/"+id.ID+"/test", f.token, 0, map[string]string{"healthCheckId": f.check, "requiredRevision": "unacknowledged"}, nil)
	var job agentwire.Job
	f.want(t, 200, "POST", prefix+"jobs/poll", s.Token, 4, nil, &job)
	if job.Agent != id.ID || job.Environment != f.environmentID || id.Environment != first.Id || job.Request.LocalRevisions != x.Revisions() {
		t.Fatal("invalid lease scope")
	}
	f.want(t, 204, "POST", prefix+"jobs/poll", s.Token, 5, nil, nil)
	forged := agentwire.Report{ID: job.Request.ID, Outcome: "Passed", Level: "TCP", Reachability: "Reachable", Code: "Verified", Operational: "Healthy", Protocol: "Detected", TLS: "NotApplicable", Capabilities: []string{"TCP"}}
	f.want(t, 400, "POST", prefix+"jobs/complete", s.Token, 6, forged, nil)
	forged.Operational = "NotApplicable"
	forged.Protocol = "NotApplicable"
	f.want(t, 204, "POST", prefix+"jobs/complete", s.Token, 7, forged, nil)
	f.want(t, 204, "POST", prefix+"jobs/complete", s.Token, 8, forged, nil)
	runs, e := f.db.AgentResults(ctx, id.ID)
	if e != nil || len(runs) != 1 || runs[0].State != "Completed" {
		t.Fatal("missing individual observation", e)
	}
	// The same identity cannot reuse staging's allow rule in another mapped environment.
	reg := requireRegistration(t, f.request("POST", registerRoute, fmt.Sprintf(`{"environment":"agent-home","instance":{"name":"second-fixture","address":%q},"endpoints":[{"name":"probe","kind":"tcp","port":16379}]}`, agentFixtureIP)))
	second, e := repo.CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{InstanceId: reg.Instance.ID, EndpointId: reg.Endpoints[0].ID, Name: "Second check", Enabled: true, Type: health.ParseProviderType("tcp"), TimeoutSeconds: 5, IntervalSeconds: 60, Metadata: map[string]string{health.OperationKey: health.OperationConnect}})
	if e != nil {
		t.Fatal(e)
	}
	assign := agentsAPI + "/" + id.ID + "/assignment"
	f.want(t, 200, "PUT", assign, f.token, 0, map[string]string{"expectedCheck": f.check}, nil)
	policy := f.policy
	policy.Definition.ID, policy.Definition.Environment = second.Id, first.Id
	secondExec, e := health.NewLocalExecution(policy)
	if e != nil {
		t.Fatal(e)
	}
	secondBeat := beat
	secondBeat.Check, secondBeat.LocalRevisions = second.Id, secondExec.Revisions()
	f.want(t, 204, "POST", prefix+"heartbeat", s.Token, 9, secondBeat, nil)
	f.want(t, 403, "PUT", assign, f.token, 0, map[string]string{"checkId": second.Id}, nil)
	rule, _ := json.Marshal(health.NetworkRule{Name: "Home Agent TCP", Action: "Allow", Justification: "Controlled fixture", Source: "Agent", Protocol: "tcp", DestinationType: "IP", Destination: agentFixtureIP, Ports: "16379", EnvironmentID: first.Id, ServiceID: f.serviceID, Enabled: true})
	if r := f.request("POST", networkAPI, string(rule)); r.Code != 201 {
		t.Fatal("second policy", r.Code)
	}
	f.want(t, 200, "PUT", assign, f.token, 0, map[string]string{"checkId": second.Id}, nil)
	f.want(t, 200, "POST", prefix+"jobs/poll", s.Token, 10, nil, &job)
	if job.Agent != id.ID || job.Environment != first.Id || job.Request.ConfigurationID != second.Id {
		t.Fatal("wrong job environment")
	}
	forged.ID = job.Request.ID
	f.want(t, 204, "POST", prefix+"jobs/complete", s.Token, 11, forged, nil)
	f.want(t, 409, "PUT", agentsAPI+"/"+id.ID, f.token, 0, map[string]any{"name": "Shared runner", "environmentIds": []string{f.environmentID}, "expectedEnvironmentIds": []string{first.Id, f.environmentID}}, nil)
	for _, table := range []string{"audit_logs", "monitoring_agents", "monitoring_agent_jobs"} {
		rows, e := f.db.Query(ctx, "SELECT * FROM "+table)
		if e != nil {
			t.Fatal(e)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			refs := make([]any, len(cols))
			for j := range vals {
				refs[j] = &vals[j]
			}
			if e = rows.Scan(refs...); e != nil {
				t.Fatal(e)
			}
			for _, v := range vals {
				for _, secret := range []string{i.EnrollmentToken, id.Credential, s.Token} {
					if strings.Contains(fmt.Sprint(v), secret) {
						t.Fatal("credential persisted", table)
					}
				}
			}
		}
		rows.Close()
	}
	f.want(t, 200, "POST", agentsAPI+"/"+id.ID+"/revoke", f.token, 0, nil, nil)
	f.want(t, 401, "POST", prefix+"jobs/poll", s.Token, 12, nil, nil)
	f.want(t, 410, "POST", prefix+"auth/token", id.Credential, 0, nil, nil)
	if _, ok, e := repo.ClaimHealthCheck(ctx, second, false); e != nil || ok {
		t.Fatal("revocation enabled Core fallback")
	}
	// Credential lifetime is independent from heartbeat freshness.
	if time.Now().Unix() >= s.Expires || s.Expires > time.Now().Unix()+121 {
		t.Fatal("unbounded session")
	}
}

func TestIdleAgentReadinessAndExecutionRestriction(t *testing.T) {
	f := agentSetup(t, 16379)
	invite := f.invite(t)
	var id agentwire.Identity
	f.want(t, 201, "POST", agentwire.Prefix+"enroll", invite.EnrollmentToken, 0,
		agentwire.Enrollment{Host: "idle", Architecture: "amd64", Version: agentwire.Version}, &id)
	var session agentwire.Session
	f.want(t, 200, "POST", agentwire.Prefix+"auth/token", id.Credential, 0, nil, &session)
	beat := agentwire.Beat{Readiness: "Ready", Version: agentwire.Version, Executor: f.policy.Identity,
		LocalRevisions: health.LocalRevisions{Policy: strings.Repeat("a", 64)}}
	f.want(t, 204, "POST", agentwire.Prefix+"heartbeat", session.Token, 1, beat, nil)
	var idle storage.AgentView
	f.want(t, 200, "GET", agentsAPI+"/"+id.ID, f.token, 0, nil, &idle)
	if idle.Readiness != "Ready" || idle.Connectivity != "Online" || idle.Check != "" || idle.LocalCheck != "" || idle.ReadinessReason != "" {
		t.Fatalf("idle execution readiness: %+v", idle)
	}
	f.want(t, 204, "POST", agentwire.Prefix+"jobs/poll", session.Token, 2, nil, nil)
	beat.Configuration = strings.Repeat("a", 64)
	f.want(t, 400, "POST", agentwire.Prefix+"heartbeat", session.Token, 3, beat, nil)
	f.want(t, 204, "POST", agentwire.Prefix+"heartbeat", session.Token, 4,
		agentwire.Beat{Version: agentwire.Version, Readiness: "Restricted"}, nil)
	f.want(t, 200, "GET", agentsAPI+"/"+id.ID, f.token, 0, nil, &idle)
	if idle.ReadinessReason != agentwire.LocalExecutionDisabled || idle.Connectivity != "Online" {
		t.Fatalf("default installer policy classification: %+v", idle)
	}
	f.want(t, 200, "POST", agentsAPI+"/"+id.ID+"/disable", f.token, 0, nil, nil)
	code, body, err := f.call("POST", agentwire.Prefix+"auth/token", id.Credential, 0, nil)
	if err != nil || code != http.StatusForbidden || strings.TrimSpace(string(body)) != agentwire.AgentDisabled {
		t.Fatalf("disabled credential classification: HTTP %d %q (%v)", code, body, err)
	}
	f.want(t, 200, "GET", agentsAPI+"/"+id.ID, f.token, 0, nil, &idle)
	if idle.Readiness != "Disabled" || idle.ReadinessReason != agentwire.AgentDisabled {
		t.Fatalf("disabled execution readiness: %+v", idle)
	}
}

func TestAgentPermissionAndDeploymentBoundaries(t *testing.T) {
	f := agentSetup(t, 18043)
	ctx := t.Context()
	invite := f.invite(t)
	var user string
	if e := f.db.QueryRow(ctx, "SELECT id FROM users WHERE username='fixture-admin'").Scan(&user); e != nil {
		t.Fatal(e)
	}
	repo := auth.NewRepository(f.db)
	token := func(env string, scopes ...auth.Scope) string {
		v, e := repo.CreateToken(ctx, auth.CreateTokenInput{UserID: user, Name: "scoped fixture", EnvironmentIDs: []string{env}, Scopes: scopes})
		if e != nil {
			t.Fatal(e)
		}
		return v.Secret
	}
	wrong := token(uuid.NewString(), "agents.read", "agents.enroll", "agents.manage", "agents.revoke")
	f.want(t, 404, "GET", agentsAPI+"/"+invite.ID, wrong, 0, nil, nil)
	f.want(t, 404, "POST", agentsAPI+"/"+invite.ID+"/revoke", wrong, 0, nil, nil)
	deletion := map[string]any{"confirmed": true, "expectedCheck": ""}
	f.want(t, 404, "DELETE", agentsAPI+"/"+invite.ID, wrong, 0, deletion, nil)
	f.want(t, 403, "POST", agentsAPI+"/enrollments", wrong, 0, map[string]any{"name": "x", "environmentId": f.environmentID}, nil)
	f.want(t, 403, "POST", agentsAPI+"/enrollments", wrong, 0, map[string]any{"name": "Shared", "environmentIds": []string{f.environmentID}}, nil)
	var page struct {
		Counts storage.AgentCounts
		Agents []storage.AgentView
	}
	f.want(t, 200, "GET", agentsAPI, wrong, 0, nil, &page)
	if page.Counts.Total != 0 || len(page.Agents) != 0 {
		t.Fatal("unscoped inventory")
	}
	otherEnvironment, err := storage.NewEnvironmentRepository(f.db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "agent-remote", Name: "Remote"})
	if err != nil {
		t.Fatal(err)
	}
	limited := token(f.environmentID, "agents.read", "agents.enroll", "agents.manage")
	both := []string{f.environmentID, otherEnvironment.Id}
	f.want(t, 403, "POST", agentsAPI+"/enrollments", limited, 0, map[string]any{"name": "Unauthorized shared identity", "environmentIds": both}, nil)
	f.want(t, 403, "PUT", agentsAPI+"/"+invite.ID, limited, 0, map[string]any{"name": "Scoped runner", "environmentIds": both, "expectedEnvironmentIds": []string{f.environmentID}}, nil)
	f.want(t, 400, "POST", agentsAPI+"/enrollments", limited, 0, map[string]any{"name": "Duplicate", "environmentIds": []string{f.environmentID, f.environmentID}}, nil)
	read := token(f.environmentID, "agents.read")
	f.want(t, 200, "GET", agentsAPI+"/"+invite.ID, read, 0, nil, nil)
	f.want(t, 403, "DELETE", agentsAPI+"/"+invite.ID, read, 0, deletion, nil)
	manageOnly := token(f.environmentID, "agents.manage")
	for _, id := range []string{invite.ID, uuid.NewString()} {
		f.want(t, 403, "DELETE", agentsAPI+"/"+id, manageOnly, 0, deletion, nil)
	}
	f.want(t, 200, "GET", agentsAPI+"?search=Local&pageSize=1", read, 0, nil, &page)
	if page.Counts.Total != 1 || len(page.Agents) != 1 {
		t.Fatal("missing scoped agent")
	}
	f.want(t, 403, "POST", agentsAPI+"/enrollments", read, 0, nil, nil)
	f.want(t, 403, "GET", agentsAPI+"/"+invite.ID+"/audit", read, 0, nil, nil)
	f.want(t, 200, "GET", agentsAPI+"/"+invite.ID+"/audit", f.token, 0, nil, nil)
	f.want(t, 200, "GET", agentsAPI+"/"+invite.ID+"/history", read, 0, nil, nil)
	f.want(t, 400, "GET", agentsAPI+"?pageSize=501", read, 0, nil, nil)
	key, e := repo.CreateApplicationKey(ctx, auth.CreateApplicationKeyInput{Name: "fixture machine", Scopes: []auth.Scope{"agents.read", "agents.manage"}})
	if e != nil {
		t.Fatal(e)
	}
	f.want(t, 403, "GET", agentsAPI, key.Secret, 0, nil, nil)
	f.want(t, 400, "POST", agentsAPI+"/enrollments", f.token, 0, map[string]any{"name": "x", "environmentId": f.environmentID, "minutes": 16}, nil)
	f.want(t, 400, "POST", agentwire.Prefix+"enroll", invite.EnrollmentToken, 0, map[string]string{"hostname": "x", "architecture": "amd64", "version": "0.1.0", "password": "canary-unauthorized"}, nil)
	for _, tc := range []struct {
		method, path string
		tls          bool
		protocol     string
		code         int
	}{{"POST", "enroll", false, "1", 403}, {"GET", "enroll", true, "1", 403}, {"POST", "enroll", true, "2", 426}} {
		scheme := "http"
		if tc.tls {
			scheme = "https"
		}
		r := httptest.NewRequest(tc.method, scheme+"://fixture"+agentwire.Prefix+tc.path, nil)
		r.Header.Set("Alauda-Protocol", tc.protocol)
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("transport gate got %d", w.Code)
		}
	}
	var id agentwire.Identity
	f.want(t, 201, "POST", agentwire.Prefix+"enroll", invite.EnrollmentToken, 0, agentwire.Enrollment{Host: "fixture", Architecture: "arm64", Version: agentwire.Version}, &id)
	f.want(t, 204, "POST", agentwire.Prefix+"auth/status", id.Credential, 0, nil, nil)
	var session agentwire.Session
	f.want(t, 200, "POST", agentwire.Prefix+"auth/token", id.Credential, 0, nil, &session)
	f.want(t, 400, "POST", agentwire.Prefix+"heartbeat", session.Token, 1, agentwire.Beat{Readiness: "Ready", Version: agentwire.Version}, nil)
	f.want(t, 400, "POST", agentwire.Prefix+"heartbeat", session.Token, 2, agentwire.Beat{Readiness: "invalid", Version: agentwire.Version}, nil)
	f.want(t, 400, "POST", agentwire.Prefix+"heartbeat", session.Token, 3, agentwire.Beat{Readiness: "Restricted", Version: "injected\nvalue"}, nil)
	for index, status := range []string{"Invalid policy", agentwire.ExecutionPolicyUnavailable} {
		f.want(t, 204, "POST", agentwire.Prefix+"heartbeat", session.Token, 4+index, agentwire.Beat{Readiness: status, Version: agentwire.Version}, nil)
		var view storage.AgentView
		f.want(t, 200, "GET", agentsAPI+"/"+id.ID, f.token, 0, nil, &view)
		if view.Connectivity != "Online" || view.Readiness != "Restricted" || view.ReadinessReason != agentwire.LocalReadinessReason(status) {
			t.Fatalf("incorrect readiness after %q: %s %s", status, view.Readiness, view.ReadinessReason)
		}
	}
	f.want(t, 200, "GET", agentsAPI+"/options/checks/"+f.check, f.token, 0, nil, nil)
	f.want(t, 204, "POST", agentwire.Prefix+"leave", session.Token, 6, nil, nil)
	f.want(t, 410, "POST", agentwire.Prefix+"auth/token", id.Credential, 0, nil, nil)
}

func TestAgentInvitationReplacementAndDeletion(t *testing.T) {
	f := agentSetup(t, 18043)
	enroll := agentwire.Enrollment{Host: "fixture", Architecture: "amd64", Version: agentwire.Version}
	deleteInput := map[string]any{"confirmed": true, "expectedCheck": ""}
	pending := f.invite(t)
	path := agentsAPI + "/" + pending.ID
	f.want(t, 400, "DELETE", path, f.token, 0, map[string]any{"confirmed": false, "expectedCheck": ""}, nil)
	var replacement invitation
	f.want(t, 201, "POST", path+"/enrollment", f.token, 0, map[string]string{"action": "Replace"}, &replacement)
	if replacement.EnrollmentToken == "" || replacement.EnrollmentToken == pending.EnrollmentToken {
		t.Fatal("replacement did not issue a fresh token")
	}
	f.want(t, 401, "POST", agentwire.Prefix+"enroll", pending.EnrollmentToken, 0, enroll, nil)
	f.want(t, 204, "DELETE", path, f.token, 0, deleteInput, nil)
	f.want(t, 404, "GET", path, f.token, 0, nil, nil)
	f.want(t, 401, "POST", agentwire.Prefix+"enroll", replacement.EnrollmentToken, 0, enroll, nil)
	revoked := f.invite(t)
	f.want(t, 200, "POST", agentsAPI+"/"+revoked.ID+"/revoke", f.token, 0, nil, nil)
	f.want(t, 204, "DELETE", agentsAPI+"/"+revoked.ID, f.token, 0, deleteInput, nil)

	racing := f.invite(t)
	var wg sync.WaitGroup
	var identity agentwire.Identity
	wg.Go(func() {
		code, data, err := f.call("POST", agentwire.Prefix+"enroll", racing.EnrollmentToken, 0, enroll)
		if err != nil || (code != 201 && code != 401) {
			t.Errorf("unexpected enrollment HTTP %d (%v)", code, err)
		}
		if code == 201 && json.Unmarshal(data, &identity) != nil {
			t.Error("unable to decode race winner identity")
		}
	})
	wg.Go(func() {
		code, _, err := f.call("DELETE", agentsAPI+"/"+racing.ID, f.token, 0, deleteInput)
		if err != nil || code != 204 {
			t.Errorf("unexpected deletion HTTP %d (%v)", code, err)
		}
	})
	wg.Wait()
	if identity.Credential != "" {
		f.want(t, 401, "POST", agentwire.Prefix+"auth/token", identity.Credential, 0, nil, nil)
	}
	f.want(t, 401, "POST", agentwire.Prefix+"enroll", racing.EnrollmentToken, 0, enroll, nil)
	var page struct{ Counts storage.AgentCounts }
	f.want(t, 200, "GET", agentsAPI, f.token, 0, nil, &page)
	if page.Counts.Total != 0 {
		t.Fatal("deleted agents remain in inventory")
	}
}

func TestAgentDeletionInventoryStates(t *testing.T) {
	f := agentSetup(t, 18044)
	input := agentDeletionInput{Confirmed: true, ExpectedCheck: new(string)}
	for _, tc := range []struct {
		state, status         string
		registered, heartbeat int64
		readiness             string
	}{
		{"Pending", "Enabled", 0, 0, "Restricted"},
		{"Restricted", "Enabled", 1, time.Now().Unix(), "Restricted"},
		{"Offline", "Enabled", 1, 1, "Ready"},
		{"Online", "Enabled", 1, time.Now().Unix(), "Ready"},
		{"Disabled", "Disabled", 1, 1, "Restricted"},
		{"Revoked", "Revoked", 0, 0, "Restricted"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			a := f.invite(t)
			path := agentsAPI + "/" + a.ID
			if _, err := f.db.Exec(t.Context(), "UPDATE monitoring_agents SET status=?,registered=?,heartbeat=?,readiness=? WHERE id=?", tc.status, tc.registered, tc.heartbeat, tc.readiness, a.ID); err != nil {
				t.Fatal(err)
			}
			var view storage.AgentView
			f.want(t, 200, "GET", path, f.token, 0, nil, &view)
			if view.InventoryStatus != tc.state || view.ID != a.ID {
				t.Fatal("unexpected fixture state", view.InventoryStatus)
			}
			f.want(t, 204, "DELETE", path, f.token, 0, input, nil)
			var result struct {
				Code string `json:"code"`
			}
			f.want(t, 404, "DELETE", path, f.token, 0, input, &result)
			if result.Code != "agent_not_found" {
				t.Fatal("unexpected repeat response", result.Code)
			}
			var page struct {
				Counts storage.AgentCounts
				Agents []storage.AgentView
			}
			f.want(t, 200, "GET", agentsAPI, f.token, 0, nil, &page)
			if len(page.Agents) != 0 || page.Counts.Total != 0 {
				t.Fatal("deleted row remained visible")
			}
		})
	}
	a := f.invite(t)
	path := agentsAPI + "/" + a.ID
	if _, err := f.db.Exec(t.Context(), "UPDATE health_checks SET execution_agent_id=? WHERE id=?", a.ID, f.check); err != nil {
		t.Fatal(err)
	}
	input.ExpectedCheck = &f.check
	input.AcknowledgeAssignment = true
	var denied struct {
		Code string `json:"code"`
	}
	f.want(t, 409, "DELETE", path, f.token, 0, input, &denied)
	if denied.Code != "agent_has_assignments" {
		t.Fatal("missing dependency error", denied.Code)
	}
	var view storage.AgentView
	f.want(t, 200, "GET", path, f.token, 0, nil, &view)
	if view.Check != f.check {
		t.Fatal("deletion detached a health check")
	}
}

func TestAgentAuthenticationRacingDeletion(t *testing.T) {
	f := agentSetup(t, 18045)
	a := f.invite(t)
	var identity agentwire.Identity
	f.want(t, 201, "POST", agentwire.Prefix+"enroll", a.EnrollmentToken, 0, agentwire.Enrollment{Host: "fixture", Architecture: "amd64", Version: agentwire.Version}, &identity)
	var previous agentwire.Session
	f.want(t, 200, "POST", agentwire.Prefix+"auth/token", identity.Credential, 0, nil, &previous)
	input := agentDeletionInput{Confirmed: true, ExpectedCheck: new(string)}
	start := make(chan struct{})
	deleted := make(chan int, 2)
	var session agentwire.Session
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			<-start
			code, _, err := f.call("DELETE", agentsAPI+"/"+a.ID, f.token, 0, input)
			if err != nil {
				t.Error(err)
			}
			deleted <- code
		})
	}
	wg.Go(func() {
		<-start
		code, data, err := f.call("POST", agentwire.Prefix+"auth/token", identity.Credential, 0, nil)
		if err != nil {
			t.Error(err)
			return
		}
		switch code {
		case 200:
			if err := json.Unmarshal(data, &session); err != nil {
				t.Error(err)
			}
		case 401:
		default:
			t.Errorf("unexpected authentication status %d", code)
		}
	})
	close(start)
	wg.Wait()
	close(deleted)
	counts := map[int]int{}
	for code := range deleted {
		counts[code]++
	}
	if counts[204] != 1 || counts[404] != 1 {
		t.Fatalf("duplicate deletion outcomes %v", counts)
	}
	for _, token := range []string{previous.Token, session.Token} {
		if token != "" {
			f.want(t, 401, "POST", agentwire.Prefix+"heartbeat", token, 1, agentwire.Beat{Version: agentwire.Version, Readiness: "Restricted"}, nil)
		}
	}
	f.want(t, 401, "POST", agentwire.Prefix+"auth/token", identity.Credential, 0, nil, nil)
	f.want(t, 404, "GET", agentsAPI+"/"+a.ID, f.token, 0, nil, nil)
}

func TestAgentDeletionAuditFailureRollsBack(t *testing.T) {
	f := agentSetup(t, 18046)
	invite := f.invite(t)
	path := agentsAPI + "/" + invite.ID
	// Force a storage constraint failure after credential invalidation, before commit.
	_, err := f.db.Exec(t.Context(), `CREATE TRIGGER deletion_fixture BEFORE INSERT ON audit_logs
		WHEN NEW.action='AgentDeleted' BEGIN SELECT RAISE(ABORT,'private fixture detail'); END`)
	if err != nil {
		t.Fatal(err)
	}
	code, data, err := f.call("DELETE", path, f.token, 0, agentDeletionInput{Confirmed: true, ExpectedCheck: new(string)})
	var problem struct{ Code string }
	if err != nil || code != 409 || json.Unmarshal(data, &problem) != nil || problem.Code != "agent_deletion_conflict" || bytes.Contains(data, []byte("private fixture detail")) {
		t.Fatalf("expected sanitized storage conflict, got %d (%v)", code, err)
	}
	f.want(t, 200, "GET", path, f.token, 0, nil, nil)
	var identity agentwire.Identity
	f.want(t, 201, "POST", agentwire.Prefix+"enroll", invite.EnrollmentToken, 0, agentwire.Enrollment{Host: "fixture", Architecture: "amd64", Version: agentwire.Version}, &identity)
	f.want(t, 200, "POST", agentwire.Prefix+"auth/token", identity.Credential, 0, nil, nil)
}

func TestAgentEnrollmentThroughConfiguredProxy(t *testing.T) {
	f := newPublicFixture(t)
	core := httptest.NewTLSServer(http.NewServeMux())
	t.Cleanup(core.Close)
	upstream, _ := url.Parse(core.URL)
	handler := httputil.NewSingleHostReverseProxy(upstream)
	handler.Transport = core.Client().Transport
	proxy := httptest.NewTLSServer(http.StripPrefix("/alauda", handler))
	t.Cleanup(proxy.Close)
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	cfg.Agents.Enabled = true
	cfg.Agents.CoreURL = proxy.URL + "/alauda"
	RegisterRoutesWithConfig(core.Config.Handler.(*http.ServeMux), f.db, cfg)
	req, err := http.NewRequest(http.MethodGet, proxy.URL+"/alauda"+agentsAPI, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.token)
	req.Header.Set("X-Forwarded-Host", "untrusted.invalid")
	resp, err := proxy.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var metadata struct {
		CoreURL          string
		CertificateModes []string
		UnavailableModes map[string]string
	}
	if err = json.NewDecoder(resp.Body).Decode(&metadata); err != nil || metadata.CoreURL != cfg.Agents.CoreURL || len(metadata.CertificateModes) != 1 || metadata.CertificateModes[0] != "Legacy" || metadata.UnavailableModes["Managed"] == "" || metadata.UnavailableModes["External"] == "" {
		t.Fatal("incorrect advertised enrollment capabilities", err)
	}
	fixture := agentFixture{publicFixture: f, server: proxy}
	var invitation invitation
	fixture.want(t, 201, "POST", "/alauda"+agentsAPI+"/enrollments", f.token, 0, map[string]any{"name": "Proxied agent", "environmentIds": []string{f.environmentID}}, &invitation)
	var machine agentwire.Identity
	fixture.want(t, 201, "POST", "/alauda"+agentwire.Prefix+"enroll", invitation.EnrollmentToken, 0, agentwire.Enrollment{Host: "proxied", Architecture: "amd64", Version: agentwire.Version}, &machine)
	var session agentwire.Session
	fixture.want(t, 200, "POST", "/alauda"+agentwire.Prefix+"auth/token", machine.Credential, 0, nil, &session)
	fixture.want(t, 204, "POST", "/alauda"+agentwire.Prefix+"heartbeat", session.Token, 1, agentwire.Beat{Readiness: "Restricted", Version: agentwire.Version}, nil)
}

func TestAgentDraftHTTPAndExecutorUpdates(t *testing.T) {
	f := agentSetup(t, 8080)
	invite := f.invite(t)
	const prefix = agentwire.Prefix
	var identity agentwire.Identity
	var session agentwire.Session
	f.want(t, 201, "POST", prefix+"enroll", invite.EnrollmentToken, 0, agentwire.Enrollment{Host: "fixture", Architecture: "amd64", Version: agentwire.Version}, &identity)
	f.want(t, 200, "POST", prefix+"auth/token", identity.Credential, 0, nil, &session)
	policy := f.policy
	policy.Definition.ID = uuid.NewString()
	policy.Definition.Service = ""
	policy.Definition.Host = "sentinel.fixture"
	policy.Definition.DNSName = "sentinel.fixture.cluster.test"
	policy.Definition.HostPin = agentFixtureIP
	policy.Definition.Protocol, policy.Definition.Objective, policy.Definition.Path = "http", health.LocalHTTPVerification, "/ready"
	revisions, err := health.LocalPolicyRevisions(policy)
	if err != nil {
		t.Fatal(err)
	}
	beat := agentwire.Beat{LocalRevisions: revisions, Check: policy.Definition.ID, Executor: policy.Identity,
		Version: agentwire.Version, Readiness: "Ready", Timeout: 5, HostPin: policy.Definition.HostPin,
		DNSName: policy.Definition.DNSName, Environment: f.environmentID, HTTP: true}
	f.want(t, 204, "POST", prefix+"heartbeat", session.Token, 1, beat, nil)
	var options struct{ Agents []storage.AgentView }
	f.want(t, 200, "GET", agentsAPI+"/options/checks?environmentId="+f.environmentID, f.token, 0, nil, &options)
	if len(options.Agents) != 1 || options.Agents[0].ID != identity.ID || !options.Agents[0].HTTPSupported {
		t.Fatalf("unexpected eligible sources: %+v", options.Agents)
	}
	const preview = "/api/v1/health/test/run"
	target := map[string]any{"environmentId": f.environmentID, "address": policy.Definition.Host, "port": 8080, "path": "/ready"}
	request := map[string]any{"directTarget": target, "type": "http", "timeoutSeconds": 4, "executionSource": "Agent", "agentId": identity.ID}
	rejectDraft := func() {
		t.Helper()
		var response struct{ Code string }
		f.want(t, 409, "POST", preview, f.token, 0, request, &response)
		if response.Code != "AgentMonitorSynchronizationRequired" {
			t.Fatalf("unexpected draft rejection: %+v", response)
		}
	}
	rejectDraft()
	request["type"] = "tcp"
	delete(target, "path")
	rejectDraft()
	request["type"] = "http"
	target["path"] = "/ready"
	rule := health.NetworkRule{Name: "HTTP fixture", Action: "Allow", Justification: "Controlled fixture", Source: "Agent", Protocol: "http",
		DestinationType: "Hostname", Destination: policy.Definition.DNSName, Ports: "8080", EnvironmentID: f.environmentID, ServiceID: "*", Enabled: true}
	f.want(t, 201, "POST", networkAPI, f.token, 0, rule, nil)

	// Saving requires an eligible Agent, even while offline, and does not require a successful dispatch.
	createPath := "/registry.v1.HealthService/CreateHealthCheck"
	updatePath := "/registry.v1.HealthService/UpdateHealthCheck"
	create := map[string]any{"name": "HTTP draft contract", "type": health.ParseProviderType("http").String(), "enabled": true,
		"intervalSeconds": 60, "timeoutSeconds": 4, "directTarget": target, "agentId": identity.ID}
	var created struct{ HealthCheck struct{ ID string } }
	f.want(t, 200, "POST", createPath, f.token, 0, create, &created)
	if owner, err := f.db.CheckAgent(t.Context(), created.HealthCheck.ID); owner != identity.ID || err != nil {
		t.Fatalf("Agent assignment was not saved: %v", err)
	}
	update := map[string]any{"id": created.HealthCheck.ID, "enabled": true, "intervalSeconds": 60, "timeoutSeconds": 4, "agentId": ""}
	f.want(t, 200, "POST", updatePath, f.token, 0, update, nil)
	if owner, err := f.db.CheckAgent(t.Context(), created.HealthCheck.ID); owner != "" || err != nil {
		t.Fatalf("switch to Core failed: %v", err)
	}
	// Assignment remains possible at configuration time while the last heartbeat is stale.
	if _, err := f.db.Exec(t.Context(), "UPDATE monitoring_agents SET heartbeat=? WHERE id=?", 1, identity.ID); err != nil {
		t.Fatal(err)
	}
	update["agentId"] = identity.ID
	f.want(t, 200, "POST", updatePath, f.token, 0, update, nil)

	rejectDraft()
	var count int
	if err := f.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM monitoring_agent_jobs WHERE agent_id=?", identity.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("draft created persisted work: %d %v", count, err)
	}
}

func TestAgentTCPOnlyDeploymentExcludesHTTPFromSnapshot(t *testing.T) {
	f := agentSetup(t, 8080, true)
	invite := f.invite(t)
	var identity agentwire.Identity
	var session agentwire.Session
	f.want(t, 201, "POST", agentwire.Prefix+"enroll", invite.EnrollmentToken, 0, agentwire.Enrollment{Host: "fixture", Architecture: "amd64", Version: agentwire.Version}, &identity)
	f.want(t, 200, "POST", agentwire.Prefix+"auth/token", identity.Credential, 0, nil, &session)
	revisions, err := health.LocalPolicyRevisions(f.policy)
	if err != nil {
		t.Fatal(err)
	}
	beat := agentwire.Beat{LocalRevisions: revisions, Check: f.check, Environment: f.environmentID, Executor: f.policy.Identity,
		Version: agentwire.Version, Readiness: "Ready", Timeout: 5, HTTP: true}
	f.want(t, 204, "POST", agentwire.Prefix+"heartbeat", session.Token, 1, beat, nil)
	f.want(t, 200, "PUT", agentsAPI+"/"+identity.ID+"/assignment", f.token, 0, map[string]string{"checkId": f.check}, nil)
	rule := health.NetworkRule{Name: "HTTP fixture", Action: "Allow", Source: "Agent", Protocol: "http", DestinationType: "IP",
		Destination: agentFixtureIP, Ports: "8080", EnvironmentID: f.environmentID, ServiceID: "*", Enabled: true}
	f.want(t, 201, "POST", networkAPI, f.token, 0, rule, nil)
	var created struct{ HealthCheck struct{ ID string } }
	f.want(t, 200, "POST", "/registry.v1.HealthService/CreateHealthCheck", f.token, 0, map[string]any{
		"name": "HTTP outside the local policy", "type": health.ParseProviderType("http").String(), "enabled": true,
		"directTarget": map[string]any{"environmentId": f.environmentID, "address": agentFixtureIP, "port": 8080, "path": "/healthz"},
		"agentId":      identity.ID, "timeoutSeconds": 5, "intervalSeconds": 60,
	}, &created)
	var grant agentwire.Schedule
	f.want(t, 200, "POST", agentwire.Prefix+"schedule/sync", session.Token, 2, agentwire.ScheduleRequest{Schema: agentwire.ScheduleSchema}, &grant)
	if len(grant.Checks) != 1 || grant.Checks[0].ID != f.check {
		t.Fatalf("TCP-only policy returned an invalid execution scope: %+v", grant.Checks)
	}
	var rows []storage.AgentMonitorSync
	f.want(t, 200, "GET", agentsAPI+"/"+identity.ID+"/monitors", f.token, 0, nil, &rows)
	for _, check := range rows {
		if check.ID == created.HealthCheck.ID {
			if check.Status != "Failed" || check.Reason != "AgentDeploymentRestriction" {
				t.Fatalf("the application allowance concealed a deployment restriction: %+v", check)
			}
			return
		}
	}
	t.Fatal("HTTP monitor missing from synchronization details")
}

func TestAgentAcknowledgesAndExecutesSynchronizedHTTP(t *testing.T) {
	var listener net.Listener
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		ip, _, err := net.ParseCIDR(address.String())
		if err == nil && ip.To4() != nil && ip.IsPrivate() && health.AgentAddress(ip.String()) {
			listener, err = net.Listen("tcp4", net.JoinHostPort(ip.String(), "0"))
			if err == nil {
				break
			}
		}
	}
	if listener == nil {
		t.Skip("isolated runner has no bindable private IPv4 interface")
	}
	defer listener.Close()
	host, _, _ := net.SplitHostPort(listener.Addr().String())
	port := listener.Addr().(*net.TCPAddr).Port
	requests := make(chan string, 2)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/ready" || r.Header.Get("Authorization") != "" {
			http.Error(w, "wrong operation", 400)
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
	f.want(t, 201, "POST", agentwire.Prefix+"enroll", invite.EnrollmentToken, 0, agentwire.Enrollment{Host: "fixture", Architecture: "amd64", Version: agentwire.Version}, &identity)
	f.want(t, 200, "POST", agentwire.Prefix+"auth/token", identity.Credential, 0, nil, &session)
	policy := f.policy
	policy.Networks = append(policy.Networks, host+"/32")
	httpDef := health.LocalDefinition{ID: uuid.NewString(), Environment: f.environmentID, Host: host, Port: port,
		Protocol: "http", Objective: health.LocalHTTPVerification, Path: "/ready", Status: "204"}
	associatedDef := httpDef
	associatedDef.ID, associatedDef.Service = uuid.NewString(), f.serviceID
	policy.Definitions = []health.LocalDefinition{httpDef, associatedDef}
	revs, err := health.LocalPolicyRevisions(policy)
	if err != nil {
		t.Fatal(err)
	}
	beat := agentwire.Beat{LocalRevisions: revs, Version: agentwire.Version, Readiness: "Ready", Timeout: policy.TimeoutSeconds,
		Check: policy.Definition.ID, Environment: f.environmentID, Executor: policy.Identity, HTTP: true,
		Definitions: policy.InstalledDefinitions()}
	f.want(t, 204, "POST", agentwire.Prefix+"heartbeat", session.Token, 1, beat, nil)
	f.want(t, 200, "PUT", agentsAPI+"/"+identity.ID+"/assignment", f.token, 0, map[string]string{"checkId": f.check}, nil)

	var options struct{ Agents []storage.AgentView }
	f.want(t, 200, "GET", agentsAPI+"/options/checks?environmentId="+f.environmentID, f.token, 0, nil, &options)
	if len(options.Agents) != 1 || options.Agents[0].ID != identity.ID || options.Agents[0].Check != f.check || !options.Agents[0].HTTPSupported {
		t.Fatalf("assigned HTTP-capable Agent was filtered out: %+v", options)
	}
	rule := health.NetworkRule{Name: "HTTP agent fixture", Action: "Allow", Source: "Agent", Protocol: "http",
		DestinationType: "IP", Destination: host, Ports: strconv.Itoa(port), EnvironmentID: f.environmentID, ServiceID: "*", Enabled: true}
	f.want(t, 201, "POST", networkAPI, f.token, 0, rule, nil)
	f.want(t, 200, "POST", "/registry.v1.HealthService/UpdateHealthCheck", f.token, 0,
		map[string]any{"id": f.check, "enabled": false, "timeoutSeconds": 5, "intervalSeconds": 60}, nil)
	runHTTP := func(sequence int) {
		t.Helper()
		var job agentwire.Job
		f.want(t, 200, "POST", agentwire.Prefix+"jobs/poll", session.Token, sequence, nil, &job)
		if job.Agent != identity.ID || job.Request.ConfigurationID != httpDef.ID || job.Request.Configuration != httpDef.Revision() || job.Request.Policy != revs.Policy {
			t.Fatalf("incorrect HTTP lease: %+v", job)
		}
		local, err := health.NewLocalExecutionFor(policy, job.Request.ConfigurationID)
		if err != nil {
			t.Fatal(err)
		}
		result, err := local.Run(t.Context(), job.Request)
		if err != nil {
			t.Fatal(err)
		}
		report := agentwire.ObservationReport(httpDef, health.ResultDiagnostic(result))
		if report.Protocol != "Detected" || report.Level != "Protocol" || report.Outcome != "Passed" {
			t.Fatalf("HTTP operation did not produce real protocol evidence: %+v", report)
		}
		select {
		case <-requests:
		default:
			t.Fatal("no HTTP request reached the fixture")
		}
		f.want(t, 204, "POST", agentwire.Prefix+"jobs/complete", session.Token, sequence+1, report, nil)
	}

	target := map[string]any{"environmentId": f.environmentID, "address": host, "port": port, "path": "/ready"}
	preview := map[string]any{"directTarget": target, "executionSource": "Agent", "agentId": identity.ID, "type": "http",
		"timeoutSeconds": 4, "metadata": map[string]string{"expectedStatus": "204"}}
	f.want(t, 409, "POST", "/api/v1/health/test/run", f.token, 0, preview, nil)
	var history []storage.AgentObservation
	f.want(t, 200, "GET", agentsAPI+"/"+identity.ID+"/history", f.token, 0, nil, &history)
	if len(history) != 0 {
		t.Fatal("draft appeared in scheduled history")
	}
	var saved struct{ HealthCheck struct{ ID string } }
	f.want(t, 200, "POST", "/registry.v1.HealthService/CreateHealthCheck", f.token, 0, map[string]any{
		"name": "Second Agent monitor", "type": health.ParseProviderType("http").String(), "enabled": true,
		"directTarget": target, "agentId": identity.ID, "intervalSeconds": 60, "timeoutSeconds": 4,
		"metadata": map[string]string{"expectedStatus": "204"},
	}, &saved)
	runHTTP(4)
	f.want(t, 200, "GET", agentsAPI+"/"+identity.ID+"/history", f.token, 0, nil, &history)
	if len(history) != 1 || history[0].Check != saved.HealthCheck.ID || history[0].Report.Protocol != "Detected" {
		t.Fatalf("HTTP scheduled evidence was not bound to the saved monitor: %+v", history)
	}
	if owner, err := f.db.CheckAgent(t.Context(), f.check); err != nil || owner != identity.ID {
		t.Fatal("second monitor replaced the first assignment", err)
	}
	registration := requireRegistration(t, f.request("POST", registerRoute,
		fmt.Sprintf(`{"environment":"stg","instance":{"name":"http-agent-fixture","address":%q},"endpoints":[{"name":"http","kind":"http","port":%d,"path":"/ready"}]}`, host, port)))
	var associated struct{ HealthCheck struct{ ID string } }
	f.want(t, 200, "POST", "/registry.v1.HealthService/CreateHealthCheck", f.token, 0, map[string]any{
		"name": "Associated HTTP", "type": health.ParseProviderType("http").String(), "enabled": true,
		"instanceId": registration.Instance.ID, "endpointId": registration.Endpoints[0].ID,
		"agentId": identity.ID, "intervalSeconds": 60, "timeoutSeconds": 4,
		"metadata": map[string]string{"expectedStatus": "204"},
	}, &associated)
	edit := map[string]any{"id": associated.HealthCheck.ID, "enabled": true, "intervalSeconds": 60, "timeoutSeconds": 4, "agentId": ""}
	f.want(t, 200, "POST", "/registry.v1.HealthService/UpdateHealthCheck", f.token, 0, edit, nil)
	if owner, err := f.db.CheckAgent(t.Context(), associated.HealthCheck.ID); err != nil || owner != "" {
		t.Fatal("switching the associated monitor to Core retained an Agent", err)
	}
	edit["agentId"] = identity.ID
	f.want(t, 200, "POST", "/registry.v1.HealthService/UpdateHealthCheck", f.token, 0, edit, nil)

	// Autonomous scheduling uses the existing HTTP probe and permits a changed
	// path or schedule within the operator-approved destination without an edit
	// on the Agent. A downloaded grant works without any additional Core call.
	policy.Definitions = nil
	policy.Destinations = []health.DeploymentDestination{{Environment: f.environmentID, Service: "*", Host: host, Ports: []int{port}}}
	revs, err = health.LocalPolicyRevisions(policy)
	if err != nil {
		t.Fatal(err)
	}
	beat.LocalRevisions, beat.Definitions, beat.Destinations = revs, policy.InstalledDefinitions(), policy.Destinations
	f.want(t, 204, "POST", agentwire.Prefix+"heartbeat", session.Token, 6, beat, nil)
	runtimePath := agentsAPI + "/" + identity.ID + "/runtime"
	f.want(t, 400, "PUT", runtimePath, f.token, 0, map[string]int{"requestPollSeconds": 301}, nil)
	f.want(t, 204, "PUT", runtimePath, f.token, 0, map[string]int{"requestPollSeconds": 25}, nil)
	var grant agentwire.Schedule
	f.want(t, 200, "POST", agentwire.Prefix+"schedule/sync", session.Token, 7, agentwire.ScheduleRequest{Schema: agentwire.ScheduleSchema}, &grant)
	if !grant.Valid(identity.ID, time.Now()) || len(grant.Checks) != 2 || grant.Runtime.RequestPollSeconds != 25 {
		t.Fatalf("snapshot did not contain both authorized HTTP checks: %+v", grant)
	}
	var revision string
	for _, check := range grant.Checks {
		if check.ID == saved.HealthCheck.ID {
			revision = check.Revision
		}
	}
	queue := agentsAPI + "/" + identity.ID + "/test"
	key := uuid.NewString()
	input := map[string]string{"healthCheckId": saved.HealthCheck.ID, "requiredRevision": revision, "idempotencyKey": key}
	f.want(t, 409, "POST", queue, f.token, 0, input, nil)
	path := filepath.Join(t.TempDir(), "monitoring.db")
	state, err := agentstate.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = state.Close() })
	ctx := t.Context()
	if err := state.Apply(ctx, identity.ID, revs.Policy, grant, time.Now()); err != nil {
		t.Fatal(err)
	}
	ack := agentwire.ScheduleAcknowledgement{Grant: grant.Grant, Revision: grant.Revision}
	f.want(t, 204, "POST", agentwire.Prefix+"schedule/ack", session.Token, 8, ack, nil)
	var monitors []storage.AgentMonitorSync
	f.want(t, 200, "GET", agentsAPI+"/"+identity.ID+"/monitors", f.token, 0, nil, &monitors)
	if len(monitors) != 3 {
		t.Fatalf("expected three assigned monitors including the disabled TCP check: %+v", monitors)
	}
	for _, monitor := range monitors {
		if monitor.ID == saved.HealthCheck.ID && (monitor.Status != "Synchronized" || monitor.Applied != revision) {
			t.Fatalf("incorrect monitor acknowledgment: %+v", monitor)
		}
	}
	var queued, duplicate struct{ ID string }
	f.want(t, 202, "POST", queue, f.token, 0, input, &queued)
	f.want(t, 202, "POST", queue, f.token, 0, input, &duplicate)
	if queued.ID == "" || duplicate.ID != queued.ID {
		t.Fatal("duplicate request did not return the original identity")
	}
	input["idempotencyKey"] = uuid.NewString()
	var cancelled struct{ ID string }
	f.want(t, 202, "POST", queue, f.token, 0, input, &cancelled)
	requestsPath := settingsAPI + "/execution-requests"
	f.want(t, 204, "POST", requestsPath+"/"+cancelled.ID+"/cancel", f.token, 0, nil, nil)
	var page struct {
		Items         []storage.ExecutionRequest
		NextPageToken string
		Counts        map[string]int
	}
	from, to := time.Now().Add(-time.Minute).UnixMilli(), time.Now().Add(time.Minute).UnixMilli()
	filter := fmt.Sprintf("?agent=%s&environment=%s&search=Second&pageSize=1&from=%d&to=%d", identity.ID, f.environmentID, from, to)
	f.want(t, 200, "GET", requestsPath+filter, f.token, 0, nil, &page)
	if len(page.Items) != 1 || page.NextPageToken == "" || page.Counts["Pending"] != 1 || page.Counts["Cancelled"] != 1 {
		t.Fatalf("incorrect filtered page or queue counts: %+v", page)
	}
	f.want(t, 200, "GET", requestsPath+filter+"&status=Pending", f.token, 0, nil, &page)
	if len(page.Items) != 1 || page.Items[0].ID != queued.ID {
		t.Fatalf("incorrect pending request: %+v", page.Items)
	}
	for _, path := range []string{"?from=invalid", "?from=200&to=100", "?pageSize=0", "/invalid", "/" + uuid.NewString()} {
		status := 400
		if len(path) == 37 {
			status = 404
		}
		f.want(t, status, "GET", requestsPath+path, f.token, 0, nil, nil)
	}
	f.want(t, 400, "POST", requestsPath+"/invalid/cancel", f.token, 0, nil, nil)
	var job agentwire.Job
	f.want(t, 200, "POST", agentwire.Prefix+"jobs/poll", session.Token, 9, nil, &job)
	if job.Request.ID != queued.ID || job.MonitorRevision != revision || job.Request.Managed == nil {
		t.Fatalf("unexpected request: %+v", job)
	}
	started := time.Now()
	if err := state.ReserveLease(ctx, job, started); err != nil {
		t.Fatal(err)
	}
	f.want(t, 204, "POST", agentwire.Prefix+"jobs/start", session.Token, 10, map[string]string{"id": queued.ID}, nil)
	runner, err := health.ManagedExecution(policy, *job.Request.Managed)
	if err != nil {
		t.Fatal(err)
	}
	measured, err := runner.Run(ctx, job.Request)
	if err != nil {
		t.Fatal(err)
	}
	asyncReport := agentwire.ObservationReport(*job.Request.Managed, health.ResultDiagnostic(measured))
	if asyncReport.Outcome != "Passed" || asyncReport.Protocol != "Detected" {
		t.Fatalf("remote HTTP request did not produce real evidence: %+v", asyncReport)
	}
	<-requests
	if err := state.FinishLease(ctx, job, started, time.Now(), asyncReport); err != nil {
		t.Fatal(err)
	}
	buffered, err := state.Pending(ctx, identity.ID, 8)
	if err != nil || len(buffered) != 1 {
		t.Fatalf("expected the requested result in SQLite: %v %v", buffered, err)
	}
	var requestAck agentwire.ResultAcknowledgement
	for seq := 11; seq <= 12; seq++ {
		f.want(t, 200, "POST", agentwire.Prefix+"schedule/result", session.Token, seq, buffered[0], &requestAck)
		if requestAck.Disposition != "Stored" {
			t.Fatalf("remote result was not accepted: %+v", requestAck)
		}
	}
	if err := state.Acknowledge(ctx, identity.ID, requestAck, time.Now()); err != nil {
		t.Fatal(err)
	}
	var requestDetail storage.ExecutionRequest
	f.want(t, 200, "GET", requestsPath+"/"+queued.ID, f.token, 0, nil, &requestDetail)
	if requestDetail.Status != "Completed" || requestDetail.Result == nil || requestDetail.Result.Protocol != "Detected" {
		t.Fatalf("queue did not report the measured HTTP result: %+v", requestDetail)
	}
	var manualSamples int
	if err := f.db.QueryRow(ctx, "SELECT COUNT(*) FROM health_results WHERE id=?", queued.ID).Scan(&manualSamples); err != nil || manualSamples != 0 {
		t.Fatalf("requested checks changed scheduled measurements: %d %v", manualSamples, err)
	}
	work, err := state.Claim(ctx, identity.ID, revs.Policy, time.Now())
	if err != nil || work == nil || !work.Check.Managed {
		t.Fatalf("no autonomous managed check: %v", err)
	}
	def := work.Check.Definition
	outside := def
	outside.Port++
	if _, err := health.ManagedExecution(policy, outside); err == nil {
		t.Fatal("managed configuration expanded the installed port boundary")
	}
	executor, err := health.ManagedExecution(policy, def)
	if err != nil {
		t.Fatal(err)
	}
	localRequest := health.LocalRequest{ID: work.ID, ExecutorID: policy.Identity, ConfigurationID: def.ID,
		LocalRevisions: health.LocalRevisions{Policy: revs.Policy, Configuration: def.Revision()}, Deadline: time.Now().Add(3 * time.Second)}
	result, err := executor.Run(ctx, localRequest)
	if err != nil {
		t.Fatal(err)
	}
	report := agentwire.ObservationReport(def, health.ResultDiagnostic(result))
	if report.Outcome != "Passed" || report.Protocol != "Detected" {
		t.Fatalf("autonomous HTTP evidence was not measured: %+v", report)
	}
	<-requests
	if err := state.Finish(ctx, *work, report, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := state.Close(); err != nil {
		t.Fatal(err)
	}
	state, err = agentstate.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	pending, err := state.Pending(ctx, identity.ID, 8)
	if err != nil || len(pending) != 1 || pending[0].Started != work.Started {
		t.Fatalf("restart did not recover the original result: %+v, %v", pending, err)
	}
	time.Sleep(2100 * time.Millisecond)
	var renewal agentwire.Schedule
	f.want(t, 200, "POST", agentwire.Prefix+"schedule/sync", session.Token, 13, agentwire.ScheduleRequest{Schema: agentwire.ScheduleSchema, Applied: grant.Revision}, &renewal)
	if !renewal.Unchanged || renewal.Checks != nil || renewal.Grant == grant.Grant {
		t.Fatalf("unchanged revision did not renew without the roster: %+v", renewal)
	}
	var detail storage.AgentView
	f.want(t, 200, "GET", agentsAPI+"/"+identity.ID, f.token, 0, nil, &detail)
	if !detail.Autonomous || detail.Synchronization == nil || detail.Synchronization.State != "Synchronized" || detail.Synchronization.Applied != grant.Revision {
		t.Fatalf("management API did not report the applied revision: %+v", detail.Synchronization)
	}
	edit["intervalSeconds"] = 75
	f.want(t, 200, "POST", "/registry.v1.HealthService/UpdateHealthCheck", f.token, 0, edit, nil)
	time.Sleep(2100 * time.Millisecond)
	var changed agentwire.Schedule
	f.want(t, 200, "POST", agentwire.Prefix+"schedule/sync", session.Token, 15, agentwire.ScheduleRequest{Schema: agentwire.ScheduleSchema, Applied: grant.Revision}, &changed)
	if changed.Revision == grant.Revision || changed.Unchanged {
		t.Fatal("interval edit did not change the synchronization revision")
	}
	var acknowledgement agentwire.ResultAcknowledgement
	for seq := 16; seq <= 17; seq++ {
		f.want(t, 200, "POST", agentwire.Prefix+"schedule/result", session.Token, seq, pending[0], &acknowledgement)
		if acknowledgement.ID != work.ID || acknowledgement.Disposition != "Stored" {
			t.Fatalf("original evidence was not acknowledged: %+v", acknowledgement)
		}
	}
	var count int
	var observationTime string
	if err := f.db.QueryRow(ctx, "SELECT COUNT(*),MAX(timestamp) FROM health_results WHERE id=?", work.ID).Scan(&count, &observationTime); err != nil ||
		count != 1 || observationTime != time.UnixMilli(pending[0].Finished).UTC().Format(time.RFC3339Nano) {
		t.Fatalf("late or retransmitted evidence changed history: %d %q %v", count, observationTime, err)
	}
	if err := state.Acknowledge(ctx, identity.ID, acknowledgement, time.Now()); err != nil {
		t.Fatal(err)
	}
	if work, err := state.Claim(ctx, identity.ID, revs.Policy, time.UnixMilli(grant.Until)); err != nil || work != nil {
		t.Fatalf("expired offline authorization was used: %+v %v", work, err)
	}

	for _, id := range []string{f.check, saved.HealthCheck.ID, associated.HealthCheck.ID} {
		f.want(t, 200, "POST", "/registry.v1.HealthService/UpdateHealthCheck", f.token, 0,
			map[string]any{"id": id, "agentId": "", "enabled": id != f.check, "intervalSeconds": 60, "timeoutSeconds": 5}, nil)
	}
	if _, claimed, err := storage.NewHealthRepository(f.db).ClaimHealthCheck(ctx, &v1.HealthCheck{Id: work.Check.ID, TimeoutSeconds: 5}, false); err != nil || claimed {
		t.Fatalf("Core acquired the old Agent's execution window: %t, %v", claimed, err)
	}
	time.Sleep(2100 * time.Millisecond)
	var empty agentwire.Schedule
	f.want(t, 200, "POST", agentwire.Prefix+"schedule/sync", session.Token, 18, agentwire.ScheduleRequest{Schema: agentwire.ScheduleSchema, Applied: grant.Revision}, &empty)
	if len(empty.Checks) != 0 || empty.Unchanged {
		t.Fatalf("detached monitors stayed in the schedule: %+v", empty)
	}
	f.want(t, 409, "POST", "/api/v1/health/test/run", f.token, 0, preview, nil)
}
