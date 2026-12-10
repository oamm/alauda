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

func TestAgentRoundTripRejectsWrongLocalExecutor(t *testing.T) {
	paths(t)
	id := agentwire.Identity{ID: uuid.NewString(), Environment: uuid.NewString(), Name: "fixture", Credential: "sr_" + strings.Repeat("m", 43)}
	def := health.LocalDefinition{ID: uuid.NewString(), Environment: id.Environment, Host: "10.254.117.19",
		Port: 80, Protocol: "tcp", Objective: health.LocalTCPVerification}
	p := health.LocalPolicy{Identity: uuid.NewString(), Networks: []string{"10.254.117.19/32"}, TimeoutSeconds: 5, Definition: def}
	revisions, err := health.LocalPolicyRevisions(p)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	monitor := agentwire.ScheduledCheck{ID: uuid.NewString(), Revision: "revision-1", Definition: def, Policy: "1",
		FirstDue: now.Add(2 * time.Minute).UnixMilli(), Interval: 90, Timeout: 5}
	schedule := agentwire.Schedule{Schema: agentwire.ScheduleSchema, Agent: id.ID, Grant: uuid.NewString(), LocalPolicy: revisions.Policy,
		Runtime: &agentwire.RuntimeSettings{RequestPollSeconds: agentwire.DefaultRequestPoll}, Issued: now.UnixMilli(),
		Until: now.Add(time.Minute).UnixMilli(), Checks: []agentwire.ScheduledCheck{monitor}}
	schedule.Revision = schedule.Digest()
	jobID := uuid.NewString()
	var claimed atomic.Bool
	reported := make(chan agentwire.Report, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		encode := json.NewEncoder(w)
		decode := json.NewDecoder(r.Body)
		switch r.URL.Path {
		case agentwire.Prefix + "auth/token":
			_ = encode.Encode(agentwire.Session{Token: "sr_" + strings.Repeat("s", 43), Expires: now.Add(time.Minute).Unix()})
		case agentwire.Prefix + "heartbeat":
			w.WriteHeader(204)
		case agentwire.Prefix + "schedule/sync":
			_ = encode.Encode(schedule)
		case agentwire.Prefix + "schedule/ack":
			var ack agentwire.ScheduleAcknowledgement
			if err := decode.Decode(&ack); err != nil || ack.Grant != schedule.Grant || ack.Revision != schedule.Revision || ack.Error != "" {
				t.Error("worker did not acknowledge the persisted configuration")
			}
			w.WriteHeader(204)
		case agentwire.Prefix + "jobs/poll":
			if claimed.Swap(true) {
				w.WriteHeader(204)
				return
			}
			issued := time.Now()
			_ = encode.Encode(agentwire.Job{Agent: id.ID, Environment: id.Environment, Issued: issued,
				Monitor: monitor.ID, MonitorRevision: monitor.Revision, PolicyRevision: monitor.Policy,
				Request: health.LocalRequest{ID: jobID, ExecutorID: uuid.NewString(), ConfigurationID: def.ID,
					LocalRevisions: revisions, Deadline: issued.Add(5 * time.Second)}})
		case agentwire.Prefix + "jobs/start":
			var request struct{ ID, Error string }
			if err := decode.Decode(&request); err != nil || request.ID != jobID || request.Error != "" {
				t.Error("worker did not ask Core to start its claimed request")
			}
			w.WriteHeader(204)
		case agentwire.Prefix + "schedule/result":
			var result agentwire.ScheduledResult
			if err := decode.Decode(&result); err != nil || result.Report.ID != jobID {
				t.Error("worker delivered mismatched evidence")
			}
			_ = encode.Encode(agentwire.ResultAcknowledgement{ID: jobID, Disposition: "Stored"})
			select {
			case reported <- result.Report:
			default:
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cert := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", cert)
	id.Core = server.URL
	if err := save(identity, localIdentity{Identity: id}, true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- runAgent(ctx, func() (health.LocalPolicy, agentwire.Beat) { return p, policyReadiness(p) })
	}()
	select {
	case report := <-reported:
		if report.Outcome != "Blocked" || report.Code != "AgentLocalPolicyDenied" {
			t.Errorf("worker accepted a job for another executor: %+v", report)
		}
	case <-ctx.Done():
		t.Error("worker did not deliver the queued result")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
