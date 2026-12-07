package servertls

import (
	"crypto/x509"
	"net"
	"time"

	"github.com/company/service-registry/internal/agentwire"
)

type Certificate struct {
	agentwire.CertificateMetadata
	DNSNames    []string `json:"dnsNames,omitempty"`
	IPAddresses []string `json:"ipAddresses,omitempty"`
}

type Status struct {
	Mode               string            `json:"mode"`
	HTTPS              bool              `json:"https"`
	ConnectionProtocol string            `json:"connectionProtocol,omitempty"`
	TLSVersion         string            `json:"tlsVersion,omitempty"`
	AutoRenew          bool              `json:"autoRenew"`
	Status             string            `json:"status"`
	Hosts              []string          `json:"configuredHosts,omitempty"`
	Certificate        *Certificate      `json:"certificate,omitempty"`
	Authority          *Certificate      `json:"authority,omitempty"`
	NextRenewalAt      int64             `json:"nextRenewalAt,omitempty"`
	LastIssuedAt       int64             `json:"lastIssuedAt,omitempty"`
	RenewalError       string            `json:"renewalError,omitempty"`
	CanRenew           bool              `json:"canRenew"`
	Origins            map[string]string `json:"origins,omitempty"`
}

func certificateMetadata(cert *x509.Certificate) *Certificate {
	value := &Certificate{CertificateMetadata: agentwire.Metadata(cert), DNSNames: cert.DNSNames}
	for _, ip := range cert.IPAddresses {
		value.IPAddresses = append(value.IPAddresses, net.IP(ip).String())
	}
	return value
}

func (m *Manager) Status(now time.Time) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	state := Status{Mode: m.options.Mode, HTTPS: m.options.Mode != Disabled, AutoRenew: m.options.AutoRenew,
		Hosts: m.options.Hosts, Status: "Disabled", RenewalError: m.lastError}
	if cert := m.current.Load(); cert != nil {
		leaf := cert.Leaf
		state.Certificate = certificateMetadata(leaf)
		switch {
		case !now.Before(leaf.NotAfter):
			state.Status = "Expired"
		case now.Before(leaf.NotBefore):
			state.Status = "Invalid"
		case !now.Before(leaf.NotAfter.Add(-RenewalWindow)):
			state.Status = "Expiring soon"
		default:
			state.Status = "Valid"
		}
		if m.ca != nil {
			state.Authority = certificateMetadata(m.ca.certificate)
			state.LastIssuedAt = leaf.NotBefore.Add(clockSkew).Unix()
			if state.AutoRenew {
				state.NextRenewalAt = leaf.NotAfter.Add(-RenewalWindow).Unix()
			}
		}
	}
	return state
}
