package servertls

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Only bounded, public configuration metadata belongs in validation responses.
type TransportRequirement struct {
	Code        string `json:"code"`
	Title       string `json:"title"`
	Status      string `json:"status"`
	Explanation string `json:"explanation"`
	Expected    string `json:"expected,omitempty"`
	Actual      string `json:"actual,omitempty"`
	Property    string `json:"property,omitempty"`
	Source      string `json:"source"`
	Action      string `json:"action,omitempty"`
}
type TransportValidation struct {
	CurrentMode       string                 `json:"currentMode"`
	CurrentEndpoint   string                 `json:"currentEndpoint,omitempty"`
	RequestedMode     string                 `json:"requestedMode"`
	CandidateEndpoint string                 `json:"candidateEndpoint,omitempty"`
	Requirements      []TransportRequirement `json:"requirements"`
	cause             error
}

const candidateSource = "Settings > TLS & Certificates (candidate)"
const listenerSource = "Running Core listener"
const recoverySource = "Core activation state"

func (r *TransportValidation) Error() string {
	for _, v := range r.Requirements {
		if v.Status == "Blocking" {
			return v.Explanation
		}
	}
	return "Transport validation complete"
}
func (r *TransportValidation) Unwrap() error { return r.cause }
func (r *TransportValidation) failure() error {
	if r.cause != nil {
		return r
	}
	return nil
}
func (r *TransportValidation) check(ok bool, cause error, code, title, property, source, expected, actual, explanation, action string) {
	v := TransportRequirement{Code: code, Title: title, Property: property, Source: source, Expected: expected, Actual: actual, Status: "Passed", Explanation: actual}
	if !ok {
		v.Status = "Blocking"
		v.Explanation = explanation
		v.Action = action
		if r.cause == nil {
			r.cause = cause
		}
	}
	r.Requirements = append(r.Requirements, v)
}
func (r *TransportValidation) note(status, code, title, source, message string) {
	r.Requirements = append(r.Requirements, TransportRequirement{Status: status, Code: code, Title: title, Source: source, Explanation: message})
}
func (m *Manager) source(key, fallback string) string {
	if s := m.options.Origins[key]; s != "" {
		if s == "environment variable" {
			switch key {
			case "ownership":
				return "Environment variable REGISTRY_TLS_OWNERSHIP"
			case "hosts":
				return "Environment variable REGISTRY_TLS_HOSTS"
			}
		}
		return s
	}
	return fallback
}
func knownMode(mode string) bool { return nativeMode(mode) || mode == External || mode == Disabled }

// inspectSettings is also used when restoring confirmed settings from disk.
func (m *Manager) inspectSettings(r *TransportValidation, p TransportSettings, origin string) TransportSettings {
	native := nativeMode(p.Mode)
	r.RequestedMode = p.Mode
	if !knownMode(p.Mode) {
		r.RequestedMode = "unknown"
	}
	r.check(knownMode(p.Mode), ErrListenerChange, "transport_mode", "Transport mode", "server.tlsMode", candidateSource, "auto, manual, external or disabled", r.RequestedMode, "Core does not implement the requested transport mode.", "Select one of the four supported modes in TLS & Certificates.")
	if !knownMode(p.Mode) {
		return p
	}
	if !native || m.options.RequireNative {
		actual := "agents.enabled = " + strconv.FormatBool(m.options.RequireNative)
		r.check(native || !m.options.RequireNative, ErrNativeRequired, "agents_native_https", "Native HTTPS for Agents", "agents.enabled", m.source("agentsEnabled", "Core deployment configuration"), "Managed or custom TLS while Agents are enabled", actual, "Core loads Agent support at startup. Agent enrollment and authenticated Agent connections require TLS at the Core listener. The requested mode uses an HTTP Core listener.", "Choose Managed TLS or Custom TLS in Settings. If retiring Agent support, disable agents.enabled at its deployment source and restart Core.")
	}
	endpointSource := candidateSource
	endpoint := p.PublicBaseURL
	if endpoint == "" && native {
		endpoint = origin
		endpointSource = "Authenticated request origin"
	}
	parsed, err := NewIngress(Auto, endpoint, nil)
	valid := err == nil && endpoint != ""
	actual := "Missing public endpoint"
	if valid {
		actual = parsed.PublicBaseURL()
		r.CandidateEndpoint = actual
	} else if endpoint != "" {
		actual = "Invalid origin (value withheld)"
	}
	if endpoint != "" || !native {
		r.check(valid, ErrTransportHosts, "public_endpoint", "Public endpoint", "server.publicBaseURL", endpointSource, "An HTTP or HTTPS origin without credentials, path or query", actual, "The candidate needs a valid public origin for reconnection and confirmation.", "Edit Public endpoint in TLS & Certificates.")
	}
	if valid {
		scheme := "https"
		if p.Mode == Disabled {
			scheme = "http"
		}
		u, _ := url.Parse(parsed.PublicBaseURL())
		r.check(u.Scheme == scheme, ErrTransportHosts, "endpoint_scheme", "Endpoint protocol", "server.publicBaseURL", endpointSource, scheme, u.Scheme, "The public endpoint protocol conflicts with the requested mode.", "Set the public endpoint to "+scheme+":// followed by the public hostname and port.")
		p.PublicBaseURL = parsed.PublicBaseURL()
	}
	if p.Mode == External {
		proxies, err := ParseTrustedProxies(p.TrustedProxies)
		detail := strconv.Itoa(len(p.TrustedProxies)) + " entries"
		explanation := "External termination requires one to 64 specific reverse proxy addresses or networks."
		if err != nil && len(p.TrustedProxies) > 0 && len(p.TrustedProxies) <= 64 {
			explanation = err.Error()
		}
		r.check(err == nil, ErrTransportHosts, "proxy_trust", "Trusted reverse proxies", "server.trustedProxies", candidateSource, "1–64 valid, specific IP addresses or CIDRs", detail, explanation, "Edit Trusted reverse proxies in TLS & Certificates to identify the terminating proxy.")
		if err == nil {
			p.TrustedProxies = (Ingress{proxies: proxies}).TrustedProxies()
		}
	} else if len(p.TrustedProxies) > 0 {
		r.check(false, ErrTransportHosts, "proxy_mode", "Proxy trust mode", "server.trustedProxies", candidateSource, "External termination", p.Mode, "Forwarded proxy trust only applies to external TLS termination.", "Clear trusted proxies or select External TLS termination.")
	}
	if p.Mode != Auto && (p.AutoRenew || p.UseBootstrapRenewal) {
		cause := ErrTransportHosts
		if p.Mode == Manual {
			cause = ErrCertificatePair
		}
		r.check(false, cause, "managed_renewal", "Automatic renewal", "autoRenew", candidateSource, "Disabled", "Enabled", "Only a managed certificate supports automatic renewal.", "Clear the managed renewal settings for this candidate.")
	}
	if p.Mode == Disabled && valid && parsed.HTTPHost() != "" {
		r.note("Warning", "explicit_http", "Unencrypted HTTP", candidateSource, "The explicit HTTP origin permits unencrypted connections. Confirm only on the intended network.")
	}
	if !native {
		return p
	}
	if p.Mode == Manual {
		actual := "Available"
		if m.approvedRoots == nil {
			actual = "Unavailable"
		}
		r.check(m.approvedRoots != nil, ErrCertificatePair, "activation_roots", "Certificate trust anchors", "server.tlsActivationCAFile", "Core deployment trust store", "Available system or deployment trust roots", actual, "Core has no approved trust store for a custom certificate.", "Provision trusted activation CA roots at the deployment or choose Managed TLS.")
	}
	if p.UseBootstrapRenewal {
		p.AutoRenew = m.options.AutoRenew
	}
	hosts, err := NormalizeHosts(p.Hosts)
	if err != nil {
		r.check(false, ErrTransportHosts, "certificate_names", "Certificate names", "server.tlsHosts", candidateSource, "1–32 exact DNS names or unicast IP addresses", "Invalid or missing names", err.Error(), "Select valid certificate names in TLS & Certificates.")
		return p
	}
	p.Hosts = hosts
	required := m.options.RequiredHosts
	if len(m.options.Hosts) > 0 && !slices.Contains(required, m.options.Hosts[0]) {
		required = append(slices.Clone(required), m.options.Hosts[0])
	}
	missing := slices.DeleteFunc(slices.Clone(required), func(h string) bool { return slices.Contains(hosts, h) })
	unauthorized := slices.ContainsFunc(hosts, func(h string) bool { return !slices.Contains(m.options.Hosts, h) })
	r.check(len(missing) == 0, ErrTransportHosts, "required_identities", "Required listener identities", "server.tlsHosts", "Core bootstrap identities", strings.Join(required, ", "), strconv.Itoa(len(hosts))+" names selected", "Missing required listener identities: "+strings.Join(missing, ", ")+".", "Include the required names shown in TLS & Certificates.")
	r.check(!unauthorized, ErrTransportHosts, "allowed_identities", "Authorized certificate names", "server.tlsHosts", m.source("hosts", "Core bootstrap identities"), "Only deployment-authorized names", observed(!unauthorized, "All selected names are authorized", "Selection includes an unauthorized name"), "A requested certificate name is outside the configured identities.", "Select authorized names. To authorize a new identity, update the deployment TLS hosts.")
	if valid {
		u, _ := url.Parse(parsed.PublicBaseURL())
		names, err := NormalizeHosts([]string{u.Hostname()})
		r.check(err == nil && slices.Contains(hosts, names[0]), ErrTransportHosts, "endpoint_identity", "Public endpoint identity", "server.publicBaseURL", candidateSource, "Endpoint hostname included in the SANs", u.Hostname(), "The certificate names do not cover the candidate endpoint.", "Select its hostname in TLS & Certificates or edit the public endpoint.")
	}
	return p
}

// A custom key may only be imported on a native TLS request.
func (r *TransportValidation) CheckUploadIngress(native bool) {
	if native || !slices.ContainsFunc(r.Requirements, func(v TransportRequirement) bool { return v.Code == "custom_material" && v.Status == "Blocking" }) {
		return
	}
	r.rejectKeyUpload()
}

func (r *TransportValidation) rejectKeyUpload() {
	r.check(false, ErrKeyUploadHTTPS, "key_upload_https", "Private key upload transport", "", listenerSource, "HTTPS at Core", "HTTP at Core", "Core only accepts a new private key over native HTTPS.", "Activate Managed TLS first, then reopen TLS & Certificates over HTTPS to import the custom pair.")
}
func observed(ok bool, passed, failed string) string {
	if ok {
		return passed
	}
	return failed
}

var ErrNativeRequired = errors.New("enabled Agents require a native HTTPS listener")
var ErrKeyUploadHTTPS = errors.New("native HTTPS is required for certificate and private key upload")

// InspectTransport performs read-only validation on the current listener and recovery state.
func (m *Manager) InspectTransport(ctx context.Context, p TransportSettings, certificate, key []byte, nativeRequest bool) *TransportValidation {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, report := m.inspectTransportLocked(ctx, p, certificate, key, nativeRequest)
	report.CheckUploadIngress(nativeRequest)
	return report
}

func (m *Manager) inspectTransportLocked(ctx context.Context, p TransportSettings, certificate, key []byte, nativeRequest bool) (TransportSettings, *TransportValidation) {
	origin := activationOrigin(ctx)
	current := m.confirmedTransport()
	if m.candidate != nil && m.current.Load() == m.candidate && m.activation.CandidateTransport != nil {
		current = *m.activation.CandidateTransport
	}
	r := &TransportValidation{CurrentMode: current.Mode, CurrentEndpoint: current.PublicBaseURL}
	if r.CurrentEndpoint == "" {
		r.CurrentEndpoint = origin
	}
	uploadRefused := !nativeRequest && (len(key) != 0 || len(certificate) != 0)
	if uploadRefused {
		r.rejectKeyUpload()
	}
	ownership := ApplicationManaged
	if !m.options.ApplicationManaged {
		ownership = DeploymentManaged
	}
	explanation := "The deployment explicitly owns the listener. Settings can only change the transport when Core delegates that operation at startup."
	action := "To delegate transport changes, update server.tlsOwnership at its deployment source and restart Core."
	if m.options.DelegationIssue != "" {
		explanation = m.options.DelegationIssue
		action = "Correct the indicated bootstrap identity and restart Core to enable transport administration."
	}
	r.check(m.options.ApplicationManaged, ErrDeploymentManaged, "transport_ownership", "Transport administration", "server.tlsOwnership", m.source("ownership", "Effective Core bootstrap configuration"), ApplicationManaged, ownership, explanation, action)
	if origin == "" {
		r.check(false, ErrTransportHosts, "request_origin", "Request origin", "", listenerSource, "Valid request authority", "Unavailable", "Core could not bind preparation to an authenticated origin.", "Reopen Settings at the configured public endpoint.")
	}
	if knownMode(p.Mode) && (!nativeMode(p.Mode) || !nativeMode(current.Mode)) {
		available := m.policy.Load() != nil
		r.check(available, ErrListenerChange, "runtime_listener", "Listener transition support", "", listenerSource, "Runtime-switchable listener", observed(available, "Runtime protocol switching installed", "Runtime protocol switching unavailable"), "This Core listener has no runtime protocol switch installed.", "Use a Core deployment running the application-managed transport listener.")
	}
	p = m.inspectSettings(r, p, origin)
	now := time.Now()
	if m.closed || m.probeAddress == "" {
		r.check(false, ErrActivationConflict, "listener_probe", "Listener verification", "", listenerSource, "Running listener with a bound verification address", "Unavailable", "Core cannot probe the bound listener.", "Retry once the Core listener is running.")
	}
	if m.activation.pending() {
		r.check(false, ErrActivationConflict, "pending_activation", "Existing activation", "", recoverySource, "No pending transaction", m.activation.State, "A TLS activation is already in progress.", "Open the pending activation and confirm or revert it first.")
	}
	if m.activationError != "" {
		r.check(false, ErrActivationConflict, "recovery_state", "Recovery state", "", recoverySource, "Healthy activation state", "Recovery required", "Core recorded a TLS recovery failure.", "Restore confirmed TLS state using the deployment recovery procedure.")
	}
	if m.root == nil && m.options.ApplicationManaged {
		r.note("Not evaluated", "recovery_identity", "Recovery identity", recoverySource, "Core initializes protected storage and checks the recovery identity during preparation.")
	} else {
		valid := m.confirmed != nil && (!nativeMode(m.confirmedTransport().Mode) || m.confirmed.Leaf.NotAfter.After(now.Add(m.timeout())))
		r.check(valid, ErrActivationConflict, "recovery_identity", "Recovery identity", "", recoverySource, "Confirmed identity available throughout the confirmation window", observed(valid, "Confirmed identity available for rollback", "Missing or expires before the deadline"), "The previous identity cannot cover the entire rollback window.", "Restore a valid confirmed identity before applying this change.")
	}
	if uploadRefused {
		r.note("Not evaluated", "uploaded_material", "Uploaded certificate material", listenerSource, "Core refused the upload before inspecting either file.")
		return p, r
	}
	if p.Mode == Manual {
		pair := m.confirmed
		if len(certificate) == 0 && len(key) == 0 {
			reuse := m.activation.ConfirmedExternal && len(m.activation.ConfirmedPEM) > 0
			r.check(reuse, ErrCertificatePair, "custom_material", "Custom certificate and key", "", recoverySource, "A confirmed custom pair or both uploaded PEM files", observed(reuse, "Confirmed custom pair available", "No confirmed custom pair"), "There is no previously confirmed custom pair to reuse.", "Select the server certificate and matching private key in this dialog.")
			if !reuse {
				pair = nil
			}
		} else {
			pair = nil
			switch {
			case len(certificate) == 0 || len(key) == 0:
				r.check(false, ErrCertificatePair, "custom_pair", "Certificate and key", "", candidateSource, "Both files", "Incomplete pair", "The certificate and private key must be supplied together.", "Select both PEM files.")
			case len(certificate)+len(key) > maxActivationPEM:
				r.check(false, ErrInvalidCandidate, "pem_size", "PEM size", "", candidateSource, "At most 64 KiB", "Limit exceeded", "The combined PEM files exceed the activation limit.", "Supply the leaf, required intermediates and matching key within the size limit.")
			default:
				parsed, err := tls.X509KeyPair(certificate, key)
				r.check(err == nil, ErrInvalidCandidate, "custom_pair", "Certificate and key", "", candidateSource, "Parseable matching PEM pair", observed(err == nil, "Matching PEM pair", "Unparseable or mismatched PEM pair"), "Core could not parse a matching certificate and private key.", "Select the matching PEM files, with the leaf certificate first.")
				if err == nil {
					pair = &parsed
				}
			}
		}
		if pair != nil {
			// Name-dependent checks require the same bounded input accepted by preparation.
			hosts, _ := NormalizeHosts(p.Hosts)
			m.inspectPair(r, pair, true, hosts, now, now.Add(m.timeout()))
		} else {
			r.note("Not evaluated", "certificate_verification", "Certificate verification", candidateSource, "A usable certificate pair is required to inspect identity, validity and trust.")
		}
	} else if len(certificate)+len(key) > 0 {
		r.check(false, ErrCertificatePair, "unexpected_material", "Certificate import", "", candidateSource, "Custom TLS certificate", r.RequestedMode, "This transport mode does not accept a PEM upload.", "Remove the files or choose Custom TLS certificate.")
	} else if p.Mode == Auto {
		if m.root != nil && m.ca != nil {
			ca, err := m.loadAuthority(now)
			valid := err == nil && bytes.Equal(ca.certificate.Raw, m.ca.certificate.Raw)
			r.check(valid, ErrInvalidCandidate, "managed_authority", "Managed CA identity", "server.tlsDirectory", recoverySource, "Readable original CA and matching key", observed(valid, "Stored CA matches active identity", "Original CA could not be verified"), "Core could not verify the stored CA against its active managed CA identity.", "Restore the original managed CA and its protected key from the deployment backup.")
		}
		r.note("Not evaluated", "managed_leaf", "Candidate certificate", recoverySource, "Core issues and verifies the managed leaf during preparation.")
	} else if knownMode(p.Mode) {
		r.note("Not applicable", "certificate_verification", "Server certificate", listenerSource, "The requested Core listener uses HTTP.")
	}
	return p, r
}
