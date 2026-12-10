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
	return !health.UsesCredentials(c) || secrets.ExecutionAuthority(ctx).Execute
}

type referenceChoice struct {
	MappingID             string              `json:"mappingId,omitempty"`
	GroupID               string              `json:"groupId,omitempty"`
	ProviderEnvironment   string              `json:"providerEnvironment,omitempty"`
	SecretName            string              `json:"secretName,omitempty"`
	SecretPath            string              `json:"secretPath,omitempty"`
	EnvironmentScope      []string            `json:"environmentScope,omitempty"`
	GroupEnvironmentScope []string            `json:"groupEnvironmentScope,omitempty"`
	GroupName             string              `json:"groupName,omitempty"`
	ID                    string              `json:"id"`
	Name                  string              `json:"name"`
	Role                  string              `json:"role"`
	Stamp                 string              `json:"revision"`
	Operation             string              `json:"operation"`
	Provider              string              `json:"provider"`
	Destination           secrets.Destination `json:"destination"`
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
	check := &v1.HealthCheck{InstanceId: in.InstanceID, EndpointId: in.EndpointID, ExecutionEnvironmentId: in.ExecutionEnvironmentID, DirectTarget: in.DirectTarget.target(), Type: typ, Metadata: in.Metadata}
	target, err := storage.NewHealthRepository(a.db).ResolveHealthTarget(r.Context(), check, true)
	if adminError(w, err) {
		return
	}
	t := health.Target{Check: target.Check, Address: target.Address, Port: target.Port, Path: target.Path, ServiceID: target.ServiceID, EnvironmentID: target.EnvironmentID, Source: in.ExecutionSource}
	items, err := a.matchingChoices(r, t)
	if !adminError(w, err) {
		writeJSON(w, 200, map[string]any{"items": items})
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
	var groups []storage.SecretGroup
	if canListSecretGroups(r.Context()) {
		groups, err = a.db.SecretGroups(r.Context())
		if err != nil {
			return nil, err
		}
	}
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
			if e != nil || entry.Reference.Source != "Local" && projected.Authorize(profile, dest) != nil ||
				entry.Reference.Source == "Local" && a.runtime.DirectCustody == nil {
				continue
			}
			remote, _ := entry.Provider.Mapping(dest.Environment)
			provider := entry.Provider.Name
			if entry.Reference.Source == "Local" {
				provider = "Local"
			}
			add := func(candidate secrets.Entry, groupName, name string, groupScope []string) {
				for _, role := range []string{"credential", "username"} {
					if role == "username" && !(dest.Operation == "RedisPing" || dest.Operation == "PostgresSelectOne" || dest.Operation == "HttpsBasic") {
						continue
					}
					items = append(items, referenceChoice{GroupID: candidate.Reference.GroupID, MappingID: candidate.Reference.MappingID, GroupName: groupName, ProviderEnvironment: remote, SecretName: candidate.Reference.Key, SecretPath: candidate.Reference.Path, EnvironmentScope: candidate.Reference.Scope(), GroupEnvironmentScope: groupScope, ID: candidate.Reference.ID, Name: name, Role: role, Stamp: candidate.DefinitionStamp(), Operation: dest.Operation, Provider: provider, Destination: dest})
				}
			}
			add(entry, "", entry.Reference.Name, nil)
			for _, group := range groups {
				if !group.Enabled || !secrets.ScopeAllows(group.Scope(), dest.Environment) {
					continue
				}
				for _, member := range group.References {
					if member.ID == entry.Reference.ID {
						candidate := entry
						candidate.Reference.GroupID, candidate.Reference.MappingID = group.ID, member.MappingID
						add(candidate, group.Name, member.Alias, group.Scope())
					}
				}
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
