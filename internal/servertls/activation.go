package servertls

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"slices"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/google/uuid"
)

const (
	activationFile    = "activation.json"
	ActivationTimeout = 180 * time.Second
	maxActivationPEM  = 64 << 10
	prepared          = "prepared"
	applying          = "applying"
	awaiting          = "awaiting_confirmation"
	confirmed         = "confirmed"
	rolledBack        = "rolled_back"
	recoveryFailed    = "recovery_failed"
)

var (
	ErrActivationConflict = errors.New("certificate activation state changed or conflicts with another operation")
	ErrInvalidCandidate   = errors.New("the certificate, key, authorized SANs, or certificate chain could not be verified")
	ErrFreshConnection    = errors.New("confirmation requires a fresh, non-resumed TLS connection using the verified candidate")
)

type Activation struct {
	ID               string `json:"id"`
	State            string `json:"state"`
	Previous         string `json:"previousFingerprint"`
	Candidate        string `json:"candidateFingerprint"`
	PreparedUntil    int64  `json:"preparedUntil"`
	ActivatedAt      int64  `json:"activatedAt,omitempty"`
	Deadline         int64  `json:"deadline,omitempty"`
	VerifiedAt       int64  `json:"verifiedAt,omitempty"`
	RestoredVerified bool   `json:"restoredVerified,omitempty"`
	Reason           string `json:"reason,omitempty"`
}

// The committed pair and transaction are replaced together. Until the first
// confirmation, server.pem is the last confirmed identity. Neither activation
// nor rollback depends on rewriting that bundle or on the database.
type activationRecord struct {
	Activation
	Owner             string `json:"owner"`
	CandidatePEM      []byte `json:"candidatePem,omitempty"`
	CandidateExternal bool   `json:"candidateExternal,omitempty"`
	ConfirmedPEM      []byte `json:"confirmedPem,omitempty"`
	ConfirmedExternal bool   `json:"confirmedExternal,omitempty"`
}

func (a activationRecord) pending() bool {
	return a.State == prepared || a.State == applying || a.State == awaiting
}

type ActivationEvent struct {
	ID, State, Actor, Reason string
}

type ActivationView struct {
	Transaction    *Activation `json:"transaction"`
	ServerTime     int64       `json:"serverTime"`
	TimeoutSeconds int         `json:"timeoutSeconds"`
	CanPrepare     bool        `json:"canPrepare"`
	CanUpload      bool        `json:"canUpload"`
	CanActivate    bool        `json:"canActivate"`
	CanConfirm     bool        `json:"canConfirm"`
	CanRollback    bool        `json:"canRollback"`
	RecoveryError  string      `json:"recoveryError,omitempty"`
}

func (m *Manager) timeout() time.Duration {
	if m.options.activationTimeout > 0 {
		return m.options.activationTimeout
	}
	return ActivationTimeout
}

func (m *Manager) ActivationView(ctx context.Context, actor string, resumed bool) ActivationView {
	m.mu.Lock()
	defer m.mu.Unlock()
	now, state := time.Now().UnixMilli(), m.activation
	view := ActivationView{ServerTime: now, TimeoutSeconds: int(m.timeout().Seconds()), RecoveryError: m.activationError}
	view.CanPrepare = !m.closed && m.probeAddress != "" && m.activationError == "" && !state.pending()
	view.CanUpload = m.approvedRoots != nil
	if state.ID != "" {
		transaction := state.Activation
		view.Transaction = &transaction
		view.CanActivate = state.State == prepared && actor == state.Owner && now < state.PreparedUntil
		view.CanConfirm = state.State == awaiting && state.VerifiedAt != 0 && now < state.Deadline && actor == state.Owner &&
			!resumed && m.candidate != nil && selectedCertificate(ctx) == m.candidate
		view.CanRollback = state.pending()
	}
	return view
}

// AddActivationRoots reads only the deployment-supplied trust file. Request data never supplies trust anchors.
func AddActivationRoots(roots *x509.CertPool, path string) error {
	invalid := errors.New("invalid deployment TLS activation CA file")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxActivationPEM {
		return invalid
	}
	f, err := os.Open(path)
	if err != nil {
		return invalid
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return invalid
	}
	data, err := io.ReadAll(io.LimitReader(f, maxActivationPEM+1))
	if err != nil || len(data) > maxActivationPEM {
		return invalid
	}
	count := 0
	for len(bytes.TrimSpace(data)) != 0 {
		block, rest := pem.Decode(data)
		if block == nil || block.Type != "CERTIFICATE" {
			return invalid
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !cert.IsCA || !cert.BasicConstraintsValid || cert.KeyUsage&x509.KeyUsageCertSign == 0 {
			return invalid
		}
		roots.AddCert(cert)
		count++
		data = rest
	}
	if count == 0 {
		return invalid
	}
	return nil
}

func (m *Manager) rootsFor(external bool) *x509.CertPool {
	if external {
		return m.approvedRoots
	}
	roots := x509.NewCertPool()
	roots.AddCert(m.ca.certificate)
	return roots
}

func (m *Manager) validatePair(pair *tls.Certificate, external bool, now time.Time) error {
	root := m.rootsFor(external)
	leaf := pair.Leaf
	if root == nil || leaf.IsCA || !slices.Equal(certificateHosts(leaf), m.options.Hosts) ||
		len(leaf.EmailAddresses) != 0 || len(leaf.URIs) != 0 || len(pair.Certificate) > 8 {
		return ErrInvalidCandidate
	}
	if key, ok := leaf.PublicKey.(*rsa.PublicKey); ok && key.N.BitLen() < 2048 {
		return ErrInvalidCandidate
	}
	chain := x509.NewCertPool()
	for _, raw := range pair.Certificate[1:] {
		issuer, err := x509.ParseCertificate(raw)
		if err != nil || !issuer.IsCA {
			return ErrInvalidCandidate
		}
		chain.AddCert(issuer)
	}
	for _, host := range m.options.Hosts {
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: root, Intermediates: chain, DNSName: host, CurrentTime: now,
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
			return ErrInvalidCandidate
		}
	}
	return nil
}

func (m *Manager) saveActivation(next activationRecord) (bool, error) {
	// Own the retained bytes independently of the request and previous record.
	next.ConfirmedPEM = bytes.Clone(next.ConfirmedPEM)
	next.CandidatePEM = bytes.Clone(next.CandidatePEM)
	data, err := json.Marshal(next)
	if err != nil {
		return false, errors.New("cannot encode certificate activation")
	}
	defer clear(data)
	committed, err := replaceTLSFile(m.root, activationFile, data)
	if committed {
		clear(m.activation.ConfirmedPEM)
		clear(m.activation.CandidatePEM)
		m.activation = next
	} else {
		clear(next.ConfirmedPEM)
		clear(next.CandidatePEM)
	}
	return committed, err
}

func (m *Manager) loadActivation(now time.Time) error {
	data, err := readTLSFile(m.root, activationFile, true, 256<<10)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	defer clear(data)
	var saved activationRecord
	if err != nil || json.Unmarshal(data, &saved) != nil || saved.ID == "" ||
		!(saved.pending() || saved.State == confirmed || saved.State == rolledBack || saved.State == recoveryFailed) {
		m.activationError = "Certificate activation state is damaged. Inspect activation.json using the local recovery procedure."
		if !now.Before(m.confirmed.Leaf.NotAfter) {
			return errors.New(m.activationError)
		}
		return nil
	}
	if len(saved.ConfirmedPEM) != 0 {
		pair, err := tls.X509KeyPair(saved.ConfirmedPEM, saved.ConfirmedPEM)
		if err != nil {
			return errors.New("confirmed certificate cannot be loaded; inspect activation.json using the local recovery procedure")
		}
		if saved.ConfirmedExternal {
			if m.validatePair(&pair, true, now) != nil {
				return errors.New("confirmed certificate no longer meets deployment trust or host policy; use local TLS recovery")
			}
		} else if _, err := m.ca.parseServer(saved.ConfirmedPEM, now); err != nil {
			return err
		}
		m.confirmed = &pair
		m.current.Store(&pair)
	}
	m.activation = saved
	if saved.pending() {
		m.rollbackLocked("Core restarted before confirmation.", "deployment")
	}
	return nil
}

// Prepare preserves the confirmed identity. Empty PEM input stages a fresh leaf from the existing managed CA.
func (m *Manager) Prepare(actor string, certificate, privateKey []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || actor == "" || m.probeAddress == "" || m.activationError != "" || m.activation.pending() {
		return ErrActivationConflict
	}
	now := time.Now()
	if m.confirmed == nil || !m.confirmed.Leaf.NotAfter.After(now.Add(m.timeout())) {
		return errors.New("a valid recovery certificate is required for the entire confirmation window")
	}
	var pair *tls.Certificate
	var bundle []byte
	external := len(certificate) != 0 || len(privateKey) != 0
	if external {
		if m.approvedRoots == nil || len(certificate)+len(privateKey) > maxActivationPEM {
			return ErrInvalidCandidate
		}
		parsed, err := tls.X509KeyPair(certificate, privateKey)
		if err != nil {
			return ErrInvalidCandidate
		}
		pair = &parsed
		for _, raw := range pair.Certificate {
			bundle = append(bundle, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw})...)
		}
		key, err := encodeKey(pair.PrivateKey)
		if err != nil {
			return ErrInvalidCandidate
		}
		bundle = append(bundle, key...)
		clear(key)
	} else {
		ca, err := m.loadAuthority(now)
		if err != nil || !bytes.Equal(ca.certificate.Raw, m.ca.certificate.Raw) {
			return ErrInvalidCandidate
		}
		bundle, pair, err = ca.issue(m.options.Hosts, now)
		if err != nil {
			return ErrInvalidCandidate
		}
	}
	defer clear(bundle)
	if len(bundle) > maxActivationPEM || m.validatePair(pair, external, now) != nil ||
		m.validatePair(pair, external, now.Add(m.timeout())) != nil || bytes.Equal(pair.Leaf.Raw, m.confirmed.Leaf.Raw) {
		return ErrInvalidCandidate
	}
	next := m.activation
	next.Activation = Activation{ID: uuid.NewString(), State: prepared, PreparedUntil: now.Add(m.timeout()).UnixMilli(),
		Previous: agentwire.Fingerprint(m.confirmed.Leaf), Candidate: agentwire.Fingerprint(pair.Leaf)}
	next.Owner, next.CandidatePEM, next.CandidateExternal = actor, bundle, external
	if saved, err := m.saveActivation(next); !saved || err != nil {
		if saved {
			m.rollbackLocked("The preparation could not be made durable.", actor)
		}
		return err
	}
	m.candidate = pair
	m.scheduleActivation(next.ID, next.PreparedUntil)
	m.emitActivation(actor)
	return nil
}

func (m *Manager) Activate(id, actor string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.activation.ID != id || m.activation.Owner != actor {
		return ErrActivationConflict
	}
	if m.activation.State == applying || m.activation.State == awaiting {
		return nil // a lost activation response never starts a second window
	}
	now := time.Now()
	if m.activation.State != prepared || now.UnixMilli() >= m.activation.PreparedUntil || m.candidate == nil ||
		!m.confirmed.Leaf.NotAfter.After(now.Add(m.timeout())) {
		return ErrActivationConflict
	}
	next := m.activation
	next.State, next.ActivatedAt, next.Deadline = applying, now.UnixMilli(), now.Add(m.timeout()).UnixMilli()
	if saved, err := m.saveActivation(next); !saved || err != nil {
		if saved {
			m.rollbackLocked("The activation deadline could not be made durable.", actor)
		}
		return err
	}
	m.current.Store(m.candidate)
	m.scheduleActivation(id, next.Deadline)
	m.drainPreviousConnections()
	m.emitActivation(actor)
	go m.verifyActivation(id, m.candidate, next.CandidateExternal, false)
	return nil
}

func (m *Manager) verifyActivation(id string, pair *tls.Certificate, external, restoring bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	dialer := tls.Dialer{Config: &tls.Config{RootCAs: m.rootsFor(external), ServerName: m.options.Hosts[0],
		MinVersion: tls.VersionTLS12, SessionTicketsDisabled: true}}
	c, err := dialer.DialContext(ctx, "tcp", m.probeAddress)
	verified := false
	if err == nil {
		state := c.(*tls.Conn).ConnectionState()
		verified = !state.DidResume && len(state.PeerCertificates) > 0 && bytes.Equal(state.PeerCertificates[0].Raw, pair.Leaf.Raw)
		_ = c.Close()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.activation.ID != id || m.current.Load() != pair {
		return
	}
	next := m.activation
	if restoring {
		if next.State != rolledBack {
			return
		}
		next.RestoredVerified = verified
		if !verified {
			next.Reason += " Core could not verify the restored listener. Check local TLS settings."
		}
		if _, err = m.saveActivation(next); err != nil {
			m.failRecovery("Could not save verification of the restored certificate.", "deployment")
		} else {
			m.emitActivation("deployment")
		}
		return
	}
	if next.State != applying {
		return
	}
	if !verified || time.Now().UnixMilli() >= next.Deadline {
		m.rollbackLocked("The candidate could not be verified on the Core listener before the deadline.", "deployment")
		return
	}
	next.State, next.VerifiedAt = awaiting, time.Now().UnixMilli()
	if _, err = m.saveActivation(next); err != nil {
		m.rollbackLocked("The verification could not be made durable.", "deployment")
	} else {
		m.emitActivation("deployment")
	}
}

func (m *Manager) Confirm(ctx context.Context, id, actor string, resumed bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.activation
	if m.closed || next.ID != id || next.Owner != actor || next.State != awaiting || next.VerifiedAt == 0 {
		return ErrActivationConflict
	}
	if time.Now().UnixMilli() >= next.Deadline {
		m.rollbackLocked("The confirmation deadline elapsed.", "deployment")
		return ErrActivationConflict
	}
	if resumed || m.candidate == nil || selectedCertificate(ctx) != m.candidate {
		return ErrFreshConnection
	}
	previousPEM := bytes.Clone(next.ConfirmedPEM)
	defer clear(previousPEM)
	previousExternal := next.ConfirmedExternal
	next.State = confirmed
	next.ConfirmedPEM, next.ConfirmedExternal = next.CandidatePEM, next.CandidateExternal
	next.CandidatePEM = nil
	saved, err := m.saveActivation(next)
	if saved {
		if err != nil {
			clear(m.activation.ConfirmedPEM)
			m.activation.ConfirmedPEM = bytes.Clone(previousPEM)
			m.activation.ConfirmedExternal = previousExternal
			_ = m.rollbackLocked("Core could not make confirmation durable.", actor)
			return err
		}
		m.confirmed, m.candidate = m.candidate, nil
		m.activationTimer.Stop()
		m.emitActivation(actor)
	}
	return err
}

func (m *Manager) Rollback(id, actor string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.activation.ID != id || !m.activation.pending() {
		return ErrActivationConflict
	}
	return m.rollbackLocked("An administrator reverted the certificate change.", actor)
}

func (m *Manager) scheduleActivation(id string, deadline int64) {
	if m.activationTimer != nil {
		m.activationTimer.Stop()
	}
	m.activationTimer = time.AfterFunc(time.Until(time.UnixMilli(deadline)), func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.closed || m.activation.ID != id || !m.activation.pending() {
			return
		}
		currentDeadline := m.activation.Deadline
		if m.activation.State == prepared {
			currentDeadline = m.activation.PreparedUntil
		}
		if currentDeadline == deadline {
			m.rollbackLocked("The confirmation deadline elapsed.", "deployment")
		}
	})
}

func (m *Manager) rollbackLocked(reason, actor string) error {
	next := m.activation
	next.State, next.Reason, next.CandidatePEM = rolledBack, reason, nil
	if m.activationTimer != nil {
		m.activationTimer.Stop()
	}
	// The in-memory rollback must work even if storage goes away after activation.
	m.candidate = nil
	if m.current.Swap(m.confirmed) != m.confirmed {
		m.drainPreviousConnections()
	}
	if m.confirmed == nil || !time.Now().Before(m.confirmed.Leaf.NotAfter) {
		next.State, next.Reason = recoveryFailed, "The confirmed recovery certificate has expired. Restore a valid certificate using local TLS recovery."
	}
	if _, err := m.saveActivation(next); err != nil {
		m.failRecovery("Core restored the previous in-memory certificate but could not save recovery state. Check local TLS storage.", actor)
		return err
	}
	if next.State == recoveryFailed {
		m.failRecovery(next.Reason, actor)
		return errors.New(next.Reason)
	}
	m.emitActivation(actor)
	if m.probeAddress != "" {
		go m.verifyActivation(next.ID, m.confirmed, next.ConfirmedExternal, true)
	}
	return nil
}

func (m *Manager) failRecovery(reason, actor string) {
	m.activationError, m.activation.State, m.activation.Reason = reason, recoveryFailed, reason
	m.emitActivation(actor)
}

func (m *Manager) emitActivation(actor string) {
	if record := m.recordActivation; record != nil {
		go record(ActivationEvent{ID: m.activation.ID, State: m.activation.State, Actor: actor, Reason: m.activation.Reason})
	}
}
