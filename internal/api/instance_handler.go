package api

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"connectrpc.com/connect"
	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/storage"
)

func instancePrimaryActor(ctx context.Context) (storage.AdminActor, bool) {
	p, ok := auth.PrincipalFromContext(ctx)
	if !ok || p.UserID == "" || p.ApplicationKeyID != "" || p.Role != auth.RoleAdministrator ||
		!auth.HasScope(p.Scopes, auth.ScopeAdmin) {
		return storage.AdminActor{}, false
	}
	return storage.AdminActor{ID: p.UserID, Name: p.Username, CorrelationID: auth.AdministrationCorrelationID(ctx)}, true
}

func authorizeInstancePrimary(ctx context.Context, requested bool) (context.Context, error) {
	if !requested {
		return ctx, nil
	}
	actor, allowed := instancePrimaryActor(ctx)
	if !allowed {
		return ctx, connect.NewError(connect.CodePermissionDenied, errors.New("Administrator permission is required to change the primary instance."))
	}
	return storage.WithRegistryActor(ctx, actor), nil
}

func (h *instanceHandler) RegisterRuntime(ctx context.Context, req *connect.Request[registryv1.RegisterRuntimeRequest]) (*connect.Response[registryv1.RegisterRuntimeResponse], error) {
	ctx, err := authorizeInstancePrimary(ctx, req.Msg.GetInstance() != nil && req.Msg.GetInstance().Primary != nil)
	if err != nil {
		return nil, err
	}
	item, err := h.runtimeRepo.RegisterRuntime(ctx, req.Msg)
	if err != nil {
		code := codeForStorageError(err)
		if errors.Is(err, storage.ErrInvalidRuntimeRegistration) {
			code = connect.CodeInvalidArgument
		}
		return nil, safeConnectError(code, err)
	}
	return connect.NewResponse(item), nil
}

func (h *instanceHandler) CreateInstance(ctx context.Context, req *connect.Request[registryv1.CreateInstanceRequest]) (*connect.Response[registryv1.CreateInstanceResponse], error) {
	if req.Msg.GetDeploymentId() == "" && (req.Msg.GetServiceId() == "" || len(req.Msg.GetEnvironmentIds()) == 0) || req.Msg.GetName() == "" || req.Msg.GetAddress() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("service, environments, name, and address are required"))
	}
	ctx, err := authorizeInstancePrimary(ctx, req.Msg.Primary != nil)
	if err != nil {
		return nil, err
	}
	item, err := h.repo.Create(ctx, req.Msg)
	if err != nil {
		return nil, safeConnectError(codeForStorageError(err), err)
	}
	return connect.NewResponse(&registryv1.CreateInstanceResponse{Instance: item}), nil
}

func (h *instanceHandler) GetInstance(ctx context.Context, req *connect.Request[registryv1.GetInstanceRequest]) (*connect.Response[registryv1.GetInstanceResponse], error) {
	item, err := h.repo.Get(ctx, req.Msg.GetId())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, safeConnectError(connect.CodeNotFound, err)
		}
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&registryv1.GetInstanceResponse{Instance: item}), nil
}

func (h *instanceHandler) ListInstances(ctx context.Context, req *connect.Request[registryv1.ListInstancesRequest]) (*connect.Response[registryv1.ListInstancesResponse], error) {
	pageSize := int32(50)
	pageToken := ""
	if req.Msg.GetPagination() != nil {
		if req.Msg.GetPagination().GetPageSize() > 0 {
			pageSize = req.Msg.GetPagination().GetPageSize()
		}
		pageToken = req.Msg.GetPagination().GetPageToken()
	}

	items, nextToken, err := h.repo.ListScoped(ctx, req.Msg.GetDeploymentId(), req.Msg.GetEnvironmentId(), int(pageSize), pageToken)
	if err != nil {
		return nil, safeConnectError(codeForStorageError(err), err)
	}

	return connect.NewResponse(&registryv1.ListInstancesResponse{
		Instances: items,
		Pagination: &registryv1.PaginationResponse{
			NextPageToken: nextToken,
			TotalSize:     int32(len(items)),
		},
	}), nil
}

func (h *instanceHandler) UpdateInstance(ctx context.Context, req *connect.Request[registryv1.UpdateInstanceRequest]) (*connect.Response[registryv1.UpdateInstanceResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if req.Msg.Name != nil && !validPublicKey(strings.TrimSpace(req.Msg.GetName())) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("instance name must use 1..128 letters, digits, dot, underscore or hyphen"))
	}
	ctx, err := authorizeInstancePrimary(ctx, req.Msg.Primary != nil)
	if err != nil {
		return nil, err
	}
	item, err := h.repo.Update(ctx, req.Msg)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, safeConnectError(connect.CodeNotFound, err)
		}
		return nil, safeConnectError(codeForStorageError(err), err)
	}
	return connect.NewResponse(&registryv1.UpdateInstanceResponse{Instance: item}), nil
}

func (h *instanceHandler) DeleteInstance(ctx context.Context, req *connect.Request[registryv1.DeleteInstanceRequest]) (*connect.Response[registryv1.DeleteInstanceResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if err := h.repo.Delete(ctx, req.Msg.GetId()); err != nil {
		return nil, safeConnectError(codeForStorageError(err), err)
	}
	return connect.NewResponse(&registryv1.DeleteInstanceResponse{}), nil
}
