package api

import (
	"context"
	"database/sql"
	"errors"

	"connectrpc.com/connect"
	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/storage"
)

func (h *eventHandler) ListEvents(ctx context.Context, req *connect.Request[registryv1.ListEventsRequest]) (*connect.Response[registryv1.ListEventsResponse], error) {
	pageSize := int32(50)
	pageToken := ""
	if req.Msg.GetPagination() != nil {
		if req.Msg.GetPagination().GetPageSize() > 0 {
			pageSize = req.Msg.GetPagination().GetPageSize()
		}
		pageToken = req.Msg.GetPagination().GetPageToken()
	}

	items, nextToken, err := h.repo.List(ctx, eventFiltersFromListRequest(req.Msg), int(pageSize), pageToken)
	if err != nil {
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&registryv1.ListEventsResponse{
		Events: items,
		Pagination: &registryv1.PaginationResponse{
			NextPageToken: nextToken,
			TotalSize:     int32(len(items)),
		},
	}), nil
}

func (h *eventHandler) WatchEvents(ctx context.Context, req *connect.Request[registryv1.WatchEventsRequest], stream *connect.ServerStream[registryv1.Event]) error {
	filters := storage.EventFilters{
		EnvironmentID: req.Msg.GetEnvironmentId(),
		ServiceID:     req.Msg.GetServiceId(),
		DeploymentID:  req.Msg.GetDeploymentId(),
		InstanceID:    req.Msg.GetInstanceId(),
	}
	err := h.feed.watch(ctx, filters, req.Header().Get("Last-Event-ID"), false, func(item storage.StreamEvent) error {
		return stream.Send(item.Event)
	})
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, sql.ErrNoRows):
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("Event cursor unavailable for this stream."))
	case errors.Is(err, errEventCapacity):
		return connect.NewError(connect.CodeResourceExhausted, err)
	case errors.Is(err, errEventInterrupted):
		return connect.NewError(connect.CodeUnavailable, err)
	default:
		return safeConnectError(connect.CodeInternal, err)
	}
}

func eventFiltersFromListRequest(req *registryv1.ListEventsRequest) storage.EventFilters {
	return storage.EventFilters{
		EnvironmentID: req.GetEnvironmentId(),
		ServiceID:     req.GetServiceId(),
		DeploymentID:  req.GetDeploymentId(),
		InstanceID:    req.GetInstanceId(),
		Type:          req.GetType(),
	}
}
