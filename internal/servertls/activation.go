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
	"net/http"
	"os"
	"slices"
	"strconv"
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
	ID                 string             `json:"id"`
	State              string             `json:"state"`
	Previous           string             `json:"previousFingerprint"`
	Candidate          string             `json:"candidateFingerprint"`
	PreparedUntil      int64              `json:"preparedUntil"`
	ActivatedAt        int64              `json:"activatedAt,omitempty"`
	Deadline           int64              `json:"deadline,omitempty"`
	VerifiedAt         int64              `json:"verifiedAt,omitempty"`
	RestoredVerified   bool               `json:"restoredVerified,omitempty"`
	Reason             string             `json:"reason,omitempty"`
	PrepareOrigin      string             `json:"prepareOrigin,omitempty"`
	Endpoint           string             `json:"endpoint,omitempty"`
	PreviousTransport  *TransportSettings `json:"previousTransport,omitempty"`
	CandidateTransport *TransportSettings `json:"candidateTransport,omitempty"`
}

// The committed pair and transaction are replaced together. Until the first
// confirmation, server.pem is the last confirmed identity. Neither activation
// nor rollback depends on rewriting that bundle or on the database.
type activationRecord struct {
	Activation
	Owner              string             `json:"owner"`
	CandidatePEM       []byte             `json:"candidatePem,omitempty"`
	CandidateExternal  bool               `json:"candidateExternal,omitempty"`
	ConfirmedPEM       []byte             `json:"confirmedPem,omitempty"`
	ConfirmedExternal  bool               `json:"confirmedExternal,omitempty"`
	BootstrapMode      string             `json:"bootstrapMode,omitempty"`
	ConfirmedTransport *TransportSettings `json:"confirmedTransport,omitempty"`
}

func (a activationRecord) pending() bool {
	return a.State == prepared || a.State == applying || a.State == awaiting
}

type ActivationEvent struct {
	ID, State, Actor, Reason string
}

type ActivationView struct {
	Transaction          *Activation  `json:"transaction"`
	ServerTime           int64        `json:"serverTime"`
	TimeoutSeconds       int          `json:"timeoutSeconds"`
	CanPrepare           bool         `json:"canPrepare"`
	CanReuseCustom       bool         `json:"canReuseCustom,omitempty"`
	CanUpload            bool         `json:"canUpload"`
	CanActivate          bool         `json:"canActivate"`
	CanConfirm           bool         `json:"canConfirm"`
	CanRollback          bool         `json:"canRollback"`
	RecoveryError        string       `json:"recoveryError,omitempty"`
	CandidateCertificate *Certificate `json:"candidateCertificate,omitempty"`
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
	view.CanReuseCustom = state.ConfirmedExternal && len(state.ConfirmedPEM) > 0
	if state.ID != "" {
		transaction := state.Activation
		view.Transaction = &transaction
		sameEndpoint := state.Endpoint == "" || state.Endpoint == activationOrigin(ctx)
		view.CanActivate = state.State == prepared && actor == state.Owner && state.prepareOriginMatches(ctx) && now < state.PreparedUntil
		view.CanConfirm = state.State == awaiting && state.VerifiedAt != 0 && now < state.Deadline && actor == state.Owner &&
			sameEndpoint && !resumed && m.candidate != nil && m.candidateConnection(ctx)
		view.CanRollback = state.pending()
		if m.candidate != nil && (state.CandidateTransport == nil || nativeMode(state.CandidateTransport.Mode)) {
			view.CandidateCertificate = certificateMetadata(m.candidate.Leaf)
		}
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

func (m *Manager) validatePair(pair *tls.Certificate, external bool, hosts []string, now time.Time) error {
	var report TransportValidation
	m.inspectPair(&report, pair, external, hosts, now, now)
	return report.failure()
}

func (m *Manager) inspectPair(r *TransportValidation, pair *tls.Certificate, external bool, hosts []string, now, through time.Time) {
	source := "Candidate certificate"
	leaf := pair.Leaf
	if leaf == nil && len(pair.Certificate) > 0 {
		leaf, _ = x509.ParseCertificate(pair.Certificate[0])
		pair.Leaf = leaf
	}
	if leaf == nil {
		r.check(false, ErrInvalidCandidate, "certificate_parse", "Leaf certificate", "", source, "X.509 leaf", "Unreadable", "Core could not parse the leaf certificate.", "Supply a PEM-encoded server certificate.")
		return
	}
	check := func(ok bool, code, title, expected, actual, explanation, action string) {
		r.check(ok, ErrInvalidCandidate, code, title, "", source, expected, actual, explanation, action)
	}
	check(!leaf.IsCA, "certificate_role", "Certificate role", "Server leaf certificate", observed(leaf.IsCA, "CA certificate", "Server leaf certificate"), "The candidate is a CA certificate.", "Upload the server leaf first, followed by its intermediates.")
	if len(hosts) == 0 {
		if !slices.ContainsFunc(r.Requirements, func(v TransportRequirement) bool { return v.Code == "certificate_names" && v.Status == "Blocking" }) {
			r.check(false, ErrInvalidCandidate, "certificate_names", "Certificate names", "server.tlsHosts", candidateSource, "At least one authorized name", "No valid candidate names", "Core needs an authorized name to verify the certificate.", "Select a valid listener identity.")
		}
		r.note("Not evaluated", "certificate_identity", "Certificate identity", source, "Core needs valid candidate names to compare them with the certificate.")
	} else {
		namesMatch := slices.Equal(certificateHosts(leaf), hosts) && len(leaf.EmailAddresses) == 0 && len(leaf.URIs) == 0
		check(namesMatch, "certificate_identity", "Certificate identity", "Exactly the selected DNS and IP SANs", observed(namesMatch, "Requested identities match the certificate", "Missing, extra or different identities"), "The certificate identities differ from the requested SANs.", "Match the selected names and supply a leaf with only those DNS and IP identities.")
	}
	if key, ok := leaf.PublicKey.(*rsa.PublicKey); ok {
		r.check(key.N.BitLen() >= 2048, ErrInvalidCandidate, "rsa_strength", "RSA key size", "", source, "At least 2048 bits", strconv.Itoa(key.N.BitLen())+" bits", "The RSA public key is too small.", "Supply a certificate with an approved RSA key size.")
	}
	valid := !now.Before(leaf.NotBefore) && !through.After(leaf.NotAfter)
	r.check(valid, ErrInvalidCandidate, "certificate_validity", "Certificate validity", "", source, "Valid through "+through.UTC().Format(time.RFC3339), leaf.NotBefore.UTC().Format(time.RFC3339)+" to "+leaf.NotAfter.UTC().Format(time.RFC3339), "The leaf is outside its validity period during the confirmation window.", "Supply a currently valid certificate covering the confirmation deadline.")
	chain := x509.NewCertPool()
	lengthOK := len(pair.Certificate) <= 8
	check(lengthOK, "certificate_chain_length", "Certificate chain length", "At most eight certificates", strconv.Itoa(len(pair.Certificate))+" certificates", "The supplied chain exceeds the activation limit.", "Supply the leaf followed by only its required intermediates.")
	chainOK := true
	for _, raw := range pair.Certificate[1:] {
		issuer, err := x509.ParseCertificate(raw)
		if err != nil || !issuer.IsCA {
			chainOK = false
			break
		}
		chain.AddCert(issuer)
	}
	check(chainOK, "certificate_chain", "Certificate chain", "Valid CA intermediates", observed(chainOK, "Intermediate chain parsed", "Malformed or non-CA intermediate"), "An intermediate is malformed or is not a CA certificate.", "Supply the leaf followed by only its issuing intermediates.")
	root := m.rootsFor(external)
	if !lengthOK || !chainOK || root == nil || len(hosts) == 0 {
		if root == nil && !slices.ContainsFunc(r.Requirements, func(v TransportRequirement) bool { return v.Code == "activation_roots" }) {
			check(false, "certificate_roots", "Trust anchors", "Approved roots available", "No approved roots", "Core cannot verify the certificate without approved roots.", "Restore the approved trust store.")
		}
		r.note("Not evaluated", "certificate_trust", "Server trust verification", source, "Core needs valid intermediates, approved roots and a hostname to verify trust.")
		return
	}
	var verifyErr error
	for _, at := range []time.Time{now, through} {
		for _, host := range hosts {
			_, verifyErr = leaf.Verify(x509.VerifyOptions{Roots: root, Intermediates: chain, DNSName: host, CurrentTime: at, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
			if verifyErr != nil {
				break
			}
		}
		if verifyErr != nil || now.Equal(through) {
			break
		}
	}
	if !valid && verifyErr != nil {
		r.note("Not evaluated", "certificate_trust", "Server trust verification", source, "Trust verification cannot complete within the required validity window.")
		return
	}
	explanation := "The certificate does not verify for server authentication with the approved roots."
	var invalid x509.CertificateInvalidError
	var unknown x509.UnknownAuthorityError
	var hostname x509.HostnameError
	switch {
	case errors.As(verifyErr, &unknown):
		explanation = "The supplied chain does not reach an approved trust anchor."
	case errors.As(verifyErr, &hostname):
		explanation = "The certificate does not authenticate a requested hostname."
	case errors.As(verifyErr, &invalid) && invalid.Reason == x509.Expired:
		explanation = "A certificate in the chain is outside its validity period during the confirmation window."
	case errors.As(verifyErr, &invalid) && invalid.Reason == x509.IncompatibleUsage:
		explanation = "The certificate chain is not authorized for TLS server authentication."
	}
	check(verifyErr == nil, "certificate_trust", "Server trust verification", "Verified server chain for selected names", observed(verifyErr == nil, "Server chain verified", "Server chain verification failed"), explanation, "Check the issuing chain and server authentication usage against Core’s approved trust anchors.")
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
		if m.options.ApplicationManaged || !now.Before(m.confirmed.Leaf.NotAfter) {
			return errors.New(m.activationError)
		}
		return nil
	}
	if !m.options.ApplicationManaged && (saved.ConfirmedTransport != nil || saved.CandidateTransport != nil) {
		return errors.New("saved transport delegation is disabled; archive activation.json using the documented local recovery procedure")
	}
	if saved.BootstrapMode != "" && saved.BootstrapMode != m.options.Mode || saved.BootstrapMode == "" && m.options.Mode != Auto {
		return errors.New("saved transport belongs to a different bootstrap mode; archive the activation journal while Core is stopped to use deployment settings")
	}
	hosts := m.options.Hosts
	if saved.ConfirmedTransport != nil {
		settings, err := m.validateTransport(*saved.ConfirmedTransport, "")
		if err != nil || (nativeMode(settings.Mode) && ((settings.Mode == Manual) != saved.ConfirmedExternal || len(saved.ConfirmedPEM) == 0)) {
			return errors.New("saved transport no longer meets deployment policy; use local TLS recovery")
		}
		saved.ConfirmedTransport = &settings
		hosts = settings.Hosts
	}
	if len(saved.ConfirmedPEM) != 0 {
		pair, err := tls.X509KeyPair(saved.ConfirmedPEM, saved.ConfirmedPEM)
		if err != nil {
			return errors.New("confirmed certificate cannot be loaded; inspect activation.json using the local recovery procedure")
		}
		if saved.ConfirmedExternal {
			verifyTime := now
			if saved.ConfirmedTransport != nil && !nativeMode(saved.ConfirmedTransport.Mode) {
				verifyTime = minTime(now, pair.Leaf.NotAfter.Add(-time.Second))
			}
			if m.validatePair(&pair, true, hosts, verifyTime) != nil {
				return errors.New("confirmed certificate no longer meets deployment trust or host policy; use local TLS recovery")
			}
		} else {
			if _, err := m.ca.parseServer(saved.ConfirmedPEM, now); err != nil {
				return err
			}
			if saved.ConfirmedTransport != nil && !slices.Equal(certificateHosts(pair.Leaf), hosts) {
				return errors.New("saved transport certificate does not cover the confirmed hostnames")
			}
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
	if m.options.ApplicationManaged {
		return ErrTransportRequired
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prepareLocked(actor, "", nil, certificate, privateKey, nil)
}

func (m *Manager) PrepareTransport(ctx context.Context, actor string, settings TransportSettings, certificate, privateKey []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	validated, report := m.inspectTransportLocked(ctx, settings, certificate, privateKey, true)
	if err := report.failure(); err != nil {
		return err
	}
	return m.prepareLocked(actor, activationOrigin(ctx), &validated, certificate, privateKey, report)
}

func (m *Manager) prepareLocked(actor, origin string, settings *TransportSettings, certificate, privateKey []byte, report *TransportValidation) error {
	stageError := func(cause error, code, title, expected, actual, why, action string) error {
		if report == nil {
			return cause
		}
		report.check(false, cause, code, title, "", recoverySource, expected, actual, why, action)
		return report
	}
	if m.closed || actor == "" || m.probeAddress == "" || m.activationError != "" || m.activation.pending() {
		return ErrActivationConflict
	}
	now := time.Now()
	if m.root == nil && m.options.ApplicationManaged {
		if err := m.openManaged(); err != nil {
			m.activationError = "Cannot open protected TLS storage."
			return stageError(err, "storage_open", "Protected TLS storage", "Writable protected storage", "Open failed", m.activationError, "Check the configured TLS directory, permissions and exclusive access.")
		}
		if _, err := m.startManaged(now); err != nil {
			m.activationError = "Cannot initialize protected TLS storage."
			return stageError(err, "storage_initialize", "Recovery initialization", "Initialized confirmed identity", "Initialization failed", m.activationError, "Inspect Core logs and restore the protected identity if required.")
		}
	}
	if m.confirmed == nil || (nativeMode(m.confirmedTransport().Mode) && !m.confirmed.Leaf.NotAfter.After(now.Add(m.timeout()))) {
		return stageError(ErrActivationConflict, "recovery_window", "Recovery certificate validity", "Valid through the confirmation deadline", "Unavailable or expires too soon", "The confirmed certificate cannot cover the full rollback window.", "Restore a valid confirmed identity before changing transport.")
	}
	var pair *tls.Certificate
	var bundle []byte
	hosts := m.options.Hosts
	if settings != nil {
		hosts = settings.Hosts
	}
	external := len(certificate) != 0 || len(privateKey) != 0
	plain := settings != nil && !nativeMode(settings.Mode)
	reuseCustom := settings != nil && settings.Mode == Manual && !external
	if reuseCustom && (!m.activation.ConfirmedExternal || len(m.activation.ConfirmedPEM) == 0) {
		return ErrCertificatePair
	}
	if plain || reuseCustom {
		copyPair := *m.confirmed
		pair = &copyPair
		if plain {
			settings.Hosts = certificateHosts(pair.Leaf)
		}
		external = m.activation.ConfirmedExternal
		bundle = bytes.Clone(m.activation.ConfirmedPEM)
	} else if external {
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
		if err != nil || m.ca == nil || !bytes.Equal(ca.certificate.Raw, m.ca.certificate.Raw) {
			return stageError(ErrInvalidCandidate, "authority_load", "Stored CA identity", "Original managed CA", "Verification failed", "Core cannot verify its original managed CA.", "Restore the original CA and protected key.")
		}
		bundle, pair, err = ca.issue(hosts, now)
		if err != nil {
			return stageError(ErrInvalidCandidate, "certificate_issue", "Managed certificate issuance", "New valid managed leaf", "Issuance failed", "Core could not issue the candidate from its managed CA.", "Check the managed CA validity and protected storage.")
		}
	}
	defer clear(bundle)
	if !plain {
		if len(bundle) > maxActivationPEM {
			return stageError(ErrInvalidCandidate, "bundle_size", "Prepared certificate bundle", "At most 64 KiB", "Limit exceeded", "The prepared PEM bundle exceeds the activation limit.", "Use only the required certificates and key.")
		}
		var result TransportValidation
		m.inspectPair(&result, pair, external, hosts, now, now.Add(m.timeout()))
		if err := result.failure(); err != nil {
			if report == nil {
				return ErrInvalidCandidate
			}
			// Replace the preflight findings with verification of the actual staged material.
			for _, v := range result.Requirements {
				report.Requirements = slices.DeleteFunc(report.Requirements, func(old TransportRequirement) bool { return old.Code == v.Code })
				report.Requirements = append(report.Requirements, v)
			}
			report.cause = result.cause
			return report
		}
		if settings == nil && bytes.Equal(pair.Leaf.Raw, m.confirmed.Leaf.Raw) {
			return ErrInvalidCandidate
		}
	}
	next := m.activation
	next.BootstrapMode = m.options.Mode
	next.Activation = Activation{ID: uuid.NewString(), State: prepared, PreparedUntil: now.Add(m.timeout()).UnixMilli(),
		Previous: agentwire.Fingerprint(m.confirmed.Leaf), Candidate: agentwire.Fingerprint(pair.Leaf)}
	if settings != nil {
		previous := m.confirmedTransport()
		next.Endpoint, next.PreviousTransport, next.CandidateTransport = settings.PublicBaseURL, &previous, settings
		next.PrepareOrigin = origin
	}
	next.Owner, next.CandidatePEM, next.CandidateExternal = actor, bundle, external
	if saved, err := m.saveActivation(next); !saved || err != nil {
		if saved {
			m.rollbackLocked("The preparation could not be made durable.", actor)
		}
		return stageError(err, "prepare_persistence", "Durable preparation", "Persisted recovery and candidate state", "Write failed", "Core could not durably prepare the transaction.", "Check Core TLS storage and recovery status before retrying.")
	}
	m.candidate = pair
	m.scheduleActivation(next.ID, next.PreparedUntil)
	m.emitActivation(actor)
	return nil
}

func (m *Manager) Activate(id, actor string) error {
	return m.ActivateFrom(context.Background(), id, actor)
}

func (m *Manager) ActivateFrom(ctx context.Context, id, actor string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.activation.ID != id || m.activation.Owner != actor ||
		!m.activation.prepareOriginMatches(ctx) {
		return ErrActivationConflict
	}
	if m.activation.State == applying || m.activation.State == awaiting {
		return nil // a lost activation response never starts a second window
	}
	now := time.Now()
	if m.activation.State != prepared || now.UnixMilli() >= m.activation.PreparedUntil || m.candidate == nil ||
		(nativeMode(m.confirmedTransport().Mode) && !m.confirmed.Leaf.NotAfter.After(now.Add(m.timeout()))) {
		return ErrActivationConflict
	}
	if settings := m.activation.CandidateTransport; settings != nil {
		through := now.Add(m.timeout())
		if (nativeMode(settings.Mode) && m.validatePair(m.candidate, m.activation.CandidateExternal, settings.Hosts, through) != nil) ||
			(nativeMode(m.confirmedTransport().Mode) && m.confirmed != m.mounted && m.validatePair(m.confirmed, m.activation.ConfirmedExternal, m.confirmedTransport().Hosts, through) != nil) {
			return ErrInvalidCandidate
		}
	}
	next := m.activation
	next.State, next.ActivatedAt, next.Deadline = applying, now.UnixMilli(), now.Add(m.timeout()).UnixMilli()
	if saved, err := m.saveActivation(next); !saved || err != nil {
		if saved {
			m.rollbackLocked("The activation deadline could not be made durable.", actor)
		}
		return err
	}
	if next.CandidateTransport != nil && m.policy.Load() != nil {
		m.installPolicy(*next.CandidateTransport, true)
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
	roots := m.rootsFor(external)
	if pair == m.mounted && pair != nil {
		roots = x509.NewCertPool()
		roots.AddCert(pair.Leaf)
	}
	dialer := tls.Dialer{Config: &tls.Config{RootCAs: roots, ServerName: m.options.Hosts[0],
		MinVersion: tls.VersionTLS12, SessionTicketsDisabled: true}}
	var err error
	verified := false
	if policy := m.policy.Load(); policy != nil && !nativeMode(policy.mode) {
		verified = m.probeHTTP(ctx)
	} else {
		c, err := dialer.DialContext(ctx, "tcp", m.probeAddress)
		if err == nil {
			state := c.(*tls.Conn).ConnectionState()
			verified = !state.DidResume && len(state.PeerCertificates) > 0 && bytes.Equal(state.PeerCertificates[0].Raw, pair.Leaf.Raw)
			_ = c.Close()
		}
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
	if resumed || m.candidate == nil || !m.candidateConnection(ctx) ||
		(next.Endpoint != "" && next.Endpoint != activationOrigin(ctx)) {
		return ErrFreshConnection
	}
	previousPEM := bytes.Clone(next.ConfirmedPEM)
	defer clear(previousPEM)
	previousExternal := next.ConfirmedExternal
	previousTransport := next.ConfirmedTransport
	next.State = confirmed
	next.ConfirmedPEM, next.ConfirmedExternal = next.CandidatePEM, next.CandidateExternal
	next.ConfirmedTransport = next.CandidateTransport
	next.CandidatePEM = nil
	saved, err := m.saveActivation(next)
	if saved {
		if err != nil {
			clear(m.activation.ConfirmedPEM)
			m.activation.ConfirmedPEM = bytes.Clone(previousPEM)
			m.activation.ConfirmedExternal = previousExternal
			m.activation.ConfirmedTransport = previousTransport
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
	if m.policy.Load() != nil && (next.ActivatedAt != 0) {
		m.installPolicy(m.confirmedTransport(), m.activation.ConfirmedTransport != nil)
	}
	m.candidate = nil
	if m.current.Swap(m.confirmed) != m.confirmed {
		m.drainPreviousConnections()
	}
	if nativeMode(m.confirmedTransport().Mode) && (m.confirmed == nil || !time.Now().Before(m.confirmed.Leaf.NotAfter)) {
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

func (a activationRecord) prepareOriginMatches(ctx context.Context) bool {
	origin := a.PrepareOrigin
	if origin == "" {
		origin = a.Endpoint
	}
	return origin == "" || origin == activationOrigin(ctx)
}

func (m *Manager) probeHTTP(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://"+m.probeAddress+"/healthz", nil)
	if err != nil {
		return false
	}
	transport := &http.Transport{DisableKeepAlives: true}
	res, err := transport.RoundTrip(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	return res.StatusCode == http.StatusOK
}

// ProbeSettings reads only the transport decision for the local readiness command.
// The authoritative journal is replaced atomically. Never retry HTTPS failures over HTTP.
func ProbeSettings(o Options) (*TransportSettings, error) {
	if !o.ApplicationManaged {
		return nil, nil
	}
	root, err := openManagedDirectory(o.Directory)
	if err != nil {
		if _, e := os.Lstat(o.Directory); errors.Is(e, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer root.Close()
	data, err := readTLSFile(root, activationFile, true, 256<<10)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	defer clear(data)
	var record struct {
		State     string             `json:"state"`
		Candidate *TransportSettings `json:"candidateTransport"`
		Confirmed *TransportSettings `json:"confirmedTransport"`
	}
	if err != nil || json.Unmarshal(data, &record) != nil {
		return nil, errors.New("cannot read listener recovery state")
	}
	settings := record.Confirmed
	if (record.State == applying || record.State == awaiting) && record.Candidate != nil {
		settings = record.Candidate
	}
	if settings != nil && !nativeMode(settings.Mode) && settings.Mode != External && settings.Mode != Disabled {
		return nil, errors.New("invalid saved listener mode")
	}
	return settings, nil
}
