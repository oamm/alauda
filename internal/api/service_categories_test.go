package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/storage"
)

func TestServiceCategoryLifecycleAndScopedCatalogue(t *testing.T) {
	f := newPublicFixture(t)
	ctx := context.Background()
	const base = "/api/v1/service-categories"
	check := func(f *publicFixture, method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := f.request(method, path, body)
		if w.Code != status {
			t.Fatalf("%s %s = %d want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w
	}
	categoryBody := `{"name":"Data Plane","description":"Infrastructure nodes","iconKey":"server","colorKey":"cyan"}`
	check(f, http.MethodGet, base+"/category-uncategorized", "", 200)
	check(f, http.MethodPatch, base+"/category-api", categoryBody, 409)
	check(f, http.MethodDelete, base+"/category-security", "", 409)
	check(f, http.MethodPost, base, `{"name":"Privileged","iconKey":"server","colorKey":"cyan","isSystem":true}`, 400)
	check(f, http.MethodPost, base, `{"name":"Invalid look","iconKey":"<svg>","colorKey":"cyan"}`, 400)
	check(f, http.MethodPost, base, `{"name":"Invalid color","iconKey":"server","colorKey":"#ffffff"}`, 400)
	var custom storage.ServiceCategory
	w := check(f, http.MethodPost, base, categoryBody, 201)
	if err := json.Unmarshal(w.Body.Bytes(), &custom); err != nil || custom.Key != "data-plane" || custom.IsSystem {
		t.Fatalf("bad category %s: %v", w.Body, err)
	}
	check(f, http.MethodPost, base, `{"key":"other-key","name":"DATA PLANE","iconKey":"server","colorKey":"cyan"}`, 409)
	edit := fmt.Sprintf(`{"name":"Compute Plane","description":"Infrastructure nodes","iconKey":"terminal","colorKey":"indigo","expectedUpdatedAt":%q}`, custom.UpdatedAt)
	check(f, http.MethodPatch, base+"/"+custom.ID, edit, 200)
	check(f, http.MethodPatch, base+"/"+custom.ID, edit, 409)
	for _, name := range []string{"searchable-1", "searchable-2"} {
		check(f, http.MethodPost, "/api/v1/services", fmt.Sprintf(`{"name":%q,"categoryId":%q,"tags":{"team":"ops"}}`, name, custom.ID), 201)
	}
	check(f, http.MethodPost, "/api/v1/services", `{"name":"unclassified-legacy-request"}`, 201)
	check(f, http.MethodPost, "/api/v1/services", `{"name":"invalid-category","categoryId":"invalid"}`, 400)
	requireRegistration(t, f.request("POST", "/api/v1/services/searchable-1/instances",
		`{"environment":"stg","instance":{"name":"one","address":"localhost"},"endpoints":[]}`))
	prod, err := storage.NewEnvironmentRepository(f.db).Create(ctx, &v1.CreateEnvironmentRequest{Key: "prod", Name: "Production"})
	if err != nil {
		t.Fatal(err)
	}
	requireRegistration(t, f.request("POST", "/api/v1/services/searchable-2/instances",
		`{"environment":"prod","instance":{"name":"two","address":"localhost"},"endpoints":[]}`))
	pageURL := "/api/v1/services?search=Compute%20Plane&tag=ops&categoryIds=" + custom.ID + "&groupBy=category&pageSize=1"
	checkCounts := func(response *httptest.ResponseRecorder, wanted int) {
		t.Helper()
		var page struct {
			TotalSize      int
			CategoryCounts map[string]int
			CategoryGroups []storage.CategoryGroup
			Services       []map[string]any
		}
		if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil || page.TotalSize != wanted || page.CategoryCounts[custom.ID] != wanted ||
			len(page.CategoryGroups) != 1 || page.CategoryGroups[0].Count != wanted || page.CategoryGroups[0].ID != custom.ID ||
			len(page.Services) != 1 || page.Services[0]["categoryId"] != custom.ID {
			t.Fatalf("catalogue counts or projection: %s %v", response.Body, err)
		}
	}
	checkCounts(check(f, http.MethodGet, pageURL, "", 200), 2)
	key, err := auth.NewRepository(f.db).CreateApplicationKey(ctx, auth.CreateApplicationKeyInput{Name: "category-scoped", Scopes: []auth.Scope{
		auth.ScopeRegistryRead, auth.ScopeCategoriesRead, auth.ScopeCategoriesDelete, auth.ScopeBulkAssignCategory, auth.ScopeAssignCategory},
		EnvironmentIDs: []string{f.environmentID}, CreatedBy: "test"})
	if err != nil {
		t.Fatal(err)
	}
	scoped := *f
	scoped.token = key.Secret
	checkCounts(check(&scoped, http.MethodGet, pageURL, "", 200), 1)
	w = check(&scoped, http.MethodGet, base+"/"+custom.ID, "", 200)
	var scopedCategory storage.ServiceCategory
	if err := json.Unmarshal(w.Body.Bytes(), &scopedCategory); err != nil || scopedCategory.ServiceCount != 1 {
		t.Fatalf("scoped count: %s %v", w.Body, err)
	}
	check(&scoped, http.MethodGet, base+"?environment="+prod.Key, "", 403)
	check(&scoped, http.MethodDelete, base+"/"+custom.ID+"?destinationCategoryId=category-api", "", 403)
	check(&scoped, http.MethodPost, "/api/v1/services/searchable-2/category", `{"categoryId":"category-api"}`, 403)
	check(&scoped, http.MethodPost, base+"/assign", `{"categoryId":"category-api","filter":{},"expectedCount":1}`, 403)
	readKey, err := auth.NewRepository(f.db).CreateApplicationKey(ctx, auth.CreateApplicationKeyInput{Name: "category-reader", Scopes: []auth.Scope{auth.ScopeCategoriesRead}, CreatedBy: "test"})
	if err != nil {
		t.Fatal(err)
	}
	readOnly := *f
	readOnly.token = readKey.Secret
	check(&readOnly, http.MethodGet, base, "", 200)
	check(&readOnly, http.MethodPost, base, categoryBody, 403)
	unauthenticated := httptest.NewRecorder()
	f.mux.ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, base, nil))
	if unauthenticated.Code != 401 {
		t.Fatalf("anonymous categories: %d", unauthenticated.Code)
	}
	repo := storage.NewServiceRepository(f.db)
	target, err := repo.GetByName(ctx, "searchable-1")
	if err != nil {
		t.Fatal(err)
	}
	check(f, http.MethodPost, base+"/assign", fmt.Sprintf(`{"categoryId":"category-api","serviceIds":[%q,"absent"]}`, target.Id), 404)
	checkCounts(check(f, http.MethodGet, pageURL, "", 200), 2)
	check(f, http.MethodPost, "/api/v1/services/searchable-1/category", `{"categoryId":"category-api"}`, 200)
	check(f, http.MethodPost, base+"/assign", `{"categoryId":"category-api","filter":{"search":"searchable-2"},"expectedCount":5}`, 409)
	check(f, http.MethodPost, base+"/assign", `{"categoryId":"category-api","filter":{"search":"searchable-2"},"expectedCount":1}`, 200)
	check(f, http.MethodPost, "/api/v1/services/searchable-2/category", fmt.Sprintf(`{"categoryId":%q}`, custom.ID), 200)
	check(f, http.MethodDelete, base+"/"+custom.ID, "", 409)
	check(f, http.MethodDelete, base+"/"+custom.ID+"?destinationCategoryId=category-uncategorized", "", 200)
	result, err := repo.GetByName(ctx, "searchable-2")
	if err != nil || result.CategoryId != storage.UncategorizedID || result.Tags["team"] != "ops" {
		t.Fatalf("deletion lost the service: %v %v", result, err)
	}
	w = check(f, http.MethodGet, "/api/v1/audit-logs", "", 200)
	for _, name := range []string{"CategoryCreated", "CategoryUpdated", "CategoryDeleted", "ServiceCategoryChanged", "ServicesBulkCategorized"} {
		if !strings.Contains(w.Body.String(), name) {
			t.Errorf("missing audit action %s", name)
		}
	}
}
