package api

import (
	"net/http"
	"slices"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

const secretGroupsPath = settingsAPI + "/secret-groups"

func (a secretAdmin) registerGroups(route func(string, http.HandlerFunc)) {
	guard := func(f http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !canListSecretGroups(r.Context()) {
				adminError(w, storage.ErrAdminPermission)
				return
			}
			f(w, r)
		}
	}
	route("GET "+secretGroupsPath, guard(func(w http.ResponseWriter, r *http.Request) {
		size, offset, ok := adminPage(w, r)
		if !ok {
			return
		}
		filter := r.URL.Query()
		groups, err := a.db.SecretGroupPage(r.Context(), filter.Get("search"), filter.Get("environment"), filter.Get("status"), size+1, offset)
		if adminError(w, err) {
			return
		}
		var total, enabled, mixed int
		err = a.db.QueryRow(r.Context(), `SELECT COUNT(*),COUNT(CASE WHEN g.enabled>0 THEN 1 END),
   COUNT(CASE WHEN EXISTS(SELECT 1 FROM secret_group_members m JOIN secret_references r ON r.id=m.secret_id WHERE m.group_id=g.id AND r.provider_id IS NULL)
   AND EXISTS(SELECT 1 FROM secret_group_members m JOIN secret_references r ON r.id=m.secret_id WHERE m.group_id=g.id AND r.provider_id IS NOT NULL) THEN 1 END)
   FROM secret_groups g`).Scan(&total, &enabled, &mixed)
		if adminError(w, err) {
			return
		}
		result := adminItems(groups, size, offset)
		result["summary"] = map[string]int{"total": total, "enabled": enabled, "mixed": mixed}
		writeJSON(w, 200, result)
	}))
	save := guard(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID          string                       `json:"id,omitempty"`
			Name        string                       `json:"name"`
			Description string                       `json:"description,omitempty"`
			Environment string                       `json:"environmentId,omitempty"`
			Enabled     bool                         `json:"enabled"`
			Revision    int64                        `json:"revision"`
			References  []struct{ ID, Alias string } `json:"references"`
		}
		if !adminCollectionDecode(w, r, &request) {
			return
		}
		g := storage.SecretGroup{ID: r.PathValue("id"), Name: request.Name, Description: request.Description,
			Environment: request.Environment, Enabled: request.Enabled, Revision: request.Revision}
		for _, member := range request.References {
			g.References = append(g.References, secrets.Reference{ID: member.ID, Alias: member.Alias})
		}
		saved, err := a.db.SaveSecretGroup(r.Context(), adminActor(r), g, r.Method == "DELETE")
		if !adminError(w, err) {
			a.runtime.Cache.ForgetGroup(saved.ID, g.Revision+1)
			writeJSON(w, 200, saved)
		}
	})
	route("POST "+secretGroupsPath, save)
	route("PUT "+secretGroupsPath+"/{id}", save)
	route("DELETE "+secretGroupsPath+"/{id}", save)
	route("POST "+secretGroupsPath+"/{id}/test", guard(a.testGroup))
}

func (a secretAdmin) testGroup(w http.ResponseWriter, r *http.Request) {
	principal, _ := auth.PrincipalFromContext(r.Context())
	if !auth.HasScope(principal.Scopes, "secrets.use") {
		adminError(w, storage.ErrAdminPermission)
		return
	}
	var input struct {
		Environment string   `json:"environmentId"`
		References  []string `json:"referenceIds"`
	}
	if !adminCollectionDecode(w, r, &input) {
		return
	}
	group, err := a.db.SecretGroup(r.Context(), r.PathValue("id"))
	if adminError(w, err) {
		return
	}
	if len(input.References) != 1 || !slices.ContainsFunc(group.References, func(ref secrets.Reference) bool { return ref.ID == input.References[0] }) {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	entry, err := a.db.SecretEntry(r.Context(), input.References[0], group.ID)
	if adminError(w, err) {
		return
	}
	if (entry.Reference.Source == "Local" || entry.Provider.CredentialSource == "Direct") && !requireProviderHTTPS(w, r) {
		return
	}
	if !entry.Reference.Reusable && entry.Reference.Destination.Environment != input.Environment {
		adminError(w, storage.ErrAdminPermission)
		return
	}
	result, err := a.verifyRegisteredSecret(r, entry, input.Environment)
	if !adminError(w, err) {
		writeJSON(w, 200, map[string]any{"items": []map[string]string{{"id": entry.Reference.ID, "alias": entry.Reference.Alias, "status": result}}})
	}
}
