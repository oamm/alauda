package api

import (
	"errors"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
	"net/http"
	"slices"
	"strings"
)

const providersPath = settingsAPI + "/secret-providers"
const referencesPath = settingsAPI + "/secret-references"
const bindingsPath = settingsAPI + "/secret-bindings"

type secretAdmin struct {
	db      *storage.Database
	runtime *health.CredentialRuntime
}

func registerSecretAdministration(mux *http.ServeMux, db *storage.Database, runtime *health.CredentialRuntime) {
	a := secretAdmin{db, runtime}
	route := func(pattern string, f http.HandlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			p, ok := auth.PrincipalFromContext(r.Context())
			if !ok || len(p.EnvironmentIDs) > 0 || !auth.HasScope(p.Scopes, auth.RequiredScope(r.Method, r.URL.Path)) {
				publicError(w, 403, "permission_denied", "An authorized administrative identity is required.", nil)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			f(w, r)
		})
	}
	route("GET "+providersPath+"/profiles", a.profiles)
	route("POST "+providersPath+"/test", a.testDraft)
	route("POST "+bindingsPath+"/choices", a.choices)
	for _, base := range []string{providersPath, referencesPath} {
		route("GET "+base, a.list)
		for _, pattern := range []string{"POST " + base, "PUT " + base + "/{id}", "DELETE " + base + "/{id}"} {
			route(pattern, a.save)
		}
	}
	route("POST "+providersPath+"/{id}/test", a.test)
	route("POST "+referencesPath+"/{id}/test", a.test)
	route("POST "+referencesPath+"/{id}/approve", a.save)
	route("GET "+referencesPath+"/{id}/usages", a.usages)
	route("GET "+providersPath+"/{id}/usages", a.providerUsages)
	route("GET "+bindingsPath+"/{id}", a.binding)
	route("PUT "+bindingsPath+"/{id}", a.binding)
	route("DELETE "+bindingsPath+"/{id}", a.binding)
}
func (a secretAdmin) profiles(w http.ResponseWriter, r *http.Request) {
	items := []secrets.Profile{}
	for _, p := range a.runtime.Profiles {
		items = append(items, p)
	}
	slices.SortFunc(items, func(a, b secrets.Profile) int { return strings.Compare(a.ID, b.ID) })
	p, _ := auth.PrincipalFromContext(r.Context())
	caps := []string{}
	for _, cap := range auth.AdministrationCapabilities {
		if auth.HasScope(p.Scopes, cap) {
			caps = append(caps, string(cap))
		}
	}
	adapters := map[string]secrets.Capabilities{}
	for id, adapter := range a.runtime.Adapters {
		adapters[id] = adapter.Capabilities()
	}
	writeJSON(w, 200, map[string]any{"items": items, "capabilities": caps, "providerCapabilities": adapters})
}
func (a secretAdmin) list(w http.ResponseWriter, r *http.Request) {
	size, offset, ok := adminPage(w, r)
	if !ok {
		return
	}
	refs := r.URL.Path == referencesPath
	q := r.URL.Query()
	if (q.Get("type") != "" && q.Get("type") != "Infisical") || (q.Get("source") != "" && q.Get("source") != "Core") {
		writeJSON(w, 200, adminItems([]any{}, size, offset))
		return
	}
	ids, err := a.db.SecretIDs(r.Context(), refs, offset, size+1, q.Get("search"), q.Get("environment"), q.Get("status"), q.Get("provider"))
	if adminError(w, err) {
		return
	}
	out := []any{}
	for _, id := range ids {
		if refs {
			e, err := a.db.SecretEntry(r.Context(), id)
			if adminError(w, err) {
				return
			}
			if e.Authorize(a.runtime.Profiles[e.Provider.Profile], e.Reference.Destination) != nil {
				e.Reference.Approval = ""
			}
			if err := a.db.QueryRow(r.Context(), "SELECT COUNT(*) FROM health_secret_bindings WHERE credential_id=? OR username_id=?", id, id).Scan(&e.Reference.UsedBy); adminError(w, err) {
				return
			}
			out = append(out, e.Reference)
		} else {
			p, err := a.db.SecretProvider(r.Context(), id)
			if adminError(w, err) {
				return
			}
			out = append(out, p)
		}
	}
	writeJSON(w, 200, adminItems(out, size, offset))
}
func (a secretAdmin) save(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	del := r.Method == "DELETE"
	actor := adminActor(r)
	if strings.HasPrefix(r.URL.Path, providersPath) {
		var p secrets.Provider
		if !adminDecode(w, r, &p) {
			return
		}
		if p.ID != "" && p.ID != id {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		p.ID = id
		if !del {
			if err := a.db.ValidateNetworkScope(ctx, p.Environment, health.All); adminError(w, err) {
				return
			}
		}
		out, err := a.db.SaveSecretProvider(ctx, actor, p, a.runtime.Profiles[p.Profile], del)
		if !adminError(w, err) {
			writeJSON(w, 200, out)
		}
		return
	}
	var ref secrets.Reference
	if !adminDecode(w, r, &ref) {
		return
	}
	if ref.ID != "" && ref.ID != id {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	ref.ID = id
	action := "update"
	var profile secrets.Profile
	if del {
		action = "delete"
	} else {
		providerID := ref.ProviderID
		if strings.HasSuffix(r.URL.Path, "/approve") {
			action = "approve"
			entry, err := a.db.SecretEntry(ctx, id)
			if adminError(w, err) {
				return
			}
			providerID = entry.Provider.ID
		}
		p, err := a.db.SecretProvider(ctx, providerID)
		if adminError(w, err) {
			return
		}
		profile = a.runtime.Profiles[p.Profile]
	}
	out, err := a.db.SaveSecretReference(ctx, actor, ref, profile, action)
	if !adminError(w, err) {
		writeJSON(w, 200, out)
	}
}
func (a secretAdmin) usages(w http.ResponseWriter, r *http.Request) {
	items, err := a.db.SecretUsages(r.Context(), r.PathValue("id"))
	if !adminError(w, err) {
		writeJSON(w, 200, map[string]any{"items": items})
	}
}
func (a secretAdmin) test(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision int64 `json:"revision"`
	}
	if !adminDecode(w, r, &in) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	actor := adminActor(r)
	var err error
	if strings.HasPrefix(r.URL.Path, providersPath) {
		p, e := a.db.SecretProvider(ctx, id)
		if adminError(w, e) {
			return
		}
		if p.Revision != in.Revision {
			adminError(w, storage.ErrAdminConflict)
			return
		}
		adapter := a.runtime.Adapters[p.Profile]
		if adapter == nil {
			err = secrets.Code("AuthenticationProfileUnavailable")
		} else {
			guarded := secrets.WithGuard(ctx, func() error {
				live, err := a.db.SecretProvider(ctx, p.ID)
				if err != nil || !live.Enabled || live.Revision != p.Revision {
					return secrets.Code("SecretBindingRevisionMismatch")
				}
				return nil
			})
			err = adapter.Verify(guarded, p, a.runtime.Profiles[p.Profile])
		}
		status := "Connected"
		if err != nil {
			status = string(secrets.Diagnostic(err))
		}
		if adminError(w, a.db.VerifySecretProvider(ctx, actor, p, status)) {
			return
		}
	} else {
		principal, _ := auth.PrincipalFromContext(ctx)
		if !auth.HasScope(principal.Scopes, "secrets.use") {
			adminError(w, storage.ErrAdminPermission)
			return
		}
		entry, e := a.db.SecretEntry(ctx, id)
		if adminError(w, e) {
			return
		}
		if entry.Reference.Revision != in.Revision {
			adminError(w, storage.ErrAdminConflict)
			return
		}
		profile := a.runtime.Profiles[entry.Provider.Profile]
		err = entry.Authorize(profile, entry.Reference.Destination)
		event := secrets.Event{Actor: actor.Name, ExecutionID: actor.CorrelationID, Provider: entry.Provider.ID, Reference: id, Source: "Core", Service: entry.Reference.Destination.Service, Environment: entry.Provider.Environment, Action: "secret.access.test", Outcome: "Attempted"}
		if adminError(w, a.db.SecretEvent(ctx, event)) {
			return
		}
		if err == nil {
			adapter := a.runtime.Adapters[profile.ID]
			if adapter == nil {
				err = secrets.Code("AuthenticationProfileUnavailable")
			} else {
				var value []byte
				guarded := secrets.WithGuard(ctx, func() error {
					live, err := a.db.SecretEntry(ctx, id)
					if err != nil || live.Reference.Approval != entry.Reference.Approval {
						return secrets.Code("SecretBindingRevisionMismatch")
					}
					return live.Authorize(profile, entry.Reference.Destination)
				})
				value, err = adapter.Resolve(guarded, entry, profile)
				clear(value)
			}
		}
		event.Outcome = "Passed"
		if err != nil {
			event.Outcome = string(secrets.Diagnostic(err))
		}
		if adminError(w, a.db.SecretEvent(ctx, event)) {
			return
		}
	}
	status := "Passed"
	if err != nil {
		status = string(secrets.Diagnostic(err))
	}
	writeJSON(w, 200, map[string]string{"result": status})
}
func (a secretAdmin) binding(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	current, err := a.db.SecretBinding(ctx, id)
	stale := errors.Is(err, secrets.Code("SecretBindingRevisionMismatch"))
	if !stale && adminError(w, err) {
		return
	}
	if r.Method == "DELETE" {
		var input struct {
			Revision string `json:"revision"`
		}
		if !adminDecode(w, r, &input) {
			return
		}
		if !adminError(w, a.db.SaveSecretBinding(ctx, adminActor(r), secrets.Binding{CheckID: id}, input.Revision, true)) {
			writeJSON(w, 200, map[string]string{"authenticationMode": "None"})
		}
		return
	}
	target, err := storage.NewHealthRepository(a.db).CredentialConfigurationTarget(ctx, id)
	if adminError(w, err) {
		return
	}
	t := health.Target{Check: target.Check, Address: target.Address, Port: target.Port, Path: target.Path, ServiceID: target.ServiceID, EnvironmentID: target.EnvironmentID, Source: "Core"}
	if r.Method == "GET" {
		choices, err := a.matchingChoices(r, t)
		if adminError(w, err) {
			return
		}
		stale = stale || current.CheckID != "" && a.runtime.ValidateMapping(ctx, t, current) != nil
		var updated string
		if err := a.db.QueryRow(ctx, "SELECT updated_at FROM health_checks WHERE id=? AND deleted_at IS NULL", id).Scan(&updated); adminError(w, err) {
			return
		}
		writeJSON(w, 200, map[string]any{"binding": current, "stale": stale, "choices": choices, "configurationRevision": health.CredentialFingerprint(t), "checkUpdatedAt": updated})
		return
	}
	if !secrets.ExecutionAuthority(ctx).Execute {
		adminError(w, storage.ErrAdminPermission)
		return
	}
	var input secrets.Binding
	if !adminDecode(w, r, &input) {
		return
	}
	if input.Updated == "" {
		adminError(w, storage.ErrAdminConflict)
		return
	}
	input.CheckID = id
	if err = a.runtime.ValidateMapping(ctx, t, input); err != nil {
		publicError(w, 409, string(secrets.Diagnostic(err)), "Review the current check, scope and approved references.", nil)
		return
	}
	if !adminError(w, a.db.SaveSecretBinding(ctx, adminActor(r), input, input.Revision, false)) {
		writeJSON(w, 200, map[string]string{"authenticationMode": "ExternalSecretProvider"})
	}
}
