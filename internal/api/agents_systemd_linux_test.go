//go:build linux

package api

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"github.com/company/service-registry/internal/health"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/storage"
)

// Requires the disposable systemd fixture prepared by deploy/agent/test-systemd.sh.
func TestAgentSystemdLifecycle(t *testing.T) {
	if os.Getenv("ALAUDA_DISPOSABLE_SYSTEMD_FIXTURE") != "1" {
		t.Skip("Requires dedicated Linux systemd fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	sudo := func(input string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, "sudo", append([]string{"-n"}, args...)...)
		cmd.Stdin = strings.NewReader(input)
		data, e := cmd.Output()
		if e != nil {
			t.Fatalf("fixture command failed: %s (%v)", args[0], e)
		}
		return string(data)
	}
	ln, e := net.Listen("tcp", net.JoinHostPort(agentFixtureIP, "0"))
	if e != nil {
		t.Fatal(e)
	}
	defer ln.Close()
	accepted := make(chan struct{}, 10)
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			c.Close()
			select {
			case accepted <- struct{}{}:
			default:
			}
		}
	}()
	f := agentSetup(t, ln.Addr().(*net.TCPAddr).Port)
	put := func(name string, data []byte) {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if e := os.WriteFile(path, data, 0600); e != nil {
			t.Fatal(e)
		}
		sudo("", "install", "-m", "0644", path, "/etc/alauda-agent/"+name)
	}
	put("fixture-ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw}))
	exe := "/usr/local/lib/alauda-agent/alauda-agent"
	cli := func(input string, args ...string) string {
		return sudo(input, append([]string{"-u", "alauda-agent", "env", "SSL_CERT_FILE=/etc/alauda-agent/fixture-ca.pem", exe}, args...)...)
	}
	until := func(check func() bool) {
		t.Helper()
		limit := time.Now().Add(50 * time.Second)
		for time.Now().Before(limit) {
			if check() {
				return
			}
			time.Sleep(300 * time.Millisecond)
		}
		t.Fatal("Timed out waiting for agent state")
	}
	if !strings.Contains(cli("", "status"), "Not enrolled") {
		t.Fatal("unexpected initial identity")
	}
	home, e := storage.NewEnvironmentRepository(f.db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "installation", Name: "Installation"})
	if e != nil {
		t.Fatal(e)
	}
	var invitation invitation
	f.want(t, 201, "POST", agentsAPI+"/enrollments", f.token, 0, map[string]any{"name": "Linux fixture", "environmentIds": []string{home.Id, f.environmentID}}, &invitation)
	cli(invitation.EnrollmentToken+"\n", "join", "--core", f.server.URL, "--token-stdin")
	info := func() storage.AgentView {
		t.Helper()
		a, e := f.db.Agent(ctx, invitation.ID)
		if e != nil {
			t.Fatal(e)
		}
		return a
	}
	until(func() bool { a := info(); return a.Connectivity == "Online" && a.Readiness == "Restricted" })
	installPolicy := func() {
		raw, e := json.Marshal(f.policy)
		if e != nil {
			t.Fatal(e)
		}
		put("security-policy.json", raw)
	}
	installPolicy()
	until(func() bool { return info().Readiness == "Ready" })
	f.want(t, 200, "PUT", agentsAPI+"/"+invitation.ID+"/assignment", f.token, 0, map[string]string{"checkId": f.check}, nil)
	until(func() bool {
		runs, e := f.db.AgentResults(ctx, invitation.ID)
		return e == nil && len(runs) > 0 && runs[0].Report != nil && runs[0].Report.Outcome == "Passed" && runs[0].Report.Operational != "Healthy"
	})
	select {
	case <-accepted:
	default:
		t.Fatal("Positive check did not reach the fixture")
	}
	old := info().Policy
	f.policy.Networks = []string{"10.254.117.31/32"}
	installPolicy()
	var revision string
	until(func() bool {
		if info().Policy == old {
			return false
		}
		checks, err := f.db.AgentMonitorSynchronization(ctx, invitation.ID)
		if err != nil || len(checks) != 1 || checks[0].ID != f.check || checks[0].Status != "Synchronized" {
			return false
		}
		revision = checks[0].Applied
		return revision != ""
	})
	var pending struct{ ID string }
	f.want(t, 202, "POST", agentsAPI+"/"+invitation.ID+"/test", f.token, 0,
		map[string]string{"healthCheckId": f.check, "requiredRevision": revision}, &pending)
	var observed []storage.ExecutionRequest
	defer func() {
		if t.Failed() && len(observed) == 1 {
			t.Logf("Last queued state: %s, reason: %s, evidence: %+v", observed[0].Status, observed[0].Reason, observed[0].Result)
		}
	}()
	until(func() bool {
		rows, err := f.db.ExecutionRequests(ctx, storage.ExecutionRequestFilter{ID: pending.ID, Limit: 1})
		observed = rows
		return err == nil && len(rows) == 1 && (rows[0].Status == "Completed" || rows[0].Status == "Rejected") &&
			rows[0].Result != nil && rows[0].Result.Outcome == "Blocked"
	})
	select {
	case <-accepted:
		t.Fatal("Denied check reached the socket")
	default:
	}
	prior := info().Heartbeat
	sudo("", "systemctl", "restart", "alauda-agent")
	until(func() bool { return info().Heartbeat > prior })
	pid := strings.TrimSpace(sudo("", "systemctl", "show", "alauda-agent", "-p", "MainPID", "--value"))
	n, e := strconv.Atoi(pid)
	if e != nil || n < 2 {
		t.Fatal("service PID unavailable")
	}
	owner := strings.TrimSpace(sudo("", "ps", "-o", "user:32=", "-p", pid))
	if owner != "alauda-agent" {
		t.Fatal("incorrect service identity")
	}
	f.want(t, 200, "POST", agentsAPI+"/"+invitation.ID+"/revoke", f.token, 0, nil, nil)
	until(func() bool { return strings.Contains(cli("", "status"), "Control channel: AgentRevoked") })
	cli("", "leave")

	managed := newCertificateFixture(t, config.AgentCertificatesConfig{Managed: true}, fixtureCustodyKey)
	managed.initialize(t)
	put("fixture-ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: managed.server.Certificate().Raw}))
	managedInvitation := managed.inviteManaged(t)
	if enroll := os.Getenv("ALAUDA_FIXTURE_ENROLL"); enroll != "" {
		cmd := exec.CommandContext(ctx, "bash", enroll, "--server", managed.server.URL, "--ca-file", "/etc/alauda-agent/fixture-ca.pem")
		cmd.Stdin = strings.NewReader(managedInvitation.EnrollmentToken + "\n")
		output, err := cmd.CombinedOutput()
		if strings.Contains(string(output), managedInvitation.EnrollmentToken) {
			t.Fatal("enrollment token exposed in installer output")
		}
		if err != nil {
			t.Fatalf("fixture enrollment: %v\n%s", err, output)
		}
	} else {
		cli(managedInvitation.EnrollmentToken+"\n", "enroll", "--core", managed.server.URL, "--token-stdin")
	}
	managedInfo := func() storage.AgentView {
		t.Helper()
		a, err := managed.db.Agent(ctx, managedInvitation.ID)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	until(func() bool { a := managedInfo(); return a.Connectivity == "Online" && a.Certificate != nil })
	original := managedInfo().Certificate.Fingerprint
	if upgrade := os.Getenv("ALAUDA_FIXTURE_UPGRADE"); upgrade != "" {
		prior := managedInfo().Heartbeat
		policy, err := os.ReadFile("/etc/alauda-agent/security-policy.json")
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, "bash", upgrade)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture upgrade: %v\n%s", err, output)
		}
		after, err := os.ReadFile("/etc/alauda-agent/security-policy.json")
		if err != nil || string(after) != string(policy) {
			t.Fatal("upgrade did not preserve the local policy")
		}
		until(func() bool {
			a := managedInfo()
			return a.Heartbeat > prior && a.Certificate != nil && a.Certificate.Fingerprint == original
		})
	}
	// Open the renewal window in this disposable fixture while keeping the
	// signed certificates valid and exercising the real daemon path.
	if _, err := managed.db.Exec(ctx, "UPDATE monitoring_agents SET renewal_at=1 WHERE id=?", managedInvitation.ID); err != nil {
		t.Fatal(err)
	}
	sudo("", "systemctl", "stop", "alauda-agent")
	sudo("", "-u", "alauda-agent", "python3", "-c", `
import json, os, pathlib, tempfile
path = pathlib.Path("/var/lib/alauda-agent/identity/core.json")
with path.open() as file:
    identity = json.load(file)
identity["renewalAt"] = 1
with tempfile.NamedTemporaryFile(mode="w", dir=path.parent, delete=False) as replacement:
    json.dump(identity, replacement)
    replacement.flush()
    os.fsync(replacement.fileno())
os.replace(replacement.name, path)
`)
	sudo("", "systemctl", "start", "alauda-agent")
	until(func() bool {
		a := managedInfo()
		return a.Certificate != nil && a.Certificate.Fingerprint != original && a.RenewedAt > 0 && a.Connectivity == "Online"
	})
	managed.want(t, 200, "POST", agentsAPI+"/"+managedInvitation.ID+"/revoke", managed.token, 0, nil, nil)
	until(func() bool { return strings.Contains(cli("", "status"), "Control channel: AgentRevoked") })

}

// Opt-in Linux process fixture. Run only inside a fresh disposable container with
// the fixture IP, the built agent/executor and their empty installation directories.
func TestAgentMultiEnvironmentProcess(t *testing.T) { agentMultiEnvironmentProcess(t, false) }
func TestRuntimeManagedAgentMultiEnvironmentProcess(t *testing.T) {
	agentMultiEnvironmentProcess(t, true)
}
func agentMultiEnvironmentProcess(t *testing.T, runtimeMode bool) {
	if os.Getenv("ALAUDA_DISPOSABLE_AGENT_PROCESS_FIXTURE") != "1" {
		t.Skip("requires isolated Linux process fixture")
	}
	ctx := t.Context()
	ln, err := net.Listen("tcp", net.JoinHostPort(agentFixtureIP, "0"))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	f := agentSetup(t, port, runtimeMode)
	home, err := storage.NewEnvironmentRepository(f.db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "runner", Name: "Runner"})
	if err != nil {
		t.Fatal(err)
	}
	var invite invitation
	f.want(t, 201, "POST", agentsAPI+"/enrollments", f.token, 0, map[string]any{"name": "Two environments", "environmentIds": []string{home.Id, f.environmentID}}, &invite)
	ca := "/etc/alauda-agent/process-ca.pem"
	if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.server.Certificate().Raw}), 0644); err != nil {
		t.Fatal(err)
	}
	cmd := func(args ...string) *exec.Cmd {
		c := exec.CommandContext(ctx, "/usr/local/lib/alauda-agent/alauda-agent", args...)
		c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 1000, Gid: 1000}}
		return c
	}
	join := cmd("join", "--core", f.server.URL, "--server-ca", ca, "--token-stdin")
	join.Stdin = strings.NewReader(invite.EnrollmentToken + "\n")
	if err = join.Run(); err != nil {
		t.Fatal("join", err)
	}
	run := cmd("run")
	if err = run.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { run.Process.Kill(); run.Wait() }()
	until := func(label string, ready func() bool) {
		t.Helper()
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(150 * time.Millisecond) {
			if ready() {
				return
			}
		}
		t.Fatal(label)
	}
	install := func() {
		data, err := json.Marshal(f.policy)
		if err != nil {
			t.Fatal(err)
		}
		const file = "/etc/alauda-agent/security-policy.json"
		if err = os.WriteFile(file+".new", data, 0644); err != nil {
			t.Fatal(err)
		}
		if err = os.Rename(file+".new", file); err != nil {
			t.Fatal(err)
		}
		until("local policy heartbeat", func() bool {
			a, err := f.db.Agent(ctx, invite.ID)
			return err == nil && a.LocalCheck == f.policy.Definition.ID && a.Readiness == "Ready"
		})
	}
	path := agentsAPI + "/" + invite.ID + "/assignment"
	execute := func(id string) {
		t.Helper()
		f.want(t, 200, "PUT", path, f.token, 0, map[string]string{"checkId": id}, nil)
		until("executor evidence", func() bool {
			runs, err := f.db.AgentResults(ctx, invite.ID)
			if err != nil {
				return false
			}
			for _, r := range runs {
				if r.Check == id && r.Report != nil && r.Report.Outcome == "Passed" {
					return true
				}
			}
			return false
		})
		f.want(t, 200, "PUT", path, f.token, 0, map[string]string{"expectedCheck": id}, nil)
	}
	install()
	execute(f.check)
	reg := requireRegistration(t, f.request("POST", registerRoute, fmt.Sprintf(`{"environment":"runner","instance":{"name":"home-probe","address":%q},"endpoints":[{"name":"probe","kind":"tcp","port":%d}]}`, agentFixtureIP, port)))
	check, err := storage.NewHealthRepository(f.db).CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{InstanceId: reg.Instance.ID, EndpointId: reg.Endpoints[0].ID, Name: "Home", Enabled: true, Type: health.ParseProviderType("tcp"), TimeoutSeconds: 5, IntervalSeconds: 60, Metadata: map[string]string{health.OperationKey: health.OperationConnect}})
	if err != nil {
		t.Fatal(err)
	}
	f.policy.Definition.ID, f.policy.Definition.Environment = check.Id, home.Id
	install()
	f.want(t, 403, "PUT", path, f.token, 0, map[string]string{"checkId": check.Id}, nil)
	rule, _ := json.Marshal(health.NetworkRule{Name: "Home probe", Action: "Allow", Justification: "Isolated process test", Source: "Agent", Protocol: "tcp", DestinationType: "IP", Destination: agentFixtureIP, Ports: strconv.Itoa(port), EnvironmentID: home.Id, ServiceID: f.serviceID, Enabled: true})
	if r := f.request("POST", networkAPI, string(rule)); r.Code != 201 {
		t.Fatal("home network rule", r.Code)
	}
	execute(check.Id)
	f.want(t, 204, "PUT", agentsAPI+"/"+invite.ID, f.token, 0, map[string]any{"name": "Two environments", "environmentIds": []string{f.environmentID}, "expectedEnvironmentIds": []string{home.Id, f.environmentID}}, nil)
	f.want(t, 404, "PUT", path, f.token, 0, map[string]string{"checkId": check.Id}, nil)
}
