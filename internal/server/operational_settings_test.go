package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"testing"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/storage"
)

func TestCoreOperationalSettingsHTTP(t *testing.T) {
	s := newTestServer(t)
	t.Cleanup(func() { s.db.Close() })
	configureHTTPTransportFixture(t, s, servertls.Disabled)
	s.cfg.Server.LogLevel = "warn"
	s.cfg.Health.WorkerCount = 2
	s.cfg.EnforcedOperational = map[string]bool{config.ReadTimeoutProperty: true}
	var level slog.LevelVar
	s.SetLogLevel(&level)
	_, err := auth.NewRepository(s.db).CreateUser(t.Context(), auth.CreateUserInput{
		Username: "configuration-viewer", Email: "configuration-viewer@example.test", Password: "fixture-viewer-password", Role: auth.RoleViewer,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(t.Context(), "INSERT INTO application_settings(setting_key,document,revision) VALUES(?,?,?)", "core_operational_settings", `{"server.logLevel":"error","server.readTimeout":"90"}`, 7); err != nil {
		t.Fatal(err)
	}
	origin := startTransportFixture(t, s, "http")
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 3 * time.Second}
	settings := origin + "/api/v1/settings/operational"
	change := `{"revision":0,"overrides":{"server.logLevel":"error","health.workerCount":"3"}}`
	transportRequest(t, client, "PUT", settings, change, nil, 401).Body.Close()
	transportRequest(t, client, "POST", origin+"/api/v1/auth/login", `{"username":"configuration-viewer","password":"fixture-viewer-password"}`, nil, 200).Body.Close()
	transportRequest(t, client, "PUT", settings, change, nil, 403).Body.Close()
	transportRequest(t, client, "POST", origin+"/api/v1/auth/login", `{"username":"transport-admin","password":"fixture-only-password"}`, nil, 200).Body.Close()
	transportRequest(t, client, "PUT", settings, change, map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://other.example.test"}, 403).Body.Close()
	transportRequest(t, client, "PUT", settings, change, nil, 405).Body.Close()
	res := transportRequest(t, client, "GET", settings, "", nil, 200)
	defer res.Body.Close()
	var view storage.OperationalView
	if err := json.NewDecoder(res.Body).Decode(&view); err != nil {
		t.Fatal(err)
	}
	if res.Header.Get("Cache-Control") != "no-store" || view.Revision != 7 || view.CanEdit || level.Level() != slog.LevelError {
		t.Fatal("diagnostics or deployed log level changed after rejected write")
	}
	for _, item := range view.Items {
		if item.Key == config.ReadTimeoutProperty && (item.Source != "Deployment enforcement" || item.Override == nil || *item.Override != "90") {
			t.Fatal("enforcement lost the saved override")
		}
	}
}
