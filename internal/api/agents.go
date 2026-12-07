package api

import (
	"context"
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

type agentDeletionInput struct {
	Confirmed             bool    `json:"confirmed"`
	ExpectedCheck         *string `json:"expectedCheck"`
	AcknowledgeAssignment bool    `json:"acknowledgeAssignment,omitempty"`
}

func agentBody(w http.ResponseWriter, r *http.Request, v any) bool {
	return boundedAgentBody(w, r, v, 4096)
}

func agentCertificateBody(w http.ResponseWriter, r *http.Request, v any) bool {
	return boundedAgentBody(w, r, v, 24576)
}

func boundedAgentBody(w http.ResponseWriter, r *http.Request, v any, maximum int64) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maximum))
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
		out[key] = r.TLS != nil && auth.HasScope(p.Scopes, auth.Scope("agents."+key))
	}
	out["delete"] = out["manage"] && out["revoke"]
	out["audit"] = auth.HasScope(p.Scopes, "security.audit.read")
	return out
}

func registerAgents(root, admin *http.ServeMux, db *storage.Database, cfg *config.Config, executor *health.Executor) {
	origin, originErr := agentwire.Origin(cfg.Agents.CoreURL)
	enabled := cfg.Agents.Enabled && originErr == nil && cfg.Auth.Enabled
	certificates := newAgentCertificates(db, cfg.Agents.Certificates)
	if cfg.Agents.Enabled {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if err := db.RecordAgentCertificateDeployment(ctx, certificates.config.Managed, certificates.config.ExternalCAFile != "", certificates.externalFingerprints,
			int(certificates.lifetime.Hours()), int(certificates.renewal.Hours()), certificates.minutes); err != nil {
			slog.Warn("Agent certificate deployment audit unavailable")
		}
		cancel()
	}
	manage := func(pattern string, handler http.HandlerFunc) {
		admin.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			p, ok := auth.PrincipalFromContext(r.Context())
			if !ok || p.UserID == "" || p.ApplicationKeyID != "" || p.Role == auth.RoleAutomation {
				publicError(w, 403, "permission_denied", "Human administrative authorization required.", nil)
				return
			}
			if r.Method != "GET" && (r.TLS == nil || !enabled && r.Method != "DELETE" && !strings.HasSuffix(pattern, "/revoke") && !strings.HasSuffix(pattern, "/disable")) {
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
	certificates.registerAdmin(manage, enabled)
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
			modes := []string{agentwire.Legacy}
			if enabled && r.TLS != nil && agentPermissions(r)["enroll"] {
				if status, _ := certificates.canIssue(r, time.Now()); status == "Active" || status == "Expiring soon" {
					modes = append(modes, agentwire.Managed)
				}
				if certificates.externalRoots != nil {
					modes = append(modes, agentwire.External)
				}
			}
			writeJSON(w, 200, map[string]any{"certificateModes": modes, "enrollmentMinutes": certificates.minutes, "agents": rows, "nextPageToken": next, "counts": counts, "enabled": enabled && r.TLS != nil, "coreUrl": origin, "serverCARequired": cfg.Server.TLSModeSetting == "auto", "permissions": agentPermissions(r)})
		}
	})
	manage("POST "+agentsAPI+"/enrollments", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name          string
			EnvironmentID string
			Minutes       int
			Mode          string
			Certificate   string
		}
		if !agentCertificateBody(w, r, &in) {
			return
		}
		if in.Mode == "" {
			in.Mode = agentwire.Legacy
		}
		if !agentwire.Label.MatchString(in.Name) || !agentwire.ID(in.EnvironmentID) {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		p, _ := auth.PrincipalFromContext(r.Context())
		if len(p.EnvironmentIDs) > 0 && !slices.Contains(p.EnvironmentIDs, in.EnvironmentID) {
			adminError(w, storage.ErrAdminPermission)
			return
		}
		id := uuid.NewString()
		now := time.Now()
		maximum := 15
		switch in.Mode {
		case agentwire.Managed:
			if !certificates.issuanceReady(w, r, now) {
				return
			}
			maximum = certificates.minutes
		case agentwire.External:
			cert, err := certificates.externalCertificate(in.Certificate, now)
			if certificateError(w, err) {
				return
			}
			if !adminError(w, db.RegisterExternalAgent(r.Context(), adminActor(r), id, in.Name, in.EnvironmentID, cert, now.Unix())) {
				writeJSON(w, 201, map[string]string{"id": id})
			}
			return
		case agentwire.Legacy:
		default:
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		if in.Minutes == 0 {
			in.Minutes = maximum
		}
		if in.Minutes < 1 || in.Minutes > maximum || in.Certificate != "" {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		token, hash, e := auth.NewToken()
		if adminError(w, e) {
			return
		}
		expires := now.Add(time.Duration(in.Minutes) * time.Minute).Unix()
		if !adminError(w, db.InviteAgentMode(r.Context(), adminActor(r), id, in.Name, in.EnvironmentID, hash, expires, in.Mode)) {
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
	manage("PUT "+agentsAPI+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		var input struct{ Name string }
		if agentBody(w, r, &input) && !adminError(w, db.RenameAgent(r.Context(), adminActor(r), r.PathValue("id"), input.Name)) {
			w.WriteHeader(http.StatusNoContent)
		}
	})
	manage("DELETE "+agentsAPI+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !agentPermissions(r)["delete"] {
			adminError(w, storage.ErrAdminPermission)
			return
		}
		var input agentDeletionInput
		if !agentBody(w, r, &input) {
			return
		}
		if !input.Confirmed || input.ExpectedCheck == nil {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		if !adminError(w, db.DeleteAgent(r.Context(), adminActor(r), r.PathValue("id"), *input.ExpectedCheck, input.AcknowledgeAssignment)) {
			w.WriteHeader(http.StatusNoContent)
		}
	})
	manage("GET "+agentsAPI+"/options/checks/{check}", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id := r.PathValue("check")
		// Resolve the check before returning assignment or tombstone metadata.
		if _, err := storage.NewHealthRepository(db).GetHealthCheckTarget(ctx, id); adminError(w, err) {
			return
		}
		reassign, err := db.CheckRequiresAgentReassignment(ctx, id)
		if adminError(w, err) {
			return
		}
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
		writeJSON(w, 200, map[string]any{"agents": choices, "canAssign": enabled && r.TLS != nil && agentPermissions(r)["assign"], "requiresReassignment": reassign})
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
	certificateSlots := make(chan struct{}, 8)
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
		hasToken := ok && len(token) == 46
		ctx := r.Context()
		path := strings.TrimPrefix(r.URL.Path, agentwire.Prefix)
		now := time.Now()

		certificateOperation := strings.HasPrefix(path, "certificates/")
		if certificateOperation {
			select {
			case certificateSlots <- struct{}{}:
				defer func() { <-certificateSlots }()
			default:
				w.WriteHeader(429)
				return
			}
		}
		if path == "certificates/enroll" {
			if !hasToken {
				rejectAgentEnrollment(w, r, http.StatusUnauthorized, "EnrollmentTokenInvalid", "")
				return
			}
			certificates.enroll(w, r, auth.HashToken(token), now)
			return
		}
		var peer storage.AgentCertificatePeer
		var fingerprint string
		if certificateOperation || len(r.TLS.PeerCertificates) != 0 {
			var e error
			peer, fingerprint, e = certificates.peer(r, now)
			if e != nil {
				http.Error(w, "Invalid agent certificate", 401)
				return
			}
			if peer.Status == "Revoked" || peer.Status == "Deleted" {
				http.Error(w, "AgentIdentityRevoked", 410)
				return
			}
			if peer.Status != "Enabled" {
				http.Error(w, "AgentDisabled", 403)
				return
			}
			if certificateOperation {
				certificates.certificateOperation(w, r, path, peer, fingerprint, now)
				return
			}
			if !peer.Active {
				http.Error(w, "Invalid agent certificate", 401)
				return
			}
		}
		if !hasToken && !(fingerprint != "" && (path == "auth/status" || path == "auth/token")) {
			http.Error(w, "Invalid identity", 401)
			return
		}
		hash := auth.HashToken(token)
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
			if fingerprint != "" {
				w.WriteHeader(401)
				return
			}
			var in agentwire.Enrollment
			if !agentBody(w, r, &in) {
				return
			}
			if !validAgentEnrollment(in) {
				adminError(w, storage.ErrAdminInvalid)
				return
			}
			secret, verifier, e := auth.NewToken()
			if reject(e) {
				return
			}
			id, e := db.EnrollAgent(ctx, hash, verifier, in)
			if errors.Is(e, sql.ErrNoRows) {
				agentID, code, err := db.AgentInvitation(ctx, hash, agentwire.Legacy, now.Unix())
				if errors.Is(err, sql.ErrNoRows) {
					code = "EnrollmentTokenInvalid"
				} else if adminError(w, err) {
					return
				}
				if code == "" {
					code = "EnrollmentTokenUnavailable"
				}
				rejectAgentEnrollment(w, r, http.StatusUnauthorized, code, agentID)
				return
			}
			if reject(e) {
				return
			}
			id.Credential = secret
			writeJSON(w, 201, id)
			return
		case "auth/status":
			if fingerprint != "" {
				w.WriteHeader(204)
				return
			}
			var id string
			e := db.QueryRow(ctx, "SELECT a.id FROM monitoring_agents a JOIN environments e ON e.id=a.environment_id WHERE a.identity_hash=? AND a.identity_mode='Legacy' AND a.status='Enabled' AND e.enabled=TRUE AND e.deleted_at IS NULL", hash).Scan(&id)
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
			if fingerprint != "" {
				e = db.AgentCertificateToken(ctx, peer.ID, fingerprint, verifier, expires, now.Unix())
			} else {
				e = db.AgentToken(ctx, hash, verifier, expires)
			}
			if fingerprint == "" && errors.Is(e, sql.ErrNoRows) {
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
		a, e := db.AgentSessionForCertificate(ctx, hash, seq, fingerprint)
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
