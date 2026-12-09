package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/google/uuid"
)

func TestServiceStatusSQLite(t *testing.T) {
	db, err := NewDatabase(t.Context(), filepath.Join(t.TempDir(), "status-upgrade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	testServiceStatus(t, db)
}

func TestServiceStatusPostgres(t *testing.T) {
	testServiceStatus(t, openPostgresContractDB(t, context.Background()))
}

func TestStatusRangeUpgradePreservesExplicitPreference(t *testing.T) {
	ctx := t.Context()
	db, err := NewDatabase(ctx, filepath.Join(t.TempDir(), "range-upgrade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := runMigrationsBefore(ctx, db, "047_status_history_default.sql"); err != nil {
		t.Fatal(err)
	}
	saved := `{"enabled":true,"title":"Existing status","description":"Published description","days":7,"groups":[],"publishedEnvironments":[]}`
	if _, err := db.Exec(ctx, "UPDATE application_settings SET document=?,revision=2 WHERE setting_key=?", saved, publicStatusSetting); err != nil {
		t.Fatal(err)
	}
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	settings, err := db.PublicStatusSettings(ctx)
	if err != nil || !settings.Enabled || settings.Title != "Existing status" || settings.Description != "Published description" ||
		StatusHistoryRange(settings.Range, settings.Days) != "7d" || settings.Groups == nil || settings.DefaultToMonitored || settings.Revision != 2 {
		t.Fatalf("upgrade changed saved configuration: %+v %v", settings, err)
	}
}

func testServiceStatus(t *testing.T, db *Database) {
	t.Helper()
	ctx := t.Context()
	if err := runMigrationsBefore(ctx, db, "036_service_status.sql"); err != nil {
		t.Fatal(err)
	}
	check := seedLegacyHealthCheck(t, ctx, db)
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	target, err := NewHealthRepository(db).GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	settings, err := db.PublicStatusSettings(ctx)
	if err != nil || settings.Enabled || settings.Range != "24h" {
		t.Fatalf("default public settings: %+v, %v", settings, err)
	}
	visibility, err := db.StatusVisibility(ctx, check.Id)
	if err != nil || visibility.Visibility != "hidden" || !visibility.AffectsOverall {
		t.Fatalf("default visibility: %+v, %v", visibility, err)
	}

	now := time.Date(2026, 6, 4, 16, 0, 0, 0, time.UTC)
	snapshot := func(ctx context.Context, public bool) []InternalStatusItem {
		t.Helper()
		rows, limited, err := db.ServiceStatus(ctx, StatusFilter{Public: public, GroupPublic: public, Days: 7}, now)
		if err != nil || limited {
			t.Fatalf("read snapshot: %v", err)
		}
		return rows
	}
	insert := func(at time.Time, metadata, errorType string) {
		t.Helper()
		if _, err := db.Exec(ctx, `INSERT INTO health_results (id,health_check_id,instance_id,timestamp,success,metadata,error_type)
			VALUES(?,?,?,?,?,?,?)`, uuid.NewString(), check.Id, check.InstanceId, at.Format(time.RFC3339Nano), true, metadata, errorType); err != nil {
			t.Fatal(err)
		}
	}
	if len(snapshot(ctx, false)) != 0 || len(snapshot(ctx, true)) != 0 {
		t.Fatal("hidden check exposed")
	}
	visibility.Visibility = "public"
	if _, err := db.SetStatusVisibility(ctx, AdminActor{Name: "test"}, check.Id, visibility); err != ErrAdminInvalid {
		t.Fatalf("missing explicit public name: %v", err)
	}
	visibility.Visibility, visibility.DisplayName = "internal", "Internal check"
	visibility, err = db.SetStatusVisibility(ctx, AdminActor{Name: "test"}, check.Id, visibility)
	if err != nil {
		t.Fatal(err)
	}

	before := now.AddDate(0, 0, -3)
	published := now.AddDate(0, 0, -2)
	insert(before, `{"operationalHealth":"Unhealthy","checkOutcome":"Failed"}`, "")
	insert(before.Add(time.Hour), `{"status":"Healthy"}`, "")
	insert(now.AddDate(0, 0, -1), `{"operationalHealth":"Healthy","checkOutcome":"Passed"}`, "")
	insert(now.Add(-time.Second), `{"operationalHealth":"Unhealthy","checkOutcome":"Blocked"}`, "policy_denied")
	if rows := snapshot(ctx, false); len(rows) != 1 || rows[0].Status != StatusUnknown || rows[0].CoveredDays != 2 ||
		rows[0].CheckSuccessRate == nil || *rows[0].CheckSuccessRate != 50 || rows[0].Days[0].Status != StatusNoData {
		t.Fatalf("incorrect internal evidence: %+v", rows)
	}
	if rows := snapshot(WithEnvironmentAccess(ctx, []string{"out-of-scope"}), false); len(rows) != 0 {
		t.Fatal("cross-environment disclosure")
	}
	if rows := snapshot(ctx, true); len(rows) != 0 {
		t.Fatal("internal check disclosed publicly")
	}

	visibility.Visibility, visibility.DisplayName, visibility.PublicCategory = "public", "Public component", "Platform"
	visibility, err = db.SetStatusVisibility(ctx, AdminActor{Name: "test"}, check.Id, visibility)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "UPDATE health_checks SET status_published_at=? WHERE id=?", published.Format(time.RFC3339Nano), check.Id); err != nil {
		t.Fatal(err)
	}
	if rows := snapshot(ctx, true); len(rows) != 1 || rows[0].Name != "Public component" || rows[0].Category != "Platform" ||
		rows[0].CheckSuccessRate == nil || *rows[0].CheckSuccessRate != 100 ||
		rows[0].CoveredDays != 1 || rows[0].Days[len(rows[0].Days)-1].Unknown != 1 {
		t.Fatalf("incorrect public evidence: %+v", rows)
	}

	if err := db.InitializeRetention(ctx, 24); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, "UPDATE retention_policies SET cleanup_enabled=TRUE,hours=12 WHERE dataset='health-executions'"); err != nil {
		t.Fatal(err)
	}
	if rows := snapshot(ctx, true); rows[0].CheckSuccessRate != nil || rows[0].CoveredDays != 0 {
		t.Fatal("data outside retention window counted")
	}

	insert(now.Add(-500*time.Millisecond), `{"operationalHealth":"Healthy","checkOutcome":"Passed"}`, "")
	if rows := snapshot(ctx, true); rows[0].Status != StatusOperational {
		t.Fatal("fresh operational sample ignored")
	}
	now = now.Add(2 * time.Hour)
	if rows := snapshot(ctx, true); rows[0].Status != StatusUnknown {
		t.Fatal("stale result counted as current")
	}
	if _, err = db.Exec(ctx, "UPDATE health_checks SET updated_at=? WHERE id=?", now.Format(time.RFC3339Nano), check.Id); err != nil {
		t.Fatal(err)
	}
	if rows := snapshot(ctx, true); len(rows) != 0 {
		t.Fatal("unapproved configuration visible")
	}
	if rows := snapshot(ctx, false); len(rows) != 1 {
		t.Fatal("internal review visibility lost")
	}
	got, err := db.StatusVisibility(ctx, check.Id)
	if err != nil || !got.NeedsReview {
		t.Fatal("revision change did not require review", err)
	}
	if _, err = db.SetStatusVisibility(ctx, AdminActor{Name: "test"}, check.Id, visibility); err != ErrAdminConflict {
		t.Fatalf("stale authorization precondition: %v", err)
	}
	if target.EnvironmentID == "" {
		t.Fatal("fixture has no controlled environment")
	}
}

func TestStatusVisibilityRestoreStartsHidden(t *testing.T) {
	db := newTestDatabase(t)
	defer db.Close()
	ctx := t.Context()
	check := createTestHealthCheck(t, ctx, db)
	v, err := db.StatusVisibility(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	v.Visibility, v.DisplayName = "public", "Previous component"
	if _, err = db.SetStatusVisibility(ctx, AdminActor{Name: "test"}, check.Id, v); err != nil {
		t.Fatal(err)
	}
	repo := NewHealthRepository(db)
	if err = repo.DeleteHealthCheck(ctx, check.Id); err != nil {
		t.Fatal(err)
	}
	next, err := repo.CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{InstanceId: check.InstanceId, EndpointId: check.EndpointId,
		Name: check.Name, Type: check.Type, Enabled: true, IntervalSeconds: check.IntervalSeconds, TimeoutSeconds: check.TimeoutSeconds})
	if err != nil {
		t.Fatal(err)
	}
	if visibility, err := db.StatusVisibility(ctx, next.Id); err != nil || visibility.Visibility != "hidden" {
		t.Fatalf("restored check inherited publication: %+v, %v", visibility, err)
	}
}
