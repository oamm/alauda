package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

func TestRunUsesMatchingAssignedAgentJob(t *testing.T) {
	var queued, history atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/settings/agents/runner/test":
			var in map[string]string
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in["healthCheckId"] != "check" {
				t.Error("request did not bind the saved check")
			}
			queued.Add(1)
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"requested","state":"Pending"}`))
		case "GET /api/v1/settings/agents/runner/history":
			history.Add(1)
			_, _ = w.Write([]byte(`[
				{"id":"unrelated","state":"Completed","evidence":{"checkOutcome":"Passed"}},
				{"id":"requested","state":"Completed","agentId":"runner","configurationId":"check","evidenceSource":"Agent","evidence":{"checkOutcome":"Passed"}}
			]`))
		default:
			t.Errorf("unexpected execution request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	original := cliConfig
	t.Cleanup(func() { cliConfig = original })
	cliConfig.ServerURL, cliConfig.Token, cliConfig.Output = server.URL, "fixture", "json"
	cmd := newPublicHealthAction("run")
	cmd.SetArgs([]string{"--check-id", "check", "--agent-id", "runner"})
	if err := cmd.ExecuteContext(t.Context()); err != nil || queued.Load() != 1 || history.Load() != 1 {
		t.Fatalf("expected one assigned Agent test and matching history lookup: %d %d %v", queued.Load(), history.Load(), err)
	}
}

func TestParseHealthCheckTypeFlag(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    registryv1.HealthCheckType
		wantErr bool
	}{
		{name: "http", input: "http", want: registryv1.HealthCheckType_HEALTH_CHECK_TYPE_HTTP},
		{name: "case insensitive", input: "HTTPS", want: registryv1.HealthCheckType_HEALTH_CHECK_TYPE_HTTPS},
		{name: "trimmed", input: " tcp ", want: registryv1.HealthCheckType_HEALTH_CHECK_TYPE_TCP},
		{name: "empty", input: "", want: registryv1.HealthCheckType_HEALTH_CHECK_TYPE_UNSPECIFIED},
		{name: "smtp", input: "smtp", want: registryv1.HealthCheckType_HEALTH_CHECK_TYPE_SMTP},
		{name: "nats", input: "nats", want: registryv1.HealthCheckType_HEALTH_CHECK_TYPE_NATS},
		{name: "kafka", input: "kafka", want: registryv1.HealthCheckType_HEALTH_CHECK_TYPE_KAFKA},
		{name: "classification only", input: "pulsar", want: registryv1.HealthCheckType_HEALTH_CHECK_TYPE_UNSPECIFIED, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseHealthCheckTypeFlag(tt.input)
			if tt.wantErr && err == nil {
				t.Fatalf("expected error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestHealthCheckCreateValidation(t *testing.T) {
	cmd := newHealthCheckCreateCommand()
	cmd.SetArgs([]string{
		"--instance-id", "inst-1",
		"--name", "ready",
		"--type", "http",
		"--interval-seconds", "0",
	})

	err := cmd.Execute()
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--interval-seconds must be greater than 0") {
		t.Fatalf("unexpected error: %v", err)
	}
}
