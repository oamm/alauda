package api

import (
	"context"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
	"net/http"
	"strings"
)

func canRunCheck(ctx context.Context, c *v1.HealthCheck) bool {
	return c.Metadata["authenticationMode"] != "ExternalSecretProvider" || c.Metadata[health.ObjectiveKey] != health.OperationalObjective || secrets.ExecutionAuthority(ctx).Execute
}

type referenceChoice struct {
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	Role        string              `json:"role"`
	Stamp       string              `json:"revision"`
	Operation   string              `json:"operation"`
	Provider    string              `json:"provider"`
	Destination secrets.Destination `json:"destination"`
}

func (a secretAdmin) choices(w http.ResponseWriter, r *http.Request) {
	var in healthPreviewInput
	if !adminDecode(w, r, &in) {
		return
	}
	typ := v1.HealthCheckType(v1.HealthCheckType_value[in.Type])
	if typ == 0 {
		typ = health.ParseProviderType(strings.ToLower(in.Type))
	}
	if err := health.ValidateConfiguration(typ, in.Metadata); err != nil {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	target, svc, err := storage.NewHealthRepository(a.db).PreviewHealthTarget(r.Context(), in.InstanceID, in.EndpointID)
	if adminError(w, err) {
		return
	}
	target.Check.Type = typ
	target.Check.Metadata = in.Metadata
	t := health.Target{Check: target.Check, Address: target.Address, Port: target.Port, Path: target.Path, ServiceID: svc, EnvironmentID: target.EnvironmentID, Source: in.ExecutionSource}
	items, err := a.matchingChoices(r, t)
	if !adminError(w, err) {
		writeJSON(w, 200, map[string]any{"items": items})
	}
}
func (a secretAdmin) matchingChoices(r *http.Request, t health.Target) ([]referenceChoice, error) {
	entries, err := a.db.CandidateSecretEntries(r.Context(), t.EnvironmentID, t.ServiceID)
	if err != nil {
		return nil, err
	}
	items := []referenceChoice{}
	for _, entry := range entries {
		dest, err := a.runtime.CredentialDestination(t, entry.Reference)
		if err == nil && entry.Authorize(a.runtime.Profiles[entry.Provider.Profile], dest) == nil {
			ref := entry.Reference
			items = append(items, referenceChoice{ref.ID, ref.Name, ref.Role, ref.Approval, dest.Operation, entry.Provider.Name, dest})
		}
	}
	return items, nil
}
func (a secretAdmin) testDraft(w http.ResponseWriter, r *http.Request) {
	var input providerInput
	if !adminDecode(w, r, &input) {
		return
	}
	p := input.Provider
	profile := a.runtime.Profiles[p.Profile]
	if !a.prepareProvider(w, r, &p, profile, input.Credentials) {
		return
	}
	ctx := r.Context()
	if profile.Direct && p.ID != "" {
		ctx = secrets.WithGuard(ctx, func() error {
			live, err := a.db.SecretProvider(r.Context(), p.ID)
			if err != nil || live.Revision != p.Revision {
				return secrets.Code("SecretBindingRevisionMismatch")
			}
			return nil
		})
	}
	if input.Credentials != nil {
		ctx = secrets.WithDraftCredentials(ctx, *input.Credentials)
	}
	actor := adminActor(r)
	event := secrets.Event{Actor: actor.Name, ExecutionID: actor.CorrelationID, Provider: "draft", Environment: p.Environment, Source: "Core", Action: "secret.provider.test", Outcome: "Attempted"}
	if adminError(w, a.db.SecretEvent(r.Context(), event)) {
		return
	}
	result := a.verifyProvider(ctx, p)
	event.Outcome = result.Result
	if !adminError(w, a.db.SecretEvent(r.Context(), event)) {
		writeJSON(w, 200, result)
	}
}
