package health

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/netip"
	"slices"
	"strings"

	v1 "github.com/company/service-registry/gen/go/api/registry/v1"
)

const (
	TLSModeKey    = "tlsMode"
	TLSDisabled   = "disable"
	TLSRequired   = "require"
	TLSVerifyCA   = "verify-ca"
	TLSVerifyFull = "verify-full"
)

var tlsModes = []string{TLSDisabled, TLSRequired, TLSVerifyCA, TLSVerifyFull}

// CleartextCredentialGrant constrains the destination and each reference.
type CleartextCredentialGrant struct {
	EnvironmentID     string `yaml:"environmentId"`
	ServiceID         string `yaml:"serviceId"`
	Host              string `yaml:"host"`
	Port              int32  `yaml:"port"`
	Protocol          string `yaml:"protocol"`
	ReferenceID       string `yaml:"referenceId"`
	ReferenceRevision int64  `yaml:"referenceRevision"`
}

func (g CleartextCredentialGrant) Valid() bool {
	ip, err := netip.ParseAddr(g.Host)
	return err == nil && ip.Zone() == "" && ip == ip.Unmap() && ip.String() == g.Host &&
		(ip.IsPrivate() || ip.IsLoopback()) &&
		(g.Protocol == "redis" || g.Protocol == "postgres") && g.Port > 0 && g.Port <= 65535 &&
		g.ReferenceID != "" && g.ReferenceRevision > 0 && g.EnvironmentID != "" && g.ServiceID != ""
}

func (g CleartextCredentialGrant) matches(t Target, protocol string, port int32) bool {
	return g.EnvironmentID == t.EnvironmentID && g.ServiceID == t.ServiceID &&
		g.Host == t.Address && g.Port == port && g.Protocol == protocol
}

func TLSModeRank(mode string) int {
	return slices.Index(tlsModes, mode)
}

func configurableTLS(id string) bool {
	return id == "postgres" || id == "redis" || id == "grpc"
}

func effectiveTLSMode(p provider, config map[string]string) string {
	if mode := config[TLSModeKey]; configurableTLS(p.ID) && mode != "" {
		return mode
	}
	switch p.ID {
	case "https", "tls":
		return TLSVerifyFull
	case "http":
		if config["scheme"] == "https" {
			return TLSVerifyFull
		}
	case "redis", "grpc", "postgres":
		return TLSVerifyFull
	}
	return TLSDisabled
}

// The deployment floor applies to application and certificate probes.
// Explicit network reachability (TCP) and DNS measure different capabilities.
func (e *Executor) ValidateTransport(pType v1.HealthCheckType, config map[string]string) error {
	_, err := e.transportRestriction(pType, config)
	return err
}

func (e *Executor) transportRestriction(pType v1.HealthCheckType, config map[string]string) (string, error) {
	p, ok := providerFor(pType)
	if !ok || p.ID == "dns" || p.VerificationLevel == "Network" || operationFor(p, config) == OperationConnect {
		return "", nil
	}
	mode := effectiveTLSMode(p, config)
	if TLSModeRank(mode) < TLSModeRank(e.minimumTLSMode) {
		return "health.minimumTLSMode", &ConfigurationError{TLSModeKey, "The deployment minimum prohibits this TLS mode."}
	}
	if config["authenticationMode"] == directAuthentication && mode != TLSVerifyFull {
		return "Direct credentials", &ConfigurationError{TLSModeKey, "Direct credentials require full TLS verification."}
	}
	if config["authenticationMode"] == "ExternalSecretProvider" && mode != TLSVerifyFull &&
		(mode != TLSDisabled || config[TLSModeKey] != TLSDisabled || !slices.ContainsFunc(e.cleartextGrants, func(g CleartextCredentialGrant) bool { return g.Protocol == p.ID })) {
		return "health.cleartextCredentialGrants", &ConfigurationError{TLSModeKey, "Secret Provider credentials require full TLS verification or an exact deployment cleartext grant."}
	}
	return "", nil
}

func (e *Executor) MinimumTLSMode() string {
	return e.minimumTLSMode
}

func (e *Executor) ValidateCleartextCredentialTarget(t Target) error {
	if t.Check.GetMetadata()[TLSModeKey] != TLSDisabled {
		return &ConfigurationError{TLSModeKey, "Cleartext authentication requires an explicit TLS mode."}
	}
	p, _ := providerFor(t.Check.GetType())
	port := int32(settingInt(t.Check.GetMetadata(), "portOverride", int(t.Port)))
	if !slices.ContainsFunc(e.cleartextGrants, func(g CleartextCredentialGrant) bool { return g.matches(t, p.ID, port) }) {
		return &ConfigurationError{TLSModeKey, "The deployment does not authorize sending credentials over cleartext to this target."}
	}
	return nil
}

func (e *Executor) CleartextAuthenticationProtocols() []string {
	protocols := []string{}
	if e.minimumTLSMode != TLSDisabled || e.invalidPolicy {
		return protocols
	}
	for _, protocol := range []string{"redis", "postgres"} {
		if slices.ContainsFunc(e.cleartextGrants, func(g CleartextCredentialGrant) bool { return g.Protocol == protocol }) {
			protocols = append(protocols, protocol)
		}
	}
	return protocols
}

func (x execution) tlsConfig() *tls.Config {
	cfg := &tls.Config{ServerName: strings.TrimSuffix(x.Address, "."), MinVersion: tls.VersionTLS12, RootCAs: x.tlsRoots}
	switch x.tlsMode {
	case TLSRequired:
		// Explicit encryption without peer authentication. Credential-bearing
		// checks never use this mode.
		cfg.InsecureSkipVerify = true
	case TLSVerifyCA:
		cfg.InsecureSkipVerify = true
		cfg.VerifyConnection = func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("TLS peer certificate missing")
			}
			intermediates := x509.NewCertPool()
			for _, cert := range state.PeerCertificates[1:] {
				intermediates.AddCert(cert)
			}
			_, err := state.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: x.tlsRoots, Intermediates: intermediates})
			return err
		}
	}
	return cfg
}

// transportDenial is shared by saved-check diagnostics and execution. Network
// permission never replaces the independent deployment transport floor.
func (e *Executor) transportDenial(t Target) *NetworkDecision {
	p, _ := providerFor(t.Check.GetType())
	config := effectiveConfiguration(p, t.Check.GetMetadata())
	denied := func(setting string, err error) *NetworkDecision {
		return &NetworkDecision{DiagnosticPolicy: DiagnosticPolicy{Phase: "Runtime", Decision: "Denied", ReasonCode: "TransportPolicyDenied", Origin: "Deployment", Setting: setting}, Message: err.Error()}
	}
	if setting, err := e.transportRestriction(t.Check.GetType(), config); err != nil {
		return denied(setting, err)
	}
	if effectiveTLSMode(p, config) == TLSDisabled && config["authenticationMode"] == "ExternalSecretProvider" {
		if err := e.ValidateCleartextCredentialTarget(t); err != nil {
			return denied("health.cleartextCredentialGrants", err)
		}
	}
	return nil
}

// ExplainHealthPolicy consumes only trusted saved/installed check settings. It
// never obtains runtime evidence or credentials and cannot authorize execution.
func (e *Executor) ExplainHealthPolicy(ctx context.Context, t Target) (NetworkDecision, error) {
	scope, err := HealthConnectionScope(t)
	if err != nil {
		return NetworkDecision{}, err
	}
	if denied := e.transportDenial(t); denied != nil {
		snapshot, err := e.snapshot(ctx)
		if err != nil {
			return NetworkDecision{}, ErrNetworkPolicyUnavailable
		}
		denied.Version, denied.Phase = snapshot.Version, "Static"
		denied.Destination, denied.EnvironmentID, denied.ServiceID, denied.Source = scope.DiagnosticTarget, scope.EnvironmentID, scope.ServiceID, scope.Source
		denied.Connectivity, denied.StaticMatch, denied.Authorization = "NotTested", "Not reached", "Denied"
		denied.Trace = []PolicyStage{{Layer: "Transport security requirements", Status: "Denied", Origin: "Deployment", Message: denied.Message}}
		denied.Resolution = networkResolution(*denied)
		return *denied, nil
	}
	result, err := e.ExplainPolicy(ctx, scope)
	if err == nil {
		result.Trace = append([]PolicyStage{{Layer: "Transport security requirements", Status: "Passed", Origin: "Deployment", Message: "Saved transport settings satisfy the deployment floor; runtime TLS identity remains independently validated."}}, result.Trace...)
	}
	return result, err
}
