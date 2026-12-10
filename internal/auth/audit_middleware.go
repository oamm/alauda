package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
)

type AuditLogger interface {
	Create(ctx context.Context, entry storage.AuditLog) (*storage.AuditLog, error)
}

func AuditMiddleware(logger AuditLogger, next http.Handler) http.Handler {
	if logger == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if AdministrationPath(r.URL.Path) {
			if adminMutation(r.Method, r.URL.Path) {
				auditAdminMutation(logger, next, w, r)
			} else {
				next.ServeHTTP(w, r)
			}
			return
		}
		required := RequiredScope(r.Method, r.URL.Path)
		if HasScope([]Scope{ScopeRead}, required) || required == ScopeHealthReport || isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}

		var body []byte
		// Keep the audit event for health administration while avoiding storage of
		// arbitrary configuration values, including requests validation rejects.
		logChanges := required != ScopeHealthWrite && required != ScopeHealthExecute && r.URL.Path != "/api/v1/health/reporter-bindings"
		if strings.HasPrefix(r.URL.Path, "/registry.v1.AlertService/") || strings.HasPrefix(r.URL.Path, "/api/v1/alerts/") || required == ScopeRegistryWrite {
			logChanges = false
		}
		switch required {
		case ScopeCategoriesCreate, ScopeCategoriesUpdate, ScopeCategoriesDelete, ScopeAssignCategory, ScopeBulkAssignCategory:
			logChanges = false
		}
		if r.Body != nil && logChanges {
			var err error
			body, err = io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "request body exceeds limit", http.StatusRequestEntityTooLarge)
				return
			}
			r.Body.Close()
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		principal, _ := PrincipalFromContext(r.Context())
		correlation, err := uuid.Parse(r.Header.Get("X-Correlation-ID"))
		if err != nil {
			correlation = uuid.New()
		}
		w.Header().Set("X-Correlation-ID", correlation.String())
		r = r.WithContext(storage.WithRegistryActor(r.Context(), storage.AdminActor{ID: actorID(principal), Name: actorName(principal), CorrelationID: correlation.String()}))
		rec := &auditResponseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		startedAt := time.Now().UTC()
		next.ServeHTTP(rec, r)

		entry := storage.AuditLog{
			Timestamp:         startedAt,
			Actor:             actorName(principal),
			ActorID:           actorID(principal),
			Action:            auditAction(r),
			ResourceType:      auditResourceType(r.URL.Path),
			ResourceID:        auditResourceID(r.URL.Path),
			Changes:           auditChanges(body),
			ChangeDescription: r.Method + " " + r.URL.Path,
			IP:                clientIP(r),
			UserAgent:         r.UserAgent(),
			Status:            auditStatus(rec.statusCode),
			Metadata: map[string]string{
				"correlationId": correlation.String(),
				"method":        r.Method,
				"path":          r.URL.Path,
				"statusCode":    statusCodeText(rec.statusCode),
			},
		}
		if rec.statusCode >= 400 {
			entry.ErrorMessage = http.StatusText(rec.statusCode)
		}
		if _, err := logger.Create(context.Background(), entry); err != nil {
			slog.Warn("Failed to write audit log", slog.String("error", err.Error()))
		}
	})
}

type auditResponseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (w *auditResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *auditResponseWriter) WriteHeader(statusCode int) {
	w.statusCode = statusCode
	w.ResponseWriter.WriteHeader(statusCode)
}

func auditStatus(statusCode int) string {
	if statusCode >= 200 && statusCode < 400 {
		return "success"
	}
	return "failure"
}

func auditAction(r *http.Request) string {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) > 0 {
		last := parts[len(parts)-1]
		if strings.Contains(last, "Service") {
			methodParts := strings.Split(last, "/")
			return methodParts[len(methodParts)-1]
		}
	}
	switch r.Method {
	case http.MethodPost:
		return "create"
	case http.MethodPut, http.MethodPatch:
		return "update"
	case http.MethodDelete:
		return "delete"
	default:
		return strings.ToLower(r.Method)
	}
}

func auditResourceType(path string) string {
	trimmed := strings.Trim(path, "/")
	if strings.HasPrefix(trimmed, "api/v1/auth/") {
		return "auth"
	}
	if strings.HasPrefix(trimmed, "api/v1/alerts/") {
		return "alert"
	}
	parts := strings.Split(trimmed, ".")
	if len(parts) >= 3 {
		servicePart := parts[len(parts)-1]
		if slash := strings.Index(servicePart, "/"); slash > 0 {
			return strings.TrimSuffix(servicePart[:slash], "Service")
		}
	}
	return "http"
}

func auditResourceID(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 4 && parts[0] == "api" {
		return parts[len(parts)-1]
	}
	return "-"
}

func auditChanges(body []byte) string {
	if len(body) == 0 {
		return ""
	}
	var payload any
	if err := json.Unmarshal(body, &payload); err != nil {
		return "[unparseable request body]"
	}
	redactValue(payload)
	sanitized, err := json.Marshal(payload)
	if err != nil {
		return ""
	}
	if len(sanitized) > 64*1024 {
		return string(sanitized[:64*1024]) + " [truncated]"
	}
	return string(sanitized)
}

func redactValue(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if sensitiveAuditKey(key) {
				typed[key] = "[REDACTED]"
				continue
			}
			redactValue(child)
		}
	case []any:
		for _, child := range typed {
			redactValue(child)
		}
	}
}

func sensitiveAuditKey(key string) bool {
	normalized := strings.ToLower(key)
	return strings.Contains(normalized, "password") ||
		strings.Contains(normalized, "token") ||
		strings.Contains(normalized, "secret") ||
		strings.Contains(normalized, "authorization")
}

func statusCodeText(statusCode int) string {
	text := http.StatusText(statusCode)
	if text == "" {
		return "unknown"
	}
	return text
}

func actorName(principal *Principal) string {
	if principal == nil {
		return "anonymous"
	}
	if principal.ApplicationKeyID != "" {
		return "application-key"
	}
	if principal.Username == "" {
		return "token"
	}
	return principal.Username
}

func actorID(principal *Principal) string {
	if principal == nil {
		return ""
	}
	if principal.UserID != "" {
		return principal.UserID
	}
	if principal.ApplicationKeyID != "" {
		return principal.ApplicationKeyID
	}
	return principal.TokenID
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return host
	}
	return r.RemoteAddr
}

const adminCorrelationKey contextKey = "auth.adminCorrelation"

func AdministrationCorrelationID(ctx context.Context) string {
	id, _ := ctx.Value(adminCorrelationKey).(string)
	return id
}

func adminMutation(method, path string) bool {
	return (method == http.MethodPost && (strings.HasPrefix(path, settingsPath+"/secret-") || strings.HasPrefix(path, settingsPath+"/agents/") ||
		strings.HasPrefix(path, settingsPath+"/tls/activation/"))) || method == http.MethodPut || method == http.MethodDelete ||
		method == http.MethodPost && (path == networkPath || path == settingsPath+"/maintenance/cleanup" || path == settingsPath+"/tls/renew")
}

func auditAdminMutation(logger AuditLogger, next http.Handler, w http.ResponseWriter, r *http.Request) {
	id := uuid.NewString()
	ctx := context.WithValue(r.Context(), adminCorrelationKey, id)
	w.Header().Set("X-Correlation-ID", id)
	response := &auditResponseWriter{ResponseWriter: w, statusCode: 200}
	next.ServeHTTP(response, r.WithContext(ctx))
	if response.statusCode < 400 {
		return
	}
	// Successful changes are written atomically by storage. Validation failures
	// record the outcome and correlation without persisting the submitted body.
	principal, _ := PrincipalFromContext(ctx)
	entry := storage.AuditLog{Actor: actorName(principal), ActorID: actorID(principal), Action: "administration.rejected",
		ResourceType: "administration", ResourceID: auditResourceID(r.URL.Path), Status: "failure",
		ChangeDescription: http.StatusText(response.statusCode), Metadata: map[string]string{"correlationId": id, "statusCode": statusCodeText(response.statusCode)}}
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if _, err := logger.Create(auditCtx, entry); err != nil {
		slog.Warn("Failed to record rejected administrative change", "correlationId", id)
	}
}
