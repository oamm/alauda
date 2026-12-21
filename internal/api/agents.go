package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/health"
	"github.com/company/service-registry/internal/servertls"
	"github.com/company/service-registry/internal/storage"
	"github.com/company/service-registry/internal/telemetry/perf"
	"github.com/google/uuid"
)

const agentsAPI = settingsAPI + "/agents"

type agentDeletionInput struct {
	Confirmed     bool    `json:"confirmed"`
	ExpectedCheck *string `json:"expectedCheck"`
	// Retained for older clients. An acknowledgement cannot override an assignment.
	AcknowledgeAssignment bool `json:"acknowledgeAssignment,omitempty"`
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

func registerAgents(root, admin *http.ServeMux, db *storage.Database, cfg *config.Config, executor *health.Executor, manager *servertls.Manager) {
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
			// Deletion authorizes both capabilities before resolving the scoped row inside its transaction.
			if id := r.PathValue("id"); id != "" && pattern != "DELETE "+agentsAPI+"/{id}" {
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
		counts, e := db.AgentCounts(r.Context(), r.URL.Query().Get("environment"))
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
			modes := []string{}
			unavailable := map[string]string{}
			reason := ""
			switch {
			case originErr != nil:
				reason = "Configure agents.coreUrl with the HTTPS endpoint reachable from the agent."
			case !cfg.Agents.Enabled:
				reason = "Enable agents.enabled in the Core deployment."
			case !enabled || r.TLS == nil:
				reason = "Enrollment requires authenticated access over native Core HTTPS."
			case !agentPermissions(r)["enroll"]:
				reason = "Agent enrollment permission is required."
			}
			if reason != "" {
				for _, mode := range []string{agentwire.Managed, agentwire.External, agentwire.Legacy} {
					unavailable[mode] = reason
				}
			} else {
				modes = append(modes, agentwire.Legacy)
				status, _ := certificates.canIssue(r, time.Now())
				if status == "Active" || status == "Expiring soon" {
					modes = append(modes, agentwire.Managed)
				} else {
					switch status {
					case "Not initialized":
						unavailable[agentwire.Managed] = "Initialize the agent CA in Settings > Agent identity."
					case "Disabled":
						unavailable[agentwire.Managed] = "Enable agents.certificates.managed in the deployment."
					case "Custody unavailable":
						unavailable[agentwire.Managed] = "Configure or restore the dedicated ALAUDA_AGENT_CA_KEY in the deployment."
					default:
						unavailable[agentwire.Managed] = "Check the agent CA in Settings > Agent identity (" + status + ")."
					}
				}
				if certificates.externalRoots != nil {
					modes = append(modes, agentwire.External)
				} else {
					unavailable[agentwire.External] = "Configure a valid agents.certificates.externalCAFile in the deployment."
				}
			}
			managedServerCA := cfg.Server.TLSMode() == servertls.Auto
			if manager != nil {
				managedServerCA = manager.Status(time.Now()).CertificateSource == "Managed server CA"
			}
			writeJSON(w, 200, map[string]any{"certificateModes": modes, "unavailableModes": unavailable, "enrollmentIssue": reason, "enrollmentMinutes": certificates.minutes, "agents": rows, "nextPageToken": next, "counts": counts, "enabled": enabled && r.TLS != nil, "coreUrl": origin, "serverUsesManagedCA": managedServerCA, "serverCARequired": managedServerCA, "permissions": agentPermissions(r)})
		}
	})
	manage("POST "+agentsAPI+"/enrollments", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name           string
			EnvironmentID  string
			EnvironmentIDs []string
			Minutes        int
			Mode           string
			Certificate    string
		}
		if !agentCertificateBody(w, r, &in) {
			return
		}
		if in.Mode == "" {
			in.Mode = agentwire.Legacy
		}
		if in.EnvironmentIDs == nil && in.EnvironmentID != "" {
			in.EnvironmentIDs = []string{in.EnvironmentID}
		}
		if !agentwire.Label.MatchString(in.Name) || len(in.EnvironmentIDs) == 0 || (in.EnvironmentID != "" && in.EnvironmentID != in.EnvironmentIDs[0]) {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		p, _ := auth.PrincipalFromContext(r.Context())
		for _, env := range in.EnvironmentIDs {
			if !agentwire.ID(env) {
				adminError(w, storage.ErrAdminInvalid)
				return
			}
			if len(p.EnvironmentIDs) > 0 && !slices.Contains(p.EnvironmentIDs, env) {
				adminError(w, storage.ErrAdminPermission)
				return
			}
		}
		in.EnvironmentID = in.EnvironmentIDs[0]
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
			if !adminError(w, db.RegisterExternalAgent(r.Context(), adminActor(r), id, in.Name, in.EnvironmentID, cert, now.Unix(), in.EnvironmentIDs[1:]...)) {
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
		if !adminError(w, db.InviteAgentMode(r.Context(), adminActor(r), id, in.Name, in.EnvironmentID, hash, expires, in.Mode, in.EnvironmentIDs[1:]...)) {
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
		var input struct {
			Name                                   string
			EnvironmentIDs, ExpectedEnvironmentIDs []string
		}
		if !agentBody(w, r, &input) {
			return
		}
		var err error
		if input.EnvironmentIDs == nil && input.ExpectedEnvironmentIDs == nil {
			err = db.RenameAgent(r.Context(), adminActor(r), r.PathValue("id"), input.Name)
		} else {
			if !agentPermissions(r)["enroll"] {
				adminError(w, storage.ErrAdminPermission)
				return
			}
			err = db.EditAgent(r.Context(), adminActor(r), r.PathValue("id"), input.Name, input.EnvironmentIDs, input.ExpectedEnvironmentIDs)
			if errors.Is(err, storage.ErrAgentAssigned) {
				publicError(w, 409, "agent_has_assignments", "Detach the assigned health check before removing its environment.", nil)
				return
			}
		}
		if !adminError(w, err) {
			w.WriteHeader(http.StatusNoContent)
		}
	})
	manage("DELETE "+agentsAPI+"/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !agentPermissions(r)["delete"] {
			publicError(w, 403, "permission_denied", "Deleting an agent requires both agent management and revocation permissions.", nil)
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
		err := db.DeleteAgent(r.Context(), adminActor(r), r.PathValue("id"), *input.ExpectedCheck)
		kind := storage.ClassifyError(err)
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, storage.ErrAgentAssigned):
			publicError(w, 409, "agent_has_assignments", storage.ErrAgentAssigned.Error(), nil)
		case errors.Is(err, sql.ErrNoRows):
			p, _ := auth.PrincipalFromContext(r.Context())
			message := "This agent is no longer in the inventory. Refresh the agent list."
			if len(p.EnvironmentIDs) > 0 {
				message = "This agent is no longer in your authorized environments. Refresh the agent list or check your environment access."
			}
			publicError(w, 404, "agent_not_found", message, nil)
		case errors.Is(err, storage.ErrAdminConflict), kind == storage.ErrorConflict, kind == storage.ErrorPrecondition:
			publicError(w, 409, "agent_deletion_conflict", "The agent or its dependencies changed. Refresh the inventory and try again.", nil)
		case kind == storage.ErrorUnavailable:
			publicError(w, 503, "agent_deletion_busy", "Another operation is changing the agent. Try again.", nil)
		default:
			publicError(w, 500, "agent_deletion_failed", "Core could not complete the deletion. Refresh the inventory before retrying.", nil)
		}
	})
	checkOptions := func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		id := r.PathValue("check")
		environment := r.URL.Query().Get("environmentId")
		canAssign := enabled && r.TLS != nil && agentPermissions(r)["assign"]
		choices := []storage.AgentView{}
		var reassign, assigned bool
		if id != "" {
			target, err := storage.NewHealthRepository(db).CredentialConfigurationTarget(ctx, id)
			if adminError(w, err) {
				return
			}
			environment = target.EnvironmentID
			reassign, err = db.CheckRequiresAgentReassignment(ctx, id)
			if adminError(w, err) {
				return
			}
			owner, err := db.CheckAgent(ctx, id)
			if adminError(w, err) {
				return
			}
			assigned = owner != ""
			if assigned && !reassign {
				a, err := db.Agent(ctx, owner)
				if err == nil {
					choices = append(choices, a)
				} else if !errors.Is(err, sql.ErrNoRows) {
					adminError(w, err)
					return
				}
			}
		} else if environment != "" {
			rows, err := db.Agents(ctx, "", "", environment, 100, 0)
			if adminError(w, err) {
				return
			}
			choices = rows
		}

		writeJSON(w, 200, map[string]any{"agents": choices, "canAssign": canAssign, "requiresReassignment": reassign, "assigned": assigned})
	}
	manage("GET "+agentsAPI+"/options/checks", checkOptions)
	manage("GET "+agentsAPI+"/options/checks/{check}", checkOptions)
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
	registerExecutionRequests(manage, db)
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
			c, e := db.AgentCheck(r.Context(), executor, a.ID, in.CheckID)
			if errors.Is(e, storage.ErrAgentDeploymentRestriction) {
				adminError(w, storage.ErrAdminInvalid)
				return
			}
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
		var input struct {
			Check    string `json:"healthCheckId,omitempty"`
			Revision string `json:"requiredRevision"`
			Key      string `json:"idempotencyKey,omitempty"`
		}
		if r.ContentLength != 0 && !agentBody(w, r, &input) {
			return
		}
		a, e := db.Agent(ctx, r.PathValue("id"))
		if adminError(w, e) {
			return
		}
		if input.Check == "" && len(a.AssignedChecks) == 1 {
			input.Check = a.AssignedChecks[0]
		}
		if !slices.Contains(a.AssignedChecks, input.Check) {
			publicError(w, 409, "AgentAssignedCheckRequired", "The saved check is no longer assigned to this Agent.", nil)
			return
		}
		if input.Revision == "" {
			publicError(w, 400, "AgentMonitorRevisionRequired", "Provide the acknowledged revision of the saved monitor.", nil)
			return
		}
		if a.Connectivity != "Online" || a.Readiness != "Ready" {
			reason := a.ReadinessReason
			if reason == "" {
				reason = "AgentUnavailable"
			}
			publicError(w, 409, reason, "The selected Agent is unavailable. Check its connectivity and local execution policy.", nil)
			return
		}
		c, e := db.AgentCheck(ctx, executor, a.ID, input.Check)
		if errors.Is(e, storage.ErrAgentPolicy) {
			reason := storage.AgentCheckRejection(e)
			message := "The current network policy denies the assigned destination."
			switch reason {
			case "ProtectedDestination":
				message = "Alauda's mandatory destination protections deny this operation."
			case "ExplicitDenyRule":
				message = "A matching Core Deny rule blocks the assigned destination."
			case "NoMatchingAllowRule":
				message = "No active Core Allow rule matches this Agent, environment and destination."
			}
			publicError(w, 409, reason, message, nil)
			return
		}
		if errors.Is(e, storage.ErrAdminInvalid) || errors.Is(e, storage.ErrAgentDeploymentRestriction) {
			publicError(w, 409, "AgentDeploymentRestriction", "The Agent deployment policy does not permit this monitor operation or destination.", nil)
			return
		}
		if adminError(w, e) {
			return
		}
		job, e := db.QueueAgentExecution(ctx, adminActor(r), a, c, input.Revision, input.Key)
		if executionRequestError(w, e) {
			return
		}
		if !adminError(w, e) {
			writeJSON(w, 202, map[string]string{"id": job, "state": "Pending"})
		}
	})
	if !enabled {
		return
	}
	certificateSlots := make(chan struct{}, 8)
	communicationSlots := make(chan struct{}, 64)
	bootstrapLimit := &rateLimiter{clients: map[string]*rateBucket{}, rate: 2, burst: 30, now: time.Now}
	agentLimit := &rateLimiter{clients: map[string]*rateBucket{}, rate: 2, burst: 30, now: time.Now}
	globalLimit := &rateLimiter{clients: map[string]*rateBucket{}, rate: 600, burst: 600, now: time.Now}
	machine := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		defer func() { perf.HTTP["agent"].Observe(time.Since(started)) }()
		w.Header().Set("Cache-Control", "no-store")
		if r.TLS == nil || r.Method != "POST" || r.URL.RawQuery != "" {
			http.Error(w, "Secure agent transport required", 403)
			return
		}
		if r.Header.Get("Alauda-Protocol") != agentwire.Protocol {
			http.Error(w, "AgentProtocolIncompatible", 426)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, agentwire.Prefix)
		if !globalLimit.allow("agents") ||
			(path == "enroll" || strings.HasPrefix(path, "auth/") || strings.HasPrefix(path, "certificates/")) && !bootstrapLimit.allow(clientAddress(r)) {
			w.Header().Set("Retry-After", "2")
			http.Error(w, "AgentCommunicationBusy", http.StatusTooManyRequests)
			return
		}
		select {
		case communicationSlots <- struct{}{}:
			defer func() { <-communicationSlots }()
		default:
			w.Header().Set("Retry-After", "2")
			http.Error(w, "AgentCommunicationBusy", http.StatusTooManyRequests)
			return
		}
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		hasToken := ok && len(token) == 46
		ctx := r.Context()
		now := time.Now()

		certificateOperation := strings.HasPrefix(path, "certificates/")
		if certificateOperation {
			select {
			case certificateSlots <- struct{}{}:
				defer func() { <-certificateSlots }()
			default:
				w.Header().Set("Retry-After", "2")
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
			e := db.QueryRow(ctx, "SELECT a.id FROM monitoring_agents a WHERE a.identity_hash=? AND a.identity_mode='Legacy' AND a.status='Enabled' AND EXISTS(SELECT 1 FROM monitoring_agent_environments m JOIN environments e ON e.id=m.environment_id WHERE m.agent_id=a.id AND e.enabled=TRUE AND e.deleted_at IS NULL)", hash).Scan(&id)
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
				if db.QueryRow(ctx, "SELECT status FROM monitoring_agents WHERE identity_hash=?", hash).Scan(&status) == nil {
					switch status {
					case "Revoked":
						http.Error(w, "AgentIdentityRevoked", http.StatusGone)
						return
					case "Disabled":
						http.Error(w, agentwire.AgentDisabled, http.StatusForbidden)
						return
					}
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
		if !agentLimit.allow(a.ID) {
			w.Header().Set("Retry-After", "2")
			http.Error(w, "AgentCommunicationBusy", http.StatusTooManyRequests)
			return
		}
		switch path {
		case "heartbeat":
			perf.Activity["agent_heartbeat"].Add(1)
			var b agentwire.Beat
			if !boundedAgentBody(w, r, &b, 32768) {
				return
			}
			if !agentwire.Label.MatchString(b.Version) || b.Hostname != "" && !agentwire.Label.MatchString(b.Hostname) {
				adminError(w, storage.ErrAdminInvalid)
				return
			}
			if b.Readiness == "Ready" {
				if !b.ValidReadyPolicy() {
					adminError(w, storage.ErrAdminInvalid)
					return
				}
			} else if agentwire.LocalReadinessReason(b.Readiness) != "" {
				b = agentwire.Beat{Version: b.Version, Hostname: b.Hostname, Readiness: b.Readiness, HTTP: b.HTTP, DNS: b.DNS}
			} else {
				adminError(w, storage.ErrAdminInvalid)
				return
			}
			if !reject(db.AgentHeartbeat(ctx, a.ID, hash, b)) {
				w.WriteHeader(204)
			}
		case "schedule/sync":
			perf.Activity["agent_sync"].Add(1)
			var request agentwire.ScheduleRequest
			if !agentBody(w, r, &request) {
				return
			}
			if request.Schema != 0 && !allowAgentPoll(w, r, db, a.ID, hash, true) {
				return
			}
			grant, err := db.SynchronizeAgentSchedule(ctx, executor, a, hash, request,
				time.Duration(cfg.Agents.OfflineAuthorizationSeconds)*time.Second)
			if !adminError(w, err) {
				writeJSON(w, 200, grant)
			}
		case "schedule/ack":
			perf.Activity["agent_ack"].Add(1)
			var ack agentwire.ScheduleAcknowledgement
			if agentBody(w, r, &ack) && !adminError(w, db.AcknowledgeAgentSchedule(ctx, a.ID, hash, ack)) {
				w.WriteHeader(204)
			}
		case "schedule/result":
			var result agentwire.ScheduledResult
			if !agentBody(w, r, &result) {
				return
			}
			ack, err := db.IngestScheduledResult(ctx, a, hash, result)
			if !reject(err) {
				writeJSON(w, 200, ack)
			}
		case "jobs/poll":
			perf.Activity["agent_poll"].Add(1)
			if a.Readiness != "Ready" {
				w.WriteHeader(204)
				return
			}
			if a.AppliedRequestPoll > 0 && !allowAgentPoll(w, r, db, a.ID, hash, false) {
				return
			}
			if reject(db.RejectStaleExecutionRequests(ctx, a)) {
				return
			}
			checks, e := db.DueAgentChecks(ctx, a.ID)
			if reject(e) {
				return
			}
			for _, check := range checks {
				c, err := db.AgentCheck(ctx, executor, a.ID, check)
				if reason := storage.AgentCheckRejection(err); reason != "" {
					if reject(db.DeferAgentCheck(ctx, a.ID, check, reason)) {
						return
					}
					continue
				}
				if reject(err) {
					return
				}
				j, err := db.LeaseAgent(ctx, a, hash, c)
				if reject(err) {
					return
				}
				if j != nil {
					writeJSON(w, 200, j)
					return
				}
			}
			w.WriteHeader(204)
		case "jobs/start":
			var in struct {
				ID    string `json:"id"`
				Error string `json:"error,omitempty"`
			}
			if !agentBody(w, r, &in) {
				return
			}
			var err error
			if in.Error != "" {
				err = db.DeclineExecutionRequest(ctx, a.ID, hash, in.ID, in.Error)
			} else {
				err = db.StartExecutionRequest(ctx, a.ID, hash, in.ID)
			}
			if !executionRequestError(w, err) && !adminError(w, err) {
				w.WriteHeader(204)
			}
		case "jobs/complete":
			var report agentwire.Report
			if !agentBody(w, r, &report) {
				return
			}
			c, e := db.AgentDraft(ctx, executor, a, report.ID)
			if errors.Is(e, sql.ErrNoRows) {
				var check string
				e = db.QueryRow(ctx, "SELECT check_id FROM monitoring_agent_jobs WHERE id=? AND agent_id=? AND check_id IS NOT NULL AND request_kind=''", report.ID, a.ID).Scan(&check)
				if e == nil {
					c, e = db.AgentCheck(ctx, executor, a.ID, check)
				}
			}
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
	})
	root.Handle(agentwire.Prefix, machine)
	endpoint, _ := url.Parse(origin) // Validated by agentwire.Origin above.
	if endpoint.Path != "" {
		root.Handle(endpoint.Path+agentwire.Prefix, http.StripPrefix(endpoint.Path, machine))
	}
}
