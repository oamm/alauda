package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/storage"
)

var errCategoryAssignmentPermission = errors.New("category assignment requires services.assign-category")

func categoryContext(ctx context.Context) context.Context {
	if p, ok := auth.PrincipalFromContext(ctx); ok {
		id := p.UserID
		if id == "" {
			id = p.ApplicationKeyID
		}
		return storage.WithCategoryActor(ctx, storage.CategoryActor{ID: id, Name: p.Username})
	}
	return ctx
}

func authorizeCategoryChoice(ctx context.Context, categoryID *string) error {
	if categoryID == nil {
		return nil
	}
	if p, ok := auth.PrincipalFromContext(ctx); ok {
		if !auth.HasScope(p.Scopes, auth.ScopeAssignCategory) {
			return errCategoryAssignmentPermission
		}
		if len(p.EnvironmentIDs) > 0 {
			return storage.ErrCategoryScope
		}
	}
	return nil
}

func categoryConnectError(err error) error {
	switch {
	case errors.Is(err, storage.ErrInvalidCategory):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, storage.ErrCategoryScope), errors.Is(err, errCategoryAssignmentPermission):
		return connect.NewError(connect.CodePermissionDenied, err)
	case errors.Is(err, sql.ErrNoRows):
		return connect.NewError(connect.CodeNotFound, err)
	default:
		return safeConnectError(codeForStorageError(err), err)
	}
}

func categoryError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, storage.ErrCategoryScope), errors.Is(err, errCategoryAssignmentPermission):
		publicError(w, 403, "permission_denied", err.Error(), nil)
	case errors.Is(err, storage.ErrInvalidCategory), errors.Is(err, storage.ErrCategoryBulkLimit):
		publicError(w, 400, "validation_failed", err.Error(), nil)
	case errors.Is(err, storage.ErrProtectedCategory):
		publicError(w, 409, "protected_category", err.Error(), nil)
	case errors.Is(err, storage.ErrCategoryChanged):
		publicError(w, 409, "concurrent_modification", err.Error(), nil)
	case errors.Is(err, storage.ErrCategoryDestination):
		publicError(w, 409, "category_destination_required", err.Error(), nil)
	case errors.Is(err, sql.ErrNoRows):
		publicError(w, 404, "resource_not_found", "Category or service does not exist.", nil)
	default:
		publicStorageError(w, err)
	}
}

func unrestrictedCategoryMutation(w http.ResponseWriter, r *http.Request) bool {
	if p, ok := auth.PrincipalFromContext(r.Context()); ok && len(p.EnvironmentIDs) > 0 {
		categoryError(w, storage.ErrCategoryScope)
		return false
	}
	return true
}

func (a *publicContractAPI) categoryEnvironment(w http.ResponseWriter, r *http.Request, key string) (string, bool) {
	if key == "" {
		return "", true
	}
	env, err := a.environments.GetByKey(r.Context(), key)
	if err != nil {
		publicLookupError(w, err, "environment_not_found", "Environment does not exist.")
		return "", false
	}
	if !environmentAllowed(r, env.Id) {
		publicError(w, 403, "permission_denied", "Credential is not authorized for this environment.", nil)
		return "", false
	}
	return env.Id, true
}

func (a *publicContractAPI) serviceCategories(w http.ResponseWriter, r *http.Request) {
	path := "/api/v1/service-categories"
	parts := resourcePathParts(r.URL.Path, path+"/")
	var id string
	if r.URL.Path != path {
		if len(parts) != 1 || !validPublicKey(parts[0]) {
			publicError(w, 404, "resource_not_found", "Category does not exist.", nil)
			return
		}
		id = parts[0]
	}
	if id == "assign" {
		a.bulkAssignCategory(w, r)
		return
	}
	if r.Method == http.MethodGet {
		a.readCategories(w, r, id)
		return
	}
	if !unrestrictedCategoryMutation(w, r) {
		return
	}
	ctx := categoryContext(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	switch {
	case r.Method == http.MethodPost && id == "", r.Method == http.MethodPatch && id != "":
		var input storage.CategoryInput
		if !decodePublic(w, r, &input) {
			return
		}
		item, err := a.services.SaveCategory(ctx, id, input)
		if err != nil {
			categoryError(w, err)
			return
		}
		status := 200
		if id == "" {
			status = 201
		}
		writeJSON(w, status, item)
	case r.Method == http.MethodDelete && id != "":
		destination := r.URL.Query().Get("destinationCategoryId")
		n, err := a.services.DeleteCategory(ctx, id, destination, r.URL.Query().Get("expectedUpdatedAt"))
		if err != nil {
			categoryError(w, err)
			return
		}
		writeJSON(w, 200, map[string]int{"reassigned": n})
	default:
		methodNotAllowed(w)
	}
}

func (a *publicContractAPI) readCategories(w http.ResponseWriter, r *http.Request, id string) {
	pagesize, offset, ok := publicPage(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	env, ok := a.categoryEnvironment(w, r, q.Get("environment"))
	if !ok {
		return
	}
	typ := q.Get("type")
	search := strings.TrimSpace(q.Get("search"))
	if (typ != "" && typ != "system" && typ != "custom") || len(search) > 256 {
		publicError(w, 400, "validation_failed", "Invalid category filters.", nil)
		return
	}
	items, next, err := a.services.Categories(r.Context(), storage.CategoryQuery{
		EnvironmentID: env, Search: search, Type: typ, Offset: offset, PageSize: pagesize,
	}, id)
	if err != nil {
		categoryError(w, err)
		return
	}
	if id != "" {
		if len(items) == 0 {
			categoryError(w, sql.ErrNoRows)
			return
		}
		writeJSON(w, 200, items[0])
		return
	}
	writeJSON(w, 200, map[string]any{"categories": items, "nextPageToken": next, "iconKeys": storage.CategoryIcons, "colorKeys": storage.CategoryColors})
}

type categoryAssignmentInput struct {
	CategoryID string `json:"categoryId"`
}

type categorySelection struct {
	Environment       string   `json:"environment,omitempty"`
	Search            string   `json:"search,omitempty"`
	Tag               string   `json:"tag,omitempty"`
	Health            string   `json:"health,omitempty"`
	DiscoveryActivity string   `json:"discoveryActivity,omitempty"`
	CategoryIDs       []string `json:"categoryIds,omitempty"`
}

type bulkCategoryInput struct {
	categoryAssignmentInput
	ServiceIDs    []string           `json:"serviceIds,omitempty"`
	Filter        *categorySelection `json:"filter,omitempty"`
	ExpectedCount *int               `json:"expectedCount,omitempty"`
}

func (a *publicContractAPI) assignServiceCategory(w http.ResponseWriter, r *http.Request, key string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !unrestrictedCategoryMutation(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var input categoryAssignmentInput
	if !decodePublic(w, r, &input) {
		return
	}
	if !validPublicKey(input.CategoryID) {
		categoryError(w, storage.ErrInvalidCategory)
		return
	}
	ctx := categoryContext(r.Context())
	svc, err := a.services.GetByName(ctx, key)
	if err != nil {
		categoryError(w, err)
		return
	}
	n, err := a.services.AssignCategory(ctx, input.CategoryID, storage.BulkCategoryAssignment{IDs: []string{svc.Id}, Single: true})
	if err != nil {
		categoryError(w, err)
		return
	}
	writeJSON(w, 200, map[string]int{"updated": n})
}

func (a *publicContractAPI) bulkAssignCategory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	if !unrestrictedCategoryMutation(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var input bulkCategoryInput
	if !decodePublic(w, r, &input) {
		return
	}
	if !validPublicKey(input.CategoryID) || (len(input.ServiceIDs) == 0) == (input.Filter == nil) ||
		(input.Filter != nil && (input.ExpectedCount == nil || *input.ExpectedCount < 1 || *input.ExpectedCount > 10000)) {
		publicError(w, 400, "validation_failed", "Specify a category and either service IDs or a filter with its expected result count.", nil)
		return
	}
	ctx := categoryContext(r.Context())
	assignment := storage.BulkCategoryAssignment{IDs: input.ServiceIDs, ExpectedCount: input.ExpectedCount}
	if input.Filter != nil {
		env, ok := a.categoryEnvironment(w, r, input.Filter.Environment)
		if !ok {
			return
		}
		q, err := serviceCatalogParameters(a.insights, time.Now().UTC(), 0, 0, env, url.Values{
			"search": {input.Filter.Search}, "tag": {input.Filter.Tag}, "health": {input.Filter.Health},
			"discoveryActivity": {input.Filter.DiscoveryActivity}, "categoryIds": {strings.Join(input.Filter.CategoryIDs, ",")},
		})
		if err != nil {
			publicError(w, 400, "validation_failed", err.Error(), nil)
			return
		}
		if q.Health != "" {
			snapshot, err := storage.NewHealthRepository(a.db).CurrentHealth(ctx, env)
			if err != nil {
				publicStorageError(w, err)
				return
			}
			q.HealthStates = snapshot.Services
		}
		assignment.Filter = &q
	} else {
		if len(input.ServiceIDs) > 10000 {
			categoryError(w, storage.ErrCategoryBulkLimit)
			return
		}
		seen := map[string]bool{}
		for _, id := range input.ServiceIDs {
			if seen[id] || !validPublicKey(id) {
				publicError(w, 400, "validation_failed", "Service IDs must be valid and unique.", nil)
				return
			}
			seen[id] = true
		}
	}
	n, err := a.services.AssignCategory(ctx, input.CategoryID, assignment)
	if err != nil {
		categoryError(w, err)
		return
	}
	writeJSON(w, 200, map[string]int{"updated": n})
}

func serviceCategoryIDs(values []string) ([]string, error) {
	if len(values) > 200 || slices.ContainsFunc(values, func(id string) bool { return !validPublicKey(id) }) {
		return nil, errors.New("Use up to 200 valid category IDs.")
	}
	return values, nil
}

func serviceCatalogParameters(opts insightsOptions, now time.Time, size, offset int, env string, values url.Values) (storage.ServiceCatalogQuery, error) {
	q, err := catalogQuery(opts, now, size, offset, env, values.Get("discoveryActivity"), values.Get("sort"))
	if err != nil {
		return q, err
	}
	q.Search, q.Tag = strings.TrimSpace(values.Get("search")), strings.TrimSpace(values.Get("tag"))
	q.Health = strings.ToLower(values.Get("health"))
	switch q.Health {
	case "", "healthy", "degraded", "unhealthy", "unknown":
	default:
		return q, errors.New("Unsupported health filter.")
	}
	if ids := values.Get("ids"); ids != "" {
		q.IDs = strings.Split(ids, ",")
		if len(q.IDs) > 200 || slices.ContainsFunc(q.IDs, func(id string) bool { return !validPublicKey(id) }) {
			return q, errors.New("Use up to 200 valid service IDs.")
		}
	}
	if v := values.Get("categoryIds"); v != "" {
		if q.CategoryIDs, err = serviceCategoryIDs(strings.Split(v, ",")); err != nil {
			return q, err
		}
	}
	if group := values.Get("groupBy"); group != "" {
		if group != "category" {
			return q, errors.New("Unsupported grouping.")
		}
		q.GroupByCategory = true
	}
	if order := values.Get("categoryOrder"); order != "" {
		if order != "asc" && order != "desc" {
			return q, errors.New("Unsupported category order.")
		}
		q.CategoryDescending = order == "desc"
	}
	if value := values.Get("categoryCounts"); value != "" {
		if _, err := strconv.ParseBool(value); err != nil {
			return q, errors.New("CategoryCounts must be a boolean.")
		}
	}
	return q, nil
}
