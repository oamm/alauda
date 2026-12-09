package health

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/address"
	"github.com/company/service-registry/internal/secrets"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Target struct {
	// DraftBinding is set only by the permission-checked manual test handler.
	DraftBinding  *secrets.Binding
	Check         *v1.HealthCheck
	Address       string
	Port          int32
	Path          string
	ServiceID     string
	EnvironmentID string
	Source        string
}

type TargetPolicy struct {
	NetworkSecurity           *NetworkDeployment
	CleartextCredentialGrants []CleartextCredentialGrant
	MinimumTLSMode            string
	MonitoringRoots           *x509.CertPool
	DNSNames                  []string
	TrustedRoots              *x509.CertPool // nil uses the executor's system trust store.
	BoundaryOnly              bool
	Provider                  NetworkPolicyProvider
	Networks                  []string
	Ports                     []int
	Concurrency               int
	PerDestination            int
}

type ipResolver interface {
	LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
}

type Executor struct {
	networkDeployment     *NetworkDeployment
	ceilingPrefixes       []netip.Prefix
	source                string
	observer              string
	dnsNames              map[string]bool
	credentials           *CredentialRuntime
	tlsRoots              *x509.CertPool
	monitoringRoots       *x509.CertPool
	minimumTLSMode        string
	cleartextGrants       []CleartextCredentialGrant
	boundaryOnly          bool
	provider              NetworkPolicyProvider
	deploymentFingerprint string
	prefixes              []netip.Prefix
	ports                 map[int]bool
	invalidPolicy         bool
	resolver              ipResolver
	dialContext           func(context.Context, string, string) (net.Conn, error)
	global                chan struct{}
	perDestination        int
	mu                    sync.Mutex
	active                map[string]int
	available             chan struct{}
}

type execution struct {
	resolver ipResolver
	tlsMode  string
	tlsRoots *x509.CertPool
	Target
	ip            netip.Addr
	diag          *diagnosticRun
	ctx           context.Context
	authorizeDial func(context.Context) NetworkDecision
	dialContext   func(context.Context, string, string) (net.Conn, error)
}

var carrierRange = netip.MustParsePrefix("100.64.0.0/10")

func NewPolicyExecutor(policy TargetPolicy) *Executor {
	e := &Executor{source: "Core", observer: "core", tlsRoots: policy.TrustedRoots, boundaryOnly: policy.BoundaryOnly, provider: policy.Provider, resolver: net.DefaultResolver, active: make(map[string]int), ports: make(map[int]bool), available: make(chan struct{}),
		dialContext: (&net.Dialer{}).DialContext,
		global:      make(chan struct{}, max(policy.Concurrency, 16)), perDestination: policy.PerDestination}
	e.minimumTLSMode = policy.MinimumTLSMode
	if e.minimumTLSMode == "" {
		e.minimumTLSMode = TLSDisabled
	}
	e.invalidPolicy = TLSModeRank(e.minimumTLSMode) < 0
	for _, grant := range policy.CleartextCredentialGrants {
		if !grant.Valid() {
			e.invalidPolicy = true
			continue
		}
		e.cleartextGrants = append(e.cleartextGrants, grant)
	}
	e.monitoringRoots = policy.MonitoringRoots
	if e.monitoringRoots == nil {
		e.monitoringRoots = e.tlsRoots
	}
	if policy.Concurrency > 0 {
		e.global = make(chan struct{}, policy.Concurrency)
	}
	if e.perDestination < 1 {
		e.perDestination = 2
	}
	e.dnsNames = map[string]bool{}
	for _, raw := range policy.DNSNames {
		name, err := normalizeHost(raw)
		if err != nil || net.ParseIP(name) != nil {
			e.invalidPolicy = true
			continue
		}
		e.dnsNames[name] = true
	}
	for _, raw := range policy.Networks {
		if prefix, err := netip.ParsePrefix(raw); err == nil {
			if prefix.Addr().Is4In6() {
				e.invalidPolicy = true
				continue
			}
			e.prefixes = append(e.prefixes, prefix.Masked())
		} else {
			e.invalidPolicy = true
		}
	}
	for _, port := range policy.Ports {
		if port < 1 || port > 65535 {
			e.invalidPolicy = true
		}
		e.ports[port] = true
	}
	if policy.NetworkSecurity != nil {
		d := *policy.NetworkSecurity
		d.CeilingNetworks = append([]string{}, d.CeilingNetworks...)
		e.networkDeployment = &d
		if !d.CeilingEnabled && len(d.CeilingNetworks) > 0 {
			e.invalidPolicy = true
		}
		if d.ManagementMode != PolicyOnly {
			e.invalidPolicy = true
		}
		for _, raw := range d.CeilingNetworks {
			p, err := netip.ParsePrefix(raw)
			if err != nil || p.Addr().Is4In6() {
				e.invalidPolicy = true
				continue
			}
			e.ceilingPrefixes = append(e.ceilingPrefixes, p.Masked())
		}
	}
	e.deploymentFingerprint = e.fingerprint()
	return e
}

func (e *Executor) inAllowedRange(ip netip.Addr) bool {
	for _, prefix := range e.prefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// SetPerDestinationLimit leaves running checks in place and wakes queued checks
// so they can take available capacity under the new limit.
func (e *Executor) SetPerDestinationLimit(value int) {
	if value < 1 {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.perDestination != value {
		e.perDestination = value
		close(e.available)
		e.available = make(chan struct{})
	}
}

func (e *Executor) acquire(ctx context.Context, target string) (func(), bool) {
	select {
	case e.global <- struct{}{}:
	case <-ctx.Done():
		return nil, false
	}
	for {
		e.mu.Lock()
		if e.active[target] < e.perDestination {
			e.active[target]++
			e.mu.Unlock()
			break
		}
		changed := e.available
		e.mu.Unlock()
		select {
		case <-changed:
		case <-ctx.Done():
			<-e.global
			return nil, false
		}
	}
	return func() {
		e.mu.Lock()
		e.active[target]--
		if e.active[target] == 0 {
			delete(e.active, target)
		}
		close(e.available)
		e.available = make(chan struct{})
		e.mu.Unlock()
		<-e.global
	}, true
}

func (e *Executor) Execute(ctx context.Context, target Target) *v1.HealthResult {
	return e.execute(ctx, target, uuid.NewString())
}

func (e *Executor) execute(ctx context.Context, target Target, executionID string) *v1.HealthResult {
	start := time.Now().UTC()
	check := target.Check
	registeredPort := target.Port
	result := &v1.HealthResult{Id: executionID, Timestamp: timestamppb.New(start), Metadata: map[string]string{"executionSource": e.source, "observer": e.observer}}
	d := newDiagnostic(result)
	if e.source == localSource {
		d.ExecutionSource = DiagnosticSource{Type: e.source, Name: e.observer}
	}
	defer func() {
		result.LatencyMs = int32(time.Since(start).Milliseconds())
		result.Metadata["receivedAt"] = time.Now().UTC().Format(time.RFC3339Nano)
		if check != nil {
			result.Metadata["expiresAt"] = start.Add(max(5*time.Minute, 3*time.Duration(check.IntervalSeconds)*time.Second)).Format(time.RFC3339Nano)
		}
		if result.Success && result.Metadata["status"] == "" {
			result.Metadata["status"], result.Metadata["reasonCode"] = "Healthy", "Success"
			if warn := settingInt(check.Metadata, "latencyWarningMs", 0); warn > 0 && result.LatencyMs >= int32(warn) {
				fail(result, "latency_warning", "LatencyWarning", "Response exceeded the latency warning threshold.", "Degraded")
			}
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		d.finish(result)
	}()
	invalid := func(legacy, reason, message string) *v1.HealthResult {
		d.stage(stageConfig, "Failed", reason, start)
		fail(result, legacy, reason, message, "Unknown")
		return result
	}
	if check == nil {
		return invalid("invalid_target", "InvalidConfiguration", "Health check is required.")
	}
	result.HealthCheckId, result.InstanceId = check.Id, check.InstanceId
	p, ok := providerFor(check.Type)
	if !ok {
		return invalid("unsupported_type", "UnsupportedHealthProtocol", "This provider is unavailable.")
	}
	config := effectiveConfiguration(p, check.Metadata)
	d.objective, d.providerID = config[ObjectiveKey], p.ID
	if config["authenticationMode"] == "ExternalSecretProvider" {
		d.AuthenticationMode = config["authenticationMode"]
		result.Metadata["authenticationMode"] = d.AuthenticationMode
	}
	d.networkOnly = p.VerificationLevel == "Network"
	if err := ValidateConfiguration(check.Type, config); err != nil {
		return invalid("invalid_target", "InvalidConfiguration", err.Error())
	}
	if check.TimeoutSeconds < 0 || check.TimeoutSeconds > 300 || check.IntervalSeconds < 0 {
		return invalid("invalid_target", "InvalidConfiguration", "Execution settings are outside their valid range.")
	}
	result.Metadata["provider"], result.Metadata["verificationLevel"], result.Metadata["serviceId"] = p.ID, p.VerificationLevel, target.ServiceID
	timeout := time.Duration(check.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if port := settingInt(config, "portOverride", 0); p.ID != "dns" && port > 0 {
		target.Port = int32(port)
	}
	if p.ID == "dns" {
		target.Address, target.Port = setting(config, "recordName", target.Address), 0
	}
	if address.ValidateHost(target.Address) != nil || p.ID == "dns" && net.ParseIP(target.Address) != nil || p.ID != "dns" && (target.Port < 1 || target.Port > 65535) {
		return invalid("invalid_target", "InvalidConfiguration", "A valid registered target is required.")
	}
	if (p.ID == "http" || p.ID == "https") && config["path"] == "" && (address.ValidatePath(target.Path) != nil || strings.Contains(target.Path, "@")) {
		return invalid("invalid_target", "InvalidConfiguration", "The registered HTTP path is invalid.")
	}
	scopeTarget := target
	scopeTarget.Source = e.source
	scope, err := HealthConnectionScope(scopeTarget)
	if err != nil {
		return invalid("invalid_target", "InvalidConfiguration", err.Error())
	}
	d.Target = scope.DiagnosticTarget
	d.identify(target, config)
	d.stage(stageConfig, "Passed", "", start)
	if p.ID != "dns" {
		d.tlsMode = effectiveTLSMode(p, config)
		if d.objective == NetworkObjective {
			d.tlsMode = TLSDisabled
		}
	}
	if target.Source != "" && target.Source != e.source {
		d.ExecutionSource = DiagnosticSource{Type: "Agent", Name: "Alauda Agent"}
		result.Metadata["executionSource"], result.Metadata["observer"] = "Agent", ""
		d.stage(stageSource, "Failed", "AgentUnavailable", time.Now())
		fail(result, "agent_unavailable", "AgentUnavailable", "No agent executor is available.", "Unknown")
		return result
	}
	d.stage(stageSource, "Passed", "", time.Now())
	policyStart := time.Now()
	ip, ipErr := netip.ParseAddr(target.Address)
	if ipErr == nil {
		d.stage(stageDNS, "NotApplicable", "", time.Time{})
		d.stage(stageAddress, "NotApplicable", "", time.Time{})
	}
	host := scope.Host
	d.EnvironmentID, d.ServiceID = scope.EnvironmentID, scope.ServiceID
	deny := func(stage int, decision NetworkDecision, started time.Time) *v1.HealthResult {
		// Group equivalent destinations in security history. The configuration
		// revision already records the original registered target.
		d.Target.Host = scope.Host
		d.Policy = &decision.DiagnosticPolicy
		d.stage(stage, "Denied", decision.ReasonCode, started)
		fail(result, "policy_denied", "PolicyDenied", decision.Message, "Unknown")
		return result
	}
	if denied := e.transportDenial(target); denied != nil {
		return deny(stageDestination, *denied, policyStart)
	}

	unavailable := NetworkDecision{DiagnosticPolicy: DiagnosticPolicy{Decision: "Denied", ReasonCode: "PolicyUnavailable", Origin: "System"}, Message: "Current outbound policies are unavailable."}
	snapshot, err := e.snapshot(ctx)
	if err != nil {
		return deny(stageDestination, unavailable, policyStart)
	}
	decision := e.evaluate(scope, ip, snapshot, time.Now())
	if decision.Decision == "Denied" {
		return deny(stageDestination, decision, policyStart)
	}
	d.stage(stageDestination, "Passed", "", policyStart)
	capacityFailure := func() *v1.HealthResult {
		if errors.Is(ctx.Err(), context.Canceled) {
			networkFailure(result, ctx.Err())
		} else {
			fail(result, "busy", "ExecutionCapacity", "The check could not start within the execution limit.", "Unknown")
		}
		return result
	}
	if p.ID == "dns" {
		d.stage(stageAddress, "NotApplicable", "", time.Time{})
		d.stage(stageTCP, "NotApplicable", "", time.Time{})
		d.stage(stageProtocol, "NotApplicable", "", time.Time{})
		d.Policy = &decision.DiagnosticPolicy
		slot, acquired := e.acquire(ctx, "lookup:"+host)
		if !acquired {
			return capacityFailure()
		}
		defer slot()
		started := time.Now()
		snapshot, err = e.snapshot(ctx)
		if err != nil {
			return deny(stageDestination, unavailable, started)
		}
		decision = e.evaluate(scope, netip.Addr{}, snapshot, time.Now())
		if decision.Decision != "Allowed" {
			return deny(stageDestination, decision, started)
		}
		d.Policy = &decision.DiagnosticPolicy
		p.run(ctx, execution{Target: target, resolver: e.resolver}, result)
		d.recordDNS(started, result)
		return result
	}
	var candidates []netip.Addr
	if ipErr != nil {
		slot, acquired := e.acquire(ctx, "lookup:"+host)
		if !acquired {
			return capacityFailure()
		}
		started := time.Now()
		ips, err := e.resolver.LookupNetIP(ctx, "ip", host+".")
		slot()
		if err != nil || len(ips) == 0 {
			dnsFailure(result, err)
			d.recordDNS(started, result)
			return result
		}
		d.stage(stageDNS, "Passed", "", started)
		started = time.Now()
		decision = e.evaluateAddresses(scope, ips, snapshot, time.Now())
		if decision.Decision != "Allowed" {
			return deny(stageAddress, decision, started)
		}
		candidates = ips
		ip = ips[0]
		d.stage(stageAddress, "Passed", "", started)
	}
	ip = ip.Unmap()
	slot, acquired := e.acquire(ctx, ip.String())
	if !acquired {
		return capacityFailure()
	}
	defer slot()
	started := time.Now()
	if len(candidates) == 0 {
		candidates = []netip.Addr{ip}
	}
	// Bind every physical dial, including an HTTP transport redial, to a fresh
	// decision over the complete answer set. Queues and credential reads can wait.
	authorizeDial := func(ctx context.Context) NetworkDecision {
		current, err := e.snapshot(ctx)
		if err != nil {
			return unavailable
		}
		return e.evaluateAddresses(scope, candidates, current, time.Now())
	}
	d.Policy = &decision.DiagnosticPolicy
	if d.objective == OperationalObjective && config["authenticationMode"] == "ExternalSecretProvider" && (e.credentials == nil || check.Id == "") {
		credentialFail(result, secrets.Code("SecretBindingDenied"))
		return result
	}
	if d.objective == OperationalObjective && config["authenticationMode"] == "ExternalSecretProvider" && e.credentials != nil && check.Id != "" {
		var binding secrets.Binding
		var loadErr error
		if target.DraftBinding != nil {
			binding = *target.DraftBinding
		} else {
			binding, loadErr = e.credentials.Store.SecretBinding(ctx, check.Id)
		}
		if loadErr == nil && binding.CheckID == "" && config["authenticationMode"] == "ExternalSecretProvider" {
			loadErr = secrets.Code("SecretBindingDenied")
		}
		if loadErr != nil {
			credentialFail(result, loadErr)
			auditCtx, cancelAudit := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
			defer cancelAudit()
			_ = e.credentials.audit(auditCtx, target, binding, result.Id, binding.CredentialID, "", "health.authenticated.execute", string(secrets.Diagnostic(loadErr)))
			return result
		}
		if binding.CheckID != "" {
			result.Metadata["authenticationMode"] = "ExternalSecretProvider"
			original := target
			// Preserve the configured port for revision comparison when a check overrides it.
			original.Port = registeredPort
			roots := e.monitoringRoots
			if roots == nil {
				roots = e.tlsRoots
			}
			x := execution{Target: target, ip: ip, diag: d, ctx: ctx, authorizeDial: authorizeDial, dialContext: e.dialContext, tlsRoots: roots, tlsMode: d.tlsMode}
			secrets.Metrics.Checks.Add(1)
			e.authenticated(ctx, x, original, scope, candidates, binding, result)
			if d.protocolDetected {
				d.stage(stageProtocol, "Passed", "", started)
			}
			auditCtx, cancelAudit := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancelAudit()
			outcome := result.Metadata["reasonCode"]
			if result.Success {
				outcome = "Passed"
			}
			if err := e.credentials.audit(auditCtx, original, binding, result.Id, binding.CredentialID, "", "health.authenticated.execute", outcome); err != nil {
				credentialFail(result, err)
				d.operationalState = ""
			}
			if result.Success {
				secrets.Metrics.Passed.Add(1)
			}
			return result
		}
	}
	run := p.run
	switch d.objective {
	case NetworkObjective:
		run = probeTCP
		d.stage(stageTLS, "NotApplicable", "", time.Time{})
	case SecureObjective:
		if p.ID != "tls" {
			run = probeSecureConnectivity
		}
	default:
		if !tlsEnabled(p, config) {
			d.stage(stageTLS, "NotApplicable", "", time.Time{})
		}
	}
	roots := e.monitoringRoots
	if roots == nil {
		roots = e.tlsRoots
	}
	run(ctx, execution{Target: target, ip: ip, diag: d, ctx: ctx, authorizeDial: authorizeDial, dialContext: e.dialContext, tlsRoots: roots, tlsMode: d.tlsMode}, result)
	d.protocolResult(p, result, started)
	return result
}

func (x execution) dial(ctx context.Context) (net.Conn, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	started := time.Now()
	if x.authorizeDial != nil {
		decision := x.authorizeDial(ctx)
		x.diag.mu.Lock()
		if x.diag.finished {
			x.diag.mu.Unlock()
			return nil, context.Canceled
		}
		x.diag.Policy = &decision.DiagnosticPolicy
		if decision.Decision != "Allowed" {
			x.diag.stage(stageDestination, "Denied", decision.ReasonCode, started)
			x.diag.mu.Unlock()
			return nil, errors.New(decision.Message)
		}
		x.diag.mu.Unlock()
	}
	if !x.diag.beginTCP(started) {
		return nil, context.Canceled
	}
	conn, err := address.DialPinned(ctx, x.dialContext, net.JoinHostPort(x.ip.String(), strconv.Itoa(int(x.Port))))
	if err == nil || errors.Is(err, address.ErrPeerMismatch) {
		x.diag.mu.Lock()
		if !x.diag.finished && x.diag.Policy != nil {
			if err == nil {
				x.diag.Policy.PeerVerification = "Passed"
			} else {
				x.diag.Policy.PeerVerification = "Failed"
				x.diag.Policy.Decision, x.diag.Policy.ReasonCode = "Denied", "ConnectedPeerMismatch"
				x.diag.Policy.Origin, x.diag.Policy.Setting = "System", "connected peer verification"
				x.diag.Policy.MatchedRuleID, x.diag.Policy.MatchedRuleName = "", ""
				x.diag.stage(stageAddress, "Denied", x.diag.Policy.ReasonCode, started)
			}
		}
		x.diag.mu.Unlock()
	}
	x.diag.attemptedTCP(started, err)
	if err != nil {
		return nil, err
	}
	if at, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(at)
	}
	return conn, nil
}

func (x execution) traceTLS(ctx context.Context) context.Context {
	var started time.Time
	var handshake sync.Mutex
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		TLSHandshakeStart: func() { handshake.Lock(); started = time.Now(); handshake.Unlock() },
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			handshake.Lock()
			at := started
			handshake.Unlock()
			x.diag.tlsResult(at, err)
		},
	})
}

func (x execution) secure(ctx context.Context, conn net.Conn) (*tls.Conn, error) {
	start := time.Now()
	if x.Check.GetType() == v1.HealthCheckType_HEALTH_CHECK_TYPE_POSTGRES {
		if err := postgresTLSRequest(conn); err != nil {
			x.diag.tlsResult(start, err)
			return nil, err
		}
	}
	stream := tls.Client(conn, x.tlsConfig())
	err := stream.HandshakeContext(ctx)
	x.diag.tlsResult(start, err)
	return stream, err
}

func (x execution) client(h2clear bool) *http.Client {
	transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 32 << 10,
		TLSClientConfig: x.tlsConfig(), ForceAttemptHTTP2: true,
		DialContext: func(_ context.Context, _ string, _ string) (net.Conn, error) { return x.dial(x.ctx) }}
	if h2clear {
		transport.Protocols = new(http.Protocols)
		transport.Protocols.SetUnencryptedHTTP2(true)
	}
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func fail(result *v1.HealthResult, legacy, reason, message, state string) {
	result.Success = false
	result.ErrorType, result.ErrorMessage = legacy, message
	result.Metadata["status"], result.Metadata["reasonCode"] = state, reason
}

func networkFailure(result *v1.HealthResult, err error) {
	legacy, reason, message, state := networkError(err, false)
	fail(result, legacy, reason, message, state)
}

func dnsFailure(result *v1.HealthResult, err error) {
	legacy, reason, message, state := networkError(err, true)
	fail(result, legacy, reason, message, state)
}

func networkError(err error, dns bool) (legacy, reason, message, state string) {
	var ne net.Error
	var de *net.DNSError
	var invalid x509.CertificateInvalidError
	var unknown x509.UnknownAuthorityError
	var wrongName x509.HostnameError
	var record tls.RecordHeaderError
	var alert tls.AlertError
	switch {
	case errors.Is(err, errPostgresTLSUnsupported):
		return "tls_error", "TlsNotSupported", "The PostgreSQL server declined required TLS.", "Unknown"
	case errors.Is(err, context.Canceled):
		return "canceled", "ExecutionCancelled", "The check was canceled.", "Unknown"
	case errors.Is(err, context.DeadlineExceeded) || socketErrorIs(err, syscall.ETIMEDOUT, 10060) || errors.As(err, &ne) && ne.Timeout():
		if dns {
			return "timeout", "DnsTimeout", "DNS resolution did not complete before the deadline.", "Unhealthy"
		}
		return "timeout", "ConnectionTimeout", "The check did not complete before its deadline.", "Unhealthy"
	case dns || errors.As(err, &de):
		return "dns_error", "DnsResolutionFailed", "The hostname could not be resolved.", "Unhealthy"
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return "tls_error", "CertificateExpired", "The TLS certificate is outside its validity period.", "Unhealthy"
	case errors.As(err, &unknown) || errors.As(err, &wrongName) || errors.As(err, &invalid):
		return "tls_error", "TlsValidationFailed", "The TLS certificate could not be validated.", "Unhealthy"
	case errors.As(err, &record) || errors.As(err, &alert):
		return "tls_error", "TlsHandshakeFailed", "The TLS handshake could not be completed.", "Unhealthy"
	case socketErrorIs(err, syscall.ECONNREFUSED, 10061):
		return "connection_error", "ConnectionRefused", "The connection was refused.", "Unhealthy"
	case socketErrorIs(err, syscall.ENETUNREACH, 10051):
		return "connection_error", "NetworkUnreachable", "The network is unreachable from the executor.", "Unhealthy"
	case socketErrorIs(err, syscall.EHOSTUNREACH, 10065):
		return "connection_error", "HostUnreachable", "The host is unreachable from the executor.", "Unhealthy"
	case socketErrorIs(err, syscall.ECONNRESET, 10054):
		return "connection_error", "ConnectionReset", "The connection was reset.", "Unhealthy"
	default:
		return "connection_error", "SocketError", "The network or protocol exchange could not be completed.", "Unhealthy"
	}
}

// net.OpError can wrap a Winsock errno rather than the portable syscall alias.
func socketErrorIs(err error, portable, winsock syscall.Errno) bool {
	return errors.Is(err, portable) || runtime.GOOS == "windows" && errors.Is(err, winsock)
}
