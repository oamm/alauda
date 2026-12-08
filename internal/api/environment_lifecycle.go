package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/storage"
)

func registerEnvironmentLifecycle(mux *http.ServeMux, db *storage.Database, cfg *config.Config) {
	repo := storage.NewEnvironmentRepository(db)
	guard := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
		p, ok := auth.PrincipalFromContext(r.Context())
		if !ok || p.UserID == "" || p.ApplicationKeyID != "" || p.Role != auth.RoleAdministrator || len(p.EnvironmentIDs) > 0 || !auth.HasScope(p.Scopes, auth.ScopeAdmin) {
			publicError(w, 403, "permission_denied", "Environment deletion requires an unrestricted human administrator.", nil)
			return false
		}
		return true
	}
	deploymentBlock := func(review *storage.EnvironmentDeletionReview) {
		add := func(kind, id, name, reason string) {
			review.Blocked = true
			review.Dependencies = append(review.Dependencies, storage.EnvironmentDependency{Kind: kind, ID: id, Name: name, Classification: "resolution", Reason: reason})
		}
		profiles := append(cfg.SecretProviders.ApplicationCredentials.Profiles(), cfg.SecretProviders.AuthenticationProfiles...)
		for _, profile := range profiles {
			for _, environment := range profile.Environments {
				if environment == review.SourceID {
					name := profile.Name
					if name == "" {
						name = profile.ID
					}
					add("deploymentProvider", profile.ID, name, "Remove the source environment from this deployment provider profile before deletion; provider authority is never transferred.")
					break
				}
			}
		}
		for _, grant := range cfg.Health.CleartextCredentialGrants {
			if grant.EnvironmentID == review.SourceID {
				add("deploymentCredentialGrant", grant.ReferenceID, "Deployment credential transport grant", "Remove this environment-specific credential grant from deployment configuration first.")
			}
		}
		for _, writer := range cfg.Auth.RegistryWriters {
			if writer.EnvironmentID == review.SourceID {
				review.Blocked = true
				review.Dependencies = append(review.Dependencies, storage.EnvironmentDependency{Kind: "deploymentWriter", ID: writer.ApplicationKeyID, Name: "Deployment registry writer assignment", Classification: "resolution", Reason: "Remove the source environment assignment from deployment configuration before deleting it."})
			}
		}
	}
	failure := func(w http.ResponseWriter, err error, review storage.EnvironmentDeletionReview) {
		switch {
		case errors.Is(err, sql.ErrNoRows):
			publicError(w, 404, "environment_not_found", "Environment does not exist.", nil)
		case errors.Is(err, storage.ErrAdminConflict):
			publicError(w, 409, "environment_changed", "The environment dependencies changed. Review them again before deleting.", nil)
		case errors.Is(err, storage.ErrAdminInvalid):
			publicError(w, 400, "validation_failed", "Type the exact source environment name and review its current dependencies.", map[string][]string{"confirmation": {"Type the exact source environment name."}})
		case errors.Is(err, storage.ErrEnvironmentDependencies):
			details := []string{}
			for _, d := range review.Dependencies {
				if d.Classification == "blocking" || d.Classification == "resolution" {
					details = append(details, d.Name+": "+d.Reason)
				}
			}
			publicError(w, 409, "environment_dependencies", "Resolve the listed dependencies before deleting this environment.", map[string][]string{"dependencies": details})
		default:
			publicStorageError(w, err)
		}
	}
	mux.HandleFunc("GET /api/v1/environments/{id}/deletion", func(w http.ResponseWriter, r *http.Request) {
		if !guard(w, r) {
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		review, err := repo.ReviewDeletion(ctx, r.PathValue("id"), r.URL.Query().Get("destinationId"))
		if err != nil {
			failure(w, err, review)
			return
		}
		deploymentBlock(&review)
		writeJSON(w, 200, review)
	})
	mux.HandleFunc("POST /api/v1/environments/{id}/delete", func(w http.ResponseWriter, r *http.Request) {
		if !guard(w, r) {
			return
		}
		var input storage.EnvironmentDeletionInput
		if !adminDecode(w, r, &input) {
			return
		}
		// Deployment settings are immutable in this process and cannot race the transaction.
		static := storage.EnvironmentDeletionReview{SourceID: r.PathValue("id")}
		deploymentBlock(&static)
		if static.Blocked {
			failure(w, storage.ErrEnvironmentDependencies, static)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		review, err := repo.DeleteReviewed(ctx, adminActor(r), r.PathValue("id"), input)
		if err != nil {
			failure(w, err, review)
			return
		}
		writeJSON(w, 200, review)
	})
}
