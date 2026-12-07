package servertls

import (
	"context"
	"errors"
	"strings"
)

var (
	ErrDeploymentManaged = errors.New("transport configuration belongs to the deployment")
	ErrTransportRequired = errors.New("include explicit transport settings when preparing application-managed TLS")
	ErrListenerChange    = errors.New("the active listener does not support this protocol transition")
	ErrTransportHosts    = errors.New("select deployment-authorized names and retain the current HTTPS endpoint and required identities")
	ErrCertificatePair   = errors.New("upload a certificate chain and matching private key trusted by the deployment")
)

type TransportSettings struct {
	PublicBaseURL       string   `json:"publicBaseURL,omitempty"`
	TrustedProxies      []string `json:"trustedProxies,omitempty"`
	Mode                string   `json:"mode"`
	Hosts               []string `json:"hosts"`
	AutoRenew           bool     `json:"autoRenew"`
	UseBootstrapRenewal bool     `json:"useBootstrapRenewal,omitempty"`
}

type activationOriginKey struct{}

// ActivationRequest binds the transaction to the validated HTTPS authority.
// The caller must require native TLS and apply normal origin and authorization checks.
func ActivationRequest(ctx context.Context, authority string) context.Context {
	return RequestOrigin(ctx, "https", authority)
}

func RequestOrigin(ctx context.Context, scheme, authority string) context.Context {
	if strings.ContainsAny(authority, "/?#\\@%") {
		return ctx
	}
	ingress, err := NewIngress(Auto, scheme+"://"+authority, nil)
	if err != nil {
		return ctx
	}
	return context.WithValue(ctx, activationOriginKey{}, ingress.PublicBaseURL())
}

func activationOrigin(ctx context.Context) string {
	origin, _ := ctx.Value(activationOriginKey{}).(string)
	return origin
}

func (m *Manager) validateTransport(proposed TransportSettings, origin string) (TransportSettings, error) {
	var report TransportValidation
	settings := m.inspectSettings(&report, proposed, origin)
	return settings, report.failure()
}

func (m *Manager) confirmedTransport() TransportSettings {
	if state := m.activation.ConfirmedTransport; state != nil {
		return *state
	}
	settings := TransportSettings{Mode: m.options.Mode, PublicBaseURL: m.options.Ingress.PublicBaseURL(), TrustedProxies: m.options.Ingress.TrustedProxies(), Hosts: m.options.Hosts, AutoRenew: m.options.AutoRenew, UseBootstrapRenewal: m.options.ApplicationManaged}
	if m.options.ApplicationManaged && m.activation.ConfirmedExternal {
		settings.Mode, settings.AutoRenew = Manual, false
		settings.UseBootstrapRenewal = false
	}
	return settings
}

func nativeMode(mode string) bool { return mode == Auto || mode == Manual }
