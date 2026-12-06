package api

import (
	"github.com/company/service-registry/internal/auth"
	"net/http"
)

// The caller has resolved both keys to live IDs and checked the credential's environment scope.
func (a *publicContractAPI) authorizeRegistryWriter(w http.ResponseWriter, r *http.Request, serviceID, environmentID string) bool {
	principal, ok := auth.PrincipalFromContext(r.Context())
	if !ok {
		publicError(w, 401, "authentication_required", "Authenticated identity required.", nil)
		return false
	}
	if principal.ApplicationKeyID == "" && principal.Role != auth.RoleAutomation {
		return true
	}
	for _, binding := range a.registryWriters {
		if principal.ApplicationKeyID != "" && principal.ApplicationKeyID == binding.ApplicationKeyID && serviceID == binding.ServiceID && environmentID == binding.EnvironmentID {
			return true
		}
	}
	publicError(w, http.StatusForbidden, "permission_denied", "Registry writer is not assigned to this service and environment.", nil)
	return false
}
