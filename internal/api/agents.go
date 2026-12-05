package api

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
)

const agentsAPI = settingsAPI + "/agents"

func agentBody(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		publicError(w, 400, "invalid_payload", "Invalid agent protocol message.", nil)
		return false
	}
	return true
}
func agentPermissions(r *http.Request) map[string]bool {
	p, _ := auth.PrincipalFromContext(r.Context())
	out := map[string]bool{}
	for _, key := range []string{"enroll", "manage", "revoke", "assign"} {
		out[key] = auth.HasScope(p.Scopes, auth.Scope("agents."+key))
	}
	out["audit"] = auth.HasScope(p.Scopes, "security.audit.read")
	return out
}

func registerAgents(root, admin *http.ServeMux, db *storage.Database, cfg *config.Config, executor *health.Executor) {
	origin, originErr := agentwire.Origin(cfg.Agents.CoreURL)
	enabled := cfg.Agents.Enabled && originErr == nil && cfg.Auth.Enabled
	manage := func(pattern string, handler http.HandlerFunc) {
		admin.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			p, ok := auth.PrincipalFromContext(r.Context())
			if !ok || p.UserID == "" || p.ApplicationKeyID != "" || p.Role == auth.RoleAutomation {
				publicError(w, 403, "permission_denied", "Human administrative authorization required.", nil)
				return
			}
			if r.Method != "GET" && (r.TLS == nil || !enabled && !strings.HasSuffix(pattern, "/revoke") && !strings.HasSuffix(pattern, "/disable")) {
				publicError(w, 503, "agents_disabled", "Distributed monitoring requires enabled HTTPS transport.", nil)
				return
			}
			if id := r.PathValue("id"); id != "" {
				if _, e := db.Agent(r.Context(), id); adminError(w, e) {
					return
				}
			}
			handler(w, r)
		})
	}
	manage("GET "+agentsAPI, func(w http.ResponseWriter, r *http.Request) {
		size, offset, ok := adminPage(w, r)
		if !ok {
			return
		}
		counts, e := db.AgentCounts(r.Context())
		if adminError(w, e) {
			return
		}
		rows, e := db.Agents(r.Context(), "", r.URL.Query().Get("search"), r.URL.Query().Get("environment"), size+1, offset)
		next := ""
		if len(rows) > size {
			rows = rows[:size]
			next = strconv.Itoa(offset + size)
		}
		if !adminError(w, e) {
			writeJSON(w, 200, map[string]any{"agents": rows, "nextPageToken": next, "counts": counts, "enabled": enabled && r.TLS != nil, "coreUrl": origin, "permissions": agentPermissions(r)})
		}
	})
	manage("POST "+agentsAPI+"/enrollments", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name          string
			EnvironmentID string
			Minutes       int
		}
		if !agentBody(w, r, &in) {
			return
		}
		if in.Minutes == 0 {
			in.Minutes = 15
		}
		if !agentwire.Label.MatchString(in.Name) || !agentwire.ID(in.EnvironmentID) || in.Minutes < 1 || in.Minutes > 15 {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		p, _ := auth.PrincipalFromContext(r.Context())
		if len(p.EnvironmentIDs) > 0 && !slices.Contains(p.EnvironmentIDs, in.EnvironmentID) {
			adminError(w, storage.ErrAdminPermission)
			return
		}
		token, hash, e := auth.NewToken()
		if adminError(w, e) {
			return
		}
		id := uuid.NewString()
		expires := time.Now().Add(time.Duration(in.Minutes) * time.Minute).Unix()
		if !adminError(w, db.InviteAgent(r.Context(), adminActor(r), id, in.Name, in.EnvironmentID, hash, expires)) {
			writeJSON(w, 201, map[string]any{"id": id, "enrollmentToken": token, "expiresAt": expires})
		}
	})
	for action, status := range map[string]string{"revoke": "Revoked", "disable": "Disabled", "enable": "Enabled"} {
		manage("POST "+agentsAPI+"/{id}/"+action, func(w http.ResponseWriter, r *http.Request) {
			if !adminError(w, db.SetAgentStatus(r.Context(), adminActor(r), r.PathValue("id"), status)) {
				writeJSON(w, 200, map[string]bool{"updated": true})
			}
		})
	}
	manage("GET "+agentsAPI+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		a, e := db.Agent(r.Context(), r.PathValue("id"))
		if !adminError(w, e) {
			writeJSON(w, 200, a)
		}
	})
	manage("GET "+agentsAPI+"/options/checks/{check}", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id := r.PathValue("check")
		rows, e := db.Agents(ctx, id, "", "", 100, 0)
		if adminError(w, e) {
			return
		}
		choices := []storage.AgentView{}
		for _, a := range rows {
			if a.Check == id {
				choices = append(choices, a)
				continue
			}
			if !enabled || r.TLS == nil || a.LocalCheck != id || a.Check != "" || a.Readiness != "Ready" {
				continue
			}
			c, e := db.AgentCheck(ctx, executor, a.Environment, id)
			if e == nil && a.Revision == c.Definition.Revision() {
				choices = append(choices, a)
			}
		}
		writeJSON(w, 200, map[string]any{"agents": choices, "canAssign": enabled && r.TLS != nil && agentPermissions(r)["assign"]})
	})
	manage("GET "+agentsAPI+"/{id}/audit", func(w http.ResponseWriter, r *http.Request) {
		if !agentPermissions(r)["audit"] {
			adminError(w, storage.ErrAdminPermission)
			return
		}
		items, _, e := storage.NewAuditRepository(db).List(r.Context(), storage.AuditFilters{ResourceType: "Agent", ResourceID: r.PathValue("id")}, 25, "")
		if adminError(w, e) {
			return
		}
		rows := []map[string]any{}
		for _, item := range items {
			rows = append(rows, map[string]any{"time": item.Timestamp, "action": item.Action, "actor": item.Actor, "outcome": item.Status})
		}
		writeJSON(w, 200, rows)
	})
	manage("GET "+agentsAPI+"/{id}/history", func(w http.ResponseWriter, r *http.Request) {
		out, e := db.AgentResults(r.Context(), r.PathValue("id"))
		if !adminError(w, e) {
			writeJSON(w, 200, out)
		}
	})
	manage("PUT "+agentsAPI+"/{id}/assignment", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			CheckID       string
			ExpectedCheck string
		}
		if !agentBody(w, r, &in) {
			return
		}
		a, e := db.Agent(r.Context(), r.PathValue("id"))
		if adminError(w, e) {
			return
		}
		if in.ExpectedCheck != a.Check {
			adminError(w, storage.ErrAdminConflict)
			return
		}
		rev := ""
		if in.CheckID != "" {
			c, e := db.AgentCheck(r.Context(), executor, a.Environment, in.CheckID)
			if adminError(w, e) {
				return
			}
			rev = c.Definition.Revision()
		}
		if !adminError(w, db.SetAssignment(r.Context(), adminActor(r), a.ID, in.CheckID, rev, in.ExpectedCheck)) {
			writeJSON(w, 200, map[string]bool{"updated": true})
		}
	})
	manage("POST "+agentsAPI+"/{id}/test", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		a, e := db.Agent(ctx, r.PathValue("id"))
		if adminError(w, e) {
			return
		}
		c, e := db.AgentCheck(ctx, executor, a.Environment, a.Check)
		if adminError(w, e) {
			return
		}
		if a.Connectivity != "Online" || a.Readiness != "Ready" || a.Revision != c.Definition.Revision() {
			publicError(w, 409, "AgentUnavailable", "Execution source unavailable.", nil)
			return
		}
		// Reserve this exact test ID so a previous/scheduled result cannot satisfy the preview.
		job, e := db.QueueAgentTest(ctx, adminActor(r), a, c)
		if !adminError(w, e) {
			writeJSON(w, 202, map[string]string{"id": job, "state": "Pending"})
		}
	})
	if !enabled {
		return
	}
	limit := newRateLimitMiddleware(config.RateLimitConfig{Enabled: true, RequestsPerMinute: 120, Burst: 30})
	root.Handle(agentwire.Prefix, limit(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.TLS == nil || r.Method != "POST" || r.URL.RawQuery != "" {
			http.Error(w, "Secure agent transport required", 403)
			return
		}
		if r.Header.Get("Alauda-Protocol") != agentwire.Protocol {
			http.Error(w, "AgentProtocolIncompatible", 426)
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || len(token) != 46 {
			http.Error(w, "Invalid identity", 401)
			return
		}
		hash := auth.HashToken(token)
		ctx := r.Context()
		path := strings.TrimPrefix(r.URL.Path, agentwire.Prefix)
		reject := func(e error) bool {
			if errors.Is(e, sql.ErrNoRows) {
				slog.WarnContext(ctx, "Agent authentication or replay rejected", "operation", "agent protocol")
				http.Error(w, "Invalid identity or lease", 401)
				return true
			}
			return adminError(w, e)
		}
		switch path {
		case "enroll":
			var in agentwire.Enrollment
			if !agentBody(w, r, &in) {
				return
			}
			if !agentwire.Label.MatchString(in.Host) || in.Architecture != "amd64" && in.Architecture != "arm64" || !agentwire.Label.MatchString(in.Version) {
				adminError(w, storage.ErrAdminInvalid)
				return
			}
			secret, verifier, e := auth.NewToken()
			if reject(e) {
				return
			}
			id, e := db.EnrollAgent(ctx, hash, verifier, in)
			if reject(e) {
				return
			}
			id.Credential = secret
			writeJSON(w, 201, id)
			return
		case "auth/status":
			var id string
			e := db.QueryRow(ctx, "SELECT a.id FROM monitoring_agents a JOIN environments e ON e.id=a.environment_id WHERE a.identity_hash=? AND a.status='Enabled' AND e.enabled=TRUE AND e.deleted_at IS NULL", hash).Scan(&id)
			if !reject(e) {
				w.WriteHeader(204)
			}
			return
		case "auth/token":
			secret, verifier, e := auth.NewToken()
			if reject(e) {
				return
			}
			expires := time.Now().Add(2 * time.Minute).Unix()
			e = db.AgentToken(ctx, hash, verifier, expires)
			if errors.Is(e, sql.ErrNoRows) {
				var status string
				if db.QueryRow(ctx, "SELECT status FROM monitoring_agents WHERE identity_hash=?", hash).Scan(&status) == nil && status == "Revoked" {
					http.Error(w, "AgentIdentityRevoked", 410)
					return
				}
			}
			if !reject(e) {
				writeJSON(w, 200, agentwire.Session{Token: secret, Expires: expires})
			}
			return
		}
		seq, e := strconv.ParseInt(r.Header.Get("Alauda-Sequence"), 10, 64)
		if e != nil || seq <= 0 {
			http.Error(w, "Invalid sequence", 401)
			return
		}
		a, e := db.AgentSession(ctx, hash, seq)
		if reject(e) {
			return
		}
		switch path {
		case "heartbeat":
			var b agentwire.Beat
			if !agentBody(w, r, &b) {
				return
			}
			if !agentwire.Label.MatchString(b.Version) {
				adminError(w, storage.ErrAdminInvalid)
				return
			}
			if b.Readiness == "Ready" {
				if !agentwire.Digest.MatchString(b.Policy) || !agentwire.Digest.MatchString(b.Configuration) || !agentwire.ID(b.Executor) || !agentwire.ID(b.Check) || b.Timeout < 1 || b.Timeout > 30 {
					adminError(w, storage.ErrAdminInvalid)
					return
				}
			} else if b.Readiness == "Restricted" || b.Readiness == "Invalid policy" {
				b = agentwire.Beat{Version: b.Version, Readiness: b.Readiness}
			} else {
				adminError(w, storage.ErrAdminInvalid)
				return
			}
			if !reject(db.AgentHeartbeat(ctx, a.ID, hash, b)) {
				w.WriteHeader(204)
			}
		case "jobs/poll":
			if a.Check == "" || a.Readiness != "Ready" {
				w.WriteHeader(204)
				return
			}
			c, e := db.AgentCheck(ctx, executor, a.Environment, a.Check)
			if errors.Is(e, storage.ErrAgentPolicy) || errors.Is(e, storage.ErrAdminInvalid) || errors.Is(e, storage.ErrAdminPermission) || errors.Is(e, sql.ErrNoRows) {
				w.WriteHeader(204)
				return
			}
			if reject(e) {
				return
			}
			j, e := db.LeaseAgent(ctx, a, hash, c)
			if reject(e) {
				return
			}
			if j == nil {
				w.WriteHeader(204)
				return
			}
			writeJSON(w, 200, j)
		case "jobs/complete":
			var report agentwire.Report
			if !agentBody(w, r, &report) {
				return
			}
			c, e := db.AgentCheck(ctx, executor, a.Environment, a.Check)
			if reject(e) {
				return
			}
			if !adminError(w, db.CompleteAgent(ctx, a, hash, c, report)) {
				w.WriteHeader(204)
			}
		case "leave":
			if !reject(db.SetAgentStatus(ctx, storage.AdminActor{Name: "agent", ID: a.ID}, a.ID, "Revoked")) {
				w.WriteHeader(204)
			}
		default:
			http.NotFound(w, r)
		}
	})))
}
