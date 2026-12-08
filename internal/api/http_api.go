package api

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/httpaccess"
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/storage"
)

const httpAPIPath = serverTLSAPI + "/http-api"

// HTTPAPIListener describes actual local capability, not external reachability.
type HTTPAPIListener struct {
	Current    func() bool `json:"-"`
	Available  bool        `json:"available"`
	Address    string      `json:"address,omitempty"`
	Limitation string      `json:"limitation,omitempty"`
}
type httpAPIView struct {
	httpaccess.Policy
	Listener       HTTPAPIListener   `json:"listener"`
	Source         string            `json:"source"`
	Bootstrap      httpaccess.Policy `json:"bootstrap"`
	HTTPS          bool              `json:"https"`
	PrimaryMode    string            `json:"primaryMode"`
	PrimaryAddress string            `json:"primaryAddress"`
	Status         string            `json:"status"`
	CanEdit        bool              `json:"canEdit"`
	TrustedProxies []string          `json:"trustedProxies"`
}
type httpAPIChange struct {
	Revision  int64     `json:"revision"`
	AllowHTTP *bool     `json:"allowHttp"`
	Networks  *[]string `json:"allowedHttpNetworks"`
	Confirmed bool      `json:"confirmed"`
}

func registerHTTPAPI(mux *http.ServeMux, db *storage.Database, manager *servertls.Manager, listener *HTTPAPIListener, bootstrap config.ServerConfig) {
	capability := HTTPAPIListener{Limitation: "The compatibility listener is disabled in deployment configuration. Configure server.httpPort and publish the port when needed."}
	if listener != nil {
		capability = *listener
	}
	view := func(r *http.Request, policy httpaccess.Policy) httpAPIView {
		state := manager.Status(time.Now())
		current := capability
		if current.Current != nil {
			current.Available = current.Current()
		}
		if !current.Available && current.Limitation == "" {
			current.Limitation = "The configured HTTP listener is unavailable. Check Core listener health and deployment port configuration."
		}
		enabledHTTPS := state.HTTPS || state.Mode == servertls.External
		status := "Denied"
		if current.Available && policy.AllowHTTP && len(policy.Networks) > 0 {
			status = "Restricted"
		}
		return httpAPIView{Policy: policy, Listener: current, Source: "Application settings", Bootstrap: bootstrap.API,
			HTTPS: enabledHTTPS, PrimaryMode: state.Mode, PrimaryAddress: net.JoinHostPort(bootstrap.Address, strconv.Itoa(bootstrap.Port)), Status: status,
			CanEdit: transportAdminConnection(r), TrustedProxies: bootstrap.TrustedProxies}
	}
	allowed := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
		p, ok := auth.PrincipalFromContext(r.Context())
		if !ok || p.Role != auth.RoleAdministrator || p.UserID == "" || len(p.EnvironmentIDs) != 0 || !auth.HasScope(p.Scopes, auth.ScopeAdmin) || !transportAdminConnection(r) {
			adminError(w, storage.ErrAdminPermission)
			return false
		}
		return true
	}
	mux.HandleFunc("GET "+httpAPIPath, func(w http.ResponseWriter, r *http.Request) {
		if !allowed(w, r) {
			return
		}
		policy, err := db.HTTPAPI(r.Context())
		if err != nil {
			publicError(w, 503, "transport_policy_unavailable", "The effective HTTP policy is unavailable. HTTP compatibility fails closed.", nil)
			return
		}
		writeJSON(w, 200, view(r, policy))
	})
	mux.HandleFunc("POST "+httpAPIPath+"/validate", func(w http.ResponseWriter, r *http.Request) {
		if !allowed(w, r) {
			return
		}
		var in httpAPIChange
		if !adminDecode(w, r, &in) {
			return
		}
		if in.Networks == nil {
			publicError(w, 400, "validation_failed", "Source networks are required.", nil)
			return
		}
		networks, err := httpaccess.Normalize(*in.Networks)
		if err != nil {
			publicError(w, 400, "validation_failed", err.Error(), map[string][]string{"allowedHttpNetworks": {err.Error()}})
			return
		}
		writeJSON(w, 200, map[string]any{"allowedHttpNetworks": networks})
	})
	mux.HandleFunc("PUT "+httpAPIPath, func(w http.ResponseWriter, r *http.Request) {
		if !allowed(w, r) {
			return
		}
		var in httpAPIChange
		if !adminDecode(w, r, &in) {
			return
		}
		if in.AllowHTTP == nil || in.Networks == nil {
			publicError(w, 400, "validation_failed", "The complete HTTP access policy is required.", nil)
			return
		}
		if *in.AllowHTTP && (!capability.Available || capability.Current != nil && !capability.Current()) {
			publicError(w, 409, "http_listener_unavailable", "The HTTP listener is unavailable. Check server.httpPort, bind availability and deployment port publication.", nil)
			return
		}
		out, err := db.SaveHTTPAPI(r.Context(), adminActor(r), httpaccess.Policy{Revision: in.Revision, AllowHTTP: *in.AllowHTTP, Networks: *in.Networks}, in.Confirmed)
		if err != nil {
			// Audit a sanitized outcome only, never payloads or error internals.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Second)
			defer cancel()
			actor := adminActor(r)
			_, _ = storage.NewAuditRepository(db).Create(ctx, storage.AuditLog{Actor: actor.Name, ActorID: actor.ID, Action: "transport.http-api.apply-failed", ResourceType: "application_setting", ResourceID: "http_api_transport", Status: "failure"})
			adminError(w, err)
			return
		}
		writeJSON(w, 200, view(r, out))
	})
}
