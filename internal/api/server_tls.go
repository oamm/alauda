package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/problem"
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
)

const serverTLSAPI = settingsAPI + "/tls"

func registerServerTLS(mux *http.ServeMux, manager *servertls.Manager, origins map[string]string, audit auth.AuditLogger, cookieName string) {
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
		state.Origins = maps.Clone(origins)
		if state.RuntimeSettings {
			if state.Origins == nil {
				state.Origins = map[string]string{}
			}
			for _, key := range []string{"mode", "hosts", "autoRenew", "publicBaseURL", "trustedProxies"} {
				if key == "autoRenew" && state.UsesBootstrapRenewal {
					continue
				}
				state.Origins[key] = "Application settings"
			}
		}
		state.ConnectionProtocol = "http"
		state.ExternalVerified = state.Mode == servertls.External && servertls.ExternalIngressVerified(r.Context())
		if r.TLS != nil {
			state.ConnectionProtocol = "https"
			state.TLSVersion = tls.VersionName(r.TLS.Version)
		}
		state.CanRenew = state.CanRenew && r.TLS != nil
		state.CanManageTransport = state.CanManageTransport && transportAdminConnection(r)
		state.CanUploadCustom = state.CanUploadCustom && state.CanManageTransport && r.TLS != nil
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
		if !transportAdminConnection(r) {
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
		current := status(r)
		if current.Ownership == servertls.ApplicationManaged {
			publicError(w, http.StatusConflict, "activation_required", "Prepare managed certificate renewal through the transport activation transaction.", nil)
			return
		}
		if !current.CanRenew {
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
		if !transportAdminConnection(r) || (r.TLS == nil && manager.Status(time.Now()).Ownership != servertls.ApplicationManaged) {
			adminError(w, storage.ErrAdminPermission)
			return nil, false
		}
		return auth.PrincipalFromContext(r.Context())
	}
	view := func(w http.ResponseWriter, r *http.Request, p *auth.Principal) {
		state := manager.ActivationView(transportOrigin(r), p.UserID, r.TLS != nil && r.TLS.DidResume)
		state.CanUpload = state.CanUpload && r.TLS != nil
		writeJSON(w, http.StatusOK, state)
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
			CertificatePEM string                       `json:"certificatePem"`
			KeyPEM         string                       `json:"keyPem"`
			Transport      *servertls.TransportSettings `json:"transport"`
		}
		if !decodeActivationRequest(w, r, &in, 96<<10) {
			return
		}
		uploadRefused := r.TLS == nil && (in.KeyPEM != "" || in.CertificatePEM != "")
		if uploadRefused && in.Transport == nil {
			publicError(w, 403, "key_upload_https", "Core requires native HTTPS to import certificate material. Reopen Settings over native HTTPS.", nil)
			return
		}
		key := []byte(in.KeyPEM)
		defer clear(key)
		var err error
		origin := transportOrigin(r)
		values, validateOnly := r.URL.Query()["validateOnly"]
		if validateOnly {
			if len(values) != 1 || values[0] != "true" {
				publicError(w, http.StatusBadRequest, "invalid_validation_request", "Use validateOnly=true to validate without preparing a transaction.", nil)
				return
			}
			if in.Transport == nil {
				activationError(w, servertls.ErrTransportRequired)
				return
			}
		}
		if validateOnly || uploadRefused {
			report := manager.InspectTransport(origin, *in.Transport, []byte(in.CertificatePEM), key, r.TLS != nil)
			if uploadRefused {
				activationError(w, report)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"validation": report})
			return
		}
		state := manager.Status(time.Now())
		if in.Transport == nil && state.Ownership == servertls.ApplicationManaged {
			if !state.HTTPS {
				activationError(w, servertls.ErrTransportRequired)
				return
			}
			// Preserve the certificate-only API for existing clients. Apply the
			// same origin, SAN and trust checks used by the transport form.
			next := servertls.TransportSettings{Mode: servertls.Auto, Hosts: state.Hosts, AutoRenew: state.AutoRenew, UseBootstrapRenewal: state.UsesBootstrapRenewal}
			if in.CertificatePEM != "" || len(key) != 0 {
				next.Mode, next.AutoRenew = servertls.Manual, false
				next.UseBootstrapRenewal = false
			}
			err = manager.PrepareTransport(origin, p.UserID, next, []byte(in.CertificatePEM), key)
		} else if in.Transport == nil {
			err = manager.Prepare(p.UserID, []byte(in.CertificatePEM), key)
		} else {
			err = manager.PrepareTransport(origin, p.UserID, *in.Transport, []byte(in.CertificatePEM), key)
		}
		var report *servertls.TransportValidation
		if errors.As(err, &report) {
			report.CheckUploadIngress(r.TLS != nil)
		}
		if !activationError(w, err) {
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
		origin := transportOrigin(r)
		switch r.PathValue("action") {
		case "activate":
			err = manager.ActivateFrom(origin, id, p.UserID)
			if err == nil && (r.TLS != nil || servertls.ExternalIngressVerified(r.Context())) {
				tx := manager.ActivationView(origin, p.UserID, false).Transaction
				if tx != nil && tx.ID == id && tx.CandidateTransport != nil && tx.CandidateTransport.Mode == servertls.Disabled {
					// Some clients treat loopback HTTP as trustworthy and send Secure cookies there.
					http.SetCookie(w, &http.Cookie{Name: cookieName, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: -1})
				}
			}
		case "confirm":
			if !in.Confirmed {
				publicError(w, http.StatusBadRequest, "confirmation_required", "Confirm the verified certificate change.", nil)
				return
			}
			err = manager.Confirm(origin, id, p.UserID, r.TLS != nil && r.TLS.DidResume)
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
	var report *servertls.TransportValidation
	if errors.As(err, &report) {
		status, code := http.StatusServiceUnavailable, "activation_unavailable"
		switch {
		case errors.Is(err, servertls.ErrDeploymentManaged):
			status, code = http.StatusForbidden, "deployment_managed"
		case errors.Is(err, servertls.ErrKeyUploadHTTPS):
			status, code = http.StatusForbidden, "key_upload_https"
		case errors.Is(err, servertls.ErrNativeRequired):
			status, code = http.StatusConflict, "agents_native_https"
		case errors.Is(err, servertls.ErrListenerChange):
			status, code = http.StatusConflict, "unsupported_transport"
		case errors.Is(err, servertls.ErrActivationConflict):
			status, code = http.StatusConflict, "activation_conflict"
		case errors.Is(err, servertls.ErrCertificatePair), errors.Is(err, servertls.ErrTransportHosts):
			status, code = http.StatusBadRequest, "invalid_transport"
		case errors.Is(err, servertls.ErrInvalidCandidate):
			status, code = http.StatusBadRequest, "invalid_candidate"
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(struct {
			problem.Details
			Validation *servertls.TransportValidation `json:"validation"`
		}{problem.Details{Type: "https://alauda.dev/problems/" + code, Status: status, Title: http.StatusText(status), Code: code, Detail: report.Error()}, report})
		return true
	}
	switch {
	case err == nil:
		return false
	case errors.Is(err, servertls.ErrInvalidCandidate):
		publicError(w, http.StatusBadRequest, "invalid_candidate", err.Error(), nil)
	case errors.Is(err, servertls.ErrTransportHosts), errors.Is(err, servertls.ErrCertificatePair), errors.Is(err, servertls.ErrTransportRequired):
		publicError(w, http.StatusBadRequest, "invalid_transport", err.Error(), nil)
	case errors.Is(err, servertls.ErrDeploymentManaged):
		publicError(w, http.StatusForbidden, "deployment_managed", err.Error(), nil)
	case errors.Is(err, servertls.ErrListenerChange):
		publicError(w, http.StatusConflict, "unsupported_transport", err.Error(), nil)
	case errors.Is(err, servertls.ErrFreshConnection):
		publicError(w, http.StatusConflict, "fresh_connection_required", err.Error(), nil)
	case errors.Is(err, servertls.ErrActivationConflict):
		publicError(w, http.StatusConflict, "activation_conflict", err.Error(), nil)
	default:
		publicError(w, http.StatusServiceUnavailable, "activation_unavailable", "Certificate activation could not be completed. Check certificate validity and local TLS storage.", nil)
	}
	return true
}

func transportAdminConnection(r *http.Request) bool {
	return r.TLS != nil || servertls.ExternalIngressVerified(r.Context()) || servertls.ManagedPlainConnection(r)
}
func transportOrigin(r *http.Request) context.Context {
	scheme := "https"
	if servertls.ManagedPlainConnection(r) {
		scheme = "http"
	}
	return servertls.RequestOrigin(r.Context(), scheme, r.Host)
}
