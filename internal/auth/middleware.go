package auth

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/company/service-registry/internal/problem"
	"github.com/company/service-registry/internal/secrets"
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/telemetry/perf"
)

type contextKey string

const principalKey contextKey = "auth.principal"

func WithPrincipal(ctx context.Context, principal *Principal) context.Context {
	return context.WithValue(ctx, principalKey, principal)
}

func PrincipalFromContext(ctx context.Context) (*Principal, bool) {
	principal, ok := ctx.Value(principalKey).(*Principal)
	return principal, ok
}

func Middleware(enabled bool, service *Service, next http.Handler) http.Handler {
	return MiddlewareWithCookieName(enabled, service, "alauda_session", next)
}

func MiddlewareWithCookieName(enabled bool, service *Service, cookieName string, next http.Handler) http.Handler {

	if cookieName == "" {
		cookieName = "alauda_session"
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		started := time.Now()
		measured := false
		defer func() {
			if !measured {
				perf.Phase["authentication"].Observe(time.Since(started))
			}
		}()
		if !enabled || service == nil {
			problem.Write(w, 503, "temporarily_unavailable", "Authentication is not configured.", nil)
			return
		}
		secret := bearerToken(r.Header.Get("Authorization"))
		credentialType := "bearer"
		if secret == "" {
			if cookie, err := r.Cookie(RequestCookieName(r, cookieName)); err == nil {
				secret = cookie.Value
				credentialType = "session"
			}
		}
		if secret == "" {
			writeAuthError(w, http.StatusUnauthorized, "missing authentication")
			return
		}
		var principal *Principal
		var err error
		switch {
		case credentialType == "session":
			principal, err = service.AuthenticateSession(r.Context(), secret)
		case strings.HasPrefix(secret, "ak_"):
			principal, err = service.AuthenticateApplicationKey(r.Context(), secret)
		default:
			principal, err = service.AuthenticateToken(r.Context(), secret)
		}
		if credentialType != "session" && errors.Is(err, sql.ErrNoRows) {
			// CLI clients may use the compatibility token returned by login; it is a hashed session secret.
			principal, err = service.AuthenticateSession(r.Context(), secret)
		}
		perf.Phase["authentication"].Observe(time.Since(started))
		measured = true
		authorizationStarted := time.Now()
		var allowed bool
		defer func() {
			if !allowed {
				perf.Phase["authorization"].Observe(time.Since(authorizationStarted))
			}
		}()
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, ErrInvalidCredentials) {
				problem.Write(w, 503, "temporarily_unavailable", "Authentication is temporarily unavailable.", nil)
				return
			}
			writeAuthError(w, http.StatusUnauthorized, "invalid authentication")
			return
		}
		if principal.MustChangePassword && !passwordChangeAllowed(r.URL.Path) {
			writeAuthError(w, http.StatusForbidden, "password_change_required")
			return
		}
		required := RequiredScope(r.Method, r.URL.Path)
		if principal.ApplicationKeyID != "" || principal.Role == RoleAutomation {
			parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/v1/services/"), "/")
			runtimeRegistration := strings.HasPrefix(r.URL.Path, "/api/v1/services/") && len(parts) >= 2 && parts[1] == "instances" && (r.Method == http.MethodPost && len(parts) == 2 || r.Method == http.MethodDelete && len(parts) == 3)
			if required == ScopeRegistryWrite && !runtimeRegistration || strings.HasPrefix(r.URL.Path, "/api/v1/auth/") && required == ScopeAdmin {
				writeAuthError(w, 403, "operation requires administrative user identity")
				return
			}
		}
		if r.URL.Path == "/registry.v1.IncidentService/VerifyIncidentRecovery" && !HasScope(principal.Scopes, ScopeHealthExecute) {
			writeAuthError(w, 403, "health execution scope is required")
			return
		}
		documentation := false
		if r.Method == http.MethodGet && (r.URL.Path == "/openapi.json" || r.URL.Path == "/swagger") {
			for _, capability := range []Scope{ScopeRead, ScopeDiscoveryRead, ScopeRegistryRead, ScopeHealthRead, ScopeIncidentRead, ScopeEventsRead} {
				documentation = documentation || HasScope(principal.Scopes, capability)
			}
		}
		if !documentation && !HasScope(principal.Scopes, required) {
			writeAuthError(w, http.StatusForbidden, "insufficient scope")
			return
		}
		ctx := WithPrincipal(r.Context(), principal)
		actor := principal.UserID
		if actor == "" {
			actor = principal.ApplicationKeyID
		}
		if actor == "" {
			actor = principal.TokenID
		}
		if actor != "" && HasScope(principal.Scopes, "secrets.use") {
			scope := executionScope(principal)
			ctx = secrets.WithAuthority(ctx, secrets.Authority{Actor: actor, Execute: HasScope(principal.Scopes, "secrets.execute"), Scope: scope})
			lookup := service.authenticateToken
			if principal.SessionID != "" {
				lookup = service.authenticateSession
			} else if principal.ApplicationKeyID != "" {
				lookup = service.authenticateApplicationKey
			}
			verifier := HashToken(secret)
			ctx = secrets.WithAuthorityGuard(ctx, func(ctx context.Context) error {
				current, err := lookup(ctx, verifier, false)
				if err != nil || current.MustChangePassword || executionScope(current) != scope {
					return secrets.Code("SecretAccessDenied")
				}
				return nil
			})
		} else {
			ctx = secrets.WithAuthority(ctx, secrets.Authority{Actor: actor})
		}
		perf.Phase["authorization"].Observe(time.Since(authorizationStarted))
		allowed = true
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func executionScope(principal *Principal) string {
	return secrets.Digest([]any{principal.UserID, principal.ApplicationKeyID, principal.TokenID, principal.SessionID, principal.Role, principal.Scopes, principal.EnvironmentIDs, principal.AuthorizationRevision})
}

func RequiredScope(method, path string) Scope {
	if path == "/metrics" {
		return ScopeMetricsRead
	}
	if AdministrationPath(path) {
		return administrationScope(method, path)
	}
	if strings.HasPrefix(path, "/api/v1/auth/users") || strings.HasPrefix(path, "/api/v1/auth/tokens") || strings.HasPrefix(path, "/api/v1/auth/application-keys") || strings.HasPrefix(path, "/api/v1/auth/sessions") {
		return ScopeAdmin
	}
	if strings.HasPrefix(path, "/api/v1/audit-logs") || strings.HasPrefix(path, "/api/v1/alerts/") || strings.HasPrefix(path, "/registry.v1.AlertService/") {
		return ScopeAdmin
	}
	if strings.HasPrefix(path, "/api/v1/discovery/") {
		return ScopeDiscoveryRead
	}
	if path == "/api/v1/service-categories/assign" {
		return ScopeBulkAssignCategory
	}
	if strings.HasPrefix(path, "/api/v1/services/") && strings.Count(strings.TrimPrefix(path, "/api/v1/services/"), "/") == 1 && strings.HasSuffix(path, "/category") {
		return ScopeAssignCategory
	}
	if path == "/api/v1/service-categories" || strings.HasPrefix(path, "/api/v1/service-categories/") {
		switch method {
		case http.MethodGet:
			return ScopeCategoriesRead
		case http.MethodPost:
			return ScopeCategoriesCreate
		case http.MethodPatch:
			return ScopeCategoriesUpdate
		case http.MethodDelete:
			return ScopeCategoriesDelete
		default:
			return ScopeCategoriesRead
		}
	}
	// Only the generated RPC procedure segment determines its operation. REST keys are data.
	rpcService, procedure, isRPC := strings.Cut(strings.TrimPrefix(path, "/registry.v1."), "/")
	isRPC = isRPC && strings.HasPrefix(path, "/registry.v1.") && !strings.Contains(procedure, "/")
	read := !isRPC && method == http.MethodGet || isRPC && (strings.HasPrefix(procedure, "Get") || strings.HasPrefix(procedure, "List") || strings.HasPrefix(procedure, "Watch"))
	if strings.HasPrefix(path, "/api/v1/services/") {
		parts := strings.Split(strings.Trim(strings.TrimPrefix(path, "/api/v1/services/"), "/"), "/")
		if len(parts) == 2 && (parts[1] == "health-results" || parts[1] == "health-observations" || parts[1] == "health-policies") || len(parts) >= 4 && parts[1] == "instances" && parts[3] == "health-checks" {
			if len(parts) == 6 && parts[5] == "run" {
				return ScopeHealthExecute
			}
			if read {
				return ScopeHealthRead
			}
			return ScopeHealthWrite
		}
		if read {
			return ScopeRegistryRead
		}
		return ScopeRegistryWrite
	}
	switch path {
	case "/api/v1/health/reports":
		return ScopeHealthReport
	case "/api/v1/health/reporter-bindings":
		return ScopeAdmin
	}
	if isRPC && rpcService == "HealthService" || strings.HasPrefix(path, "/api/v1/health/") {
		if strings.Contains(path, "/Run") || strings.HasSuffix(path, "/run") {
			return ScopeHealthExecute
		}
		if read {
			return ScopeHealthRead
		}
		return ScopeHealthWrite
	}
	if isRPC && rpcService == "IncidentService" || strings.HasPrefix(path, "/api/v1/incidents") {
		if read {
			return ScopeIncidentRead
		}
		return ScopeIncidentResolve
	}
	if isRPC && rpcService == "EventService" || strings.HasPrefix(path, "/api/v1/events/") {
		return ScopeEventsRead
	}
	if strings.HasPrefix(path, "/api/v1/services") || strings.HasPrefix(path, "/api/v1/environments") || isRPC {
		if read {
			return ScopeRegistryRead
		}
		return ScopeRegistryWrite
	}
	if read {
		return ScopeRead
	}
	if strings.Contains(path, "/CreateUser") || strings.Contains(path, "/CreateAPIToken") || strings.Contains(path, "/RevokeAPIToken") {
		return ScopeAdmin
	}
	return ScopeWrite
}

func isPublicPath(path string) bool {
	return path == "/api/v1/auth/login" || path == "/api/v1/ping"
}

func passwordChangeAllowed(path string) bool {
	return path == "/api/v1/auth/me" || path == "/api/v1/auth/logout" || path == "/api/v1/auth/password"
}

func writeAuthError(w http.ResponseWriter, status int, message string) {
	recordAccessRejection(status, message)
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="alauda"`)
	}
	code := "authentication_required"
	if status == http.StatusForbidden {
		code = "permission_denied"
	}
	if message == "password_change_required" {
		code = message
	}
	problem.Write(w, status, code, message, nil)
}

func bearerToken(header string) string {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(header, prefix))
}

func RequestCookieName(r *http.Request, name string) string {
	if servertls.RuntimeHTTP(r) {
		return name + "_http"
	}
	return name
}
