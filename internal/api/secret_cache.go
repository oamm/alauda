package api

import (
	"net/http"

	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/storage"
)

func (a secretAdmin) registerCache(route func(string, http.HandlerFunc)) {
	const path = settingsAPI + "/secret-cache"
	guard := func(handler http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !canListSecretGroups(r.Context()) {
				adminError(w, storage.ErrAdminPermission)
				return
			}
			handler(w, r)
		}
	}
	route("GET "+path, guard(func(w http.ResponseWriter, r *http.Request) {
		policy, err := a.db.SecretCachePolicy(r.Context())
		if !adminError(w, err) {
			a.runtime.Cache.Apply(policy)
			writeJSON(w, 200, policy)
		}
	}))
	save := guard(func(w http.ResponseWriter, r *http.Request) {
		var policy *secrets.CachePolicy
		if r.Method == http.MethodPut {
			policy = new(secrets.CachePolicy)
			if !adminDecode(w, r, policy) {
				return
			}
		}
		saved, err := a.db.SaveSecretCachePolicy(r.Context(), adminActor(r), policy)
		if !adminError(w, err) {
			a.runtime.Cache.Apply(saved)
			writeJSON(w, 200, saved)
		}
	})
	route("PUT "+path, save)
	route("DELETE "+path, save)
	route("GET "+referencesPath+"/{id}/cache", guard(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		entry, err := a.db.SecretEntry(ctx, r.PathValue("id"))
		if adminError(w, err) {
			return
		}
		policy, err := a.db.SecretCachePolicy(ctx)
		if !adminError(w, err) {
			writeJSON(w, 200, a.runtime.Cache.Metadata(policy, entry))
		}
	}))
	route("DELETE "+referencesPath+"/{id}/cache", guard(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		revision, err := a.db.InvalidateSecretCache(r.Context(), adminActor(r), id)
		if !adminError(w, err) {
			a.runtime.Cache.ForgetReference(id, revision)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
}
