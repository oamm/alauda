package api

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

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
			ID             string              `json:"id,omitempty"`
			Name           string              `json:"name"`
			Description    string              `json:"description,omitempty"`
			Environment    string              `json:"environmentId,omitempty"`
			EnvironmentIDs []string            `json:"environmentIds,omitempty"`
			Enabled        bool                `json:"enabled"`
			Revision       int64               `json:"revision"`
			References     []groupMappingInput `json:"references"`
		}
		if !adminCollectionDecode(w, r, &request) {
			return
		}
		g := storage.SecretGroup{ID: r.PathValue("id"), Name: request.Name, Description: request.Description,
			Environment: request.Environment, EnvironmentIDs: request.EnvironmentIDs, Enabled: request.Enabled, Revision: request.Revision}
		for _, member := range request.References {
			g.References = append(g.References, secrets.Reference{ID: member.ID, Alias: member.Alias, MappingID: member.MappingID})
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
	route("POST "+secretGroupsPath+"/test", guard(a.testGroup))
	route("POST "+secretGroupsPath+"/{id}/test", guard(a.testGroup))
}

type groupMappingInput struct {
	MappingID string `json:"mappingId,omitempty"`
	ID        string `json:"id"`
	Alias     string `json:"alias"`
}

type groupTestInput struct {
	Environment     string              `json:"environmentId,omitempty"`
	EnvironmentIDs  []string            `json:"environmentIds,omitempty"`
	TestEnvironment string              `json:"testEnvironmentId,omitempty"`
	ReferenceIDs    []string            `json:"referenceIds,omitempty"`
	References      []groupMappingInput `json:"references,omitempty"`
}

func (a secretAdmin) testGroup(w http.ResponseWriter, r *http.Request) {
	ctx, done, ok := startSecretVerification(w, r, a.verificationSlots)
	if !ok {
		return
	}
	defer done()
	var input groupTestInput
	if !adminCollectionDecode(w, r, &input) {
		return
	}
	if len(input.ReferenceIDs) > 256 {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	id := r.PathValue("id")
	scope, scopeIDs, err := secrets.NormalizeEnvironmentScope(input.Environment, input.EnvironmentIDs)
	if err != nil {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	environment := input.TestEnvironment
	members := input.References
	var groupRevision int64
	if id != "" {
		if len(members) != 0 {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		group, err := a.db.SecretGroup(ctx, id)
		if adminError(w, err) {
			return
		}
		scope, scopeIDs = group.Environment, group.EnvironmentIDs
		groupRevision = group.Revision
		if environment == "" {
			environment = input.Environment
		}
		selected := make(map[string]bool, len(input.ReferenceIDs))
		for _, key := range input.ReferenceIDs {
			selected[key] = false
		}
		for _, ref := range group.References {
			_, requested := selected[ref.ID]
			if len(selected) == 0 || requested {
				members = append(members, groupMappingInput{ID: ref.ID, Alias: ref.Alias, MappingID: ref.MappingID})
			}
			if requested {
				selected[ref.ID] = true
			}
		}
		for _, found := range selected {
			if !found {
				adminError(w, storage.ErrAdminInvalid)
				return
			}
		}

	} else if len(input.ReferenceIDs) != 0 {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	aliases := make(map[string]bool, len(members))
	if len(members) == 0 || len(members) > 256 {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	for i := range members {
		members[i].Alias = strings.TrimSpace(members[i].Alias)
		alias := strings.ToLower(members[i].Alias)
		if members[i].ID == "" || !secrets.ValidAlias(alias) || aliases[alias] {
			publicError(w, 400, "validation_failed", "Select a secret and enter a unique alias for every mapping.", nil)
			return
		}
		aliases[alias] = true
	}
	if environment == "" {
		environment = scope
	}
	// Load and authorize the entire request's transport before resolving any member.
	entries := make(map[string]secrets.Entry, len(members))
	failures := make(map[string]secrets.VerificationResult)
	for _, member := range members {
		if _, loaded := entries[member.ID]; loaded {
			continue
		}
		if _, failed := failures[member.ID]; failed {
			continue
		}
		mappingID := ""
		if id != "" {
			mappingID = member.MappingID
		}
		entry, err := a.db.SecretEntry(ctx, member.ID, id, mappingID)
		if errors.Is(err, sql.ErrNoRows) {
			failures[member.ID] = secrets.VerificationResult{Result: "Not found", Reason: "SecretNotFound", Message: "Secret not found"}
			continue
		}
		if adminError(w, err) {
			return
		}
		if id != "" && entry.GroupRevision != groupRevision {
			adminError(w, storage.ErrAdminConflict)
			return
		}
		if (entry.Reference.Source == "Local" || entry.Provider.CredentialSource == "Direct") && !requireProviderHTTPS(w, r) {
			return
		}
		if !entry.Reference.Reusable && id == "" {
			failures[member.ID] = secrets.VerificationResult{Result: "Access denied", Reason: "SecretAccessDenied", Message: "Select a registered reusable secret"}
			continue
		}
		entries[member.ID] = entry
	}
	items := make([]secrets.MappingVerification, 0, len(members))
	results := failures
	resolved := 0
	for _, member := range members {
		result, tested := results[member.ID]
		if !tested {
			entry := entries[member.ID]
			guard := a.savedSecretGuard(ctx, entry)
			if id == "" {
				entry.GroupEnvironment, entry.GroupEnvironmentIDs = scope, scopeIDs
			}
			switch {
			case ctx.Err() != nil:
				result = secrets.VerificationResult{Result: "Provider unavailable", Reason: "SecretProviderTimeout", Message: "Verification timed out"}
			case entry.Reference.Reusable && !groupIncludesSecret(entry, secrets.ScopedEnvironmentIDs(scope, scopeIDs)):
				result = secrets.VerificationResult{Result: "Configuration error", Reason: "EnvironmentScopeMismatch", Message: "Environment scope mismatch"}
			default:
				var err error
				result, err = a.verifyRegisteredSecret(ctx, r, entry, environment, guard, false)
				if adminError(w, err) {
					return
				}
			}
			results[member.ID] = result
		}
		if result.Result == "Available" {
			resolved++
		}
		items = append(items, secrets.MappingVerification{MappingID: member.MappingID, ID: member.ID, Alias: member.Alias, Status: result.Result, Reason: result.Reason, Message: result.Message})
	}
	writeJSON(w, 200, secrets.GroupVerification{Items: items, Resolved: resolved, Total: len(items)})
}

func groupIncludesSecret(entry secrets.Entry, scope []string) bool {
	if !secrets.ScopeIncludes(entry.Reference.Scope(), scope) {
		return false
	}
	if entry.Reference.Source != "Local" {
		for _, id := range scope {
			if _, mapped := entry.Provider.Mapping(id); !mapped {
				return false
			}
		}
	}
	return true
}
