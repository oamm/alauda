package api

import (
	"encoding/json"
	"net/http"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
	"google.golang.org/protobuf/encoding/protojson"
)

func (a *publicContractAPI) healthPolicy(w http.ResponseWriter, r *http.Request, key string) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	var input struct {
		storage.HealthPolicy
		InstanceID string `json:"instanceId"`
	}
	if !decodePublic(w, r, &input) {
		return
	}
	policy := input.HealthPolicy
	if health.UsesCredentials(&v1.HealthCheck{Metadata: policy.Metadata}) {
		publicError(w, 400, "invalid_scope", "Bind credentials to one instance check.", nil)
		return
	}
	typ := v1.HealthCheckType(v1.HealthCheckType_value[policy.Type])
	if policy.ID != "" || !validPublicKey(policy.Name) || policy.EndpointName != "" && !validPublicKey(policy.EndpointName) ||
		policy.IntervalSeconds < 1 || policy.IntervalSeconds > 86400 || policy.TimeoutSeconds < 1 || policy.TimeoutSeconds > 300 ||
		policy.FailuresBeforeUnhealthy < 1 || policy.SuccessesBeforeHealthy < 1 {
		publicError(w, 400, "validation_failed", "The health policy is invalid.", nil)
		return
	}
	if err := health.ValidateConfiguration(typ, policy.Metadata); err != nil {
		publicError(w, 400, "validation_failed", err.Error(), nil)
		return
	}
	if err := a.healthExecutor.ValidateTransport(typ, policy.Metadata); err != nil {
		publicError(w, 403, "TransportPolicyDenied", err.Error(), nil)
		return
	}
	if err := health.ValidateAnnotations(policy.Description, nil); err != nil {
		publicError(w, 400, "validation_failed", err.Error(), nil)
		return
	}
	if principal, ok := auth.PrincipalFromContext(r.Context()); ok && len(principal.EnvironmentIDs) > 0 && policy.EnvironmentID == "" {
		publicError(w, 403, "permission_denied", "A service-wide policy requires unrestricted environment access.", nil)
		return
	}
	if policy.EnvironmentID != "" && !environmentAllowed(r, policy.EnvironmentID) {
		publicError(w, 403, "permission_denied", "Environment is outside the authorized scope.", nil)
		return
	}
	svc, err := a.services.GetByName(r.Context(), key)
	if err != nil {
		publicLookupError(w, err, "service_not_found", "Service does not exist.")
		return
	}
	var selected string
	err = a.db.QueryRow(r.Context(), `SELECT i.id FROM service_instances i JOIN service_deployments d ON d.id=i.deployment_id
		WHERE i.id=? AND i.deleted_at IS NULL AND d.deleted_at IS NULL AND d.service_id=? AND (?='' OR d.environment_id=?)`,
		input.InstanceID, svc.Id, policy.EnvironmentID, policy.EnvironmentID).Scan(&selected)
	if err != nil {
		publicLookupError(w, err, "instance_not_found", "The reference instance is outside the policy scope.")
		return
	}
	repo := storage.NewHealthRepository(a.db)
	policy, err = repo.SaveHealthPolicy(r.Context(), svc.Id, policy)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	check, err := repo.MaterializedHealthCheck(r.Context(), selected, policy.Name)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	body, err := protojson.Marshal(check)
	if err != nil {
		publicStorageError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"policy": policy, "healthCheck": json.RawMessage(body)})
}
