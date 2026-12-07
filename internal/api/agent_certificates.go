package api

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/storage"
	"github.com/google/uuid"
)

func validAgentEnrollment(in agentwire.Enrollment) bool {
	return agentwire.Label.MatchString(in.Host) && (in.Architecture == "amd64" || in.Architecture == "arm64") && agentwire.Label.MatchString(in.Version)
}

func (a *agentCertificates) externalCertificate(in string, now time.Time) (storage.AgentCertificate, error) {
	chain, err := agentwire.Certificates(in, 8)
	if err != nil || agentwire.ValidateClient(chain, a.externalRoots, now) != nil {
		return storage.AgentCertificate{}, agentwire.ErrCertificate
	}
	leaf := chain[0]
	for _, u := range leaf.URIs {
		if strings.HasPrefix(u.String(), "urn:alauda:agent:") {
			return storage.AgentCertificate{}, agentwire.ErrCertificate
		}
	}
	return storage.AgentCertificate{PEM: certificatePEM(leaf.Raw), Fingerprint: agentwire.Fingerprint(leaf), KeyFingerprint: agentwire.KeyFingerprint(leaf), Expires: leaf.NotAfter.Unix()}, nil
}

func (a *agentCertificates) canIssue(r *http.Request, now time.Time) (string, agentAuthority) {
	if !a.config.Managed {
		return "Disabled", agentAuthority{}
	}
	ca, err := a.authority(r.Context())
	switch {
	case errors.Is(err, sql.ErrNoRows):
		if a.custody == nil {
			return "Custody unavailable", ca
		}
		return "Not initialized", ca
	case err != nil:
		return "Invalid", ca
	case now.Before(ca.certificate.NotBefore):
		return "Invalid", ca
	case !now.Before(ca.certificate.NotAfter):
		return "Expired", ca
	case a.lifetime == 0:
		return "Invalid policy", ca
	case now.Add(a.lifetime).After(ca.certificate.NotAfter):
		return "Rotation required", ca
	}
	if _, err = a.signingKey(ca); err != nil {
		return "Custody unavailable", ca
	}
	if now.AddDate(0, 0, 90).After(ca.certificate.NotAfter) {
		return "Expiring soon", ca
	}
	return "Active", ca
}

func (a *agentCertificates) registerAdmin(manage func(string, http.HandlerFunc), enabled bool) {
	canInitialize := func(r *http.Request) bool {
		p, ok := auth.PrincipalFromContext(r.Context())
		return ok && p.Role == auth.RoleAdministrator && len(p.EnvironmentIDs) == 0 &&
			auth.HasScope(p.Scopes, "agents.manage") && r.TLS != nil && enabled
	}

	manage("GET "+agentsAPI+"/certificate-authority", func(w http.ResponseWriter, r *http.Request) {
		status, ca := a.canIssue(r, time.Now())
		summary, err := a.db.CertificateCounts(r.Context())
		if adminError(w, err) {
			return
		}
		out := map[string]any{"managed": a.config.Managed, "external": a.config.ExternalCAFile != "", "externalTrusted": a.externalRoots != nil,
			"status": status, "lifetimeHours": int(a.lifetime.Hours()), "renewalHours": int(a.renewal.Hours()), "enrollmentMinutes": a.minutes,
			"canInitialize": status == "Not initialized" && canInitialize(r), "summary": summary}
		if ca.certificate != nil {
			out["certificate"] = agentwire.Metadata(ca.certificate)
			out["publicCertificate"] = ca.publicPEM
		}
		writeJSON(w, 200, out)
	})
	manage("POST "+agentsAPI+"/certificate-authority/initialize", func(w http.ResponseWriter, r *http.Request) {
		if !canInitialize(r) {
			adminError(w, storage.ErrAdminPermission)
			return
		}
		var in struct{ Confirmed bool }
		if !agentBody(w, r, &in) {
			return
		}
		if !in.Confirmed {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		if !certificateError(w, a.initialize(r.Context(), adminActor(r), time.Now())) {
			writeJSON(w, http.StatusCreated, map[string]bool{"initialized": true})
		}
	})
	manage("GET "+agentsAPI+"/{id}/certificate", func(w http.ResponseWriter, r *http.Request) {
		cert, err := a.db.AgentPublicCertificate(r.Context(), r.PathValue("id"))
		if !adminError(w, err) {
			writeJSON(w, 200, map[string]string{"certificate": cert})
		}
	})
	manage("POST "+agentsAPI+"/{id}/enrollment", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Action string }
		if !agentBody(w, r, &in) {
			return
		}
		id := r.PathValue("id")
		now := time.Now()
		current, err := a.db.Agent(r.Context(), id)
		if adminError(w, err) {
			return
		}
		change := a.db.ChangeManagedInvitation
		minutes := a.minutes
		if current.IdentityMode == agentwire.Legacy {
			change = a.db.ChangeLegacyInvitation
			minutes = 15
		} else if current.IdentityMode != agentwire.Managed {
			adminError(w, storage.ErrAdminInvalid)
			return
		}
		switch in.Action {
		case "Revoke":
			if !adminError(w, change(r.Context(), adminActor(r), id, "", 0, now.Unix())) {
				w.WriteHeader(204)
			}
		case "Replace":
			if current.IdentityMode == agentwire.Managed && !a.issuanceReady(w, r, now) {
				return
			}
			token, hash, err := auth.NewToken()
			if adminError(w, err) {
				return
			}
			expires := now.Add(time.Duration(minutes) * time.Minute).Unix()
			if !adminError(w, change(r.Context(), adminActor(r), id, hash, expires, now.Unix())) {
				writeJSON(w, 201, map[string]any{"id": id, "enrollmentToken": token, "expiresAt": expires})
			}
		default:
			adminError(w, storage.ErrAdminInvalid)
		}
	})
	manage("PUT "+agentsAPI+"/{id}/certificate", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Certificate string }
		if !agentCertificateBody(w, r, &in) {
			return
		}
		now := time.Now()
		cert, err := a.externalCertificate(in.Certificate, now)
		if certificateError(w, err) {
			return
		}
		if !adminError(w, a.db.ReplaceExternalAgentCertificate(r.Context(), adminActor(r), r.PathValue("id"), cert, now.Unix(), agentPermissions(r)["enroll"])) {
			w.WriteHeader(204)
		}
	})
}

func (a *agentCertificates) issuanceReady(w http.ResponseWriter, r *http.Request, now time.Time) bool {
	status, _ := a.canIssue(r, now)
	if status == "Active" || status == "Expiring soon" {
		return true
	}
	return !certificateError(w, errAuthorityUnavailable)
}

func certificateError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, errAuthorityUnavailable):
		publicError(w, 503, "AgentCAUnavailable", "Managed agent certificate issuance is unavailable. Review Settings → Agent identity.", nil)
	case errors.Is(err, agentwire.ErrCertificate):
		publicError(w, 400, "InvalidAgentCertificate", "Invalid agent certificate or signing request.", nil)
	default:
		return adminError(w, err)
	}
	return true
}

func (a *agentCertificates) peer(r *http.Request, now time.Time) (storage.AgentCertificatePeer, string, error) {
	if !a.config.Enabled() || r.TLS == nil || len(r.TLS.PeerCertificates) == 0 || len(r.TLS.PeerCertificates) > 8 {
		return storage.AgentCertificatePeer{}, "", agentwire.ErrCertificate
	}
	chain := r.TLS.PeerCertificates
	hash := agentwire.Fingerprint(chain[0])
	peer, err := a.db.AgentPeer(r.Context(), hash, now.Unix())
	if err != nil {
		return peer, "", err
	}
	switch peer.Mode {
	case agentwire.Managed:
		if !a.config.Managed {
			return peer, "", agentwire.ErrCertificate
		}
		ca, err := a.authority(r.Context())
		if err != nil || agentwire.ManagedLeaf(chain, ca.certificate, peer.ID, now) != nil {
			return peer, "", agentwire.ErrCertificate
		}
	case agentwire.External:
		if agentwire.ValidateClient(chain, a.externalRoots, now) != nil {
			return peer, "", agentwire.ErrCertificate
		}
	default:
		return peer, "", agentwire.ErrCertificate
	}
	return peer, hash, nil
}

func (a *agentCertificates) enroll(w http.ResponseWriter, r *http.Request, invite string, now time.Time) {
	if !a.config.Managed {
		w.WriteHeader(404)
		return
	}
	var in agentwire.CertificateEnrollment
	if !agentBody(w, r, &in) {
		return
	}
	if !validAgentEnrollment(in.Enrollment) {
		adminError(w, storage.ErrAdminInvalid)
		return
	}
	key, err := agentCSR(in.CSR)
	if certificateError(w, err) {
		return
	}
	ctx := r.Context()
	id, result, err := a.db.ManagedInvitation(ctx, invite, now.Unix())
	if errors.Is(err, sql.ErrNoRows) {
		rejectAgentEnrollment(w, r, http.StatusUnauthorized, "EnrollmentTokenInvalid", "")
		return
	}
	if adminError(w, err) {
		return
	}
	if result != "" {
		rejectAgentEnrollment(w, r, http.StatusConflict, result, id)
		return
	}
	cert, ca, err := a.issue(ctx, id, key, now)
	if certificateError(w, err) {
		return
	}
	actor := storage.AdminActor{Name: "agent", ID: id, CorrelationID: uuid.NewString()}
	out, err := a.db.EnrollManagedAgent(ctx, actor, id, invite, in.Enrollment, cert, now.Unix())
	if errors.Is(err, sql.ErrNoRows) {
		rejectAgentEnrollment(w, r, http.StatusConflict, "EnrollmentTokenUnavailable", id)
		return
	}
	if adminError(w, err) {
		return
	}
	out.Certificate, out.Authority, out.RenewalAt = cert.PEM, ca, cert.RenewalAt
	writeJSON(w, 201, out)
}

func (a *agentCertificates) certificateOperation(w http.ResponseWriter, r *http.Request, path string, peer storage.AgentCertificatePeer, hash string, now time.Time) {
	ctx := r.Context()
	actor := storage.AdminActor{Name: "agent", ID: peer.ID, CorrelationID: uuid.NewString()}
	switch path {
	case "certificates/identity":
		if !peer.Active || peer.Mode != agentwire.External {
			w.WriteHeader(401)
			return
		}
		writeJSON(w, 200, peer.CertificateIdentity)
	case "certificates/renew":
		if !peer.Active || peer.Mode != agentwire.Managed {
			w.WriteHeader(401)
			return
		}
		if now.Unix() < peer.RenewalAt {
			http.Error(w, "RenewalWindowNotOpen", 409)
			return
		}
		var in agentwire.CertificateRequest
		if !agentBody(w, r, &in) {
			return
		}
		key, err := agentCSR(in.CSR)
		if err == nil && key.Equal(r.TLS.PeerCertificates[0].PublicKey) {
			err = agentwire.ErrCertificate
		}
		if certificateError(w, err) {
			a.recordRenewalFailure(r, actor, peer.ID, hash, "Signing request rejected")
			return
		}
		cert, ca, err := a.issue(ctx, peer.ID, key, now)
		if certificateError(w, err) {
			a.recordRenewalFailure(r, actor, peer.ID, hash, "Issuance unavailable")
			return
		}
		// Staged keys can only activate. At most one is outstanding for five minutes.
		until := min(now.Add(5*time.Minute).Unix(), r.TLS.PeerCertificates[0].NotAfter.Unix())
		if err = a.db.StageAgentCertificate(ctx, actor, peer.ID, hash, cert, until, now.Unix()); errors.Is(err, sql.ErrNoRows) {
			http.Error(w, "AgentRenewalUnavailable", 409)
			return
		}
		if adminError(w, err) {
			return
		}
		out := peer.CertificateIdentity
		out.Certificate, out.Authority, out.RenewalAt, out.ActivationUntil = cert.PEM, ca, cert.RenewalAt, until
		writeJSON(w, 201, out)
	case "certificates/activate":
		if peer.Mode != agentwire.Managed || !peer.Active && !peer.Staged {
			w.WriteHeader(401)
			return
		}
		if peer.Active {
			w.WriteHeader(204)
			return
		}
		if !adminError(w, a.db.ActivateAgentCertificate(ctx, actor, peer.ID, hash, now.Unix())) {
			w.WriteHeader(204)
		}
	default:
		w.WriteHeader(404)
	}
}

func (a *agentCertificates) recordRenewalFailure(r *http.Request, actor storage.AdminActor, id, fingerprint, outcome string) {
	if err := a.db.RecordAgentRenewalFailure(r.Context(), actor, id, fingerprint, outcome); err != nil {
		slog.WarnContext(r.Context(), "Agent renewal audit unavailable", "correlationId", actor.CorrelationID)
	}
}

func rejectAgentEnrollment(w http.ResponseWriter, r *http.Request, status int, code, id string) {
	slog.WarnContext(r.Context(), "Agent enrollment rejected", "agentId", id, "outcome", code, "correlationId", uuid.NewString())
	http.Error(w, code, status)
}
