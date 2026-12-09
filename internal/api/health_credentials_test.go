package api

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/company/service-registry/gen/go/api/registry/v1/registryv1connect"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
)

type credentialScheduleStore struct{ *storage.HealthRepository }

func (s credentialScheduleStore) ListDueHealthCheckTargets(ctx context.Context, limit int) ([]health.Target, error) {
	rows, err := s.HealthRepository.ListDueHealthCheckTargets(ctx, limit)
	if err != nil {
		return nil, err
	}
	targets := make([]health.Target, 0, len(rows))
	for _, row := range rows {
		targets = append(targets, health.Target{Check: row.Check, Address: row.Address, Port: row.Port, Path: row.Path,
			ServiceID: row.ServiceID, EnvironmentID: row.EnvironmentID})
	}
	return targets, nil
}

func TestDirectHealthCredentialLifecycle(t *testing.T) {
	for _, scheme := range []string{"https", "http"} {
		t.Run(scheme+"/registered", func(t *testing.T) { testDirectHealthCredentialLifecycle(t, scheme, false) })
		t.Run(scheme+"/standalone", func(t *testing.T) { testDirectHealthCredentialLifecycle(t, scheme, true) })
	}
}

func testDirectHealthCredentialLifecycle(t *testing.T, scheme string, standalone bool) {
	f := newPublicFixture(t)
	const canary = "synthetic-health-test-token"
	var targetCalls atomic.Int64
	target := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetCalls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+canary {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprint(w, `{"status":"Healthy","unused":"synthetic-response-canary"}`)
	}))
	if scheme == "https" {
		target.StartTLS()
	} else {
		target.Start()
	}
	defer target.Close()
	t.Setenv("ALAUDA_INFISICAL_CUSTODY_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{19}, 32)))
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	cfg.Server.TLSCert, cfg.Server.TLSKey = "fixture.crt", "fixture.key"
	roots := x509.NewCertPool()
	if certificate := target.Certificate(); certificate != nil {
		roots.AddCert(certificate)
	}
	executor := health.NewPolicyExecutor(health.TargetPolicy{
		Provider: f.db, NetworkSecurity: &health.NetworkDeployment{ManagementMode: health.PolicyOnly},
		Networks: []string{"127.0.0.1/32"}, TrustedRoots: roots,
	})
	f.mux = http.NewServeMux()
	RegisterRoutesWithDiscovery(f.mux, f.db, cfg, nil, executor)
	server := httptest.NewTLSServer(f.mux)
	defer server.Close()
	client := server.Client()
	call := func(method, path, body string, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+f.token)
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != status || bytes.Contains(raw, []byte(canary)) ||
			bytes.Contains(raw, []byte("synthetic-response-canary")) {
			t.Fatalf("unexpected or unsanitized %s %s response, status %d, read error %v", method, path, res.StatusCode, err)
		}
		return raw
	}
	port := strings.TrimPrefix(target.URL, scheme+"://127.0.0.1:")
	const metadata = `"metadata":{"authenticationMode":"Direct","jsonField":"$.status","jsonOperator":"equals","jsonValue":"\"Healthy\""}`
	var targetJSON, instanceID string
	if standalone {
		targetJSON = fmt.Sprintf(`"directTarget":{"environmentId":%q,"address":"127.0.0.1","port":%s,"path":"/health"}`, f.environmentID, port)
	} else {
		registration := requireRegistration(t, f.request("POST", registerRoute, fmt.Sprintf(
			`{"environment":"stg","instance":{"name":"direct-target","address":"127.0.0.1"},"endpoints":[{"name":"health","kind":%q,"port":%s,"path":"/health"}]}`, scheme, port)))
		instanceID = registration.Instance.ID
		targetJSON = fmt.Sprintf(`"instanceId":%q,"endpointId":%q`, instanceID, registration.Endpoints[0].ID)
	}
	targetJSON += fmt.Sprintf(`,"type":%q,"timeoutSeconds":3,"intervalSeconds":30`, "HEALTH_CHECK_TYPE_"+strings.ToUpper(scheme))
	previewPath := "/api/v1/health/test/run"
	preview := "{" + targetJSON + "," + metadata + fmt.Sprintf(`,"directCredentials":{"secret":%q}}`, canary)
	raw := call("POST", previewPath, preview, 200)
	if !bytes.Contains(raw, []byte(`"checkOutcome":"Blocked"`)) || targetCalls.Load() != 0 {
		t.Fatal("draft before a Network grant did not fail closed")
	}
	if standalone {
		rule := health.NetworkRule{Name: "Standalone fixture", Action: "Allow", DestinationType: "IP", Destination: "127.0.0.1",
			Ports: port, Protocol: scheme, EnvironmentID: f.environmentID, ServiceID: health.All, Source: "Core", Enabled: true}
		payload, err := json.Marshal(rule)
		if err != nil {
			t.Fatal(err)
		}
		call("POST", networkAPI, string(payload), 201)
	} else {
		allowFixtureConnection(t, f, scheme, port)
	}
	raw = call("POST", previewPath, preview, 200)
	if !bytes.Contains(raw, []byte(`"checkOutcome":"Passed"`)) {
		t.Fatalf("authorized draft should pass: %s", raw)
	}
	var count int
	if err := f.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM health_checks").Scan(&count); err != nil || count != 0 {
		t.Fatal("draft persisted a check")
	}
	createPath := registryv1connect.HealthServiceCreateHealthCheckProcedure
	raw = call("POST", createPath, "{"+targetJSON+","+metadata+`,"name":"direct","enabled":true}`, 200)
	var out struct{ HealthCheck struct{ ID string } }
	if err := json.Unmarshal(raw, &out); err != nil || out.HealthCheck.ID == "" {
		t.Fatal("missing health check identity")
	}
	id := out.HealthCheck.ID
	path := "/api/v1/security/health-credentials/" + id
	credential := fmt.Sprintf(`{"secret":%q}`, canary)
	if f.request("PUT", path, credential).Code != 403 {
		t.Fatal("credential input accepted over plaintext management")
	}
	call("PUT", path, credential, 200)
	envelope, err := f.db.DirectHealthEnvelope(t.Context(), id)
	if err != nil || !strings.HasPrefix(envelope, "v1.") || strings.Contains(envelope, canary) {
		t.Fatal("expected a sealed envelope")
	}
	if raw := call("GET", path, "", 200); !bytes.Contains(raw, []byte(`"configured":true`)) || bytes.Contains(raw, []byte(envelope)) {
		t.Fatal("credential status did not redact custody data")
	}
	repo := storage.NewHealthRepository(f.db)
	monitor := health.NewMonitor(credentialScheduleStore{repo}, executor, health.MonitorConfig{CheckInterval: 20 * time.Millisecond})
	monitor.Start(t.Context())
	defer monitor.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for {
		results, _, err := repo.ListHealthResults(t.Context(), id, instanceID, 10, "")
		if err != nil {
			t.Fatal(err)
		}
		if len(results) > 0 {
			if result := results[0]; !result.Success || result.Metadata["reasonCode"] != "CredentialedRequestAccepted" {
				t.Fatal("the scheduler failed to use the bound credential")
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("scheduled result did not arrive")
		}
		time.Sleep(25 * time.Millisecond)
	}
	monitor.Stop()
	run := func(want string) {
		t.Helper()
		raw := call("POST", registryv1connect.HealthServiceRunHealthCheckProcedure, fmt.Sprintf(`{"id":%q}`, id), 200)
		if !bytes.Contains(raw, []byte(want)) || bytes.Contains(raw, []byte(envelope)) {
			t.Fatal("saved execution returned unexpected diagnostics")
		}
	}
	run("CredentialedRequestAccepted")
	update := registryv1connect.HealthServiceUpdateHealthCheckProcedure
	call("POST", update, fmt.Sprintf(`{"id":%q,"enabled":true,"intervalSeconds":45,"timeoutSeconds":3}`, id), 200)
	run("CredentialedRequestAccepted")
	call("PUT", path, `{"secret":"fixture-rejected-token"}`, 200)
	run("CredentialRejected")
	call("DELETE", path, "", 200)
	run("SecretNotFound")
	call("PUT", path, credential, 200)
	if standalone {
		call("POST", update, fmt.Sprintf(`{"id":%q,"enabled":true,"intervalSeconds":45,"timeoutSeconds":3,
			"directTarget":{"environmentId":%q,"address":"127.0.0.1","port":%s,"path":"/other"}}`, id, f.environmentID, port), 200)
	} else {
		call("POST", update, fmt.Sprintf(`{"id":%q,"enabled":true,"intervalSeconds":45,"timeoutSeconds":3,"replaceConfiguration":true,"metadata":{"authenticationMode":"Direct","path":"/other"}}`, id), 200)
	}
	run("SecretNotFound")
	if err := f.db.QueryRow(t.Context(), "SELECT COUNT(*) FROM audit_logs WHERE changes LIKE ?", "%"+canary+"%").Scan(&count); err != nil || count != 0 {
		t.Fatal("direct credential persisted in audit data")
	}
}
