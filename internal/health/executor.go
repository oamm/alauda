package health

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/address"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type Target struct {
	Check     *v1.HealthCheck
	Address   string
	Port      int32
	Path      string
	ServiceID string
	Source    string
}

type TargetPolicy struct {
	Networks       []string
	Ports          []int
	Concurrency    int
	PerDestination int
}

type Executor struct {
	prefixes      []netip.Prefix
	ports         map[int]bool
	invalidPolicy bool
	resolver      interface {
		LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
	}
	dialContext    func(context.Context, string, string) (net.Conn, error)
	global         chan struct{}
	perDestination int
	mu             sync.Mutex
	active         map[string]int
	available      chan struct{}
}

type execution struct {
	Target
	ip          netip.Addr
	diag        *diagnosticRun
	ctx         context.Context
	dialContext func(context.Context, string, string) (net.Conn, error)
}

var forbiddenIPs = []netip.Prefix{
	netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("168.63.129.16/32"), netip.MustParsePrefix("100.100.100.200/32"),
	netip.MustParsePrefix("fd00:ec2::254/128"), netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("::ffff:0:0/96"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("240.0.0.0/4"),
}
var carrierRange = netip.MustParsePrefix("100.64.0.0/10")

// NewExecutor supports controlled in-process fixtures. Server wiring uses NewPolicyExecutor.
func NewExecutor(_ *http.Client) *Executor {
	return NewPolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.0/8", "::1/128"}})
}

func NewPolicyExecutor(policy TargetPolicy) *Executor {
	e := &Executor{resolver: net.DefaultResolver, active: make(map[string]int), ports: make(map[int]bool), available: make(chan struct{}),
		dialContext: (&net.Dialer{}).DialContext,
		global:      make(chan struct{}, max(policy.Concurrency, 16)), perDestination: policy.PerDestination}
	if policy.Concurrency > 0 {
		e.global = make(chan struct{}, policy.Concurrency)
	}
	if e.perDestination < 1 {
		e.perDestination = 2
	}
	for _, raw := range policy.Networks {
		if prefix, err := netip.ParsePrefix(raw); err == nil {
			e.prefixes = append(e.prefixes, prefix)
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
	return e
}

func (e *Executor) addressDenial(ip netip.Addr) string {
	ip = ip.Unmap()
	for _, blocked := range forbiddenIPs {
		if blocked.Contains(ip) {
			return "ExplicitDenyRule"
		}
	}
	if !ip.IsValid() || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return "AddressRangeDenied"
	}
	if (len(e.prefixes) > 0 || ip.IsPrivate() || ip.IsLoopback() || !ip.IsGlobalUnicast() || carrierRange.Contains(ip)) && !e.inAllowedRange(ip) {
		return "NoMatchingAllowRule"
	}
	return ""
}

func (e *Executor) inAllowedRange(ip netip.Addr) bool {
	for _, prefix := range e.prefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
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
	start := time.Now().UTC()
	check := target.Check
	result := &v1.HealthResult{Id: uuid.NewString(), Timestamp: timestamppb.New(start), Metadata: map[string]string{"executionSource": "Core", "observer": "core"}}
	d := newDiagnostic(result)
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
	d.Target = DiagnosticTarget{Host: target.Address, Port: target.Port, Protocol: p.ID}
	if p.ID == "http" && config["scheme"] == "https" {
		d.Target.Protocol = "https"
	}
	d.identify(target, config)
	d.stage(stageConfig, "Passed", "", start)
	if target.Source != "" && target.Source != "Core" {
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
	deny := func(stage int, code, key string, started time.Time) *v1.HealthResult {
		d.Policy = &DiagnosticPolicy{Decision: "Denied", ReasonCode: code, Setting: key}
		d.stage(stage, "Denied", code, started)
		fail(result, "policy_denied", "PolicyDenied", "Connection blocked by security policy.", "Unknown")
		return result
	}
	if e.invalidPolicy {
		return deny(stageDestination, "PolicyConfigurationError", "health outbound policy", policyStart)
	}
	if p.ID != "dns" && len(e.ports) > 0 && !e.ports[int(target.Port)] {
		return deny(stageDestination, "PortNotAllowed", "health.allowedPorts", policyStart)
	}
	host := strings.ToLower(strings.TrimSuffix(target.Address, "."))
	if host == "metadata.google.internal" || host == "instance-data.ec2.internal" || host == "metadata.azure.internal" {
		return deny(stageDestination, "ExplicitDenyRule", "built-in destination restrictions", policyStart)
	}
	if ipErr == nil {
		if reason := e.addressDenial(ip); reason != "" {
			return deny(stageDestination, reason, policySetting(reason), policyStart)
		}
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
		d.Policy = &DiagnosticPolicy{Decision: "Passed", ReasonCode: "ResolverOnly"}
		slot, acquired := e.acquire(ctx, "lookup:"+host)
		if !acquired {
			return capacityFailure()
		}
		defer slot()
		started := time.Now()
		p.run(ctx, execution{Target: target}, result)
		d.recordDNS(started, result)
		return result
	}
	if ipErr != nil {
		slot, acquired := e.acquire(ctx, "lookup:"+host)
		if !acquired {
			return capacityFailure()
		}
		started := time.Now()
		ips, err := e.resolver.LookupNetIP(ctx, "ip", target.Address)
		slot()
		if err != nil || len(ips) == 0 {
			dnsFailure(result, err)
			d.recordDNS(started, result)
			return result
		}
		d.stage(stageDNS, "Passed", "", started)
		started = time.Now()
		for _, resolved := range ips {
			if reason := e.addressDenial(resolved); reason != "" {
				return deny(stageAddress, reason, policySetting(reason), started)
			}
		}
		ip = ips[0]
		d.stage(stageAddress, "Passed", "", started)
	}
	d.Policy = &DiagnosticPolicy{Decision: "Passed", ReasonCode: "DestinationAllowed"}
	ip = ip.Unmap()
	slot, acquired := e.acquire(ctx, ip.String())
	if !acquired {
		return capacityFailure()
	}
	defer slot()
	started := time.Now()
	p.run(ctx, execution{Target: target, ip: ip, diag: d, ctx: ctx, dialContext: e.dialContext}, result)
	d.protocolResult(p, result, started)
	return result
}

func (x execution) dial(ctx context.Context) (net.Conn, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	started := time.Now()
	if !x.diag.beginTCP(started) {
		return nil, context.Canceled
	}
	conn, err := x.dialContext(ctx, "tcp", net.JoinHostPort(x.ip.String(), strconv.Itoa(int(x.Port))))
	x.diag.attemptedTCP(started, err)
	if err != nil {
		return nil, err
	}
	if at, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(at)
	}
	return conn, nil
}

func (x execution) tlsConfig() *tls.Config {
	return &tls.Config{ServerName: strings.TrimSuffix(x.Address, "."), MinVersion: tls.VersionTLS12}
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
