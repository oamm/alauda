package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
	"io"
	"net/http"
	"net/http/httptest"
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

func agentSetup(t *testing.T, port int) *agentFixture {
	t.Helper()
	f := newPublicFixture(t)
	ctx := context.Background()
	reg := requireRegistration(t, f.request("POST", registerRoute, fmt.Sprintf(`{"environment":"stg","instance":{"name":"agent-fixture","address":%q},"endpoints":[{"name":"probe","kind":"tcp","port":%d}]}`, agentFixtureIP, port)))
	check, e := storage.NewHealthRepository(f.db).CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{InstanceId: reg.Instance.ID, EndpointId: reg.Endpoints[0].ID, Name: "Agent reachability", Enabled: true, Type: health.ParseProviderType("tcp"), TimeoutSeconds: 5, IntervalSeconds: 60, Metadata: map[string]string{health.ObjectiveKey: health.NetworkObjective}})
	if e != nil {
		t.Fatal(e)
	}
	f.mux = http.NewServeMux()
	s := httptest.NewTLSServer(f.mux)
	t.Cleanup(s.Close)
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}, Health: config.HealthConfig{AllowedNetworks: []string{agentFixtureIP + "/32"}, AllowedPorts: []int{port}}}
	cfg.Agents.Enabled = true
	cfg.Agents.CoreURL = s.URL
	RegisterRoutesWithConfig(f.mux, f.db, cfg)
	rule, _ := json.Marshal(health.NetworkRule{Name: "Fixture Agent TCP", Action: "Allow", Justification: "Controlled local fixture", Source: "Agent", Protocol: "tcp", DestinationType: "IP", Destination: agentFixtureIP, Ports: strconv.Itoa(port), EnvironmentID: f.environmentID, ServiceID: f.serviceID, Enabled: true})
	if r := f.request("POST", networkAPI, string(rule)); r.Code != 201 {
		t.Fatalf("fixture policy %d", r.Code)
	}
	return &agentFixture{f, s, check.Id, health.LocalPolicy{Identity: uuid.NewString(), Networks: []string{agentFixtureIP + "/32"}, TimeoutSeconds: 5, Definition: health.LocalDefinition{ID: check.Id, Environment: f.environmentID, Service: f.serviceID, Host: agentFixtureIP, Port: port, Protocol: "tcp", Objective: health.NetworkObjective}}}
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
func TestAgentLifecycleTLS(t *testing.T) {
	f := agentSetup(t, 16379)
	ctx := context.Background()
	const prefix = agentwire.Prefix
	f.want(t, 401, "POST", agentsAPI+"/enrollments", "", 0, nil, nil)
	i := f.invite(t)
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
	var ticket struct{ ID string }
	f.want(t, 202, "POST", agentsAPI+"/"+id.ID+"/test", f.token, 0, nil, &ticket)
	var job agentwire.Job
	f.want(t, 200, "POST", prefix+"jobs/poll", s.Token, 4, nil, &job)
	if job.Agent != id.ID || job.Request.ID != ticket.ID || job.Environment != id.Environment || job.Request.LocalRevisions != x.Revisions() {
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
	f.want(t, 401, "POST", prefix+"jobs/poll", s.Token, 9, nil, nil)
	f.want(t, 410, "POST", prefix+"auth/token", id.Credential, 0, nil, nil)
	if _, ok, e := repo.ClaimHealthCheck(ctx, check.Check, false); e != nil || ok {
		t.Fatal("revocation enabled Core fallback")
	}
	// Credential lifetime is independent from heartbeat freshness.
	if time.Now().Unix() >= s.Expires || s.Expires > time.Now().Unix()+121 {
		t.Fatal("unbounded session")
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
	var page struct {
		Counts storage.AgentCounts
		Agents []storage.AgentView
	}
	f.want(t, 200, "GET", agentsAPI, wrong, 0, nil, &page)
	if page.Counts.Total != 0 || len(page.Agents) != 0 {
		t.Fatal("unscoped inventory")
	}
	read := token(f.environmentID, "agents.read")
	f.want(t, 200, "GET", agentsAPI+"/"+invite.ID, read, 0, nil, nil)
	f.want(t, 403, "DELETE", agentsAPI+"/"+invite.ID, read, 0, deletion, nil)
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
	f.want(t, 204, "POST", agentwire.Prefix+"heartbeat", session.Token, 4, agentwire.Beat{Readiness: "Invalid policy", Version: agentwire.Version}, nil)
	f.want(t, 200, "GET", agentsAPI+"/options/checks/"+f.check, f.token, 0, nil, nil)
	f.want(t, 204, "POST", agentwire.Prefix+"leave", session.Token, 5, nil, nil)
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
