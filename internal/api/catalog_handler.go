package api

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"

	"connectrpc.com/connect"
	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/storage"
)

func (h *catalogHandler) CreateService(ctx context.Context, req *connect.Request[registryv1.CreateServiceRequest]) (*connect.Response[registryv1.CreateServiceResponse], error) {
	if req.Msg.GetName() == "" || req.Msg.GetDisplayName() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name and display_name are required"))
	}
	if err := authorizeCategoryChoice(ctx, req.Msg.CategoryId); err != nil {
		return nil, categoryConnectError(err)
	}
	svc, err := h.repo.Create(categoryContext(ctx), req.Msg)
	if err != nil {
		return nil, categoryConnectError(err)
	}
	return connect.NewResponse(&registryv1.CreateServiceResponse{Service: svc}), nil
}

func (h *catalogHandler) GetService(ctx context.Context, req *connect.Request[registryv1.GetServiceRequest]) (*connect.Response[registryv1.GetServiceResponse], error) {
	svc, err := h.repo.Get(ctx, req.Msg.GetId())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, safeConnectError(connect.CodeNotFound, err)
		}
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	if environmentID := req.Msg.GetEnvironmentId(); environmentID != "" {
		member, err := h.repo.BelongsToEnvironment(ctx, svc.Id, environmentID)
		if err != nil {
			return nil, safeConnectError(connect.CodeInternal, err)
		}
		if !member {
			return nil, safeConnectError(connect.CodeNotFound, sql.ErrNoRows)
		}
	}
	summary, err := h.repo.ConsumerSummary(ctx, svc.Id, req.Msg.GetEnvironmentId())
	if err != nil {
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	svc.DiscoveryInsights = insightsProto(h.insights, summary.Activity, time.Now().UTC())
	svc.DiscoveryInsights.ConsumerInsights = consumerInsightsProto(h.insights, summary)
	return connect.NewResponse(&registryv1.GetServiceResponse{Service: svc}), nil
}

func (h *catalogHandler) ListServices(ctx context.Context, req *connect.Request[registryv1.ListServicesRequest]) (*connect.Response[registryv1.ListServicesResponse], error) {
	pageSize := int32(50)
	pageToken := ""
	if req.Msg.GetPagination() != nil {
		if req.Msg.GetPagination().GetPageSize() > 0 {
			pageSize = req.Msg.GetPagination().GetPageSize()
		}
		pageToken = req.Msg.GetPagination().GetPageToken()
	}

	if pageSize > 200 {
		pageSize = 50
	}
	offset, _ := strconv.Atoi(pageToken)
	now := time.Now().UTC()
	query, err := catalogQuery(h.insights, now, int(pageSize), max(0, offset), req.Msg.GetEnvironmentId(), req.Msg.GetDiscoveryActivity(), req.Msg.GetSort())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if query.Sort == "health" {
		snapshot, err := storage.NewHealthRepository(h.db).CurrentHealth(ctx, query.EnvironmentID)
		if err != nil {
			return nil, safeConnectError(connect.CodeInternal, err)
		}
		query.HealthStates = snapshot.Services
	}
	query.CategoryIDs, err = serviceCategoryIDs(req.Msg.GetCategoryIds())
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	rows, nextToken, total, err := h.repo.QueryCatalog(ctx, query)
	if err != nil {
		return nil, safeConnectError(connect.CodeInternal, err)
	}

	items := make([]*registryv1.Service, 0, len(rows))
	for _, row := range rows {
		row.Service.DiscoveryInsights = insightsProto(h.insights, row.Activity, now)
		items = append(items, row.Service)
	}
	return connect.NewResponse(&registryv1.ListServicesResponse{
		Services: items,
		Pagination: &registryv1.PaginationResponse{
			NextPageToken: nextToken,
			TotalSize:     int32(total),
		},
	}), nil
}

func (h *catalogHandler) UpdateService(ctx context.Context, req *connect.Request[registryv1.UpdateServiceRequest]) (*connect.Response[registryv1.UpdateServiceResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if err := authorizeCategoryChoice(ctx, req.Msg.CategoryId); err != nil {
		return nil, categoryConnectError(err)
	}
	svc, err := h.repo.Update(categoryContext(ctx), req.Msg)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, safeConnectError(connect.CodeNotFound, err)
		}
		return nil, categoryConnectError(err)
	}
	return connect.NewResponse(&registryv1.UpdateServiceResponse{Service: svc}), nil
}

func (h *catalogHandler) DeleteService(ctx context.Context, req *connect.Request[registryv1.DeleteServiceRequest]) (*connect.Response[registryv1.DeleteServiceResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if err := h.repo.Delete(ctx, req.Msg.GetId()); err != nil {
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&registryv1.DeleteServiceResponse{}), nil
}
