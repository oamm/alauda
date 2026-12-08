package api

import (
	"context"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
	"net/http"
	"slices"
	"strings"
	"time"
)

const secretGroupsPath = settingsAPI + "/secret-groups"

func (a secretAdmin) registerGroups(route func(string, http.HandlerFunc)) {
	guard := func(f http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			p, ok := auth.PrincipalFromContext(r.Context())
			if !ok || p.UserID == "" || p.ApplicationKeyID != "" || p.Role == auth.RoleAutomation || len(p.EnvironmentIDs) > 0 || !auth.HasScope(p.Scopes, auth.ScopeAdmin) {
				adminError(w, storage.ErrAdminPermission)
				return
			}
			f(w, r)
		}
	}
	route("GET "+secretGroupsPath, guard(func(w http.ResponseWriter, r *http.Request) {
		g, err := a.db.SecretGroups(r.Context())
		if !adminError(w, err) {
			writeJSON(w, 200, map[string]any{"items": g})
		}
	}))
	save := guard(func(w http.ResponseWriter, r *http.Request) {
		var g storage.SecretGroup
		if !adminCollectionDecode(w, r, &g) {
			return
		}
		g.ID = r.PathValue("id")
		g, err := a.db.SaveSecretGroup(r.Context(), adminActor(r), g, r.Method == "DELETE")
		if !adminError(w, err) {
			writeJSON(w, 200, g)
		}
	})
	route("POST "+secretGroupsPath, save)
	route("PUT "+secretGroupsPath+"/{id}", save)
	route("DELETE "+secretGroupsPath+"/{id}", save)
	route("POST "+secretGroupsPath+"/{id}/test", guard(a.testGroup))
	route("POST "+secretGroupsPath+"/test", guard(a.testGroup))
}
func (a secretAdmin) testGroup(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Environment string               `json:"environmentId"`
		References  []string             `json:"referenceIds"`
		Suffix      bool                 `json:"showSuffix"`
		Group       *storage.SecretGroup `json:"group,omitempty"`
	}
	if !adminCollectionDecode(w, r, &input) {
		return
	}
	var g storage.SecretGroup
	var err error
	draft := r.PathValue("id") == ""
	if draft {
		if input.Group == nil || len(input.Group.References) == 0 || len(input.Group.References) > 256 {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		g = *input.Group
		aliases := map[string]bool{}
		for i, ref := range g.References {
			if !secrets.ValidAlias(ref.Alias) || !secrets.ValidLocation(ref.Path, ref.Key) || aliases[ref.Alias] {
				adminError(w, storage.ErrAdminInvalid)
				return
			}
			aliases[ref.Alias] = true
			ref.ProviderID = g.ProviderID
			ref.Reusable = true
			if ref.ID != "" && !strings.HasPrefix(ref.ID, "draft:") {
				old, e := a.db.SecretEntry(r.Context(), ref.ID)
				if e != nil || old.Provider.ID != g.ProviderID || old.Reference.GroupID != g.ID {
					adminError(w, storage.ErrAdminInvalid)
					return
				}
				if !old.Reference.Reusable {
					ref.Reusable = false
					ref.Destination = old.Reference.Destination
				}
			}
			g.References[i] = ref
		}
	} else {
		g, err = a.db.SecretGroup(r.Context(), r.PathValue("id"))
		if adminError(w, err) {
			return
		}
	}
	p, err := a.db.SecretProvider(r.Context(), g.ProviderID)
	if adminError(w, err) {
		return
	}
	profile := a.providerProfile(p)
	adapter, ok := a.runtime.Adapter(p).(*secrets.Infisical)
	if p.Profile == secrets.RuntimeProfileID && a.applicationVerifier != nil {
		adapter = a.applicationVerifier
		ok = true
	}
	type result struct {
		ID      string `json:"id"`
		Alias   string `json:"alias"`
		Status  string `json:"status"`
		Preview string `json:"preview,omitempty"`
	}
	out := []result{}
	known := map[string]bool{}
	for _, ref := range g.References {
		known[ref.ID] = true
	}
	for _, id := range input.References {
		if !known[id] {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
	}
	if input.Environment == "" {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	for _, ref := range g.References {
		if len(input.References) > 0 && !slices.Contains(input.References, ref.ID) {
			continue
		}
		row := result{ID: ref.ID, Alias: ref.Alias}
		switch {
		case !g.Enabled || !p.Enabled || !ref.Enabled:
			row.Status = "Disabled"
		case !ok || adapter == nil:
			row.Status = "Provider unavailable"
		default:
			_, mapped := p.Mapping(input.Environment)
			if !mapped {
				row.Status = "Environment mapping missing"
			} else if !ref.Reusable && ref.Destination.Environment != input.Environment {
				row.Status = "Permission denied"
			} else {
				event := secrets.Event{Actor: adminActor(r).Name, Reference: ref.ID, Provider: p.ID, Environment: input.Environment, Source: "Core", Action: "secret.group.verify", Outcome: "Attempted"}
				if err = a.db.SecretEvent(ctx, event); err != nil {
					adminError(w, err)
					return
				}
				// Recheck group/location/provider before each outbound request and before disclosure.
				stamp := secrets.Entry{Provider: p, Reference: ref}.DefinitionStamp()
				verify := func() error {
					if draft {
						live, e := a.db.SecretProvider(ctx, p.ID)
						if e != nil || !live.Enabled || live.Revision != p.Revision {
							return secrets.Code("SecretAccessDenied")
						}
						return nil
					}
					live, e := a.db.SecretEntry(ctx, ref.ID)
					if e != nil || !live.Reference.Enabled || live.DefinitionStamp() != stamp {
						return secrets.Code("SecretAccessDenied")
					}
					return nil
				}
				callctx := secrets.WithGuard(ctx, verify)
				value, e := adapter.Retrieve(callctx, p, ref, profile, input.Environment)
				row.Status = "Retrieved"
				if e == nil {
					e = verify()
				}
				if e != nil {
					switch secrets.Diagnostic(e) {
					case "SecretNotFound":
						row.Status = "Missing secret"
					case "SecretProviderAuthenticationFailed":
						row.Status = "Authentication failed"
					case "SecretBindingDenied":
						row.Status = "Blocked by network policy"
					case "SecretAccessDenied":
						row.Status = "Permission denied"
					default:
						row.Status = "Provider unavailable"
					}
				} else {
					row.Preview = secrets.MaskPreview(value, input.Suffix)
				}
				clear(value)
				event.Outcome = row.Status
				if err = a.db.SecretEvent(ctx, event); err != nil {
					adminError(w, err)
					return
				}
			}
		}
		out = append(out, row)
	}
	writeJSON(w, 200, map[string]any{"items": out})
}
