package api

import (
	"context"
	"database/sql"
	"errors"

	"connectrpc.com/connect"
	registryv1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	healthsvc "github.com/company/service-registry/internal/health"
)

func canConfigureHealthAgent(ctx context.Context, enabled, tls bool) bool {
	p, ok := auth.PrincipalFromContext(ctx)
	return enabled && tls && ok && p.UserID != "" && p.ApplicationKeyID == "" && p.Role != auth.RoleAutomation && auth.HasScope(p.Scopes, "agents.assign")
}

func (h *healthHandler) CreateHealthCheck(ctx context.Context, req *connect.Request[registryv1.CreateHealthCheckRequest]) (*connect.Response[registryv1.CreateHealthCheckResponse], error) {
	tls, _ := ctx.Value(agentHealthTLSKey{}).(bool)
	if req.Msg.GetAgentId() != "" && !canConfigureHealthAgent(ctx, h.agentsEnabled, tls) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("Agent assignment requires authorized HTTPS administration"))
	}
	if req.Msg.GetName() == "" || req.Msg.GetType() == registryv1.HealthCheckType_HEALTH_CHECK_TYPE_UNSPECIFIED ||
		(req.Msg.GetInstanceId() == "") == (req.Msg.GetDirectTarget() == nil) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name, type and one monitoring target are required"))
	}
	if err := healthsvc.ValidateConfiguration(req.Msg.GetType(), req.Msg.GetMetadata()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := healthsvc.ValidateAnnotations(req.Msg.GetDescription(), req.Msg.GetTags()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	req.Msg.Metadata = healthsvc.ConfigureNewCheck(req.Msg.GetType(), req.Msg.Metadata)
	if err := h.executor.ValidateTransport(req.Msg.GetType(), req.Msg.GetMetadata()); err != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	item, err := h.repo.CreateHealthCheck(ctx, req.Msg)
	if err != nil {
		return nil, safeConnectError(codeForStorageError(err), err)
	}
	return connect.NewResponse(&registryv1.CreateHealthCheckResponse{HealthCheck: item}), nil
}

func (h *healthHandler) GetHealthCheck(ctx context.Context, req *connect.Request[registryv1.GetHealthCheckRequest]) (*connect.Response[registryv1.GetHealthCheckResponse], error) {
	item, err := h.repo.GetHealthCheck(ctx, req.Msg.GetId())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, safeConnectError(connect.CodeNotFound, err)
		}
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&registryv1.GetHealthCheckResponse{HealthCheck: item}), nil
}

func (h *healthHandler) ListHealthChecks(ctx context.Context, req *connect.Request[registryv1.ListHealthChecksRequest]) (*connect.Response[registryv1.ListHealthChecksResponse], error) {
	pageSize := int32(50)
	pageToken := ""
	if req.Msg.GetPagination() != nil {
		if req.Msg.GetPagination().GetPageSize() > 0 {
			pageSize = req.Msg.GetPagination().GetPageSize()
		}
		pageToken = req.Msg.GetPagination().GetPageToken()
	}

	items, nextToken, err := h.repo.ListHealthChecks(ctx, req.Msg, int(pageSize), pageToken)
	if err != nil {
		return nil, safeConnectError(connect.CodeInternal, err)
	}

	return connect.NewResponse(&registryv1.ListHealthChecksResponse{
		HealthChecks: items,
		Pagination: &registryv1.PaginationResponse{
			NextPageToken: nextToken,
			TotalSize:     int32(len(items)),
		},
	}), nil
}

func (h *healthHandler) UpdateHealthCheck(ctx context.Context, req *connect.Request[registryv1.UpdateHealthCheckRequest]) (*connect.Response[registryv1.UpdateHealthCheckResponse], error) {
	tls, _ := ctx.Value(agentHealthTLSKey{}).(bool)
	if req.Msg.AgentId != nil && !canConfigureHealthAgent(ctx, h.agentsEnabled, tls) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("Changing the execution source requires authorized HTTPS administration"))
	}
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if err := healthsvc.ValidateAnnotations(req.Msg.GetDescription(), nil); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if req.Msg.GetReplaceConfiguration() {
		current, err := h.repo.GetHealthCheck(ctx, req.Msg.GetId())
		if err != nil {
			return nil, safeConnectError(codeForStorageError(err), err)
		}
		if err := healthsvc.ValidateConfiguration(current.GetType(), req.Msg.GetMetadata()); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		req.Msg.Metadata = healthsvc.ConfigureNewCheck(current.GetType(), req.Msg.GetMetadata())
		if err := h.executor.ValidateTransport(current.GetType(), req.Msg.GetMetadata()); err != nil {
			return nil, connect.NewError(connect.CodePermissionDenied, err)
		}
	}
	item, err := h.repo.UpdateHealthCheck(ctx, req.Msg)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, safeConnectError(connect.CodeNotFound, err)
		}
		return nil, safeConnectError(codeForStorageError(err), err)
	}
	return connect.NewResponse(&registryv1.UpdateHealthCheckResponse{HealthCheck: item}), nil
}

func (h *healthHandler) DeleteHealthCheck(ctx context.Context, req *connect.Request[registryv1.DeleteHealthCheckRequest]) (*connect.Response[registryv1.DeleteHealthCheckResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	if err := h.repo.DeleteHealthCheck(ctx, req.Msg.GetId()); err != nil {
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&registryv1.DeleteHealthCheckResponse{}), nil
}

func (h *healthHandler) RunHealthCheck(ctx context.Context, req *connect.Request[registryv1.RunHealthCheckRequest]) (*connect.Response[registryv1.RunHealthCheckResponse], error) {
	if req.Msg.GetId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("id is required"))
	}
	target, err := h.repo.GetHealthCheckTarget(ctx, req.Msg.GetId())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, safeConnectError(connect.CodeNotFound, err)
		}
		return nil, safeConnectError(connect.CodeInternal, err)
	}

	if !canRunCheck(ctx, target.Check) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("authenticated check execution requires credential authorization"))
	}
	release, claimed, err := h.repo.ClaimHealthCheck(ctx, target.Check, false)
	if err != nil {
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	if !claimed {
		if assigned, err := h.repo.IsAgentCheck(ctx, target.Check.Id); err != nil {
			return nil, safeConnectError(connect.CodeInternal, err)
		} else if assigned {
			return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("AgentAssignedCheckRequired: Run this check through its assigned Agent."))
		}
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("health check is already running or disabled"))
	}
	defer release()
	result := h.executor.Execute(ctx, healthsvc.Target{
		ServiceID: target.ServiceID, EnvironmentID: target.EnvironmentID,
		Check:   target.Check,
		Address: target.Address,
		Port:    target.Port,
		Path:    target.Path,
	})
	state, err := h.repo.RecordHealthResult(ctx, target.Check, result)
	if err != nil {
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	sanitizeHealthResult(ctx, result)
	return connect.NewResponse(&registryv1.RunHealthCheckResponse{
		Result: result,
		State:  state,
	}), nil
}

func (h *healthHandler) GetInstanceHealthState(ctx context.Context, req *connect.Request[registryv1.GetInstanceHealthStateRequest]) (*connect.Response[registryv1.GetInstanceHealthStateResponse], error) {
	if req.Msg.GetInstanceId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("instance_id is required"))
	}
	state, err := h.repo.GetInstanceHealthState(ctx, req.Msg.GetInstanceId())
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, safeConnectError(connect.CodeNotFound, err)
		}
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&registryv1.GetInstanceHealthStateResponse{State: state}), nil
}

func (h *healthHandler) ListHealthResults(ctx context.Context, req *connect.Request[registryv1.ListHealthResultsRequest]) (*connect.Response[registryv1.ListHealthResultsResponse], error) {
	pageSize := int32(50)
	pageToken := ""
	if req.Msg.GetPagination() != nil {
		if req.Msg.GetPagination().GetPageSize() > 0 {
			pageSize = req.Msg.GetPagination().GetPageSize()
		}
		pageToken = req.Msg.GetPagination().GetPageToken()
	}

	items, nextToken, err := h.repo.ListHealthResults(ctx, req.Msg.GetHealthCheckId(), req.Msg.GetInstanceId(), int(pageSize), pageToken)
	if err != nil {
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	for _, item := range items {
		sanitizeHealthResult(ctx, item)
	}
	return connect.NewResponse(&registryv1.ListHealthResultsResponse{
		Results: items,
		Pagination: &registryv1.PaginationResponse{
			NextPageToken: nextToken,
			TotalSize:     int32(len(items)),
		},
	}), nil
}

func (h *healthHandler) GetAvailability(ctx context.Context, req *connect.Request[registryv1.GetAvailabilityRequest]) (*connect.Response[registryv1.GetAvailabilityResponse], error) {
	response, err := h.availabilityRepo.GetAvailability(ctx, req.Msg)
	if err != nil {
		return nil, safeConnectError(connect.CodeInternal, err)
	}
	return connect.NewResponse(response), nil
}
