package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/storage"
)

func TestServiceStatusPublicBoundary(t *testing.T) {
	f := newPublicFixture(t)
	ctx := t.Context()
	anonym := func(method, path string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("status response can be cached")
		}
		return w
	}
	code := func(w *httptest.ResponseRecorder, want int) {
		t.Helper()
		if w.Code != want {
			t.Fatalf("want %d, got %d: %s", want, w.Code, w.Body.String())
		}
	}
	payload := func(value any) string {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	code(anonym("GET", publicStatusPath), 404)
	code(anonym("GET", internalStatusPath), 401)
	code(anonym("PUT", statusSettingsPath), 401)
	code(anonym("POST", publicStatusPath), 401)
	code(anonym("GET", publicStatusPath+"?checkId=enumerate"), 400)
	deployment, err := storage.NewDeploymentRepository(f.db).Create(ctx, &v1.CreateDeploymentRequest{EnvironmentId: f.environmentID, ServiceId: f.serviceID, HealthEnabled: true})
	if err != nil {
		t.Fatal(err)
	}
	instance, err := storage.NewInstanceRepository(f.db).Create(ctx, &v1.CreateInstanceRequest{
		DeploymentId: deployment.Id, Name: "private-instance", Address: "private-address.invalid", Port: 443, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	makeCheck := func(name, visibility, display string) string {
		t.Helper()
		check, err := storage.NewHealthRepository(f.db).CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{
			InstanceId: instance.Id, Name: name, Enabled: true, IntervalSeconds: 60, TimeoutSeconds: 2})
		if err != nil {
			t.Fatal(err)
		}
		v, err := f.db.StatusVisibility(ctx, check.Id)
		if err != nil {
			t.Fatal(err)
		}
		v.Visibility, v.DisplayName, v.PublicCategory = visibility, display, "Approved group"
		v.Description = "<script>published text</script>"
		code(f.request("PUT", statusSettingsPath+"/checks/"+check.Id, payload(v)), 200)
		return check.Id
	}
	publicID := makeCheck("private-check-name", "hidden", "Public component")
	internalID := makeCheck("internal-check-name", "internal", "Internal only")
	hiddenID := makeCheck("hidden-check-name", "hidden", "Hidden only")
	settings, err := f.db.PublicStatusSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.GroupByCategory = true
	settings.Environments = []storage.StatusPublishedEnvironment{{ID: f.environmentID}}
	settings.Groups = []storage.StatusPresentationGroup{{ID: "fixture-group", Name: "Approved group", Components: []storage.StatusComponent{
		{ID: "public-component", ServiceID: f.serviceID, EnvironmentID: f.environmentID, Name: "Public component", CheckIDs: []string{publicID}, Visibility: "public"},
	}}}
	catalog := f.request("GET", statusSettingsPath+"/catalog", "")
	code(catalog, 200)
	var items struct{ Items []storage.StatusCatalogItem }
	if err = json.Unmarshal(catalog.Body.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	for _, item := range items.Items {
		if item.ID == publicID && !item.Public && item.CheckRevision != "" {
			settings.CheckApprovals = []storage.StatusCheckApproval{{
				ID: item.ID, Revision: item.Revision, CheckRevision: item.CheckRevision, DisplayName: "Public component",
			}}
		}
	}
	if len(settings.CheckApprovals) != 1 {
		t.Fatal("catalog did not provide the selected check revision")
	}
	unapproved := settings
	unapproved.Environments = []storage.StatusPublishedEnvironment{}
	code(f.request("PUT", statusSettingsPath, payload(unapproved)), 403)
	w := f.request("POST", statusSettingsPath+"/preview", payload(map[string]any{"settings": settings, "public": true}))
	code(w, 200)
	if !strings.Contains(w.Body.String(), "Public component") {
		t.Fatal("draft preview did not show the selected component")
	}
	pending, err := f.db.StatusVisibility(ctx, publicID)
	if err != nil || pending.Visibility != "hidden" {
		t.Fatal("preview or rejected save changed stored check approval", err)
	}
	code(anonym("GET", publicStatusPath), 404)

	code(f.request("PUT", statusSettingsPath, payload(settings)), 200)
	w = f.request("GET", statusSettingsPath+"/preview", "")
	code(w, 200)
	if !strings.Contains(w.Body.String(), "Public component") {
		t.Fatal("preview did not show publication while disabled")
	}
	code(anonym("GET", publicStatusPath), 404)
	settings, err = f.db.PublicStatusSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.Enabled = true
	code(f.request("PUT", statusSettingsPath, payload(settings)), 200)
	w = anonym("GET", publicStatusPath)
	code(w, 200)
	type pageSnapshot struct {
		Items   []map[string]json.RawMessage
		Summary statusSummary
		Overall string
	}
	var page pageSnapshot
	if json.Unmarshal(w.Body.Bytes(), &page) != nil || len(page.Items) != 1 || page.Summary.Total != 1 || page.Overall != storage.StatusUnknown {
		t.Fatalf("unexpected published projection: %s", w.Body.String())
	}
	newCheck, err := storage.NewHealthRepository(f.db).CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{
		InstanceId: instance.Id, Name: "new-unselected-check", Enabled: true, IntervalSeconds: 60, TimeoutSeconds: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if visibility, e := f.db.StatusVisibility(ctx, newCheck.Id); e != nil || visibility.Visibility == "public" {
		t.Fatal("new unselected check received publication approval", e)
	}
	after := anonym("GET", publicStatusPath)
	code(after, 200)
	var unchanged pageSnapshot
	if json.Unmarshal(after.Body.Bytes(), &unchanged) != nil || unchanged.Summary != page.Summary || len(unchanged.Items) != 1 || strings.Contains(after.Body.String(), newCheck.Id) {
		t.Fatal("new unselected check changed the public projection")
	}
	for key := range page.Items[0] {
		switch key {
		case "name", "description", "category", "status", "days", "coveredDays", "checkSuccessRate", "conclusiveRate", "conclusiveResults", "recordedResults", "lastCompletedCheckUtc":
		default:
			t.Fatalf("public response leaked %s", key)
		}
	}
	for _, forbidden := range []string{publicID, internalID, hiddenID, instance.Id, f.environmentID, "private-instance", "private-address.invalid", "Internal only", "private-check-name", "<script>", `"failed":`} {
		if strings.Contains(w.Body.String(), forbidden) {
			t.Fatalf("unexpected public data: %s", forbidden)
		}
	}
	w = f.request("GET", internalStatusPath+"?layout=all&days=30&environmentId="+f.environmentID, "")
	code(w, 200)
	if !strings.Contains(w.Body.String(), internalID) || !strings.Contains(w.Body.String(), hiddenID) {
		t.Fatal("incorrect internal projection")
	}
	code(f.request("GET", internalStatusPath+"?days=3650", ""), 400)
	code(anonym("GET", publicStatusPath+"?range=1h"), 200)
	code(anonym("GET", publicStatusPath+"?range=1h&range=90d"), 400)
	code(anonym("GET", publicStatusPath+"?range=1h&environmentId="+f.environmentID), 400)
	repo := auth.NewRepository(f.db)
	other, err := storage.NewEnvironmentRepository(f.db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "other", Name: "Other scope"})
	if err != nil {
		t.Fatal(err)
	}
	scoped, err := repo.CreateApplicationKey(ctx, auth.CreateApplicationKeyInput{Name: "scoped status reader", Scopes: []auth.Scope{auth.ScopeHealthRead}, EnvironmentIDs: []string{other.Id}})
	if err != nil {
		t.Fatal(err)
	}
	scopedGet := func(target string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("GET", target, nil)
		r.Header.Set("Authorization", "Bearer "+scoped.Secret)
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		return w
	}
	w = scopedGet(internalStatusPath)
	code(w, 200)
	if strings.Contains(w.Body.String(), publicID) || strings.Contains(w.Body.String(), internalID) {
		t.Fatal("scoped identity saw a check in another environment")
	}
	code(scopedGet(internalStatusPath+"?environmentId="+f.environmentID), 403)
	viewer, err := repo.CreateUser(ctx, auth.CreateUserInput{Username: "status-viewer", Password: "fixture-only-password", DisplayName: "Viewer", Email: "status@example.test", Role: auth.RoleViewer})
	if err != nil {
		t.Fatal(err)
	}
	token, err := repo.CreateToken(ctx, auth.CreateTokenInput{UserID: viewer.ID, Name: "status-read", Scopes: []auth.Scope{auth.ScopeHealthRead}})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("PUT", statusSettingsPath+"/checks/"+publicID, strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer "+token.Secret)
	r.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	code(w, 403)
	r = httptest.NewRequest("PUT", statusSettingsPath, strings.NewReader(payload(settings)))
	r.Header.Set("Authorization", "Bearer "+token.Secret)
	r.Header.Set("Content-Type", "application/json")
	w = httptest.NewRecorder()
	f.mux.ServeHTTP(w, r)
	code(w, 403)
	visibility, err := f.db.StatusVisibility(ctx, publicID)
	if err != nil {
		t.Fatal(err)
	}
	visibility.Visibility = "hidden"
	code(f.request("PUT", statusSettingsPath+"/checks/"+publicID, payload(visibility)), 200)
	w = anonym("GET", publicStatusPath)
	code(w, 200)
	if strings.Contains(w.Body.String(), "Public component") {
		t.Fatal("revoked publication persisted")
	}
	var events int
	if err := f.db.QueryRow(ctx, "SELECT COUNT(*) FROM audit_logs WHERE action LIKE 'service_status.%'").Scan(&events); err != nil || events != 7 {
		t.Fatalf("publication audit events: %d, %v", events, err)
	}
	settings, err = f.db.PublicStatusSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	settings.Enabled = false
	code(f.request("PUT", statusSettingsPath, payload(settings)), 200)
	code(anonym("GET", publicStatusPath), 404)
}

func TestServiceStatusOverallUsesEveryVisibleComponent(t *testing.T) {
	row := func(status string, affects bool) storage.InternalStatusItem {
		return storage.InternalStatusItem{StatusItem: storage.StatusItem{Status: status, AffectsOverall: affects}}
	}
	for _, tc := range []struct {
		rows    []storage.InternalStatusItem
		limited bool
		want    string
	}{
		{nil, false, storage.StatusUnknown},
		{[]storage.InternalStatusItem{row(storage.StatusOperational, false)}, false, storage.StatusOperational},
		{[]storage.InternalStatusItem{row(storage.StatusOperational, true), row(storage.StatusUnknown, true)}, false, storage.StatusUnknown},
		{[]storage.InternalStatusItem{row(storage.StatusOperational, true), row(storage.StatusUnavailable, false)}, false, storage.StatusUnavailable},
		{[]storage.InternalStatusItem{row(storage.StatusOperational, true)}, true, storage.StatusUnknown},
		{[]storage.InternalStatusItem{row(storage.StatusUnknown, true), row(storage.StatusDegraded, true)}, false, storage.StatusDegraded},
		{[]storage.InternalStatusItem{row(storage.StatusDegraded, true), row(storage.StatusUnavailable, true)}, false, storage.StatusUnavailable},
	} {
		_, got := evaluateStatus(tc.rows, tc.limited)
		if got != tc.want {
			t.Fatalf("expected %s, got %s", tc.want, got)
		}
	}
}
