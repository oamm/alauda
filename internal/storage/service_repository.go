package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type ServiceRepository struct {
	db *Database
}

const serviceFields = "s.id,s.name,s.display_name,COALESCE(s.description,''),s.tags,s.metadata,s.created_at,s.updated_at"
const serviceCategoryJoin = " FROM services s JOIN service_categories c ON c.id=s.category_id "

func NewServiceRepository(db *Database) *ServiceRepository {
	return &ServiceRepository{db: db}
}

func (r *ServiceRepository) Create(ctx context.Context, req *registryv1.CreateServiceRequest) (*registryv1.Service, error) {
	now := time.Now().UTC()
	id := uuid.NewString()
	tagsJSON, err := json.Marshal(req.GetTags())
	if err != nil {
		return nil, err
	}
	metadataJSON, err := json.Marshal(req.GetMetadata())
	if err != nil {
		return nil, err
	}

	query := `INSERT INTO services (id,name,display_name,description,tags,metadata,created_at,updated_at,category_id)
		VALUES(?,?,?,?,?,?,?,?,?)`
	args := []any{id, req.GetName(), req.GetDisplayName(), req.GetDescription(), string(tagsJSON), string(metadataJSON), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)}
	if req.CategoryId == nil {
		_, err = r.db.Exec(ctx, query, append(args, UncategorizedID)...)
	} else {
		err = r.writeClassifiedService(ctx, id, *req.CategoryId, query, append(args, *req.CategoryId), true)
	}
	if err != nil {
		return nil, err
	}
	return r.Get(ctx, id)
}

func (r *ServiceRepository) Get(ctx context.Context, id string) (*registryv1.Service, error) {
	row := r.db.QueryRow(ctx, "SELECT "+serviceFields+","+categoryIdentityFields+serviceCategoryJoin+"WHERE s.id=? AND s.deleted_at IS NULL", id)
	return scanService(row)
}

func (r *ServiceRepository) GetByName(ctx context.Context, name string) (*registryv1.Service, error) {
	row := r.db.QueryRow(ctx, "SELECT "+serviceFields+","+categoryIdentityFields+serviceCategoryJoin+"WHERE s.name=? AND s.deleted_at IS NULL", name)
	return scanService(row)
}

func (r *ServiceRepository) List(ctx context.Context, environmentID string, pageSize int, pageToken string) ([]*registryv1.Service, string, error) {
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 50
	}
	offset := 0
	if pageToken != "" {
		parsed, err := strconv.Atoi(pageToken)
		if err == nil && parsed >= 0 {
			offset = parsed
		}
	}

	query := "SELECT " + serviceFields + "," + categoryIdentityFields + serviceCategoryJoin + " WHERE s.deleted_at IS NULL"
	args := make([]any, 0, 3)
	if environmentID != "" {
		query += " AND EXISTS (SELECT 1 FROM service_deployments d WHERE d.service_id=s.id AND d.deleted_at IS NULL AND d.environment_id=?)"
		args = append(args, environmentID)
	}
	if len(environmentAccess(ctx)) > 0 {
		sub, subargs := appendEnvironmentAccess(ctx, "SELECT 1 FROM service_deployments scoped WHERE scoped.service_id=s.id AND scoped.deleted_at IS NULL", "scoped.environment_id", nil)
		query += " AND EXISTS (" + sub + ")"
		args = append(args, subargs...)
	}
	query += ` ORDER BY julianday(s.created_at) ASC LIMIT ? OFFSET ?`
	args = append(args, pageSize, offset)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	items := make([]*registryv1.Service, 0, pageSize)
	for rows.Next() {
		svc, err := scanService(rows)
		if err != nil {
			return nil, "", err
		}
		items = append(items, svc)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}

	nextToken := ""
	if len(items) == pageSize {
		nextToken = strconv.Itoa(offset + len(items))
	}
	return items, nextToken, nil
}

func (r *ServiceRepository) Update(ctx context.Context, req *registryv1.UpdateServiceRequest) (*registryv1.Service, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tagsJSON, err := json.Marshal(req.GetTags())
	if err != nil {
		return nil, err
	}
	metadataJSON, err := json.Marshal(req.GetMetadata())
	if err != nil {
		return nil, err
	}

	query := `
		UPDATE services
		SET display_name = ?, description = ?, tags = ?, metadata = ?, updated_at = ?
	`
	args := []any{req.GetDisplayName(), req.GetDescription(), string(tagsJSON), string(metadataJSON), now}
	const predicate = " WHERE id=? AND deleted_at IS NULL"
	if req.CategoryId == nil {
		_, err = r.db.Exec(ctx, query+predicate, append(args, req.Id)...)
	} else {
		err = r.writeClassifiedService(ctx, req.Id, *req.CategoryId, query+", category_id=?"+predicate, append(args, *req.CategoryId, req.Id), false)
	}
	if err != nil {
		return nil, err
	}

	return r.Get(ctx, req.GetId())
}

func (r *ServiceRepository) writeClassifiedService(ctx context.Context, id, categoryID, statement string, args []any, creating bool) error {
	tx, err := r.beginCategoryWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := ensureCategory(ctx, tx, categoryID); err != nil {
		return err
	}
	var previous string
	if !creating {
		if err := tx.QueryRowContext(ctx, "SELECT category_id FROM services WHERE id=? AND deleted_at IS NULL", id).Scan(&previous); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, statement, args...); err != nil {
		return err
	}
	if previous != categoryID {
		if err := auditCategoryChange(ctx, tx, "ServiceCategoryChanged", id, map[string]string{"before": previous, "after": categoryID}); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *ServiceRepository) BelongsToEnvironment(ctx context.Context, serviceID, environmentID string) (bool, error) {
	var count int
	err := r.db.QueryRow(ctx, `SELECT COUNT(*) FROM service_deployments WHERE service_id=? AND environment_id=? AND deleted_at IS NULL`, serviceID, environmentID).Scan(&count)
	return count > 0, err
}

func (r *ServiceRepository) Delete(ctx context.Context, id string) error {
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockHealthAssociations(ctx, tx); err != nil {
		return err
	}
	if err = guardHealthAssociation(ctx, tx, "service_id", id); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		UPDATE services
		SET deleted_at = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL
	`, time.Now().UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func scanService(row scanner, extra ...any) (*registryv1.Service, error) {
	var (
		id          string
		name        string
		displayName string
		description string
		tagsRaw     string
		metadataRaw string
		createdRaw  string
		updatedRaw  string
	)
	category := new(registryv1.ServiceCategoryIdentity)

	columns := []any{&id, &name, &displayName, &description, &tagsRaw, &metadataRaw, &createdRaw, &updatedRaw}
	columns = append(columns, categoryIdentityScan(category)...)
	if err := row.Scan(append(columns, extra...)...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		return nil, err
	}

	tags := map[string]string{}
	if tagsRaw != "" {
		_ = json.Unmarshal([]byte(tagsRaw), &tags)
	}
	metadata := map[string]string{}
	if metadataRaw != "" {
		_ = json.Unmarshal([]byte(metadataRaw), &metadata)
	}

	createdAt := timestamppb.Now()
	if t, err := time.Parse(time.RFC3339Nano, createdRaw); err == nil {
		createdAt = timestamppb.New(t)
	}
	updatedAt := timestamppb.Now()
	if t, err := time.Parse(time.RFC3339Nano, updatedRaw); err == nil {
		updatedAt = timestamppb.New(t)
	}

	return &registryv1.Service{
		Id:          id,
		Name:        name,
		DisplayName: displayName,
		Description: description,
		Tags:        tags,
		Metadata:    metadata,
		CreatedAt:   createdAt,
		UpdatedAt:   updatedAt,
		Category:    category,
		CategoryId:  category.Id,
	}, nil
}
