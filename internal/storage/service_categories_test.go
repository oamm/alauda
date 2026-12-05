package storage

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

func TestServiceCategoryMigrationPreservesRegistry(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase(ctx, filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	runCategoryUpgradeContract(t, ctx, db)
}

func runCategoryUpgradeContract(t *testing.T, ctx context.Context, db *Database) {
	t.Helper()
	if err := runMigrationsBefore(ctx, db, categoryMigration); err != nil {
		t.Fatal(err)
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	seed := []struct{ id, name, meta, key string }{
		{"legacy-db", "Postgres", "{}", "database"},
		{"legacy-cache", "Redis", "{}", "cache"},
		{"legacy-api", "DatabaseManagement.Api", "{}", "api"},
		{"legacy-rpc", "FileKeeper.Grpc", "{}", "rpc"},
		{"legacy-external", "ExternalServices.Conducef.Reune", "{}", "external"},
		{"legacy-ambiguous", "RedisManagement", "{}", "uncategorized"},
		{"legacy-explicit", "Keycloak", "{\"categoryKey\":\"infrastructure\"}", "infrastructure"},
	}
	for _, item := range seed {
		exec(`INSERT INTO services(id,name,display_name,description,tags,metadata,created_at,updated_at) VALUES(?,?,?,'retained','{"team":"ops"}',?,?,?)`,
			item.id, item.name, item.name, item.meta, now, now)
	}
	env, err := NewEnvironmentRepository(db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "legacy", Name: "Legacy"})
	if err != nil {
		t.Fatal(err)
	}
	exec("INSERT INTO service_deployments(id,service_id,environment_id,created_at,updated_at) VALUES('legacy-deployment','legacy-db',?,?,?)", env.Id, now, now)
	exec("INSERT INTO service_instances(id,deployment_id,name,address,created_at,updated_at) VALUES('legacy-instance','legacy-deployment','primary','db.local',?,?)", now, now)
	for i := 0; i < 2; i++ {
		if err := RunMigrations(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	repo := NewServiceRepository(db)
	for _, item := range seed {
		svc, err := repo.Get(ctx, item.id)
		if err != nil || svc.GetCategory().GetKey() != item.key || svc.GetTags()["team"] != "ops" || svc.GetDescription() != "retained" {
			t.Fatalf("%s after migration: %v %v", item.name, svc, err)
		}
	}
	var child string
	if err := db.QueryRow(ctx, "SELECT deployment_id FROM service_instances WHERE id='legacy-instance'").Scan(&child); err != nil || child != "legacy-deployment" {
		t.Fatalf("legacy relation %q %v", child, err)
	}
	for _, statement := range []string{
		"UPDATE services SET category_id=NULL WHERE id='legacy-db'",
		"UPDATE services SET category_id='absent' WHERE id='legacy-db'",
		"UPDATE service_categories SET name='Changed' WHERE id='category-api'",
		"DELETE FROM service_categories WHERE id='category-security'",
	} {
		if _, err := db.Exec(ctx, statement); err == nil {
			t.Fatalf("required constraint unexpectedly allowed %s", statement)
		}
	}
	list, _, err := repo.Categories(ctx, CategoryQuery{}, "")
	if err != nil || len(list) != 12 {
		t.Fatalf("built-ins=%d %v", len(list), err)
	}
	group, err := repo.CatalogCategoryGroups(ctx, ServiceCatalogQuery{Search: "Databases", GroupByCategory: true})
	if err != nil || len(group) != 1 || group[0].Key != "database" || group[0].Count != 1 {
		t.Fatalf("category groups: %v %v", group, err)
	}
}

func TestCategoryClassificationAndConcurrentDeletion(t *testing.T) {
	ctx := context.Background()
	db, err := NewDatabase(ctx, filepath.Join(t.TempDir(), "categories.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := RunMigrations(ctx, db); err != nil {
		t.Fatal(err)
	}
	runCategoryMutationContract(t, ctx, db)
}

func runCategoryMutationContract(t *testing.T, ctx context.Context, db *Database) {
	t.Helper()
	repo := NewServiceRepository(db)
	svc, err := repo.Create(ctx, &v1.CreateServiceRequest{Name: "Classifier.Worker", DisplayName: "Classifier Worker"})
	if err != nil || svc.CategoryId != UncategorizedID {
		t.Fatalf("optional category default: %v %v", svc, err)
	}
	report, err := repo.ClassifyUncategorized(ctx, false)
	if err != nil || report.Classified < 1 {
		t.Fatalf("dry run: %+v %v", report, err)
	}
	svc, err = repo.Get(ctx, svc.Id)
	if err != nil || svc.CategoryId != UncategorizedID {
		t.Fatalf("dry run wrote category: %v %v", svc, err)
	}
	if report, err = repo.ClassifyUncategorized(ctx, true); err != nil || report.Classified < 1 {
		t.Fatalf("apply: %+v %v", report, err)
	}
	if report, err = repo.ClassifyUncategorized(ctx, true); err != nil || report.Classified != 0 {
		t.Fatalf("repeat: %+v %v", report, err)
	}
	svc, err = repo.Get(ctx, svc.Id)
	if err != nil || svc.Category.GetKey() != "worker" {
		t.Fatalf("classified: %v %v", svc, err)
	}
	svc, err = repo.Update(ctx, &v1.UpdateServiceRequest{Id: svc.Id, DisplayName: "Changed without category", Description: "still categorized"})
	if err != nil || svc.GetCategory().GetKey() != "worker" {
		t.Fatalf("legacy update lost category: %v %v", svc, err)
	}

	draft := CategoryInput{Name: "Temporary category", IconKey: "globe", ColorKey: "violet"}
	item, err := repo.SaveCategory(ctx, "", draft)
	if err != nil {
		t.Fatal(err)
	}
	draft.Name = "TEMPORARY CATEGORY"
	draft.Key = "different-stable-key"
	if _, err := repo.SaveCategory(ctx, "", draft); err == nil {
		t.Fatal("case-insensitive duplicate allowed")
	}
	var wg sync.WaitGroup
	wg.Add(2)
	results := make(chan error, 2)
	go func() {
		defer wg.Done()
		_, err := repo.AssignCategory(ctx, item.ID, BulkCategoryAssignment{IDs: []string{svc.Id}})
		results <- err
	}()
	go func() {
		defer wg.Done()
		_, err := repo.DeleteCategory(ctx, item.ID, UncategorizedID, "")
		results <- err
	}()
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil && !errors.Is(err, ErrInvalidCategory) {
			t.Fatal(err)
		}
	}
	after, err := repo.Get(ctx, svc.Id)
	if err != nil || after.CategoryId == item.ID {
		t.Fatalf("orphaned service: %v %v", after, err)
	}
}

func TestServiceCategoryNameRules(t *testing.T) {
	for name, want := range map[string]string{
		"Postgres": "database", "POSTGRESQL": "database", "Redis": "cache", "FinanceTracker.Api": "api", "IdentityIntegration.Api": "api",
		"FinancialReferences.Api": "api", "RedecoManagement.Api": "api", "DatabaseManagement.Api": "api", "FileKeeper.Grpc": "rpc",
		"LlmCompiler.Grpc": "rpc", "Management.Grpc": "rpc", "OrganizationManagement.Grpc": "rpc", "PropertyManager.Grpc": "rpc", "Workflow.Grpc": "rpc",
		"ExternalServices.Conducef.Reune": "external", "ExternalServices.Partner.Api": "external", "Jobs.Scheduler": "worker",
		"myredis": "uncategorized", "IdentityIntegration": "uncategorized", "Company.Kafka.Tool": "uncategorized", ".Api": "uncategorized",
	} {
		if got := ClassifyService(name, ""); got != want {
			t.Errorf("%q: got %q want %q", name, got, want)
		}
	}
	if got := ClassifyService("Postgres", "rpc"); got != "rpc" {
		t.Fatal(got)
	}
}
