package storage

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/company/service-registry/internal/config"
)

func TestOperationalSettingsStorage(t *testing.T) {
	for _, provider := range []string{"sqlite", "postgres"} {
		t.Run(provider, func(t *testing.T) {
			ctx := t.Context()
			var db *Database
			if provider == "sqlite" {
				db = newTestDatabase(t)
				t.Cleanup(func() { db.Close() })
			} else {
				db = postgresContractDB(t, ctx)
			}
			cfg := &config.Config{Server: config.ServerConfig{LogLevel: "warn"}, Health: config.HealthConfig{WorkerCount: 4, CheckInterval: 10 * time.Second, PerDestination: 2},
				OperationalOrigins:  map[string]string{config.LogLevelProperty: "Environment variable"},
				EnforcedOperational: map[string]bool{config.PerDestinationProperty: true}}
			open := func() *OperationalSettings {
				t.Helper()
				s, err := OpenOperationalSettings(ctx, db, cfg)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			a, b := open(), open()
			var level slog.Level
			var interval time.Duration
			var limit int
			a.SetLiveConsumer(func(l slog.Level, d time.Duration, n int) { level, interval, limit = l, d, n })
			if level != slog.LevelWarn || interval != 10*time.Second || limit != 2 {
				t.Fatal("bootstrap was not applied")
			}
			actor := AdminActor{Name: "fixture"}
			request := OperationalChange{Overrides: map[string]string{config.PerDestinationProperty: "4"}}
			if _, err := a.Save(ctx, actor, request); !errors.Is(err, ErrAdminProtected) {
				t.Fatal("allowed protected override", err)
			}
			request.Overrides = map[string]string{config.CheckIntervalProperty: "0"}
			if _, err := a.Save(ctx, actor, request); !errors.Is(err, ErrAdminInvalid) {
				t.Fatal("accepted unbounded cadence", err)
			}
			request.Overrides = map[string]string{"storage.connectionString": "fixture-value-that-must-not-be-stored"}
			if _, err := a.Save(ctx, actor, request); !errors.Is(err, ErrAdminInvalid) {
				t.Fatal("accepted sensitive property", err)
			}
			request.Overrides = map[string]string{config.LogLevelProperty: "error", config.CheckIntervalProperty: "3", config.WorkerCountProperty: "6"}
			saved, err := a.Save(ctx, actor, request)
			if err != nil || saved.Revision != 1 || level != slog.LevelError || interval != 3*time.Second || limit != 2 {
				t.Fatal("live settings did not apply after the save", err)
			}
			if _, err := b.Save(ctx, actor, request); !errors.Is(err, ErrAdminConflict) {
				t.Fatal("accepted stale update", err)
			}
			property := findOperational(t, saved, config.WorkerCountProperty)
			if property.Effective != "4" || property.Pending == nil || *property.Pending != "6" {
				t.Fatalf("worker pool did not remain pending: %+v", property)
			}
			cfg.Server.LogLevel = "debug"
			cfg.Health.WorkerCount = 8
			reopened := open()
			if reopened.WorkerCount() != 6 || findOperational(t, reopened.View(), config.LogLevelProperty).Effective != "error" {
				t.Fatal("new bootstrap values overwrote persisted settings")
			}
			cfg.EnforcedOperational = map[string]bool{config.LogLevelProperty: true}
			pinned := open()
			if field := findOperational(t, pinned.View(), config.LogLevelProperty); !field.Protected || field.Effective != "debug" {
				t.Fatal("deployment enforcement did not take precedence")
			}
			cfg.EnforcedOperational = nil
			reopened = open()
			reset, err := reopened.Save(ctx, actor, OperationalChange{Revision: 1, Overrides: map[string]string{}})
			if err != nil || findOperational(t, reset, config.LogLevelProperty).Effective != "debug" {
				t.Fatal("reset did not return to bootstrap", err)
			}
			if field := findOperational(t, reset, config.WorkerCountProperty); field.Effective != "6" || field.Pending == nil || *field.Pending != "8" {
				t.Fatal("reset incorrectly resized the running pool")
			}
			var audit string
			if err := db.QueryRow(ctx, "SELECT changes FROM audit_logs WHERE action='settings.operational.update' ORDER BY timestamp LIMIT 1").Scan(&audit); err != nil ||
				!strings.Contains(audit, config.LogLevelProperty) || strings.Contains(audit, "\"error\"") {
				t.Fatalf("audit did not limit its record to property names: %v", err)
			}
			first, second := open(), open()
			start := make(chan struct{})
			errs := make(chan error, 2)
			for _, controller := range []*OperationalSettings{first, second} {
				go func() {
					<-start
					_, err := controller.Save(ctx, actor, OperationalChange{Revision: reset.Revision, Overrides: map[string]string{config.LogLevelProperty: "info"}})
					errs <- err
				}()
			}
			close(start)
			conflicts := 0
			for range 2 {
				err := <-errs
				if errors.Is(err, ErrAdminConflict) {
					conflicts++
				} else if err != nil {
					t.Fatal(err)
				}
			}
			if conflicts != 1 {
				t.Fatalf("wanted exactly one concurrent update conflict, got %d", conflicts)
			}
		})
	}
}

func findOperational(t *testing.T, view OperationalView, key string) OperationalValue {
	t.Helper()
	for _, row := range view.Items {
		if row.Key == key {
			return row
		}
	}
	t.Fatalf("missing setting %s", key)
	return OperationalValue{}
}
