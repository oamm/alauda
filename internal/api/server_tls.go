package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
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
		state.ExternalVerified = state.Mode == servertls.External && servertls.ExternalIngressVerified(r.Context())
		if r.TLS != nil {
			state.ConnectionProtocol = "https"
			state.TLSVersion = tls.VersionName(r.TLS.Version)
		}
		state.CanRenew = state.CanRenew && r.TLS != nil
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

	activation := serverTLSAPI + "/activation"
	guard := func(w http.ResponseWriter, r *http.Request) (*auth.Principal, bool) {
		if !allowed(w, r) {
			return nil, false
		}
		if r.TLS == nil {
			adminError(w, storage.ErrAdminPermission)
			return nil, false
		}
		return auth.PrincipalFromContext(r.Context())
	}
	view := func(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
		writeJSON(w, http.StatusOK, manager.ActivationView(r.Context(), p.UserID, r.TLS.DidResume))
	}
	mux.HandleFunc("GET "+activation, func(w http.ResponseWriter, r *http.Request) {
		if p, ok := guard(w, r); ok {
			view(w, r, p)
		}
	})
	mux.HandleFunc("POST "+activation+"/prepare", func(w http.ResponseWriter, r *http.Request) {
		p, ok := guard(w, r)
		if !ok {
			return
		}
		var in struct {
			CertificatePEM string `json:"certificatePem"`
			KeyPEM         string `json:"keyPem"`
		}
		if !decodeActivationRequest(w, r, &in, 96<<10) {
			return
		}
		key := []byte(in.KeyPEM)
		defer clear(key)
		if !activationError(w, manager.Prepare(p.UserID, []byte(in.CertificatePEM), key)) {
			view(w, r, p)
		}
	})
	mux.HandleFunc("POST "+activation+"/{id}/{action}", func(w http.ResponseWriter, r *http.Request) {
		p, ok := guard(w, r)
		if !ok {
			return
		}
		id := r.PathValue("id")
		if parsed, err := uuid.Parse(id); err != nil || parsed.String() != id {
			publicError(w, http.StatusBadRequest, "invalid_transaction", "Invalid TLS activation transaction ID.", nil)
			return
		}
		var in struct {
			Confirmed bool `json:"confirmed"`
		}
		if !decodeActivationRequest(w, r, &in, 1024) {
			return
		}
		var err error
		switch r.PathValue("action") {
		case "activate":
			err = manager.Activate(id, p.UserID)
		case "confirm":
			if !in.Confirmed {
				publicError(w, http.StatusBadRequest, "confirmation_required", "Confirm the verified certificate change.", nil)
				return
			}
			err = manager.Confirm(r.Context(), id, p.UserID, r.TLS.DidResume)
		case "rollback":
			err = manager.Rollback(id, p.UserID)
		default:
			publicError(w, http.StatusNotFound, "activation_action_unknown", "Unknown TLS activation action.", nil)
			return
		}
		if !activationError(w, err) {
			view(w, r, p)
		}
	})
}

func decodeActivationRequest(w http.ResponseWriter, r *http.Request, value any, limit int64) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if decoder.Decode(value) != nil || decoder.Decode(new(any)) != io.EOF {
		publicError(w, http.StatusBadRequest, "invalid_activation_payload", "Invalid TLS activation payload.", nil)
		return false
	}
	return true
}

func activationError(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, servertls.ErrInvalidCandidate):
		publicError(w, http.StatusBadRequest, "invalid_candidate", err.Error(), nil)
	case errors.Is(err, servertls.ErrFreshConnection):
		publicError(w, http.StatusConflict, "fresh_connection_required", err.Error(), nil)
	case errors.Is(err, servertls.ErrActivationConflict):
		publicError(w, http.StatusConflict, "activation_conflict", err.Error(), nil)
	default:
		publicError(w, http.StatusServiceUnavailable, "activation_unavailable", "Certificate activation could not be completed. Check certificate validity and local TLS storage.", nil)
	}
	return true
}
