package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"github.com/company/service-registry/internal/api"
	"github.com/company/service-registry/internal/auth"
	appconfig "github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
	"gopkg.in/yaml.v3"
)

func captureCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old; r.Close() }()
	output := make(chan string, 1)
	go func() { data, _ := io.ReadAll(r); output <- string(data) }()
	cmd := newRootCommand()
	cmd.SetArgs(args)
	runErr := cmd.Execute()
	w.Close()
	return <-output, runErr
}

func TestAuthenticatedPublicCLIWorkflow(t *testing.T) {
	old := cliConfig
	defer func() { cliConfig = old }()
	ctx := context.Background()
	db, err := storage.NewDatabase(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.GetDB().SetMaxOpenConns(1)
	if err = storage.RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	repo := auth.NewRepository(db)
	user, err := repo.CreateUser(ctx, auth.CreateUserInput{Username: "cli-admin", Password: "fixture-only-password", Role: auth.RoleAdministrator, DisplayName: "Fixture", Email: "fixture@example.test"})
	if err != nil {
		t.Fatal(err)
	}
	key, err := repo.CreateToken(ctx, auth.CreateTokenInput{UserID: user.ID, Name: "test", Scopes: []auth.Scope{auth.ScopeAdmin}})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	api.RegisterRoutesWithConfig(mux, db, &appconfig.Config{Auth: appconfig.AuthConfig{Enabled: true},
		Health: appconfig.HealthConfig{AllowedNetworks: []string{"127.0.0.1/32"}}})
	server := httptest.NewServer(mux)
	defer server.Close()
	t.Setenv("ALAUDA_TOKEN", key.Secret)
	t.Setenv("ALAUDA_ENVIRONMENT", "stg")
	run := func(args ...string) (string, error) {
		cliConfig = defaultCLIConfig()
		return captureCLI(t, append(args, "--server", server.URL, "--config", "")...)
	}
	require := func(args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		if strings.Contains(out, key.Secret) || strings.Contains(strings.ToLower(out), "deployment") {
			t.Fatal("public workflow leaks internal detail or credential")
		}
		return out
	}
	require("environments", "create", "--key", "stg", "--quiet")
	require("services", "create", "--name", "Authentication.Grpc", "--quiet")
	args := []string{"services", "register", "--name", "Authentication.Grpc", "--address", "lynx-authentication.lynx", "--port", "81", "--output", "json"}
	first := require(args...)
	second := require(args...)
	var a, b struct {
		Instance struct {
			ID string `json:"id"`
		}
		Endpoints []struct {
			ID string `json:"id"`
		}
	}
	if json.Unmarshal([]byte(first), &a) != nil || json.Unmarshal([]byte(second), &b) != nil || a.Instance.ID == "" || a.Instance.ID != b.Instance.ID || a.Endpoints[0].ID != b.Endpoints[0].ID {
		t.Fatal("rerun identity not stable")
	}
	value := require("services", "resolve", "Authentication.Grpc", "--output", "value", "--quiet")
	if value != "http://lynx-authentication.lynx:81\n" {
		t.Fatalf("value=%q", value)
	}
	require("services", "create", "--name", "RabbitMQ", "--technology", "rabbitmq", "--quiet")
	require("services", "register", "--name", "RabbitMQ", "--address", "broker.example", "--kind", "amqps", "--port", "5671", "--quiet")
	if value := require("services", "resolve", "RabbitMQ", "--output", "value", "--quiet"); value != "amqps://broker.example:5671\n" {
		t.Fatalf("AMQPS value=%q", value)
	}
	instanceID, endpointID := a.Instance.ID, a.Endpoints[0].ID
	createdEndpoint := require("endpoint", "create", "--instance-id", instanceID, "--name", "pool", "--kind", "1", "--port", "82", "--enabled=false", "--output", "json")
	var endpoint struct {
		Endpoint struct {
			ID      string
			Name    string
			Enabled bool
		}
	}
	if err := json.Unmarshal([]byte(createdEndpoint), &endpoint); err != nil || endpoint.Endpoint.Name != "pool" || endpoint.Endpoint.ID == "" {
		t.Fatalf("create named endpoint: %s (%v)", createdEndpoint, err)
	}
	if _, err := run("endpoint", "update", endpointID, "--name", "pool"); connect.CodeOf(err) != connect.CodeAlreadyExists {
		t.Fatalf("duplicate endpoint rename: %v", err)
	}
	require("endpoint", "update", endpoint.Endpoint.ID, "--name", "pool-v2")
	listed := require("services", "endpoints", "Authentication.Grpc", "--instance", "lynx-authentication.lynx", "--output", "json")
	var inventory struct {
		Endpoints []struct {
			ID      string
			Name    string
			Enabled bool
		}
	}
	if err := json.Unmarshal([]byte(listed), &inventory); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range inventory.Endpoints {
		if item.ID == endpoint.Endpoint.ID {
			found = item.Name == "pool-v2" && !item.Enabled
		}
	}
	if !found || len(inventory.Endpoints) != 2 {
		t.Fatalf("rename lost endpoint identity or state: %s", listed)
	}
	for _, format := range []string{"json", "yaml", "table"} {
		out := require("services", "endpoints", "Authentication.Grpc", "--instance", "lynx-authentication.lynx", "--output", format)
		if strings.Contains(out, "%!") {
			t.Fatal("table artifact")
		}
		if format == "json" {
			var dto any
			if json.Unmarshal([]byte(out), &dto) != nil {
				t.Fatal("invalid json")
			}
		}
		if format == "yaml" {
			var dto any
			if yaml.Unmarshal([]byte(out), &dto) != nil {
				t.Fatal("invalid YAML")
			}
		}
	}
	serviceList := require("services", "list", "--environment", "stg", "--output", "json")
	if !strings.Contains(serviceList, `"healthStatus":"Unknown"`) {
		t.Fatalf("unmonitored Service must report canonical Unknown health: %s", serviceList)
	}
	serviceTable := require("services", "list", "--environment", "stg", "--output", "table")
	if !strings.Contains(serviceTable, "HEALTHSTATUS") || !strings.Contains(serviceTable, "Unknown") {
		t.Fatalf("table omitted canonical health status: %s", serviceTable)
	}
	require("services", "instances", "Authentication.Grpc", "--output", "table", "--page-size", "1")
	require("environments", "create", "--key", "prod", "--quiet")
	require("services", "create", "--name", "SharedRedis", "--quiet")
	shared := require("services", "register", "--name", "SharedRedis", "--instance", "redis", "--address", "redis.example", "--environment", "stg", "--environment", "prod", "--kind", "redis", "--port", "6379", "--output", "json")
	var registration struct {
		Instance struct {
			ID             string
			EnvironmentIDs []string
		}
	}
	if json.Unmarshal([]byte(shared), &registration) != nil || registration.Instance.ID == "" || len(registration.Instance.EnvironmentIDs) != 2 {
		t.Fatal("CLI lost the requested memberships")
	}
	for _, scope := range []string{"stg", "prod"} {
		list := require("services", "instances", "SharedRedis", "--environment", scope, "--output", "json")
		if !strings.Contains(list, registration.Instance.ID) {
			t.Fatal("CLI list did not find the shared instance in", scope)
		}
	}
	status := require("health", "status", "--range", "1h", "--output", "json")
	if !strings.Contains(status, `"range":"1h"`) || !strings.Contains(status, `"overall":"Unknown"`) {
		t.Fatal("CLI did not return the requested Service Status snapshot")
	}
	if config := require("health", "status", "configuration", "--output", "json"); !strings.Contains(config, `"enabled":false`) {
		t.Fatal("CLI did not return the saved publication switch")
	}
	if preview := require("health", "status", "preview", "--range", "6h", "--output", "json"); !strings.Contains(preview, `"range":"6h"`) {
		t.Fatal("CLI did not retrieve authenticated preview while public access was disabled")
	}
	if _, err = run("health", "status", "preview", "--token", "invalid"); exitCode(err) != 3 {
		t.Fatalf("preview authentication=%v", err)
	}
	if _, err = run("services", "endpoints", "Authentication.Grpc", "--instance", "missing"); exitCode(err) != 5 {
		t.Fatalf("not found=%v", err)
	}
	if _, err = run("services", "register", "--name", "Authentication.Grpc", "--address", "host", "--port", "65536"); exitCode(err) != 2 {
		t.Fatalf("validation=%v", err)
	}
	if _, err = run("services", "resolve", "Authentication.Grpc", "--token", "invalid", "--output", "value"); exitCode(err) != 3 {
		t.Fatalf("auth=%v", err)
	}
	var calls atomic.Int32
	monitored := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/ready" {
			t.Errorf("unexpected monitoring path: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer monitored.Close()
	port := strings.TrimPrefix(monitored.URL, "http://127.0.0.1:")
	env, err := storage.NewEnvironmentRepository(db).GetByKey(ctx, "stg")
	if err != nil {
		t.Fatal(err)
	}
	rule := func(action, service string) {
		t.Helper()
		data, err := json.Marshal(health.NetworkRule{Name: action + " fixture " + service, Action: action, DestinationType: "IP",
			Destination: "127.0.0.1", Ports: port, Protocol: "http", EnvironmentID: env.Id, ServiceID: service, Source: "Core", Enabled: true})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/security/network-policies", strings.NewReader(string(data)))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+key.Secret)
		response := httptest.NewRecorder()
		mux.ServeHTTP(response, req)
		if response.Code != http.StatusCreated {
			t.Fatalf("fixture network rule: %d %s", response.Code, response.Body.String())
		}
	}
	created := require("health", "checks", "create", "--target-source", "direct", "--name", "standalone-ready",
		"--address", "127.0.0.1", "--port", port, "--path", "/ready", "--set", "expectedStatus=204", "--output", "json")
	var check struct {
		HealthCheck struct {
			ID string `json:"id"`
		} `json:"healthCheck"`
	}
	if err := json.Unmarshal([]byte(created), &check); err != nil || check.HealthCheck.ID == "" {
		t.Fatalf("missing direct check identity: %v", err)
	}
	id := check.HealthCheck.ID
	if list := require("health", "checks", "list", "--target-source", "direct", "--output", "json"); !strings.Contains(list, id) {
		t.Fatal("direct check not listed")
	}
	service, err := storage.NewServiceRepository(db).GetByName(ctx, "Authentication.Grpc")
	if err != nil {
		t.Fatal(err)
	}
	rule("Allow", service.Id)
	require("health", "checks", "run", "--check-id", id, "--output", "json")
	if calls.Load() != 0 {
		t.Fatal("standalone check inherited a service-specific Allow")
	}
	rule("Allow", health.All)
	result := require("health", "checks", "run", "--check-id", id, "--output", "json")
	if calls.Load() != 1 || !strings.Contains(result, `"success":true`) {
		t.Fatalf("authorized standalone probe did not reach fixture: %s", result)
	}
	rule("Deny", health.All)
	require("health", "checks", "run", "--check-id", id, "--output", "json")
	if calls.Load() != 1 {
		t.Fatal("explicit Deny did not block the standalone probe")
	}
	if results := require("health", "results", "list", "--check-id", id, "--output", "json"); !strings.Contains(results, "policy_denied") {
		t.Fatal("blocked result not retained")
	}
	require("health", "checks", "delete", "--check-id", id)
	require("services", "deregister", "--name", "Authentication.Grpc", "--instance", "lynx-authentication.lynx", "--yes")
	require("services", "deregister", "--name", "Authentication.Grpc", "--instance", "lynx-authentication.lynx", "--yes")
	if _, err = run("services", "resolve", "Authentication.Grpc", "--output", "value"); exitCode(err) != 7 {
		t.Fatalf("candidate failure=%v", err)
	}
}
