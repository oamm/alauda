package storage

import (
	"context"
	"errors"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"strings"
	"testing"
	"time"
)

func TestStatusCompositionSQLite(t *testing.T) {
	d := newTestDatabase(t)
	defer d.Close()
	statusCompositionContract(t, d)
}
func TestStatusCompositionPostgres(t *testing.T) {
	statusCompositionContract(t, postgresContractDB(t, context.Background()))
}
func statusCompositionContract(t *testing.T, d *Database) {
	ctx := t.Context()
	actor := AdminActor{Name: "fixture"}
	check := createTestHealthCheck(t, ctx, d)
	target, err := NewHealthRepository(d).GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewHealthRepository(d).CreateHealthCheck(ctx, &v1.CreateHealthCheckRequest{InstanceId: check.InstanceId, Name: "Internal only", Enabled: true, IntervalSeconds: 30, TimeoutSeconds: 2})
	if err != nil {
		t.Fatal(err)
	}
	s, err := d.PublicStatusSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c := StatusComponent{ID: "component", ServiceID: target.ServiceID, EnvironmentID: target.EnvironmentID, Name: "Approved Redis", CheckIDs: []string{check.Id}, Visibility: "internal"}
	s.Groups = []StatusPresentationGroup{{ID: "group", Name: "Infrastructure", Components: []StatusComponent{c}}}
	s.Environments = []StatusPublishedEnvironment{{ID: target.EnvironmentID}}
	saved, err := d.SetPublicStatusSettings(ctx, actor, s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.SetPublicStatusSettings(ctx, actor, s); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("lost update", err)
	}
	s = saved
	rows, _, err := d.ComposedStatus(ctx, s, StatusFilter{Days: 7}, time.Now())
	if err != nil || len(rows) != 1 || rows[0].Status != StatusUnknown || rows[0].CheckSuccessRate != nil {
		t.Fatal("unknown evidence", rows, err)
	}
	if rows, _, err = d.ComposedStatus(WithEnvironmentAccess(ctx, []string{"forbidden"}), s, StatusFilter{Days: 7}, time.Now()); err != nil || len(rows) != 0 {
		t.Fatal("composition leaked environment", err)
	}
	if rows, _, err = d.ComposedStatus(ctx, s, StatusFilter{Days: 7, Public: true}, time.Now()); err != nil || len(rows) != 0 {
		t.Fatal("internal component public", err)
	}
	s.Groups[0].Components[0].Visibility = "public"
	if _, err = d.SetPublicStatusSettings(ctx, actor, s); !errors.Is(err, ErrAdminPermission) {
		t.Fatal("unapproved check published", err)
	}
	v, _ := d.StatusVisibility(ctx, check.Id)
	v.Visibility = "public"
	v.DisplayName = "Approved check"
	if _, err = d.SetStatusVisibility(ctx, actor, check.Id, v); err != nil {
		t.Fatal(err)
	}
	current, _ := d.PublicStatusSettings(ctx)
	s.Revision = current.Revision
	s, err = d.SetPublicStatusSettings(ctx, actor, s)
	if err != nil {
		t.Fatal(err)
	}
	if rows, _, err = d.ComposedStatus(ctx, s, StatusFilter{Days: 7, Public: true}, time.Now()); err != nil || len(rows) != 1 || rows[0].Name != "Approved Redis" {
		t.Fatal("approved component missing", err)
	}
	internal := false
	s.Groups[0].Components[0].Internal = &internal
	if rows, _, err = d.ComposedStatus(ctx, s, StatusFilter{Range: "1h"}, time.Now()); err != nil || len(rows) != 0 {
		t.Fatal("component excluded internally is still visible", err)
	}
	if rows, _, err = d.ComposedStatus(ctx, s, StatusFilter{Range: "1h", Public: true}, time.Now()); err != nil || len(rows) != 1 {
		t.Fatal("internal visibility unexpectedly scoped the public projection", err)
	}
	s.Groups[0].Components[0].Internal = nil
	// Internal check data cannot be added to an already approved public aggregate.
	s.Groups[0].Components[0].CheckIDs = append(s.Groups[0].Components[0].CheckIDs, second.Id)
	if _, err = d.SetPublicStatusSettings(ctx, actor, s); !errors.Is(err, ErrAdminPermission) {
		t.Fatal("aggregate leaked internal check", err)
	}
	s.Groups[0].Components[0].CheckIDs = []string{check.Id}
	s.Environments = []StatusPublishedEnvironment{}
	if _, err = d.SetPublicStatusSettings(ctx, actor, s); !errors.Is(err, ErrAdminPermission) {
		t.Fatal("unapproved environment", err)
	}
	s.Environments = []StatusPublishedEnvironment{{ID: target.EnvironmentID}}
	v, _ = d.StatusVisibility(ctx, check.Id)
	v.Visibility = "hidden"
	if _, err = d.SetStatusVisibility(ctx, actor, check.Id, v); err != nil {
		t.Fatal(err)
	}
	if rows, _, err = d.ComposedStatus(ctx, s, StatusFilter{Days: 7, Public: true}, time.Now()); err != nil || len(rows) != 0 {
		t.Fatal("revocation ignored", err)
	}
	current, _ = d.PublicStatusSettings(ctx)
	current.Groups = []StatusPresentationGroup{}
	current.Environments = []StatusPublishedEnvironment{}
	if _, err = d.SetPublicStatusSettings(ctx, actor, current); err != nil {
		t.Fatal(err)
	}
	reloaded, _ := d.PublicStatusSettings(ctx)
	if len(reloaded.Groups) != 0 {
		t.Fatal("empty layout fell back")
	}
	var exists bool
	if err = d.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM health_checks WHERE id=?)", check.Id).Scan(&exists); err != nil || !exists {
		t.Fatal("presentation removed monitoring record", err)
	}
}

func TestCompositionApprovalsCommitAtomicallySQLite(t *testing.T) {
	d := newTestDatabase(t)
	defer d.Close()
	compositionApprovalContract(t, d)
}
func TestCompositionApprovalsCommitAtomicallyPostgres(t *testing.T) {
	compositionApprovalContract(t, postgresContractDB(t, context.Background()))
}
func compositionApprovalContract(t *testing.T, d *Database) {
	ctx := t.Context()
	actor := AdminActor{Name: "publisher"}
	check := createTestHealthCheck(t, ctx, d)
	target, err := NewHealthRepository(d).GetHealthCheckTarget(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	s, err := d.PublicStatusSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v, err := d.StatusVisibility(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	s.Enabled = true
	s.Environments = []StatusPublishedEnvironment{{ID: target.EnvironmentID}}
	s.Groups = []StatusPresentationGroup{{ID: "g", Name: "Infrastructure", Components: []StatusComponent{{ID: "c", Name: "Approved component", ServiceID: target.ServiceID, EnvironmentID: target.EnvironmentID, CheckIDs: []string{check.Id}, Visibility: "public"}}}}
	s.CheckApprovals = []StatusCheckApproval{{ID: check.Id, DisplayName: "Approved check", Revision: v.Revision, CheckRevision: v.CheckRevision}}
	staleCheck := s
	staleCheck.CheckApprovals = append([]StatusCheckApproval(nil), s.CheckApprovals...)
	staleCheck.CheckApprovals[0].CheckRevision = "stale revision"
	if _, err = d.SetPublicStatusSettings(ctx, actor, staleCheck); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("stale check revision accepted", err)
	}
	if err = d.ValidateStatusComposition(ctx, s); err != nil {
		t.Fatal(err)
	}
	rows, _, err := d.ComposedStatus(ctx, s, StatusFilter{Public: true, Days: 7}, time.Now())
	if err != nil || len(rows) != 1 || rows[0].Status != StatusUnknown || rows[0].CheckSuccessRate != nil {
		t.Fatal("draft preview did not remain unknown", err)
	}
	for _, day := range rows[0].Days {
		if day.Passed+day.Degraded+day.Failed+day.Unknown != 0 {
			t.Fatal("preview invented health observations")
		}
	}
	current, _ := d.StatusVisibility(ctx, check.Id)
	if current.Visibility != "hidden" {
		t.Fatal("preview published a check")
	}
	stale := s
	stale.Revision--
	if _, err = d.SetPublicStatusSettings(ctx, actor, stale); !errors.Is(err, ErrAdminConflict) {
		t.Fatal("stale save", err)
	}
	current, _ = d.StatusVisibility(ctx, check.Id)
	if current.Visibility != "hidden" {
		t.Fatal("failed save applied approvals")
	}
	result, err := d.SetPublicStatusSettings(ctx, actor, s)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.CheckApprovals) > 0 {
		t.Fatal("transient approval intent persisted")
	}
	current, _ = d.StatusVisibility(ctx, check.Id)
	if current.Visibility != "public" || current.NeedsReview {
		t.Fatal("save did not atomically approve", current)
	}
	var document string
	if err = d.QueryRow(ctx, "SELECT document FROM application_settings WHERE setting_key=?", publicStatusSetting).Scan(&document); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(document, "checkApprovals") {
		t.Fatal("persisted approval request")
	}
	rows, _, err = d.ComposedStatus(ctx, result, StatusFilter{Public: true, Days: 7}, time.Now())
	if err != nil || len(rows) != 1 {
		t.Fatal("saved component missing", err)
	}
	result.Groups[0].Components[0].Visibility = "internal"
	result, err = d.SetPublicStatusSettings(ctx, actor, result)
	if err != nil || !result.Enabled {
		t.Fatal("could not revoke a component without disabling public access", err)
	}
	if rows, _, err = d.ComposedStatus(ctx, result, StatusFilter{Public: true, Days: 7}, time.Now()); err != nil || len(rows) != 0 {
		t.Fatal("internal component remains publicly visible", err)
	}
	result.Groups[0].Components[0].Visibility = "public"
	// A later revocation advances the shared revision and cannot be overwritten by the old draft.
	current.Visibility = "hidden"
	if _, err = d.SetStatusVisibility(ctx, actor, check.Id, current); err != nil {
		t.Fatal(err)
	}
	if _, err = d.SetPublicStatusSettings(ctx, actor, result); err == nil {
		t.Fatal("old composition revived publication")
	}
}

func TestLegacyStatusMigrationPreservesHiddenLabelsSQLite(t *testing.T) {
	d := newTestDatabase(t)
	defer d.Close()
	legacyHiddenLabelContract(t, d)
}
func TestLegacyStatusMigrationPreservesHiddenLabelsPostgres(t *testing.T) {
	legacyHiddenLabelContract(t, postgresContractDB(t, context.Background()))
}
func legacyHiddenLabelContract(t *testing.T, d *Database) {
	ctx := t.Context()
	check := createTestHealthCheck(t, ctx, d)
	v, err := d.StatusVisibility(ctx, check.Id)
	if err != nil {
		t.Fatal(err)
	}
	v.Visibility = "public"
	v.DisplayName = "Approved component"
	v.PublicCategory = "Previously hidden category"
	v.AffectsOverall = false
	if _, err = d.SetStatusVisibility(ctx, AdminActor{Name: "fixture"}, check.Id, v); err != nil {
		t.Fatal(err)
	}
	s := PublicStatusSettings{GroupByCategory: false}
	if err = d.importLegacyStatusComposition(ctx, &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Groups) != 1 || s.Groups[0].Name != "Services" {
		t.Fatal("migration published a previously hidden category")
	}
	if len(s.Groups[0].Components) != 1 || s.Groups[0].Components[0].Name != v.DisplayName {
		t.Fatal("approved presentation lost")
	}
	rows, _, err := d.ComposedStatus(ctx, s, StatusFilter{Public: true, Days: 7}, time.Now())
	if err != nil || len(rows) != 1 || rows[0].AffectsOverall {
		t.Fatal("migration changed the existing overall contribution", err)
	}
}
