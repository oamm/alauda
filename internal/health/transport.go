package health

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"time"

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

func TLSModeRank(mode string) int {
	return slices.Index(tlsModes, mode)
}

func configurableTLS(id string) bool {
	return id == "postgres" || id == "redis" || id == "grpc" || id == "nats" || id == "smtp" || id == "kafka" || id == "rabbitmq"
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
	}
	if configurableTLS(p.ID) {
		return TLSVerifyFull
	}
	return TLSDisabled
}

// The deployment floor applies to application and certificate probes.
// Explicit network reachability (TCP) and DNS measure different capabilities.
func (e *Executor) ValidateTransport(pType v1.HealthCheckType, config map[string]string) error {
	p, ok := providerFor(pType)
	if !ok || p.ID == "dns" || p.VerificationLevel == "Network" || operationFor(p, config) == OperationConnect {
		return nil
	}
	mode := effectiveTLSMode(p, config)
	if TLSModeRank(mode) < TLSModeRank(e.minimumTLSMode) {
		return &ConfigurationError{TLSModeKey, "The deployment setting health.minimumTLSMode prohibits this TLS mode."}
	}
	return nil
}

func (e *Executor) MinimumTLSMode() string {
	return e.minimumTLSMode
}

func (x execution) tlsConfig() *tls.Config {
	cfg := &tls.Config{ServerName: strings.TrimSuffix(x.Address, "."), MinVersion: tls.VersionTLS12, RootCAs: x.tlsRoots}
	switch x.tlsMode {
	case TLSRequired:
		// Explicit encryption without peer authentication.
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
	if err := e.ValidateTransport(t.Check.GetType(), t.Check.GetMetadata()); err != nil {
		return &NetworkDecision{DiagnosticPolicy: DiagnosticPolicy{Phase: "Runtime", Decision: "Denied", ReasonCode: "TransportPolicyDenied", Origin: "Deployment", Setting: "health.minimumTLSMode"}, Message: err.Error()}
	}
	return nil
}

// ExplainHealthPolicy consumes only trusted saved/installed check settings. It
// never obtains runtime evidence or credentials and cannot authorize execution.
func (e *Executor) ExplainHealthPolicy(ctx context.Context, t Target) (NetworkDecision, error) {
	return e.explainHealthDestination(ctx, t, false)
}

func (e *Executor) ValidateHealthDestination(ctx context.Context, t Target) (NetworkDecision, error) {
	return e.explainHealthDestination(ctx, t, true)
}

func (e *Executor) explainHealthDestination(ctx context.Context, t Target, validate bool) (NetworkDecision, error) {
	scope, err := HealthConnectionScope(t)
	if err != nil {
		return NetworkDecision{}, err
	}
	if validate && !SupportsDestinationValidation(scope) {
		return NetworkDecision{}, ErrDestinationValidationUnsupported
	}
	if denied := e.transportDenial(t); denied != nil {
		snapshot, err := e.snapshot(ctx)
		if err != nil {
			return NetworkDecision{}, ErrNetworkPolicyUnavailable
		}
		denied.Version, denied.Phase = snapshot.Version, "Static"
		denied.Destination, denied.EnvironmentID, denied.ServiceID, denied.Source = scope.DiagnosticTarget, scope.EnvironmentID, scope.ServiceID, scope.Source
		denied.Connectivity, denied.StaticMatch, denied.Authorization = "NotTested", "Not reached", "Denied"
		denied.Mode, denied.DNSStatus, denied.AddressStatus = PolicyEvaluationMode, "Not performed", "Not evaluated"
		if _, err := netip.ParseAddr(scope.Host); err == nil {
			denied.DNSStatus = "Not applicable"
		}
		if validate {
			denied.Mode, denied.Phase = DestinationValidationMode, "DestinationValidation"
		}
		now := time.Now().UTC()
		denied.EvaluatedAt, denied.StaticOutcome = &now, staticPolicyOutcome(*denied)
		denied.Trace = []PolicyStage{{Layer: "Transport security requirements", Status: "Denied", Origin: "Deployment", Message: denied.Message}}
		denied.Resolution = networkResolution(*denied)
		return *denied, nil
	}
	var result NetworkDecision
	if validate {
		result, err = e.ValidateDestination(ctx, scope)
	} else {
		result, err = e.ExplainPolicy(ctx, scope)
	}
	if err == nil {
		result.Trace = append([]PolicyStage{{Layer: "Transport security requirements", Status: "Passed", Origin: "Deployment", Message: "Saved transport settings satisfy the deployment floor; runtime TLS identity remains independently validated."}}, result.Trace...)
	}
	return result, err
}
