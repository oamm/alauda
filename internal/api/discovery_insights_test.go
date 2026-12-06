package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/discovery"
	"github.com/company/service-registry/internal/storage"
)

const discoveryPath = "/api/v1/discovery/Authentication.Grpc"
const insightsDetail = "/api/v1/services/Authentication.Grpc?environment=stg"

func mountInsights(f *publicFixture, cfg config.DiscoveryInsightsConfig, tracker *discovery.Tracker) {
	f.mux = http.NewServeMux()
	RegisterRoutesWithDiscovery(f.mux, f.db, &config.Config{
		Auth:              config.AuthConfig{Enabled: true, TokenTTL: time.Hour},
		DiscoveryInsights: cfg,
	}, tracker)
}

func readInsights(t *testing.T, f *publicFixture) discoveryInsightsDTO {
	t.Helper()
	w := f.request("GET", insightsDetail, "")
	var response struct{ DiscoveryInsights discoveryInsightsDTO }
	if w.Code != http.StatusOK {
		t.Fatalf("detail: %d %s", w.Code, w.Body)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	return response.DiscoveryInsights
}

func TestDiscoveryInsightsRecordsOnlySuccessfulConsumerRequests(t *testing.T) {
	f := newPublicFixture(t)
	cfg := config.DefaultDiscoveryInsights()
	cfg.FlushInterval = time.Hour
	tracker := discovery.NewTracker(f.db, cfg.FlushInterval)
	mountInsights(f, cfg, tracker)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	tracker.Start()
	defer tracker.Stop(ctx)

	if w := f.request("GET", discoveryPath+"?environment=stg", ""); w.Code != http.StatusNotFound {
		t.Fatalf("service without instances: %d %s", w.Code, w.Body)
	}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }))
	defer target.Close()
	u, err := url.Parse(target.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	body := func(name string) string {
		return fmt.Sprintf("{\"environment\":\"stg\",\"instance\":{\"name\":%q,\"address\":%q},\"endpoints\":[{\"name\":\"default\",\"kind\":\"http\",\"port\":%d},{\"name\":\"alternate\",\"kind\":\"http\",\"port\":8081}]}", name, u.Hostname(), port)
	}
	for _, name := range []string{"one", "two"} {
		requireRegistration(t, f.request("POST", registerRoute, body(name)))
	}
	state := readInsights(t, f)
	if state.DiscoveryCount != "0" || state.LastDiscoveredAt != nil || state.ActivityStatus == nil || *state.ActivityStatus != discovery.Never {
		t.Fatalf("initial insights %+v", state)
	}
	for _, path := range []string{discoveryPath + "?environment=stg&health=healthy", discoveryPath + "/resolve?environment=stg&endpoint=missing"} {
		if w := f.request("GET", path, ""); w.Code != http.StatusNotFound {
			t.Fatalf("expected no candidate: %d %s", w.Code, w.Body)
		}
	}
	if w := f.request("GET", discoveryPath, ""); w.Code != http.StatusBadRequest {
		t.Fatalf("validation status %d", w.Code)
	}

	start := time.Now().UTC().Add(-time.Millisecond)
	for _, path := range []string{
		discoveryPath + "?environment=stg",
		discoveryPath + "?environment=stg&endpoint=alternate",
		discoveryPath + "/resolve?environment=stg",
	} {
		if w := f.request("GET", path, ""); w.Code != http.StatusOK || bytes.Contains(w.Body.Bytes(), []byte("discoveryInsights")) {
			t.Fatalf("consumer response changed: %d %s", w.Code, w.Body)
		}
	}
	if got := readInsights(t, f); got.DiscoveryCount != "0" {
		t.Fatalf("a discovery request performed a synchronous write: %+v", got)
	}

	// Dashboard data, administrative inspection, metadata writes, and health runs do not count.
	for _, path := range []string{"/api/v1/services", "/api/v1/health/status", "/api/v1/environments/stg/services", insightsDetail, registerRoute + "?environment=stg"} {
		if w := f.request("GET", path, ""); w.Code != http.StatusOK {
			t.Fatalf("read %s: %d %s", path, w.Code, w.Body)
		}
	}
	requireRegistration(t, f.request("POST", registerRoute, body("one")))
	healthPath := registerRoute + "/one/health-checks"
	w := f.request("POST", healthPath+"?environment=stg", "{\"name\":\"alive\",\"endpoint\":\"default\",\"type\":\"http\"}")
	if w.Code != http.StatusCreated {
		t.Fatalf("create health check: %d %s", w.Code, w.Body)
	}
	if w = f.request("POST", healthPath+"/alive/run?environment=stg", ""); w.Code != http.StatusOK {
		t.Fatalf("run health check: %d %s", w.Code, w.Body)
	}
	tracker.Stop(ctx)
	state = readInsights(t, f)
	if state.DiscoveryCount != "3" || state.LastDiscoveredAt == nil || state.LastDiscoveredAt.Before(start) || state.LastDiscoveredAt.After(time.Now()) || state.ActivityStatus == nil || *state.ActivityStatus != discovery.Recent {
		t.Fatalf("persisted insights %+v", state)
	}
	if w = f.request("POST", "/registry.v1.CatalogService/GetService", fmt.Sprintf("{\"id\":%q,\"environmentId\":%q}", f.serviceID, f.environmentID)); w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte("\"discoveryCount\":\"3\"")) {
		t.Fatalf("Connect detail: %d %s", w.Code, w.Body)
	}
	if w = f.request("GET", "/api/v1/services?environment=stg&discoveryActivity=RECENT&sort=discovered-desc&pageSize=1", ""); w.Code != http.StatusOK || !bytes.Contains(w.Body.Bytes(), []byte("\"totalSize\":1")) {
		t.Fatalf("filtered catalog: %d %s", w.Code, w.Body)
	}
	requireRegistration(t, f.request("POST", registerRoute, body("one")))
	update := fmt.Sprintf("{\"id\":%q,\"displayName\":\"Authentication updated\"}", f.serviceID)
	if w = f.request("POST", "/registry.v1.CatalogService/UpdateService", update); w.Code != http.StatusOK {
		t.Fatalf("service update: %d %s", w.Code, w.Body)
	}
	if got := readInsights(t, f); got.DiscoveryCount != "3" || got.LastDiscoveredAt == nil || !got.LastDiscoveredAt.Equal(*state.LastDiscoveredAt) {
		t.Fatalf("catalog writes changed recorded activity: %+v", got)
	}

	cfg.Enabled = false
	mountInsights(f, cfg, nil)
	if w = f.request("GET", discoveryPath+"/resolve?environment=stg", ""); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	if got := readInsights(t, f); got.TrackingEnabled || got.DiscoveryCount != "3" || got.LastDiscoveredAt == nil || !got.LastDiscoveredAt.Equal(*state.LastDiscoveredAt) {
		t.Fatalf("disabled tracking lost or changed history: %+v", got)
	}
}

type unavailableDiscoveryStore struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (s *unavailableDiscoveryStore) ApplyDiscoveryBatch(ctx context.Context, _ discovery.Batch) error {
	s.once.Do(func() { close(s.entered) })
	select {
	case <-s.release:
		return errors.New("discovery storage unavailable")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestDiscoveryRemainsAvailableWhileInsightsPersistenceIsBlocked(t *testing.T) {
	f := newPublicFixture(t)
	cfg := config.DefaultDiscoveryInsights()
	cfg.FlushInterval = 10 * time.Millisecond
	store := &unavailableDiscoveryStore{entered: make(chan struct{}), release: make(chan struct{})}
	tracker := discovery.NewTracker(store, cfg.FlushInterval)
	tracker.Start()
	t.Cleanup(func() {
		close(store.release)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		tracker.Stop(ctx)
	})
	mountInsights(f, cfg, tracker)
	requireRegistration(t, f.request("POST", registerRoute, `{"environment":"stg","instance":{"name":"live","address":"example.test"},"endpoints":[{"name":"main","kind":"http","port":8080}]}`))
	if w := f.request("GET", discoveryPath+"?environment=stg", ""); w.Code != http.StatusOK {
		t.Fatal(w.Body.String())
	}
	select {
	case <-store.entered:
	case <-time.After(4 * time.Second):
		t.Fatal("collector never reached storage")
	}
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- f.request("GET", discoveryPath+"/resolve?environment=stg", "") }()
	select {
	case w := <-result:
		if w.Code != 200 {
			t.Fatalf("discovery failed: %d %s", w.Code, w.Body)
		}
	case <-time.After(time.Second):
		t.Fatal("discovery waited for the persistence operation")
	}
	got, err := storage.NewServiceRepository(f.db).DiscoveryActivity(context.Background(), f.serviceID, f.environmentID)
	if err != nil || got.Count != 0 {
		t.Fatalf("unexpected persisted activity %+v: %v", got, err)
	}
}
