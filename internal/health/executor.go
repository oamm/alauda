package health

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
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
}

type TargetPolicy struct {
	Networks       []string
	Ports          []int
	Concurrency    int
	PerDestination int
}

type Executor struct {
	prefixes []netip.Prefix
	ports    map[int]bool
	resolver interface {
		LookupNetIP(context.Context, string, string) ([]netip.Addr, error)
	}
	global         chan struct{}
	perDestination int
	mu             sync.Mutex
	active         map[string]int
	available      chan struct{}
}

type execution struct {
	Target
	ip netip.Addr
}

var errDenied = errors.New("destination denied by health policy")
var forbiddenIPs = []netip.Prefix{
	netip.MustParsePrefix("169.254.0.0/16"), netip.MustParsePrefix("fe80::/10"),
	netip.MustParsePrefix("168.63.129.16/32"), netip.MustParsePrefix("100.100.100.200/32"),
	netip.MustParsePrefix("fd00:ec2::254/128"), netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("::ffff:0:0/96"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
}
var carrierRange = netip.MustParsePrefix("100.64.0.0/10")

// NewExecutor supports controlled in-process fixtures. Server wiring uses NewPolicyExecutor.
func NewExecutor(_ *http.Client) *Executor {
	return NewPolicyExecutor(TargetPolicy{Networks: []string{"127.0.0.0/8", "::1/128"}})
}

func NewPolicyExecutor(policy TargetPolicy) *Executor {
	e := &Executor{resolver: net.DefaultResolver, active: make(map[string]int), ports: make(map[int]bool), available: make(chan struct{}),
		global: make(chan struct{}, max(policy.Concurrency, 16)), perDestination: policy.PerDestination}
	if policy.Concurrency > 0 {
		e.global = make(chan struct{}, policy.Concurrency)
	}
	if e.perDestination < 1 {
		e.perDestination = 2
	}
	for _, raw := range policy.Networks {
		if prefix, err := netip.ParsePrefix(raw); err == nil {
			e.prefixes = append(e.prefixes, prefix)
		}
	}
	for _, port := range policy.Ports {
		e.ports[port] = true
	}
	return e
}

func (e *Executor) allowed(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, blocked := range forbiddenIPs {
		if blocked.Contains(ip) {
			return false
		}
	}
	if ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
		return false
	}
	if ip.IsPrivate() || ip.IsLoopback() || !ip.IsGlobalUnicast() || carrierRange.Contains(ip) {
		for _, prefix := range e.prefixes {
			if prefix.Contains(ip) {
				return true
			}
		}
		return false
	}
	return len(e.prefixes) == 0 || e.inAllowedRange(ip)
}

func (e *Executor) inAllowedRange(ip netip.Addr) bool {
	for _, prefix := range e.prefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

func (e *Executor) resolve(ctx context.Context, host string) (netip.Addr, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		if e.allowed(ip) {
			return ip.Unmap(), nil
		}
		return netip.Addr{}, errDenied
	}
	ips, err := e.resolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return netip.Addr{}, err
	}
	if len(ips) == 0 {
		return netip.Addr{}, &net.DNSError{Err: "no addresses"}
	}
	for _, ip := range ips {
		if !e.allowed(ip) {
			return netip.Addr{}, errDenied
		}
	}
	return ips[0].Unmap(), nil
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
	if check == nil {
		fail(result, "invalid_target", "PolicyDenied", "Health check is required.", "Unknown")
		return result
	}
	result.HealthCheckId, result.InstanceId = check.Id, check.InstanceId
	p, ok := providerFor(check.Type)
	if !ok {
		fail(result, "unsupported_type", "UnsupportedHealthProtocol", "This provider is unavailable.", "Unknown")
		return result
	}
	result.Metadata["provider"], result.Metadata["verificationLevel"], result.Metadata["serviceId"] = p.ID, p.VerificationLevel, target.ServiceID
	timeout := time.Duration(check.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if port := settingInt(check.Metadata, "portOverride", 0); p.ID != "dns" && port > 0 && port <= 65535 {
		target.Port = int32(port)
	}
	if p.ID != "dns" && (address.ValidateHost(target.Address) != nil || target.Port < 1 || target.Port > 65535) {
		fail(result, "invalid_target", "PolicyDenied", "A registered host and valid port are required.", "Unknown")
		return result
	}
	defer func() {
		result.LatencyMs = int32(time.Since(start).Milliseconds())
		result.Metadata["receivedAt"] = time.Now().UTC().Format(time.RFC3339Nano)
		result.Metadata["expiresAt"] = start.Add(max(5*time.Minute, 3*time.Duration(check.IntervalSeconds)*time.Second)).Format(time.RFC3339Nano)
		if result.Success && result.Metadata["status"] == "" {
			result.Metadata["status"], result.Metadata["reasonCode"] = "Healthy", "Success"
			if warn := settingInt(check.Metadata, "latencyWarningMs", 0); warn > 0 && result.LatencyMs >= int32(warn) {
				fail(result, "latency_warning", "LatencyWarning", "Response exceeded the latency warning threshold.", "Degraded")
			}
		}
	}()
	// Bound DNS work as well as the connection attempts.
	slot, acquired := e.acquire(ctx, "lookup:"+strings.ToLower(target.Address))
	if !acquired {
		fail(result, "busy", "PolicyDenied", "The check is waiting for execution capacity.", "Unknown")
		return result
	}
	if p.ID == "dns" {
		defer slot()
		p.run(ctx, execution{Target: target}, result)
		return result
	}
	if len(e.ports) > 0 && !e.ports[int(target.Port)] {
		slot()
		networkFailure(result, errDenied)
		return result
	}
	ip, err := e.resolve(ctx, target.Address)
	slot()
	if err != nil {
		networkFailure(result, err)
		return result
	}
	slot, acquired = e.acquire(ctx, ip.String())
	if !acquired {
		fail(result, "busy", "PolicyDenied", "The destination execution limit has been reached.", "Unknown")
		return result
	}
	defer slot()
	p.run(ctx, execution{Target: target, ip: ip}, result)
	return result
}

func (x execution) dial(ctx context.Context) (net.Conn, error) {
	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(x.ip.String(), strconv.Itoa(int(x.Port))))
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
		DialContext: func(ctx context.Context, _ string, _ string) (net.Conn, error) { return x.dial(ctx) }}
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
	var ne net.Error
	var de *net.DNSError
	var invalid x509.CertificateInvalidError
	var unknown x509.UnknownAuthorityError
	var wrongName x509.HostnameError
	switch {
	case errors.Is(err, errDenied):
		fail(result, "policy_denied", "PolicyDenied", "The destination is blocked by the health policy.", "Unknown")
	case errors.Is(err, context.Canceled):
		fail(result, "canceled", "Canceled", "The check was canceled.", "Unknown")
	case errors.Is(err, context.DeadlineExceeded) || errors.As(err, &ne) && ne.Timeout():
		fail(result, "timeout", "ConnectionTimeout", "The check did not complete before its deadline.", "Unhealthy")
	case errors.As(err, &de):
		fail(result, "dns_error", "DnsResolutionFailed", "The hostname could not be resolved.", "Unhealthy")
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		fail(result, "tls_error", "CertificateExpired", "The TLS certificate is outside its validity period.", "Unhealthy")
	case errors.As(err, &unknown) || errors.As(err, &wrongName) || errors.As(err, &invalid):
		fail(result, "tls_error", "TlsValidationFailed", "The TLS certificate could not be validated.", "Unhealthy")
	case errors.Is(err, syscall.ECONNREFUSED):
		fail(result, "connection_error", "ConnectionRefused", "The connection was refused.", "Unhealthy")
	default:
		fail(result, "connection_error", "ProtocolError", "The network or protocol exchange could not be completed.", "Unhealthy")
	}
}
