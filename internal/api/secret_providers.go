package api

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

const providersPath = settingsAPI + "/secret-providers"
const referencesPath = settingsAPI + "/secret-references"
const bindingsPath = settingsAPI + "/secret-bindings"

type secretAdmin struct {
	db                  *storage.Database
	runtime             *health.CredentialRuntime
	catalog             []deploymentProfile
	executor            *health.Executor
	resolution          bool
	custody             *secrets.Custody
	protection          providerCustody
	applicationVerifier *secrets.Infisical
}

func registerSecretAdministration(mux *http.ServeMux, db *storage.Database, runtime *health.CredentialRuntime, catalog []deploymentProfile, executor *health.Executor, resolution bool, protection providerCustody, verifier *secrets.Infisical) {
	a := secretAdmin{db: db, runtime: runtime, catalog: catalog, executor: executor, resolution: resolution, custody: protection.key, protection: protection, applicationVerifier: verifier}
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
	a.registerGroups(route)
	a.registerCache(route)
	for _, method := range []string{"GET", "PUT", "DELETE"} {
		route(method+" /api/v1/security/health-credentials/{id}", a.healthCredentials)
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
	route("DELETE "+providersPath+"/{id}/credentials", a.removeCredentials)
	route("GET "+credentialManagementPath, a.credentialManagement)
	route("PUT "+credentialManagementPath, a.credentialManagement)
	route("POST "+referencesPath+"/{id}/test", a.test)
	route("POST "+referencesPath+"/{id}/approve", a.save)
	route("GET "+referencesPath+"/{id}/usages", a.usages)
	route("GET "+providersPath+"/{id}/usages", a.providerUsages)
	route("GET "+bindingsPath+"/{id}", a.binding)
	route("PUT "+bindingsPath+"/{id}", a.binding)
	route("DELETE "+bindingsPath+"/{id}", a.binding)
}

func (a secretAdmin) providerProfile(p secrets.Provider) secrets.Profile {
	if a.protection.runtime && p.Profile == secrets.RuntimeProfileID {
		return p.ApplicationProfile()
	}
	return a.runtime.Profiles[p.Profile]
}

func (a secretAdmin) prepareProfile(p *secrets.Provider) secrets.Profile {
	p.NormalizeMappings()
	if p.Path == "" {
		p.Path = "/"
	}
	if p.CredentialSource == "Direct" && p.Profile == "" {
		p.Profile = secrets.RuntimeProfileID
	}
	return a.providerProfile(*p)
}
func (a secretAdmin) profiles(w http.ResponseWriter, r *http.Request) {
	items, direct := []deploymentProfile{}, []deploymentProfile{}
	catalog := append([]deploymentProfile{}, a.catalog...)
	for i, row := range catalog {
		if row.Usable {
			if row.Direct {
				if r.TLS != nil {
					direct = append(direct, row)
				} else {
					catalog[i].Usable = false
					catalog[i].Status, catalog[i].Reason = "Unavailable", "SecureTransportRequired"
				}
			} else if a.runtime.Profiles[row.ID].CredentialsConfigured() {
				items = append(items, row)
			} else {
				catalog[i].Usable = false
				catalog[i].Status, catalog[i].Reason = "Unavailable", "MissingCredentials"
			}
		}
	}
	status := "Not configured"
	if len(catalog) > 0 {
		status = "Disabled"
		if len(items)+len(direct) > 0 {
			status = "Configured"
		} else if slices.ContainsFunc(catalog, func(p deploymentProfile) bool { return p.Status == "Invalid configuration" }) {
			status = "Invalid configuration"
		} else if slices.ContainsFunc(catalog, func(p deploymentProfile) bool { return p.Status == "Unavailable" }) {
			status = "Unavailable"
		}
	}
	p, _ := auth.PrincipalFromContext(r.Context())
	caps := []string{}
	for _, cap := range auth.AdministrationCapabilities {
		if auth.HasScope(p.Scopes, cap) {
			caps = append(caps, string(cap))
		}
	}
	adapters := map[string]secrets.Capabilities{}
	for _, p := range append(append([]deploymentProfile{}, items...), direct...) {
		adapters[p.ID] = a.runtime.Adapters[p.ID].Capabilities()
	}
	var management credentialCapabilities
	if a.db != nil {
		var err error
		management, err = a.credentialCapabilities(r)
		if adminError(w, err) {
			return
		}
	}
	writeJSON(w, 200, map[string]any{"items": items, "directProfiles": direct, "profiles": catalog, "resolutionEnabled": a.resolution, "status": status, "capabilities": caps, "providerCapabilities": adapters, "credentialManagement": management})
}
func (a secretAdmin) list(w http.ResponseWriter, r *http.Request) {
	size, offset, ok := adminPage(w, r)
	if !ok {
		return
	}
	refs := r.URL.Path == referencesPath
	q := r.URL.Query()
	source := q.Get("source")
	if (q.Get("type") != "" && q.Get("type") != "Infisical") || !refs && source != "" && source != "Core" || refs && source != "" && source != "Local" && source != "External" {
		writeJSON(w, 200, adminItems([]any{}, size, offset))
		return
	}
	ids, err := a.db.SecretIDs(r.Context(), refs, offset, size+1, q.Get("search"), q.Get("environment"), q.Get("status"), q.Get("provider"), source)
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
			if !e.Reference.Reusable && e.Authorize(a.providerProfile(e.Provider), e.Reference.Destination) != nil {
				e.Reference.Approval = ""
			}
			if err := a.db.QueryRow(r.Context(), `SELECT
				(SELECT COUNT(*) FROM health_secret_bindings WHERE credential_id=? OR username_id=?)
				+(SELECT COUNT(*) FROM secret_group_members WHERE secret_id=?)`, id, id, id).Scan(&e.Reference.UsedBy); adminError(w, err) {
				return
			}
			view := e.Reference
			if view.Source == "" {
				view.Source = "External"
			}
			if view.Environment == "" {
				view.Environment = view.Destination.Environment
			}
			out = append(out, struct {
				secrets.Reference
				ProviderName string `json:"providerName,omitempty"`
			}{view, e.Provider.Name})
		} else {
			p, err := a.db.SecretProvider(r.Context(), id)
			if adminError(w, err) {
				return
			}
			if err := a.db.QueryRow(r.Context(), "SELECT COUNT(*) FROM secret_references WHERE provider_id=?", id).Scan(&p.ReferenceCount); adminError(w, err) {
				return
			}
			out = append(out, a.providerView(p))
		}
	}
	page := adminItems(out, size, offset)
	if refs {
		var total, local int
		if err := a.db.QueryRow(r.Context(), "SELECT COUNT(*),COUNT(CASE WHEN provider_id IS NULL THEN 1 END) FROM secret_references").Scan(&total, &local); adminError(w, err) {
			return
		}
		page["summary"] = map[string]int{"total": total, "local": local, "external": total - local}
	}
	writeJSON(w, 200, page)
}
func (a secretAdmin) save(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id := r.PathValue("id")
	del := r.Method == "DELETE"
	actor := adminActor(r)
	if strings.HasPrefix(r.URL.Path, providersPath) {
		var input providerInput
		if !decodeProviderInput(w, r, &input) {
			return
		}
		p := input.Provider
		if p.ID != "" && p.ID != id {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		p.ID = id
		if !del && !a.providerDefaults(w, r, &p) {
			return
		}
		profile := a.prepareProfile(&p)
		var seal func(secrets.Provider) (string, error)
		if !del {
			if id != "" && !p.Enabled && input.Credentials == nil && (!p.Valid(profile) || profile.Direct && a.custody == nil || !profile.Direct && !profile.CredentialsConfigured()) {
				// Keep the disable operation available after a profile or key is withdrawn.
				live, err := a.db.SecretProvider(ctx, id)
				if adminError(w, err) {
					return
				}
				if p.Revision != live.Revision || input.Mappings != nil && !slices.Equal(p.Mappings, live.Mappings) {
					adminError(w, storage.ErrAdminConflict)
					return
				}
				p = live
				p.Enabled = false
			} else {
				if !a.prepareProvider(w, r, &p, profile, &input) {
					return
				}
				if blocked, diagnostics := a.blockedProviderEnvironments(ctx, p); len(blocked) > 0 {
					publicError(w, 403, "SecretBindingDenied", "The effective network policy rejected the provider connection. Review the affected environments and policy diagnostics.", blockedMappingFields(blocked, diagnostics))
					return
				}
				if input.Credentials != nil {
					status, ok := a.verifyProviderWrite(w, r, p, *input.Credentials)
					if !ok {
						return
					}
					p.CredentialVerification = status
					seal = func(saved secrets.Provider) (string, error) {
						return a.custody.Seal(saved, profile, *input.Credentials)
					}
				}
			}
		} else if input.Credentials != nil {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		out, err := a.db.SaveSecretProviderWithCredentials(ctx, actor, p, profile, del, seal)
		if !adminError(w, err) {
			a.runtime.Cache.ForgetProvider(out.ID, p.Revision+1)
			writeJSON(w, 200, a.providerView(out))
		}
		return
	}
	var request struct {
		secrets.Reference
		Value *string `json:"value,omitempty"`
	}
	if !adminDecode(w, r, &request) {
		return
	}
	ref := request.Reference
	if ref.ID != "" && ref.ID != id {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	ref.ID = id
	if !del && ref.Source != "" && !strings.HasSuffix(r.URL.Path, "/approve") {
		a.saveRegisteredSecret(w, r, ref, request.Value)
		return
	}
	if request.Value != nil {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	if ref.Reusable || ref.GroupID != "" {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	if id != "" {
		existing, e := a.db.SecretEntry(ctx, id)
		if adminError(w, e) {
			return
		}
		if existing.Reference.Reusable && !del {
			publicError(w, 409, "registered_secret", "Use registered secret fields to edit this definition.", nil)
			return
		}
	}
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
		profile = a.providerProfile(p)
		if profile.Direct && (ref.Enabled || action == "approve") {
			if _, err := a.custody.Open(p, profile); err != nil {
				publicError(w, 422, "ProviderCredentialsUnavailable", "The provider credentials are unavailable.", nil)
				return
			}
		}
	}
	out, err := a.db.SaveSecretReference(ctx, actor, ref, profile, action)
	if !adminError(w, err) {
		a.runtime.Cache.ForgetDefinition(out.ID, ref.Revision+1)
		writeJSON(w, 200, out)
	}
}
func (a secretAdmin) usages(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	items, err := a.db.SecretUsages(ctx, id)
	if adminError(w, err) {
		return
	}
	if !canListSecretGroups(ctx) {
		writeJSON(w, 200, map[string]any{"items": items})
		return
	}
	rows, err := a.db.Query(ctx, "SELECT g.name FROM secret_group_members m JOIN secret_groups g ON g.id=m.group_id WHERE m.secret_id=? ORDER BY g.name,g.id", id)
	if adminError(w, err) {
		return
	}
	defer rows.Close()
	groups := []string{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); adminError(w, err) {
			return
		}
		groups = append(groups, name)
	}
	if adminError(w, rows.Err()) {
		return
	}
	rows.Close()
	checks := []map[string]string{}
	rows, err = a.db.Query(ctx, `SELECT DISTINCT h.id,h.name,scope.service_name,scope.environment_name
		FROM health_secret_bindings b JOIN health_checks h ON h.id=b.check_id JOIN health_check_scope scope ON scope.check_id=h.id
		WHERE b.credential_id=? OR b.username_id=? ORDER BY h.name,h.id`, id, id)
	if adminError(w, err) {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var checkID, name, service, environment string
		if err := rows.Scan(&checkID, &name, &service, &environment); adminError(w, err) {
			return
		}
		checks = append(checks, map[string]string{"id": checkID, "name": name, "service": service, "environment": environment})
	}
	if !adminError(w, rows.Err()) {
		writeJSON(w, 200, map[string]any{"items": items, "groups": groups, "checks": checks})
	}
}
func (a secretAdmin) test(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Revision    int64  `json:"revision"`
		Environment string `json:"environmentId,omitempty"`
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
		if p.CredentialSource == "Direct" && !requireProviderHTTPS(w, r) {
			return
		}
		guarded := secrets.WithGuard(ctx, func() error {
			live, err := a.db.SecretProvider(ctx, p.ID)
			if err != nil || !live.Enabled || live.Revision != p.Revision {
				return secrets.Code("SecretBindingRevisionMismatch")
			}
			return nil
		})
		result := a.verifyProvider(guarded, p)
		status := providerVerification(result.Result)
		if !adminError(w, a.db.VerifySecretProvider(ctx, actor, p, status)) {
			writeJSON(w, 200, result)
		}
		return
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
		if entry.Reference.Reusable {
			if (entry.Reference.Source == "Local" || entry.Provider.CredentialSource == "Direct") && !requireProviderHTTPS(w, r) {
				return
			}
			status, err := a.verifyRegisteredSecret(r, entry, in.Environment)
			if !adminError(w, err) {
				writeJSON(w, 200, map[string]string{"result": status})
			}
			return
		}
		if entry.Provider.CredentialSource == "Direct" && !requireProviderHTTPS(w, r) {
			return
		}
		profile := a.runtime.Profile(entry.Provider)
		err = entry.Authorize(profile, entry.Reference.Destination)
		event := secrets.Event{Actor: actor.Name, ExecutionID: actor.CorrelationID, Provider: entry.Provider.ID, Reference: id, Source: "Core", Service: entry.Reference.Destination.Service, Environment: entry.Reference.Destination.Environment, Action: "secret.access.test", Outcome: "Attempted"}
		if adminError(w, a.db.SecretEvent(ctx, event)) {
			return
		}
		if err == nil {
			adapter := a.runtime.Adapter(entry.Provider)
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
			a.runtime.Cache.ForgetBinding(input.Revision)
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
	selected, selectErr := a.db.SecretEntry(ctx, input.CredentialID, input.GroupID)
	if selectErr != nil {
		adminError(w, selectErr)
		return
	}
	usernameReusable := false
	if input.UsernameID != "" {
		username, err := a.db.SecretEntry(ctx, input.UsernameID, input.UsernameGroupID)
		if adminError(w, err) {
			return
		}
		usernameReusable = username.Reference.Reusable
	}
	if selected.Reference.Reusable || usernameReusable {
		principal, _ := auth.PrincipalFromContext(ctx)
		if principal.UserID == "" || principal.ApplicationKeyID != "" || principal.Role == auth.RoleAutomation || !auth.HasScope(principal.Scopes, auth.ScopeAdmin) {
			adminError(w, storage.ErrAdminPermission)
			return
		}
		input.Destination, err = a.runtime.ConsumptionDestination(t)
		if adminError(w, err) {
			return
		}
	}
	if err = a.runtime.ValidateMapping(ctx, t, input); err != nil {
		publicError(w, 409, string(secrets.Diagnostic(err)), "Review the current check, scope and approved references.", nil)
		return
	}
	if !adminError(w, a.db.SaveSecretBinding(ctx, adminActor(r), input, input.Revision, false)) {
		a.runtime.Cache.ForgetBinding(input.Revision)
		writeJSON(w, 200, map[string]string{"authenticationMode": "ExternalSecretProvider"})
	}
}
