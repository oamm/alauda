package api

import (
	"net/http"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

type directCredentialInput struct {
	Username string `json:"username,omitempty"`
	Secret   string `json:"secret"`
}

func directCredentialAuthority(r *http.Request) bool {
	p, ok := auth.PrincipalFromContext(r.Context())
	return ok && p.UserID != "" && p.ApplicationKeyID == "" && p.Role != auth.RoleAutomation &&
		len(p.EnvironmentIDs) == 0 && auth.HasScope(p.Scopes, auth.ScopeAdmin) && secrets.ExecutionAuthority(r.Context()).Execute
}

func (a secretAdmin) healthCredentials(w http.ResponseWriter, r *http.Request) {
	if !directCredentialAuthority(r) {
		adminError(w, storage.ErrAdminPermission)
		return
	}
	if r.TLS == nil {
		publicError(w, 403, "InsecureTransportDenied", "Health check credential management requires HTTPS at Alauda Core.", nil)
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	repo := storage.NewHealthRepository(a.db)
	if r.Method != http.MethodPut {
		configured, revision, err := a.db.DirectHealthCredentialStatus(ctx, id)
		if adminError(w, err) {
			return
		}
		if r.Method == http.MethodDelete && configured {
			if adminError(w, a.db.SetDirectHealthEnvelope(ctx, adminActor(r), id, revision, "")) {
				return
			}
			configured = false
		}
		writeJSON(w, 200, map[string]bool{"configured": configured})
		return
	}
	if !a.runtime.CanManageDirect() {
		publicError(w, 503, "CustodyUnavailable", "Health check credential custody is unavailable.", nil)
		return
	}
	target, err := repo.CredentialConfigurationTarget(ctx, id)
	if adminError(w, err) {
		return
	}
	if owner, err := a.db.CheckAgent(ctx, id); adminError(w, err) {
		return
	} else if owner != "" {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	var input directCredentialInput
	if !decodePublic(w, r, &input) {
		return
	}
	material := health.DirectCredentials{Username: []byte(input.Username), Secret: []byte(input.Secret)}
	defer clear(material.Username)
	defer clear(material.Secret)
	t := health.Target{Check: target.Check, Address: target.Address, Port: target.Port, Path: target.Path, EnvironmentID: target.EnvironmentID, ServiceID: target.ServiceID}
	envelope, err := a.runtime.SealDirect(t, material)
	if err != nil {
		publicError(w, 400, "invalid_credentials", "Review the credential fields and check destination.", nil)
		return
	}
	if !adminError(w, a.db.SetDirectHealthEnvelope(ctx, adminActor(r), id, target.Check.Metadata["_registryRevision"], envelope)) {
		writeJSON(w, 200, map[string]bool{"configured": true})
	}
}
