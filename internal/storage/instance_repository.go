package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type InstanceRepository struct {
	db *Database
}

func NewInstanceRepository(db *Database) *InstanceRepository {
	return &InstanceRepository{db: db}
}

func (r *InstanceRepository) Create(ctx context.Context, req *registryv1.CreateInstanceRequest) (*registryv1.ServiceInstance, error) {
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := lockHealthAssociations(ctx, tx); err != nil {
		return nil, err
	}
	deployment, serviceID := req.GetDeploymentId(), req.GetServiceId()
	environments := req.GetEnvironmentIds()
	if deployment != "" {
		var owner, environment string
		if err := tx.QueryRowContext(ctx, `SELECT service_id,environment_id FROM service_deployments WHERE id=? AND deleted_at IS NULL`, deployment).Scan(&owner, &environment); err != nil {
			return nil, instanceOwnerError(err)
		}
		if serviceID != "" && owner != serviceID {
			return nil, ErrAdminInvalid
		}
		serviceID = owner
		if len(environments) == 0 {
			environments = []string{environment}
		}
	}
	if serviceID == "" {
		return nil, ErrAdminInvalid
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM services WHERE id=? AND deleted_at IS NULL)`, serviceID).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrAdminInvalid
	}
	deployments, err := NewRuntimeRepository(r.db).environmentDeployments(ctx, tx, serviceID, environments)
	if err != nil {
		return nil, err
	}
	if deployment == "" {
		deployment = deployments[environments[0]]
	} else if !slices.Contains(slices.Collect(maps.Values(deployments)), deployment) {
		return nil, ErrAdminInvalid
	}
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

	_, err = tx.ExecContext(ctx, `
		INSERT INTO service_instances (
			id, deployment_id, name, address, port, description, enabled, tags, metadata, created_at, updated_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, id, deployment, req.GetName(), req.GetAddress(), req.GetPort(), req.GetDescription(), req.GetEnabled(), string(tagsJSON), string(metadataJSON), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	if err := setInstanceEnvironments(ctx, tx, &registryv1.ServiceInstance{Id: id, DeploymentId: deployment, Name: req.Name}, deployments); err != nil {
		return nil, err
	}
	if primary := req.GetPrimary(); primary != nil {
		if err := applyInstancePrimary(ctx, tx, id, primary); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.Get(ctx, id)
}

func (r *InstanceRepository) Get(ctx context.Context, id string) (*registryv1.ServiceInstance, error) {
	row := r.db.QueryRow(ctx, `
		SELECT id, deployment_id, name, address, port, description, enabled, tags, metadata, created_at, updated_at, last_seen_at
		FROM service_instances
		WHERE id = ? AND deleted_at IS NULL
	`, id)
	item, err := scanInstance(row)
	if err == nil {
		err = hydrateInstance(ctx, r.db, item)
	}
	return item, err
}

func (r *InstanceRepository) List(ctx context.Context, deploymentID string, pageSize int, pageToken string) ([]*registryv1.ServiceInstance, string, error) {
	return r.ListScoped(ctx, deploymentID, "", pageSize, pageToken)
}

func (r *InstanceRepository) ListScoped(ctx context.Context, deploymentID, environmentID string, pageSize int, pageToken string) ([]*registryv1.ServiceInstance, string, error) {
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

	query := `
		SELECT id, deployment_id, name, address, port, description, enabled, tags, metadata, created_at, updated_at, last_seen_at
		FROM service_instances
		WHERE deleted_at IS NULL
	`
	args := make([]any, 0, 3)
	scope := `SELECT 1 FROM instance_environment_scope m WHERE m.instance_id=service_instances.id`
	if deploymentID != "" {
		scope += ` AND m.deployment_id = ?`
		args = append(args, deploymentID)
	}
	if environmentID != "" {
		scope += ` AND m.environment_id = ?`
		args = append(args, environmentID)
	}
	scope, args = appendEnvironmentAccess(ctx, scope, "m.environment_id", args)
	query += " AND EXISTS (" + scope + ")"
	query += ` ORDER BY julianday(created_at) ASC LIMIT ? OFFSET ?`
	args = append(args, pageSize, offset)

	rows, err := r.db.Query(ctx, query, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()

	items := make([]*registryv1.ServiceInstance, 0, pageSize)
	for rows.Next() {
		item, err := scanInstance(rows)
		if err != nil {
			return nil, "", err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	rows.Close()
	for _, item := range items {
		if err := hydrateInstance(ctx, r.db, item); err != nil {
			return nil, "", err
		}
	}

	nextToken := ""
	if len(items) == pageSize {
		nextToken = strconv.Itoa(offset + len(items))
	}
	return items, nextToken, nil
}

func (r *InstanceRepository) Update(ctx context.Context, req *registryv1.UpdateInstanceRequest) (*registryv1.ServiceInstance, error) {
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := lockHealthAssociations(ctx, tx); err != nil {
		return nil, err
	}
	if err := instanceMutationAllowed(ctx, tx, req.Id); err != nil {
		return nil, err
	}
	var name *string
	if req.Name != nil {
		trimmed := strings.TrimSpace(req.GetName())
		if trimmed == "" {
			return nil, ErrAdminInvalid
		}
		name = &trimmed
	}
	if req.Environments != nil {
		item := &registryv1.ServiceInstance{Id: req.Id}
		if err := tx.QueryRowContext(ctx, `SELECT i.deployment_id,i.name,d.service_id FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id WHERE i.id=? AND i.deleted_at IS NULL`, req.Id).Scan(&item.DeploymentId, &item.Name, &item.ServiceId); err != nil {
			return nil, err
		}
		if name != nil {
			item.Name = *name
		}
		deployments, err := NewRuntimeRepository(r.db).environmentDeployments(ctx, tx, item.ServiceId, req.Environments.EnvironmentIds)
		if err != nil {
			return nil, err
		}
		if err := setInstanceEnvironments(ctx, tx, item, deployments); err != nil {
			return nil, err
		}
	} else if name != nil {
		var collision bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM instance_environment_scope target
			JOIN instance_environment_scope peer ON peer.deployment_id=target.deployment_id AND peer.instance_id<>target.instance_id
			JOIN service_instances i ON i.id=peer.instance_id
			WHERE target.instance_id=? AND i.name=?)`, req.Id, *name).Scan(&collision)
		if err != nil {
			return nil, err
		}
		if collision {
			return nil, fmt.Errorf("%w: an instance with that name already belongs to the environment", ErrAdminConflict)
		}
	}
	if primary := req.GetPrimary(); primary != nil {
		if err := applyInstancePrimary(ctx, tx, req.Id, primary); err != nil {
			return nil, err
		}
	}
	if err := applyInstanceEndpointChanges(ctx, tx, req.GetId(), req.GetEndpointChanges()); err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	// Name, designation and endpoint edits can leave the other registered settings alone.
	if (name != nil || req.Primary != nil && req.Environments == nil || len(req.EndpointChanges) > 0) && req.Address == "" &&
		req.Port == 0 && req.Description == "" && !req.Enabled && req.Tags == nil && req.Metadata == nil {
		if name != nil {
			if _, err := tx.ExecContext(ctx, "UPDATE service_instances SET name=?,updated_at=? WHERE id=?", *name, now, req.Id); err != nil {
				return nil, err
			}
		}
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return r.Get(ctx, req.Id)
	}
	tagsJSON, err := json.Marshal(req.GetTags())
	if err != nil {
		return nil, err
	}
	metadataJSON, err := json.Marshal(req.GetMetadata())
	if err != nil {
		return nil, err
	}

	_, err = tx.ExecContext(ctx, `
		UPDATE service_instances
		SET name = COALESCE(?,name), address = ?, port = ?, description = ?, enabled = ?, tags = ?, metadata = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL
	`, name, req.GetAddress(), req.GetPort(), req.GetDescription(), req.GetEnabled(), string(tagsJSON), string(metadataJSON), now, req.GetId())
	if err != nil {
		return nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return r.Get(ctx, req.GetId())
}

func applyInstanceEndpointChanges(ctx context.Context, tx *Tx, instanceID string, changes []*registryv1.InstanceEndpointChange) error {
	if len(changes) > 512 {
		return ErrAdminInvalid
	}
	for _, change := range changes {
		switch {
		case change.GetCreate() != nil:
			request := change.GetCreate()
			if request.GetInstanceId() != "" && request.GetInstanceId() != instanceID {
				return ErrAdminInvalid
			}
			if _, err := createEndpoint(ctx, tx, request, instanceID); err != nil {
				return err
			}
		case change.GetUpdate() != nil:
			if err := updateEndpoint(ctx, tx, change.GetUpdate(), "", instanceID); err != nil {
				return err
			}
		case change.GetRemove() != nil:
			if err := deleteEndpoint(ctx, tx, change.GetRemove().GetId(), instanceID); err != nil {
				return err
			}
		default:
			return ErrAdminInvalid
		}
	}
	return nil
}

func (r *InstanceRepository) Delete(ctx context.Context, id string) error {
	tx, err := r.db.BeginTx(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = lockHealthAssociations(ctx, tx); err != nil {
		return err
	}
	if err := instanceMutationAllowed(ctx, tx, id); err != nil {
		return err
	}
	if err = guardHealthAssociation(ctx, tx, "instance_id", id); err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.ExecContext(ctx, `
		UPDATE service_instances
		SET deleted_at = ?, updated_at = ?
		WHERE id = ? AND deleted_at IS NULL
	`, now, now, id)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func scanInstance(row scanner) (*registryv1.ServiceInstance, error) {
	var (
		id           string
		deploymentID string
		name         string
		address      string
		port         sql.NullInt32
		description  sql.NullString
		enabled      bool
		tagsRaw      string
		metadataRaw  string
		createdRaw   string
		updatedRaw   string
		lastSeenRaw  sql.NullString
	)

	if err := row.Scan(&id, &deploymentID, &name, &address, &port, &description, &enabled, &tagsRaw, &metadataRaw, &createdRaw, &updatedRaw, &lastSeenRaw); err != nil {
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
	var lastSeenAt *timestamppb.Timestamp
	if lastSeenRaw.Valid {
		if t, err := time.Parse(time.RFC3339Nano, lastSeenRaw.String); err == nil {
			lastSeenAt = timestamppb.New(t)
		}
	}

	return &registryv1.ServiceInstance{
		Id:           id,
		DeploymentId: deploymentID,
		Name:         name,
		Address:      address,
		Port:         port.Int32,
		Description:  description.String,
		Enabled:      enabled,
		Tags:         tags,
		Metadata:     metadata,
		CreatedAt:    createdAt,
		UpdatedAt:    updatedAt,
		LastSeenAt:   lastSeenAt,
	}, nil
}
