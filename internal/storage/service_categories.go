package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/google/uuid"
)

var (
	ErrInvalidCategory     = errors.New("invalid service category")
	ErrProtectedCategory   = errors.New("system categories cannot be modified")
	ErrCategoryDestination = errors.New("select a different destination category")
	ErrCategoryChanged     = errors.New("categories or matching services have changed")
	ErrCategoryScope       = errors.New("a global category change requires unrestricted environment access")
	ErrCategoryBulkLimit   = errors.New("select at most 10000 services")
)

type ServiceCategory struct {
	ID string `json:"id"`
	CategoryAppearance
	Description  string `json:"description"`
	IsSystem     bool   `json:"isSystem"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
	ServiceCount int    `json:"serviceCount"`
}

type CategoryIdentity struct {
	ID string `json:"id"`
	CategoryAppearance
}

type CategoryInput struct {
	Key               string `json:"key,omitempty"`
	Name              string `json:"name"`
	Description       string `json:"description"`
	IconKey           string `json:"iconKey"`
	ColorKey          string `json:"colorKey"`
	ExpectedUpdatedAt string `json:"expectedUpdatedAt,omitempty"`
}

type CategoryActor struct{ ID, Name string }
type categoryActorKey struct{}

func WithCategoryActor(ctx context.Context, actor CategoryActor) context.Context {
	return context.WithValue(ctx, categoryActorKey{}, actor)
}

func categoryActor(ctx context.Context) CategoryActor {
	actor, _ := ctx.Value(categoryActorKey{}).(CategoryActor)
	if actor.Name == "" {
		actor.Name = "system"
	}
	return actor
}

var categoryKeyPattern = regexp.MustCompile("^[a-z0-9]+(?:-[a-z0-9]+)*$")
var categoryKeySeparator = regexp.MustCompile("[^a-z0-9]+")

func validateCategory(input *CategoryInput, create bool) error {
	input.Name = strings.TrimSpace(input.Name)
	input.Description = strings.TrimSpace(input.Description)
	if input.Name == "" || utf8.RuneCountInString(input.Name) > 80 {
		return fmt.Errorf("%w: name must have 1 to 80 characters", ErrInvalidCategory)
	}
	if utf8.RuneCountInString(input.Description) > 500 {
		return fmt.Errorf("%w: description must have at most 500 characters", ErrInvalidCategory)
	}
	if !slices.Contains(CategoryIcons, input.IconKey) || !slices.Contains(CategoryColors, input.ColorKey) {
		return fmt.Errorf("%w: select a supported icon and color", ErrInvalidCategory)
	}
	if create {
		if input.Key == "" {
			input.Key = strings.Trim(categoryKeySeparator.ReplaceAllString(strings.ToLower(input.Name), "-"), "-")
			if input.Key == "" {
				input.Key = "custom-" + uuid.NewString()
			}
		}
		if len(input.Key) > 80 || !categoryKeyPattern.MatchString(input.Key) || input.ExpectedUpdatedAt != "" {
			return fmt.Errorf("%w: key must have 1 to 80 lowercase letters, numbers or hyphen-separated segments", ErrInvalidCategory)
		}
	} else if input.Key != "" {
		return fmt.Errorf("%w: category keys cannot be changed", ErrInvalidCategory)
	}
	return nil
}

type CategoryQuery struct {
	EnvironmentID, Search, Type string
	Offset, PageSize            int
}

const categoryFields = "c.id,c.key,c.name,c.icon_key,c.color_key,c.description,c.is_system,c.created_at,c.updated_at"
const categoryIdentityFields = "c.id,c.key,c.name,c.icon_key,c.color_key"

func categoryIdentityScan(c *v1.ServiceCategoryIdentity) []any {
	return []any{&c.Id, &c.Key, &c.Name, &c.IconKey, &c.ColorKey}
}

func scanCategory(row scanner, count bool) (ServiceCategory, error) {
	var c ServiceCategory
	fields := []any{&c.ID, &c.Key, &c.Name, &c.IconKey, &c.ColorKey, &c.Description, &c.IsSystem, &c.CreatedAt, &c.UpdatedAt}
	if count {
		fields = append(fields, &c.ServiceCount)
	}
	err := row.Scan(fields...)
	return c, err
}

func (r *ServiceRepository) Categories(ctx context.Context, q CategoryQuery, id string) ([]ServiceCategory, string, error) {
	scope, scopeArgs := catalogDeployments(ctx, q.EnvironmentID)
	from := ` FROM service_categories c LEFT JOIN (
		SELECT s.category_id,COUNT(*) service_count FROM services s WHERE s.deleted_at IS NULL`
	args := []any{}
	if q.EnvironmentID != "" || len(environmentAccess(ctx)) > 0 {
		from += " AND EXISTS (SELECT 1 FROM service_deployments d WHERE d.service_id=s.id AND " + scope + ")"
		args = append(args, scopeArgs...)
	}
	from += " GROUP BY s.category_id) counts ON counts.category_id=c.id WHERE TRUE"
	if id != "" {
		from += " AND c.id=?"
		args = append(args, id)
	}
	if q.Search != "" {
		from += " AND LOWER(c.name || ' ' || c.description || ' ' || c.key) LIKE ? ESCAPE '!'"
		args = append(args, catalogPattern(q.Search))
	}
	switch q.Type {
	case "system":
		from += " AND c.is_system=TRUE"
	case "custom":
		from += " AND c.is_system=FALSE"
	}
	if q.PageSize < 1 || q.PageSize > 200 {
		q.PageSize = 50
	}
	args = append(args, q.PageSize+1, q.Offset)
	rows, err := r.db.Query(ctx, "SELECT "+categoryFields+",COALESCE(counts.service_count,0)"+from+
		" ORDER BY CASE WHEN c.id='category-uncategorized' THEN 1 ELSE 0 END,c.name_fold,c.id LIMIT ? OFFSET ?", args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	items := []ServiceCategory{}
	for rows.Next() {
		item, err := scanCategory(rows, true)
		if err != nil {
			return nil, "", err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	if len(items) > q.PageSize {
		return items[:q.PageSize], strconv.Itoa(q.Offset + q.PageSize), nil
	}
	return items, "", nil
}

func lockServiceCategories(ctx context.Context, tx *Tx) error {
	_, err := tx.ExecContext(ctx, "UPDATE service_category_write_lock SET id=id WHERE id=1")
	return err
}

func (r *ServiceRepository) beginCategoryWrite(ctx context.Context) (*Tx, error) {
	if len(environmentAccess(ctx)) > 0 {
		return nil, ErrCategoryScope
	}
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	if err := lockServiceCategories(ctx, tx); err != nil {
		_ = tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func ensureCategory(ctx context.Context, tx *Tx, id string) error {
	var found string
	err := tx.QueryRowContext(ctx, "SELECT id FROM service_categories WHERE id=?", id).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalidCategory
	}
	return err
}

func checkCategoryVersion(category ServiceCategory, expected string) error {
	if category.IsSystem {
		return ErrProtectedCategory
	}
	if expected != "" && expected != category.UpdatedAt {
		return ErrCategoryChanged
	}
	return nil
}

func (r *ServiceRepository) SaveCategory(ctx context.Context, id string, input CategoryInput) (ServiceCategory, error) {
	var item ServiceCategory
	if err := validateCategory(&input, id == ""); err != nil {
		return item, err
	}
	tx, err := r.beginCategoryWrite(ctx)
	if err != nil {
		return item, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	var before *CategoryAppearance
	action := "CategoryCreated"
	if id == "" {
		id = uuid.NewString()
		_, err = tx.ExecContext(ctx, `INSERT INTO service_categories(id,key,name,name_fold,description,icon_key,color_key,created_at,updated_at)
			VALUES(?,?,?,?,?,?,?,?,?)`, id, input.Key, input.Name, strings.ToLower(input.Name), input.Description, input.IconKey, input.ColorKey, now, now)
	} else {
		previous, err := scanCategory(tx.QueryRowContext(ctx, "SELECT "+categoryFields+" FROM service_categories c WHERE c.id=?", id), false)
		if err != nil {
			return item, err
		}
		if err := checkCategoryVersion(previous, input.ExpectedUpdatedAt); err != nil {
			return item, err
		}
		now = nextRevisionTime(previous.UpdatedAt)
		before = &previous.CategoryAppearance
		action = "CategoryUpdated"
		_, err = tx.ExecContext(ctx, `UPDATE service_categories SET name=?,name_fold=?,description=?,icon_key=?,color_key=?,updated_at=? WHERE id=?`,
			input.Name, strings.ToLower(input.Name), input.Description, input.IconKey, input.ColorKey, now, id)
		if err != nil {
			return item, err
		}
	}
	if err != nil {
		return item, err
	}
	item, err = scanCategory(tx.QueryRowContext(ctx, "SELECT "+categoryFields+
		",(SELECT COUNT(*) FROM services WHERE category_id=c.id AND deleted_at IS NULL) FROM service_categories c WHERE c.id=?", id), true)
	if err != nil {
		return item, err
	}
	if err := auditCategoryChange(ctx, tx, action, id, map[string]any{"before": before, "after": item.CategoryAppearance}); err != nil {
		return item, err
	}
	return item, tx.Commit()
}

type CategoryAssignment struct {
	ServiceID          string `json:"serviceId"`
	PreviousCategoryID string `json:"previousCategoryId"`
}

func (r *ServiceRepository) DeleteCategory(ctx context.Context, id, destination, expected string) (int, error) {
	tx, err := r.beginCategoryWrite(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	before, err := scanCategory(tx.QueryRowContext(ctx, "SELECT "+categoryFields+" FROM service_categories c WHERE c.id=?", id), false)
	if err != nil {
		return 0, err
	}
	if err := checkCategoryVersion(before, expected); err != nil {
		return 0, err
	}
	var count int
	if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM services WHERE category_id=? AND deleted_at IS NULL", id).Scan(&count); err != nil {
		return 0, err
	}
	if destination == id || destination == "" && count > 0 {
		return count, ErrCategoryDestination
	}
	if destination == "" {
		destination = UncategorizedID
	}
	if err := ensureCategory(ctx, tx, destination); err != nil {
		return count, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT id,category_id FROM services WHERE category_id=? ORDER BY id", id)
	if err != nil {
		return 0, err
	}
	ids, err := readCategoryAssignments(rows, 0)
	if err != nil {
		return count, err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE services SET category_id=?,updated_at=? WHERE category_id=?", destination, time.Now().UTC().Format(time.RFC3339Nano), id); err != nil {
		return count, err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM service_categories WHERE id=?", id); err != nil {
		return count, err
	}
	if err := auditCategoryChange(ctx, tx, "CategoryDeleted", id, map[string]any{"before": before.CategoryAppearance, "destinationCategoryId": destination, "services": ids}); err != nil {
		return count, err
	}
	return count, tx.Commit()
}

type BulkCategoryAssignment struct {
	IDs           []string
	Filter        *ServiceCatalogQuery
	ExpectedCount *int
	Single        bool
}

func (r *ServiceRepository) AssignCategory(ctx context.Context, destination string, input BulkCategoryAssignment) (int, error) {
	tx, err := r.beginCategoryWrite(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if err := ensureCategory(ctx, tx, destination); err != nil {
		return 0, err
	}
	var rows *sql.Rows
	if input.Filter != nil {
		from, args, _, err := r.catalogSource(ctx, *input.Filter)
		if err != nil {
			return 0, err
		}
		rows, err = tx.QueryContext(ctx, "SELECT s.id,s.category_id"+from+" ORDER BY s.id LIMIT 10001", args...)
		if err != nil {
			return 0, err
		}
	} else {
		if len(input.IDs) == 0 {
			return 0, sql.ErrNoRows
		}
		if len(input.IDs) > 10000 {
			return 0, ErrCategoryBulkLimit
		}
		clause, args := topologyIDs(input.IDs)
		rows, err = tx.QueryContext(ctx, "SELECT id,category_id FROM services WHERE deleted_at IS NULL AND id IN "+clause+" ORDER BY id", args...)
		if err != nil {
			return 0, err
		}
	}
	items, err := readCategoryAssignments(rows, 10000)
	if err != nil {
		return 0, err
	}
	if input.Filter == nil && len(items) != len(input.IDs) {
		return 0, sql.ErrNoRows
	}
	if input.ExpectedCount != nil && len(items) != *input.ExpectedCount {
		return 0, ErrCategoryChanged
	}
	changes := make([]CategoryAssignment, 0, len(items))
	ids := make([]string, 0, len(items))
	for _, item := range items {
		if item.PreviousCategoryID != destination {
			changes = append(changes, item)
			ids = append(ids, item.ServiceID)
		}
	}
	if len(changes) == 0 {
		return 0, nil
	}
	if err := assignCategoryIDs(ctx, tx, destination, ids); err != nil {
		return 0, err
	}
	action, resource := "ServicesBulkCategorized", destination
	if input.Single {
		action, resource = "ServiceCategoryChanged", ids[0]
	}
	if err := auditCategoryChange(ctx, tx, action, resource, map[string]any{"categoryId": destination, "services": changes}); err != nil {
		return 0, err
	}
	return len(changes), tx.Commit()
}

func assignCategoryIDs(ctx context.Context, tx *Tx, destination string, ids []string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for part := range slices.Chunk(ids, 200) {
		clause, args := topologyIDs(part)
		res, err := tx.ExecContext(ctx, "UPDATE services SET category_id=?,updated_at=? WHERE deleted_at IS NULL AND id IN "+clause,
			append([]any{destination, now}, args...)...)
		if err != nil {
			return err
		}
		count, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if count != int64(len(part)) {
			return ErrCategoryChanged
		}
	}
	return nil
}

func readCategoryAssignments(rows *sql.Rows, limit int) ([]CategoryAssignment, error) {
	defer rows.Close()
	var items []CategoryAssignment
	for rows.Next() {
		var item CategoryAssignment
		if err := rows.Scan(&item.ServiceID, &item.PreviousCategoryID); err != nil {
			return nil, err
		}
		items = append(items, item)
		if limit > 0 && len(items) > limit {
			return nil, ErrCategoryBulkLimit
		}
	}
	return items, rows.Err()
}

func auditCategoryChange(ctx context.Context, tx *Tx, action, id string, changes any) error {
	data, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	return writeCategoryAudit(ctx, tx, categoryActor(ctx), action, id, string(data))
}

func writeCategoryAudit(ctx context.Context, tx *Tx, actor CategoryActor, action, id, changes string) error {
	resource := "ServiceCategory"
	if action == "ServiceCategoryChanged" {
		resource = "Service"
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO audit_logs(id,timestamp,actor,actor_id,action,resource_type,resource_id,changes,status,metadata)
	  VALUES(?,?,?,?,?,?,?,?,'success','{}')`,
		uuid.NewString(), time.Now().UTC().Format(time.RFC3339Nano), actor.Name, nullIfEmptyAudit(actor.ID), action, resource, id, changes)
	return err
}
