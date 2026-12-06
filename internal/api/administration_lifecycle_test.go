package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
)

func adminCall(t *testing.T, f *publicFixture, method, path string, input any, want int, result any) {
	t.Helper()
	var body string
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		body = string(data)
	}
	response := f.request(method, path, body)
	if response.Code != want {
		t.Fatalf("%s %s: got %d, want %d: %.450s", method, path, response.Code, want, response.Body.String())
	}
	if result != nil {
		if err := json.Unmarshal(response.Body.Bytes(), result); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPolicyAdministrationLifecycle(t *testing.T) {
	f := newPublicFixture(t)
	rule := health.NetworkRule{Name: "Scoped approval", Justification: "Readiness test", Action: "Allow", Destination: "10.52.0.12", DestinationType: "IP", Ports: "5432", Protocol: "postgres", Source: "Core", ServiceID: f.serviceID, EnvironmentID: f.environmentID, Enabled: true}
	adminCall(t, f, "POST", networkAPI, rule, 201, &rule)
	if rule.ID == "" || rule.Origin != "Custom" || rule.Version != 1 {
		t.Fatalf("unexpected saved rule: %+v", rule)
	}
	path := networkAPI + "/" + rule.ID
	var detail health.NetworkRule
	adminCall(t, f, "GET", path, nil, 200, &detail)
	if detail.Justification != rule.Justification {
		t.Fatal("missing detail justification")
	}
	var page struct {
		Items           []health.NetworkRule
		PolicyVersion   string
		BlockedAttempts int
	}
	adminCall(t, f, "GET", networkAPI+"?summary=true&search=10.52.0.12&action=Allow&status=Active&origin=Custom&source=Core&environmentId="+f.environmentID, nil, 200, &page)
	if len(page.Items) != 1 || page.Items[0].ID != rule.ID || page.Items[0].Justification != "" || page.PolicyVersion == "" {
		t.Fatalf("list filter or projection: %+v", page)
	}
	proposed := rule
	proposed.ID = ""
	proposed.ServiceID = "*"
	proposed.EnvironmentID = "*"
	var preview struct{ Warnings []string }
	adminCall(t, f, "POST", networkAPI+"/preview", proposed, 200, &preview)
	if len(preview.Warnings) == 0 {
		t.Fatal("broad proposal should include warnings")
	}
	old := rule
	rule.Enabled = false
	adminCall(t, f, "PUT", path, rule, 200, &rule)
	adminCall(t, f, "PUT", path, old, 409, nil)
	adminCall(t, f, "DELETE", networkAPI+"/system:protected", rule, 409, nil)
	adminCall(t, f, "GET", networkAPI+"/system:protected", nil, 200, &detail)
	if !detail.SystemManaged {
		t.Fatal("protected destination editable")
	}
	adminCall(t, f, "DELETE", path, rule, 200, nil)
	adminCall(t, f, "GET", path, nil, 404, nil)
	var audit struct {
		Items         []struct{ ID, Changes string }
		NextPageToken string
	}
	adminCall(t, f, "GET", "/api/v1/security/audit?resourceType=network_policy&resourceId="+rule.ID+"&pageSize=1", nil, 200, &audit)
	if len(audit.Items) != 1 || audit.Items[0].Changes != "" || audit.NextPageToken == "" {
		t.Fatalf("audit summary: %+v", audit)
	}
	adminCall(t, f, "GET", "/api/v1/security/audit/"+audit.Items[0].ID, nil, 200, nil)
	for _, bad := range []string{networkAPI + "?pageToken=-1", networkAPI + "?pageSize=101", networkAPI + "?search=" + strings.Repeat("a", 257), "/api/v1/security/audit?from=yesterday", "/api/v1/security/blocked-destinations?hours=169"} {
		adminCall(t, f, "GET", bad, nil, 400, nil)
	}
	adminCall(t, f, "GET", "/api/v1/security/blocked-destinations?hours=1&source=Core&reason=PolicyDenied", nil, 200, nil)
}

func TestMaintenanceAuthorizationLifecycle(t *testing.T) {
	f := newPublicFixture(t)
	if err := f.db.InitializeRetention(t.Context(), 720); err != nil {
		t.Fatal(err)
	}
	const key = "health-executions"
	base := settingsAPI + "/retention"
	path := base + "/" + key
	var policy storage.RetentionPolicy
	adminCall(t, f, "GET", settingsAPI, nil, 200, nil)
	adminCall(t, f, "GET", base, nil, 200, nil)
	adminCall(t, f, "GET", path, nil, 200, &policy)
	if policy.Enabled {
		t.Fatal("destructive cleanup enabled by default")
	}
	change := storage.RetentionChange{Hours: policy.Hours, Version: policy.Version, Enabled: true, Reason: "Reviewed by administrator", Confirmed: true}
	adminCall(t, f, "PUT", base+"/security-audit", change, 409, nil)
	adminCall(t, f, "PUT", path, change, 200, &policy)
	adminCall(t, f, "PUT", path, change, 409, nil)
	input := map[string]any{"datasetKey": key, "retentionHours": policy.Hours, "version": policy.Version}
	var impact storage.RetentionImpact
	adminCall(t, f, "POST", base+"/preview", input, 200, &impact)
	if impact.Receipt == "" || impact.Cutoff == nil {
		t.Fatalf("preview: %+v", impact)
	}
	var s storage.CleanupSchedule
	adminCall(t, f, "GET", maintenanceAPI+"/schedule", nil, 200, &s)
	s.Enabled = true
	schedule := storage.ScheduleChange{CleanupSchedule: s, Confirmed: true, Reason: "Approve reviewed maintenance window"}
	adminCall(t, f, "PUT", maintenanceAPI+"/schedule", schedule, 200, &s)
	selection := storage.CleanupSelection{Dataset: key, Version: policy.Version}
	request := storage.CleanupRequest{Datasets: []storage.CleanupSelection{selection}, ScheduleVersion: s.Version, Confirmed: true, Reason: "Explicit manual maintenance"}
	adminCall(t, f, "POST", maintenanceAPI+"/cleanup", request, 400, nil)
	request.Datasets[0].Receipt = impact.Receipt
	var jobs struct{ Items []storage.CleanupExecution }
	adminCall(t, f, "POST", maintenanceAPI+"/cleanup", request, 202, &jobs)
	if len(jobs.Items) != 1 || jobs.Items[0].Status != "Pending" {
		t.Fatalf("expected queue: %+v", jobs)
	}
	var detail storage.CleanupExecution
	adminCall(t, f, "GET", maintenanceAPI+"/history/"+jobs.Items[0].ID, nil, 200, &detail)
	if detail.Dataset != key || detail.Trigger != "Manual" {
		t.Fatalf("incorrect history: %+v", detail)
	}
	adminCall(t, f, "POST", maintenanceAPI+"/cleanup", request, 409, nil)
	adminCall(t, f, "GET", maintenanceAPI+"/history?pageSize=1", nil, 200, nil)
	adminCall(t, f, "GET", maintenanceAPI+"/status", nil, 200, nil)
	var snapshot, cached storage.StorageSnapshot
	adminCall(t, f, "GET", maintenanceAPI+"/storage", nil, 200, &snapshot)
	adminCall(t, f, "GET", maintenanceAPI+"/storage", nil, 200, &cached)
	if snapshot.DatabaseBytes == nil || *snapshot.DatabaseBytes <= 0 || len(snapshot.Datasets) == 0 || !cached.MeasuredAt.Equal(snapshot.MeasuredAt) {
		t.Fatalf("storage measurement: %+v", snapshot)
	}
}
