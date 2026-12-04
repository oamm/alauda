package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/discovery"
	"github.com/company/service-registry/internal/storage"
)

func TestConsumerHeadersPreserveDiscoveryAndAccountByIdentity(t *testing.T) {
	f := newPublicFixture(t)
	cfg := config.DefaultDiscoveryInsights()
	cfg.FlushInterval = time.Hour
	tracker := discovery.NewTracker(f.db, cfg.FlushInterval, cfg.ConsumerTracking)
	mountInsights(f, cfg, tracker)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	tracker.Start()
	defer tracker.Stop(ctx)
	for _, body := range []string{
		`{"environment":"stg","instance":{"name":"one","address":"one.example.test"},"endpoints":[{"name":"default","kind":"http","port":8080}]}`,
		`{"environment":"stg","instance":{"name":"two","address":"two.example.test"},"endpoints":[{"name":"default","kind":"http","port":8080}]}`,
	} {
		requireRegistration(t, f.request("POST", registerRoute, body))
	}

	get := func(path, token string, names []string, namespace *string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		for _, name := range names {
			r.Header.Add(discovery.ConsumerHeader, name)
		}
		if namespace != nil {
			r.Header.Set(discovery.ConsumerNamespaceHeader, *namespace)
		}
		w := httptest.NewRecorder()
		f.mux.ServeHTTP(w, r)
		return w
	}
	stage, prod, invalid := "stg", "prod", "invalid/namespace"
	valid := get(discoveryPath+"?environment=stg", f.token, []string{" billing "}, &stage)
	if valid.Code != 200 {
		t.Fatalf("discovery: %d %s", valid.Code, valid.Body)
	}
	for _, attempt := range []struct {
		names []string
		space *string
	}{
		{nil, nil}, {nil, &prod}, {[]string{"dup", "dup"}, &stage},
		{[]string{"name,other"}, nil}, {[]string{"name"}, &invalid}, {[]string{"name"}, nil},
		{[]string{"billing"}, &prod}, {[]string{"Billing"}, &stage},
	} {
		w := get(discoveryPath+"?environment=stg", f.token, attempt.names, attempt.space)
		if w.Code != 200 || w.Body.String() != valid.Body.String() {
			t.Fatalf("consumer metadata changed discovery: %d %s", w.Code, w.Body)
		}
	}
	if w := get(discoveryPath+"/resolve?environment=stg&endpoint=missing", f.token, []string{"billing"}, &stage); w.Code != 404 {
		t.Fatalf("failed resolution=%d %s", w.Code, w.Body)
	}
	if w := get(discoveryPath+"?environment=stg", "", []string{"billing"}, &stage); w.Code != 401 {
		t.Fatalf("headers granted access: %d %s", w.Code, w.Body)
	}
	tracker.Stop(ctx)
	got := readInsights(t, f)
	if got.DiscoveryCount != "9" || got.ConsumerInsights == nil || got.ConsumerInsights.IdentifiedDiscoveryCount != "4" ||
		got.ConsumerInsights.UnidentifiedDiscoveryCount != "5" || got.ConsumerInsights.KnownConsumerCount != 4 {
		t.Fatalf("consumer accounting = %+v / %+v", got, got.ConsumerInsights)
	}
	w := f.request("GET", "/api/v1/services/Authentication.Grpc/consumers?environment=stg&search=prod&sort=name&pageSize=1", "")
	var result struct {
		Items      []struct{ ConsumerName, ConsumerNamespace, ConsumerType, IdentityTrust, DiscoveryCount string }
		Pagination struct{ Total int }
	}
	if w.Code != 200 {
		t.Fatalf("consumers=%d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Pagination.Total != 1 || len(result.Items) != 1 || result.Items[0].ConsumerNamespace != "prod" ||
		result.Items[0].IdentityTrust != "SELF_REPORTED" || result.Items[0].ConsumerType != "EXTERNAL" {
		t.Fatalf("consumer page=%+v", result)
	}

	disabled := cfg
	disabled.ConsumerTracking.Enabled = false
	another := discovery.NewTracker(f.db, time.Hour, disabled.ConsumerTracking)
	mountInsights(f, disabled, another)
	another.Start()
	if w := get(discoveryPath+"/resolve?environment=stg", f.token, []string{"ignored"}, nil); w.Code != 200 {
		t.Fatalf("disabled discovery=%d %s", w.Code, w.Body)
	}
	another.Stop(ctx)
	got = readInsights(t, f)
	if got.ConsumerInsights.TrackingEnabled || got.DiscoveryCount != "10" || got.ConsumerInsights.HistoricalUnclassifiedDiscoveryCount != "1" ||
		got.ConsumerInsights.KnownConsumerCount != 4 {
		t.Fatalf("disabled accounting %+v / %+v", got, got.ConsumerInsights)
	}
}

func TestConsumerRelationshipRoutesEnforceEnvironmentAndReadScope(t *testing.T) {
	f := newPublicFixture(t)
	ctx := context.Background()
	other, err := storage.NewEnvironmentRepository(f.db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "private", Name: "Private"})
	if err != nil {
		t.Fatal(err)
	}
	svc, err := storage.NewServiceRepository(f.db).Create(ctx, &v1.CreateServiceRequest{Name: "private-service", DisplayName: "Private"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = storage.NewDeploymentRepository(f.db).Create(ctx, &v1.CreateDeploymentRequest{ServiceId: svc.Id, EnvironmentId: other.Id}); err != nil {
		t.Fatal(err)
	}
	token, err := auth.NewRepository(f.db).CreateApplicationKey(ctx, auth.CreateApplicationKeyInput{
		Name: "stage-only", Scopes: []auth.Scope{auth.ScopeRegistryRead}, EnvironmentIDs: []string{f.environmentID}, CreatedBy: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	f.token = token.Secret
	for _, direction := range []string{"consumers", "dependencies"} {
		path := "/api/v1/services/private-service/" + direction
		if w := f.request("GET", path, ""); w.Code != 404 {
			t.Fatalf("scope without environment %d %s", w.Code, w.Body)
		}
		if w := f.request("GET", path+"?environment=private", ""); w.Code != 403 {
			t.Fatalf("scope with environment %d %s", w.Code, w.Body)
		}
	}
}
