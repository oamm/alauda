package api

import (
	"net/http"
	"strconv"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
)

type networkAuthorizationInput struct {
	PolicyVersion        string                  `json:"policyVersion"`
	Networks             []health.ManagedNetwork `json:"networks"`
	AllowPublicHostnames bool                    `json:"allowPublicHostnames"`
	Confirmed            bool                    `json:"confirmed"`
}

func (a *administration) saveNetworkAuthorization(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.PrincipalFromContext(r.Context())
	if !auth.HasScope(p.Scopes, auth.ScopeAdmin) {
		adminError(w, storage.ErrAdminPermission)
		return
	}
	if a.executor.NetworkBootstrap().Deployment.ManagementMode != health.RuntimeManaged {
		adminError(w, storage.ErrAdminProtected)
		return
	}
	if _, err := a.executor.CurrentNetworkPolicy(r.Context()); adminError(w, err) {
		return
	}
	var input networkAuthorizationInput
	r.Body = http.MaxBytesReader(w, r.Body, 512<<10)
	if !decodePublic(w, r, &input) {
		return
	}
	if input.Networks == nil {
		publicError(w, 400, "validation_failed", "Supply the complete networks collection; use [] for an intentionally empty list.", nil)
		return
	}
	version, err := strconv.ParseInt(input.PolicyVersion, 10, 64)
	if err != nil {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	if err = a.db.SaveNetworkAuthorization(r.Context(), adminActor(r), version, a.executor.DeploymentFingerprint(), input.Networks, input.AllowPublicHostnames, input.Confirmed); adminError(w, err) {
		return
	}
	a.networkConfiguration(w, r)
}
