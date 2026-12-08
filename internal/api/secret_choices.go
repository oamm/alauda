package api

import (
	"context"
	"errors"
	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/auth"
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
	GroupID             string              `json:"groupId,omitempty"`
	ProviderEnvironment string              `json:"providerEnvironment,omitempty"`
	GroupName           string              `json:"groupName,omitempty"`
	ID                  string              `json:"id"`
	Name                string              `json:"name"`
	Role                string              `json:"role"`
	Stamp               string              `json:"revision"`
	Operation           string              `json:"operation"`
	Provider            string              `json:"provider"`
	Destination         secrets.Destination `json:"destination"`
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
		fields := map[string][]string{}
		var field *health.ConfigurationError
		if errors.As(err, &field) {
			fields[field.Field] = []string{field.Message}
		}
		publicError(w, 400, "validation_failed", err.Error(), fields)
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
		response := map[string]any{"items": items}
		if canListSecretGroups(r.Context()) {
			groups, err := a.db.SecretGroups(r.Context())
			if adminError(w, err) {
				return
			}
			enabled := 0
			for _, group := range groups {
				for _, ref := range group.References {
					if group.Enabled && ref.Enabled {
						enabled++
					}
				}
			}
			response["groupCount"] = len(groups)
			response["enabledReferenceCount"] = enabled
		}
		writeJSON(w, 200, response)
	}
}
func canListSecretGroups(ctx context.Context) bool {
	p, _ := auth.PrincipalFromContext(ctx)
	return p.UserID != "" && p.ApplicationKeyID == "" && p.Role != auth.RoleAutomation && len(p.EnvironmentIDs) == 0 && auth.HasScope(p.Scopes, auth.ScopeAdmin)
}

func (a secretAdmin) matchingChoices(r *http.Request, t health.Target) ([]referenceChoice, error) {
	entries, err := a.db.CandidateSecretEntries(r.Context(), t.EnvironmentID, t.ServiceID)
	if err != nil {
		return nil, err
	}
	items := []referenceChoice{}
	for _, entry := range entries {
		if entry.Reference.Reusable {
			if !canListSecretGroups(r.Context()) {
				continue
			}
			dest, e := a.runtime.CredentialChoiceDestination(t)
			if e != nil {
				continue
			}
			profile := a.providerProfile(entry.Provider)
			projected, e := entry.ForConsumption(dest, "credential", profile)
			if e != nil || projected.Authorize(profile, dest) != nil {
				continue
			}
			g, e := a.db.SecretGroup(r.Context(), entry.Reference.GroupID)
			if e != nil {
				return nil, e
			}
			if !g.Enabled {
				continue
			}
			remote, _ := entry.Provider.Mapping(dest.Environment)
			for _, role := range []string{"credential", "username"} {
				if role == "username" && !(dest.Operation == "RedisPing" || dest.Operation == "PostgresSelectOne" || dest.Operation == "HttpsBasic") {
					continue
				}
				items = append(items, referenceChoice{GroupID: g.ID, GroupName: g.Name, ProviderEnvironment: remote, ID: entry.Reference.ID, Name: entry.Reference.Alias, Role: role, Stamp: entry.DefinitionStamp(), Operation: dest.Operation, Provider: entry.Provider.Name, Destination: dest})
			}
			continue
		}
		dest, err := a.runtime.CredentialDestination(t, entry.Reference)
		if err == nil && entry.Authorize(a.runtime.Profile(entry.Provider), dest) == nil {
			ref := entry.Reference
			items = append(items, referenceChoice{ID: ref.ID, Name: ref.Name, Role: ref.Role, Stamp: ref.Approval, Operation: dest.Operation, Provider: entry.Provider.Name, Destination: dest})
		}
	}
	return items, nil
}
func (a secretAdmin) testDraft(w http.ResponseWriter, r *http.Request) {
	var input providerInput
	if !decodeProviderInput(w, r, &input) {
		return
	}
	p := input.Provider
	if !a.providerDefaults(w, r, &p) {
		return
	}
	profile := a.prepareProfile(&p)
	if !a.prepareProvider(w, r, &p, profile, &input) {
		return
	}
	ctx := a.providerDraftContext(r.Context(), p, input.Credentials)
	if input.Credentials != nil {
		p.Enabled = true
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
