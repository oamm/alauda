package health

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
	"github.com/company/service-registry/internal/address"
	"github.com/company/service-registry/internal/secrets"
)

type CredentialRuntime struct {
	cleartextGrants    []CleartextCredentialGrant
	minimumTLSMode     string
	Store              secrets.Store
	Profiles           map[string]secrets.Profile
	Adapters           map[string]secrets.Adapter
	ApplicationAdapter secrets.Adapter
	GroupAdapter       secrets.Adapter
	DirectCustody      *secrets.Custody
	DirectEnvelope     func(context.Context, string) (string, error)
}

func (e *Executor) SetCredentialRuntime(r *CredentialRuntime) {
	if r != nil {
		r.cleartextGrants = e.cleartextGrants
		r.minimumTLSMode = e.minimumTLSMode
	}
	e.credentials = r
}
func (e *Executor) SupportsCredentials() bool {
	return e.credentials != nil && (len(e.credentials.Adapters) > 0 || e.credentials.ApplicationAdapter != nil || e.credentials.GroupAdapter != nil)
}

func (e *Executor) SupportsDirectCredentials() bool { return e.credentials.CanManageDirect() }

func (r *CredentialRuntime) Profile(p secrets.Provider) secrets.Profile {
	if (r.ApplicationAdapter != nil || r.GroupAdapter != nil) && p.Profile == secrets.RuntimeProfileID {
		return p.ApplicationProfile()
	}
	return r.Profiles[p.Profile]
}

func (r *CredentialRuntime) Adapter(p secrets.Provider) secrets.Adapter {
	if p.Profile == secrets.RuntimeProfileID {
		return r.ApplicationAdapter
	}
	return r.Adapters[p.Profile]
}

func secretProviderScope(p secrets.Provider, origin *url.URL) ConnectionScope {
	port := 443
	if origin.Port() != "" {
		port, _ = strconv.Atoi(origin.Port())
	}
	host, _ := normalizeHost(origin.Hostname())
	return ConnectionScope{DiagnosticTarget: DiagnosticTarget{Host: host, Port: int32(port), Protocol: "secret-provider-https"}, EnvironmentID: p.NetworkEnvironment(), Source: "Core", deploymentProvider: p.Profile != secrets.RuntimeProfileID}
}

// CheckProviderPolicy validates the known destination without resolving DNS or dialing.
func (e *Executor) CheckProviderPolicy(ctx context.Context, p secrets.Provider) error {
	d, err := e.ExplainProviderPolicy(ctx, p)
	if err != nil || d.Decision == "Denied" {
		return secrets.Code("SecretBindingDenied")
	}
	return nil
}

func (e *Executor) ExplainProviderPolicy(ctx context.Context, p secrets.Provider) (NetworkDecision, error) {
	u, err := url.Parse(p.Endpoint)
	if err != nil || e.provider == nil || u.Scheme != "https" || u.Hostname() == "" {
		return NetworkDecision{}, secrets.Code("SecretBindingDenied")
	}
	return e.ExplainPolicy(ctx, secretProviderScope(p, u))
}

func applicationProviderAllowed(scope ConnectionScope, snapshot PolicySnapshot, now time.Time) bool {
	return slices.ContainsFunc(snapshot.Rules, func(rule NetworkRule) bool {
		return providerRuleMatches(scope, rule, now)
	})
}

func providerRuleMatches(scope ConnectionScope, rule NetworkRule, now time.Time) bool {
	return rule.Action == "Allow" && rule.Protocol == scope.Protocol && rule.Source == "Core" &&
		(rule.EnvironmentID == All || rule.EnvironmentID == scope.EnvironmentID) && rule.ServiceID == All && rule.Ports == strconv.Itoa(int(scope.Port)) &&
		rule.DestinationType != "CIDR" && rule.MatchesDestination(scope.Host) && rule.scopeMatches(scope, now)
}

// Provider traffic has its own HTTPS policy scope. Every request obtains a fresh
// snapshot and pins the dial, including token renewals. Never use ambient proxies.
func (e *Executor) ProviderClient(ctx context.Context, p secrets.Provider) *http.Client {
	u, _ := url.Parse(p.Endpoint)
	transport := &http.Transport{DisableKeepAlives: true, DisableCompression: true, MaxResponseHeaderBytes: 16384, TLSClientConfig: &tls.Config{ServerName: u.Hostname(), RootCAs: e.tlsRoots, MinVersion: tls.VersionTLS12}}
	transport.DialContext = func(context.Context, string, string) (net.Conn, error) {
		return nil, secrets.Code("InsecureTransportDenied")
	}
	transport.DialTLSContext = func(_ context.Context, network, addr string) (net.Conn, error) {
		host, portText, err := net.SplitHostPort(addr)
		port, _ := strconv.Atoi(portText)
		if err != nil || host != u.Hostname() || portText != u.Port() && !(u.Port() == "" && port == 443) || e.provider == nil {
			return nil, secrets.Code("SecretBindingDenied")
		}
		scope := secretProviderScope(p, u)
		ip, _ := netip.ParseAddr(host)
		snapshot, err := e.snapshot(ctx)
		now := time.Now()
		decision := e.evaluate(scope, ip, snapshot, now)
		if err != nil || decision.Decision == "Denied" {
			if err == nil {
				markProviderDenial(ctx, decision)
			}
			secrets.MarkConnectionStage(ctx, secrets.TestPolicy, "Blocked")
			return nil, secrets.Code("SecretBindingDenied")
		}
		ips := []netip.Addr{ip}
		if !ip.IsValid() {
			ips, err = e.resolver.LookupNetIP(ctx, "ip", scope.Host+".")
			if err != nil || len(ips) == 0 {
				secrets.MarkConnectionStage(ctx, secrets.TestDNS, "Failed")
				return nil, secrets.Code("SecretProviderUnavailable")
			}
			secrets.MarkConnectionStage(ctx, secrets.TestDNS, "Passed")
		}
		authorize := func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			snap, err := e.snapshot(ctx)
			now := time.Now()
			if err != nil {
				secrets.MarkConnectionStage(ctx, secrets.TestPolicy, "Blocked")
				return secrets.Code("SecretBindingDenied")
			}
			decision := e.evaluateAddresses(scope, ips, snap, now)
			if decision.Decision != "Allowed" {
				markProviderDenial(ctx, decision)
				secrets.MarkConnectionStage(ctx, secrets.TestPolicy, "Blocked")
				return secrets.Code("SecretBindingDenied")
			}
			if err := secrets.Revalidate(ctx); err != nil {
				secrets.MarkConnectionStage(ctx, secrets.TestScope, "Blocked")
				return err
			}
			return nil
		}
		if err := authorize(); err != nil {
			return nil, err
		}
		secrets.MarkConnectionStage(ctx, secrets.TestPolicy, "Passed")
		raw, err := address.DialPinned(ctx, e.dialContext, net.JoinHostPort(ips[0].Unmap().String(), portText))
		if err != nil {
			secrets.MarkConnectionStage(ctx, secrets.TestTCP, "Failed")
			return nil, err
		}
		secrets.MarkConnectionStage(ctx, secrets.TestTCP, "Passed")
		conn := tls.Client(raw, transport.TLSClientConfig)
		if err := conn.HandshakeContext(ctx); err != nil {
			secrets.MarkConnectionStage(ctx, secrets.TestTLS, "Failed")
			raw.Close()
			return nil, err
		}
		secrets.MarkConnectionStage(ctx, secrets.TestTLS, "Passed")
		if err := authorize(); err != nil {
			conn.Close()
			return nil, err
		}
		return conn, nil
	}
	return &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func markProviderDenial(ctx context.Context, d NetworkDecision, resolved ...netip.Addr) {
	ip := d.ResolvedAddress
	if len(resolved) > 0 && resolved[0].IsValid() {
		ip = resolved[0].Unmap().String()
	}
	secrets.MarkProviderPolicy(ctx, secrets.ProviderPolicyDiagnostic{
		Version: d.Version, Protocol: d.Destination.Protocol, Source: d.Source, ResolvedAddress: ip,
		Environment: d.EnvironmentID, Host: d.Destination.Host, Port: d.Destination.Port,
		Reason: d.ReasonCode, Message: d.Message, Setting: d.Setting, Rule: d.MatchedRuleID,
	})
}

const directAuthentication = "Direct"

func usesCredentials(config map[string]string) bool {
	return config["authenticationMode"] == "ExternalSecretProvider" || config["authenticationMode"] == directAuthentication
}

func UsesCredentials(check *v1.HealthCheck) bool {
	return usesCredentials(check.GetMetadata())
}

func CredentialFingerprint(t Target) string {
	metadata := map[string]string{}
	for k, v := range t.Check.GetMetadata() {
		if k != "_registryRevision" {
			metadata[k] = v
		}
	}

	return secrets.Digest([]any{t.Check.GetId(), t.Check.GetInstanceId(), t.Check.GetEndpointId(), t.Check.GetType().String(), metadata, t.Address, t.Port, t.Path, t.ServiceID, t.EnvironmentID, t.Check.GetIntervalSeconds(), t.Check.GetTimeoutSeconds()})
}

// Verify the full scope derived from the registered target and fixed operation.
func (r *CredentialRuntime) CredentialDestination(t Target, ref secrets.Reference) (secrets.Destination, error) {
	d := ref.Destination
	p, ok := providerFor(t.Check.GetType())
	if !ok || (p.ID != "redis" && p.ID != "postgres" && p.ID != "http" && p.ID != "https") || validateOperation(p, t.Check.Metadata) != nil || t.Check.Metadata["authenticationMode"] != "ExternalSecretProvider" {
		return d, secrets.Code("SecretBindingDenied")
	}
	source := t.Source
	if source == "" {
		source = "Core"
	}
	port := settingInt(t.Check.Metadata, "portOverride", int(t.Port))
	if source != "Core" || source != d.Source || t.ServiceID != d.Service || t.EnvironmentID != d.Environment || strings.ToLower(t.Address) != d.Host || port != d.Port || !d.Valid() {
		return d, secrets.Code("SecretBindingDenied")
	}
	if operation := t.Check.Metadata["credentialOperation"]; operation != "" && operation != d.Operation {
		return d, secrets.Code("SecretBindingDenied")
	}
	mode := effectiveTLSMode(p, t.Check.Metadata)
	if mode != TLSVerifyFull && (mode != TLSDisabled || t.Check.Metadata[TLSModeKey] != TLSDisabled || TLSModeRank(r.minimumTLSMode) > TLSModeRank(TLSDisabled) ||
		!slices.ContainsFunc(r.cleartextGrants, func(g CleartextCredentialGrant) bool {
			return g.matches(t, p.ID, int32(port)) && g.ReferenceID == ref.ID && g.ReferenceRevision == ref.Revision
		})) {
		return d, secrets.Code("InsecureTransportDenied")
	}
	switch p.ID {
	case "redis":
		if d.Protocol != "redis" {
			return d, secrets.Code("InsecureTransportDenied")
		}
	case "postgres":
		if d.Protocol != "postgres" || t.Check.Metadata["database"] != "" && t.Check.Metadata["database"] != d.Database {
			return d, secrets.Code("SecretBindingDenied")
		}
	case "http", "https":
		if effectiveTLSMode(p, t.Check.Metadata) == TLSDisabled || d.Protocol != "https" {
			return d, secrets.Code("InsecureTransportDenied")
		}
		endpointPath := t.Path
		if endpointPath == "" {
			endpointPath = "/"
		}
		if setting(t.Check.Metadata, "path", endpointPath) != d.Path ||
			!ref.Reusable && (setting(t.Check.Metadata, "httpMethod", "GET") != "GET" ||
				t.Check.Metadata["expectedBody"] != "" || t.Check.Metadata["jsonField"] != "") {
			return d, secrets.Code("SecretBindingDenied")
		}
	default:
		return d, secrets.Code("SecretBindingDenied")
	}
	return d, nil
}

// Consumption is derived from registered target metadata, never a caller URL.
func (r *CredentialRuntime) ConsumptionDestination(t Target) (secrets.Destination, error) {
	d, err := r.CredentialChoiceDestination(t)
	if err != nil {
		return d, err
	}
	return r.CredentialDestination(t, secrets.Reference{Destination: d, Reusable: true})
}

// CredentialChoiceDestination supplies listing context, never execution authority.
// Transport policy is enforced again by ConsumptionDestination at binding and run.
func (r *CredentialRuntime) CredentialChoiceDestination(t Target) (secrets.Destination, error) {
	p, ok := providerFor(t.Check.GetType())
	if !ok || (p.ID != "redis" && p.ID != "postgres" && p.ID != "http" && p.ID != "https") || (t.Source != "" && t.Source != "Core") {
		return secrets.Destination{}, secrets.Code("SecretBindingDenied")
	}
	op := t.Check.Metadata["credentialOperation"]
	protocol := p.ID
	if op == "" {
		switch protocol {
		case "redis":
			op = "RedisPing"
		case "postgres":
			op = "PostgresSelectOne"
		default:
			op = "HttpsBearer"
		}
	}
	d := secrets.Destination{Service: t.ServiceID, Environment: t.EnvironmentID, Source: "Core", Host: strings.ToLower(t.Address), Port: settingInt(t.Check.Metadata, "portOverride", int(t.Port)), Protocol: protocol, Operation: op}
	if protocol == "http" || protocol == "https" {
		d.Protocol = "https"
		d.Path = t.Path
		if d.Path == "" {
			d.Path = "/"
		}
		d.Path = setting(t.Check.Metadata, "path", d.Path)
	}
	if protocol == "postgres" {
		d.Database = setting(t.Check.Metadata, "database", "postgres")
	}
	return d, nil
}

type authorizedReferences struct {
	binding              secrets.Binding
	credential, username secrets.Entry
}

func (r *CredentialRuntime) entries(ctx context.Context, t Target, b secrets.Binding) (authorizedReferences, error) {
	out := authorizedReferences{binding: b}
	var err error
	if b.CheckID == "" || b.CheckID != t.Check.GetId() || b.Configuration != CredentialFingerprint(t) {
		return out, secrets.Code("SecretBindingRevisionMismatch")
	}
	load := func(id, stamp, role string) (secrets.Entry, error) {
		entry, err := r.Store.SecretEntry(ctx, id)
		if err != nil {
			return entry, secrets.Code("SecretAccessDenied")
		}
		if entry.Reference.Reusable {
			if b.GroupID != entry.Reference.GroupID || b.GroupID == "" || entry.DefinitionStamp() != stamp {
				return entry, secrets.Code("SecretBindingRevisionMismatch")
			}
			dest, err := r.ConsumptionDestination(t)
			if err != nil || dest != b.Destination {
				return entry, secrets.Code("SecretBindingRevisionMismatch")
			}
			return entry.ForConsumption(dest, role, r.Profile(entry.Provider))
		}
		dest, err := r.CredentialDestination(t, entry.Reference)
		if err != nil {
			return entry, err
		}
		if entry.Reference.Role != role || entry.Reference.Approval != stamp {
			return entry, secrets.Code("SecretBindingRevisionMismatch")
		}
		return entry, entry.Authorize(r.Profile(entry.Provider), dest)
	}
	out.credential, err = load(b.CredentialID, b.CredentialStamp, "credential")
	if err != nil {
		return out, err
	}
	d := out.credential.Reference.Destination
	if b.UsernameID != "" {
		out.username, err = load(b.UsernameID, b.UsernameStamp, "username")
		if err != nil {
			return out, err
		}
		if out.username.Reference.Destination != d || out.credential.Reference.Reusable && (!out.username.Reference.Reusable || out.username.Reference.GroupID != out.credential.Reference.GroupID) {
			return out, secrets.Code("SecretBindingDenied")
		}
	}
	if b.UsernameID == "" && (d.Operation == "PostgresSelectOne" || d.Operation == "HttpsBasic") {
		return out, secrets.Code("SecretBindingDenied")
	}
	return out, nil
}
func (r *CredentialRuntime) ValidateMapping(ctx context.Context, t Target, b secrets.Binding) error {
	_, err := r.entries(ctx, t, b)
	return err
}
func (r *CredentialRuntime) audit(ctx context.Context, t Target, b secrets.Binding, exec, ref, provider, action, outcome string) error {
	return r.Store.SecretEvent(ctx, secrets.Event{Actor: secrets.ExecutionAuthority(ctx).Actor, ExecutionID: exec, CheckID: t.Check.Id, Binding: b.Revision, Provider: provider, Reference: ref, Service: t.ServiceID, Environment: t.EnvironmentID, Source: "Core", Action: action, Outcome: outcome})
}
func credentialFail(result *v1.HealthResult, err error) {
	code := secrets.Diagnostic(err)
	if code == "SecretBindingDenied" || code == "SecretAccessDenied" || code == "SecretBindingRevisionMismatch" {
		secrets.Metrics.AccessDenied.Add(1)
	}
	fail(result, "credential_check", string(code), credentialMessage(code), "Unknown")
}
func credentialMessage(c secrets.Code) string {
	switch c {
	case "SecretProviderUnavailable", "SecretProviderTimeout":
		return "The external secret provider could not complete the request."
	case "CredentialRejected":
		return "The service rejected the monitoring credentials."
	case "SecretBindingRevisionMismatch":
		return "The approved configuration has changed. Review the credential binding."
	case "InsecureTransportDenied":
		return "The operation requires verified TLS."
	case "SecretNotFound":
		return "The registered secret was not found at the approved location."
	case "AuthenticationProfileUnavailable", "SecretProviderAuthenticationFailed":
		return "Check the deployment authentication profile and machine identity."
	case "SecretProviderDisabled", "SecretReferenceDisabled":
		return "The provider or reference is disabled."
	case "SecretBindingDenied", "SecretAccessDenied":
		return "The current authorization does not permit this credential operation."
	}
	return "The authenticated operation could not be verified."
}
func (e *Executor) authenticated(ctx context.Context, x execution, original Target, scope ConnectionScope, candidates []netip.Addr, b secrets.Binding, result *v1.HealthResult) {
	r := e.credentials
	stage := func(name, status, code string, at time.Time) {
		ms := time.Since(at).Milliseconds()
		x.diag.Stages = append(x.diag.Stages, DiagnosticStage{Name: name, Status: status, ReasonCode: code, DurationMS: &ms})
		if name == "SecretResolution" {
			result.Metadata["secretResolutionStatus"] = status
		}
		if name == "ServiceAuthentication" {
			result.Metadata["authenticationStatus"] = status
		}
	}
	verify := func() (authorizedReferences, error) {
		live := secrets.RegisteredTarget{Check: b.CheckID, Instance: original.Check.InstanceId, Endpoint: original.Check.EndpointId, Service: original.ServiceID, Environment: original.EnvironmentID, Host: original.Address, Port: original.Port, Path: original.Path, Stamp: b.Configuration, Draft: original.DraftBinding != nil}
		if err := r.Store.ValidateCredentialTarget(ctx, live); err != nil {
			return authorizedReferences{}, err
		}
		if original.DraftBinding == nil {
			current, err := r.Store.SecretBinding(ctx, b.CheckID)
			if err != nil || current != b {
				return authorizedReferences{}, secrets.Code("SecretBindingRevisionMismatch")
			}
		}
		snap, err := e.snapshot(ctx)
		if err != nil {
			return authorizedReferences{}, secrets.Code("SecretBindingDenied")
		}
		decision := e.evaluateAddresses(scope, candidates, snap, time.Now())
		if decision.Decision != "Allowed" {
			x.diag.Policy = &decision.DiagnosticPolicy
			return authorizedReferences{}, secrets.Code("SecretBindingDenied")
		}
		return r.entries(ctx, original, b)
	}
	event := func(entry secrets.Entry, action, outcome string) error {
		return r.audit(ctx, original, b, result.Id, entry.Reference.ID, entry.Provider.ID, action, outcome)
	}
	started := time.Now()
	entries, err := verify()
	if !secrets.ExecutionAuthority(ctx).Execute {
		err = secrets.Code("SecretAccessDenied")
	}
	if err != nil {
		stage("DestinationAuthorization", "Denied", string(secrets.Diagnostic(err)), started)
		credentialFail(result, err)
		_ = r.audit(ctx, original, b, result.Id, b.CredentialID, "", "secret.access", result.Metadata["reasonCode"])
		return
	}
	result.Metadata["secretProviderId"] = entries.credential.Provider.ID
	stage("DestinationAuthorization", "Passed", "", started)
	resolve := func(entry secrets.Entry) ([]byte, error) {
		if _, err := verify(); err != nil {
			return nil, err
		}
		if err := event(entry, "secret.access", "Attempted"); err != nil {
			return nil, secrets.Code("SecretAccessDenied")
		}
		adapter := r.Adapter(entry.Provider)
		if entry.Reference.Reusable && r.GroupAdapter != nil && entry.Provider.Profile == secrets.RuntimeProfileID {
			adapter = r.GroupAdapter
		}
		if adapter == nil {
			return nil, secrets.Code("AuthenticationProfileUnavailable")
		}
		resolveCtx := secrets.WithGuard(ctx, func() error { _, err := verify(); return err })
		v, err := adapter.Resolve(resolveCtx, entry, r.Profile(entry.Provider))
		status := "Passed"
		if err != nil {
			status = string(secrets.Diagnostic(err))
		}
		auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		if r.audit(auditCtx, original, b, result.Id, entry.Reference.ID, entry.Provider.ID, "secret.resolve", status) != nil {
			clear(v)
			if err != nil {
				return nil, err
			}
			return nil, secrets.Code("SecretAccessDenied")
		}
		return v, err
	}
	d := entries.credential.Reference.Destination
	x.runAuthenticated(ctx, d, func() (user, key []byte, err error) {
		key, err = resolve(entries.credential)
		if err == nil && b.UsernameID != "" {
			user, err = resolve(entries.username)
		}
		if err == nil {
			_, err = verify()
		}
		return user, key, err
	}, result)
}

func (x execution) runAuthenticated(ctx context.Context, d secrets.Destination, resolve func() ([]byte, []byte, error), result *v1.HealthResult) {
	stage := func(name, status, code string, at time.Time) {
		if name == "SecretResolution" {
			x.diag.stage(stageCredential, status, code, at)
			result.Metadata["secretResolutionStatus"] = status
		} else {
			x.diag.stage(stageAuthentication, status, code, at)
			result.Metadata["authenticationStatus"] = status
		}
	}
	conn, err := x.dial(ctx)
	if err != nil {
		networkFailure(result, err)
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	var stream net.Conn = conn
	if x.tlsMode != TLSDisabled {
		stream, err = x.secure(ctx, conn)
		if err != nil {
			networkFailure(result, err)
			return
		}
	} else {
		x.diag.stage(stageTLS, "NotApplicable", "", time.Time{})
	}
	started := time.Now()
	user, key, err := resolve()
	defer clear(key)
	defer clear(user)
	if err != nil {
		stage("SecretResolution", "Failed", string(secrets.Diagnostic(err)), started)
		credentialFail(result, err)
		return
	}
	stage("SecretResolution", "Passed", "", started)
	started = time.Now()
	authCode := "AuthenticationSucceeded"
	if d.Protocol == "https" {
		authCode = "CredentialedRequestAccepted"
	} else if d.Protocol == "postgres" {
		authCode = "DatabaseSessionAccepted"
	}
	authenticated := func() {
		stage("ServiceAuthentication", "Passed", authCode, started)
		x.diag.detected()
	}
	err = runCredentialOperation(ctx, x, stream, d, user, key, authenticated)
	if err != nil {
		if errors.Is(err, errHTTPAssertion) {
			x.diag.operational("Unhealthy")
			x.diag.stage(stageResult, "Failed", "AssertionFailed", time.Time{})
			fail(result, "unexpected_body", "AssertionFailed", "The expected result was not confirmed within the response size limit.", "Unhealthy")
			return
		}
		if errors.Is(err, secrets.Code("CredentialRejected")) {
			stage("ServiceAuthentication", "Failed", "CredentialRejected", started)
		}
		credentialFail(result, err)
	} else {
		x.diag.stage(stageResult, "Passed", "", time.Time{})
		result.Success = true
		result.Metadata["reasonCode"] = authCode
		result.Metadata["status"] = "Healthy"
		x.diag.operational("Healthy")
	}
}

func (e *Executor) CredentialDestinationForGroup(t Target) (secrets.Destination, error) {
	if e.credentials == nil {
		return secrets.Destination{}, secrets.Code("SecretAccessDenied")
	}
	return e.credentials.ConsumptionDestination(t)
}
