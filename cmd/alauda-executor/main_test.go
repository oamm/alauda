package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/company/service-registry/internal/health"
	"github.com/google/uuid"
)

func TestOperatorInstalledDefinitionIsTheOnlyExecutableInput(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	policy := health.LocalPolicy{Identity: uuid.NewString(), Networks: []string{"127.0.0.1/32"}, TimeoutSeconds: 5, Definition: health.LocalDefinition{ID: uuid.NewString(), Service: uuid.NewString(), Environment: uuid.NewString(), Protocol: "tcp", Objective: health.LocalTCPVerification, Host: "127.0.0.1", Port: listener.Addr().(*net.TCPAddr).Port}}
	dir := t.TempDir()
	policyFile := filepath.Join(dir, "policy.json")
	jobFile := filepath.Join(dir, "job.json")
	write := func(path string, data any) {
		t.Helper()
		b, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(policyFile, policy)
	var out bytes.Buffer
	if err = run(t.Context(), []string{"-policy", policyFile, "-revisions"}, &out); err != nil {
		t.Fatal(err)
	}
	var job health.LocalRequest
	if err = json.Unmarshal(out.Bytes(), &job.LocalRevisions); err != nil {
		t.Fatal(err)
	}
	job.ID = uuid.NewString()
	job.ConfigurationID = policy.Definition.ID
	job.ExecutorID = policy.Identity
	job.Deadline = time.Now().Add(3 * time.Second)
	write(jobFile, job)
	args := []string{"-request", jobFile, "-policy", policyFile}
	out.Reset()
	if err = run(t.Context(), args, &out); err != nil {
		t.Fatal(err)
	}
	var result struct{ Diagnostic health.Diagnostic }
	if err = json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	d := result.Diagnostic
	if d.ExecutionID != job.ID || d.ExecutionSource.Type != "IsolatedExecutor" || d.ExecutionSource.Name != policy.Identity || d.Policy.Version != job.Policy || d.Evidence.Outcome != "Passed" || d.Evidence.Operational != "NotApplicable" {
		t.Fatalf("incorrect evidence %+v", d)
	}
	const canary = "fixture-private-value"
	for _, key := range []string{"host", "networks", "script", "secret", "executionSource"} {
		var fields map[string]any
		b, _ := json.Marshal(job)
		if err = json.Unmarshal(b, &fields); err != nil {
			t.Fatal(err)
		}
		fields[key] = canary
		write(jobFile, fields)
		out.Reset()
		err = run(t.Context(), args, &out)
		if err == nil || out.Len() != 0 || strings.Contains(err.Error(), canary) {
			t.Fatal("untrusted job extension accepted or disclosed")
		}
	}
	if err = os.WriteFile(jobFile, bytes.Repeat([]byte("a"), 17000), 0600); err != nil {
		t.Fatal(err)
	}
	if run(t.Context(), args, io.Discard) == nil {
		t.Fatal("oversized document accepted")
	}
}
