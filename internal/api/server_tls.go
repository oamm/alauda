package api

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net/http"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/storage"
)

const serverTLSAPI = settingsAPI + "/tls"

func registerServerTLS(mux *http.ServeMux, manager *servertls.Manager, origins map[string]string, audit auth.AuditLogger) {
	allowed := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
		p, ok := auth.PrincipalFromContext(r.Context())
		if !ok || p.Role != auth.RoleAdministrator || p.UserID == "" ||
			len(p.EnvironmentIDs) != 0 || !auth.HasScope(p.Scopes, auth.ScopeAdmin) {
			adminError(w, storage.ErrAdminPermission)
			return false
		}
		return true
	}
	status := func(r *http.Request) servertls.Status {
		state := manager.Status(time.Now())
		state.Origins = origins
		state.ConnectionProtocol = "http"
		if r.TLS != nil {
			state.ConnectionProtocol = "https"
			state.TLSVersion = tls.VersionName(r.TLS.Version)
		}
		state.CanRenew = state.Mode == servertls.Auto && r.TLS != nil
		return state
	}
	mux.HandleFunc("GET "+serverTLSAPI, func(w http.ResponseWriter, r *http.Request) {
		if allowed(w, r) {
			writeJSON(w, http.StatusOK, status(r))
		}
	})
	mux.HandleFunc("GET "+serverTLSAPI+"/ca", func(w http.ResponseWriter, r *http.Request) {
		if !allowed(w, r) {
			return
		}
		if r.TLS == nil {
			adminError(w, storage.ErrAdminPermission)
			return
		}
		public := manager.PublicCA()
		if len(public) == 0 {
			publicError(w, http.StatusNotFound, "managed_ca_unavailable", "Managed server CA is unavailable.", nil)
			return
		}
		w.Header().Set("Content-Type", "application/x-pem-file")
		w.Header().Set("Content-Disposition", `attachment; filename="alauda-ca.crt"`)
		_, _ = w.Write(public)
	})
	mux.HandleFunc("POST "+serverTLSAPI+"/renew", func(w http.ResponseWriter, r *http.Request) {
		if !allowed(w, r) {
			return
		}
		if r.TLS == nil {
			adminError(w, storage.ErrAdminPermission)
			return
		}
		var in struct {
			Confirmed bool `json:"confirmed"`
		}
		if !agentBody(w, r, &in) {
			return
		}
		if !in.Confirmed {
			publicError(w, http.StatusBadRequest, "confirmation_required", "Confirm server certificate renewal.", nil)
			return
		}
		if !status(r).CanRenew {
			publicError(w, http.StatusConflict, "managed_tls_required", "Server certificate renewal requires managed TLS.", nil)
			return
		}
		if err := manager.Renew(time.Now()); err != nil {
			slog.Warn("TLS server certificate renewal failed", "reason", err.Error())
			publicError(w, http.StatusServiceUnavailable, "certificate_renewal_failed", "Server certificate renewal failed. Check Core certificate storage and logs.", nil)
			return
		}
		actor := adminActor(r)
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
		defer cancel()
		if _, err := audit.Create(ctx, storage.AuditLog{
			Actor: actor.Name, ActorID: actor.ID, Action: "tls.server.renewed", ResourceType: "server-tls", ResourceID: "core",
			Metadata: map[string]string{"correlationId": actor.CorrelationID},
		}); err != nil {
			slog.Warn("Unable to record server TLS renewal audit event", "correlationId", actor.CorrelationID)
		}
		writeJSON(w, http.StatusOK, status(r))
	})
}
