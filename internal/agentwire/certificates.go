package agentwire

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	Managed  = "Managed"
	External = "External"
	Legacy   = "Legacy"
)

type CertificateEnrollment struct {
	Enrollment
	CSR string `json:"csr"`
}

type CertificateRequest struct {
	CSR string `json:"csr"`
}

type CertificateIdentity struct {
	ID              string `json:"agentId"`
	Name            string `json:"name"`
	Environment     string `json:"environmentId"`
	Certificate     string `json:"certificate,omitempty"`
	Authority       string `json:"authority,omitempty"`
	RenewalAt       int64  `json:"renewalAt,omitempty"`
	ActivationUntil int64  `json:"activationUntil,omitempty"`
}

type CertificateMetadata struct {
	CommonName  string `json:"commonName"`
	Issuer      string `json:"issuer"`
	Fingerprint string `json:"fingerprint"`
	Serial      string `json:"serial"`
	Algorithm   string `json:"algorithm"`
	IssuedAt    int64  `json:"issuedAt"`
	ExpiresAt   int64  `json:"expiresAt"`
}

func Metadata(c *x509.Certificate) CertificateMetadata {
	return CertificateMetadata{c.Subject.CommonName, c.Issuer.CommonName, Fingerprint(c), c.SerialNumber.Text(16), c.PublicKeyAlgorithm.String(), c.NotBefore.Unix(), c.NotAfter.Unix()}
}

func Fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}

func KeyFingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(sum[:])
}

func AgentURI(id string) *url.URL { return &url.URL{Scheme: "urn", Opaque: "alauda:agent:" + id} }

var ErrCertificate = errors.New("Invalid agent certificate material")

func Certificates(data string, limit int) ([]*x509.Certificate, error) {
	var certificates []*x509.Certificate
	data = strings.TrimSpace(data)
	for data != "" && len(certificates) < limit {
		if !strings.HasPrefix(data, "-----BEGIN CERTIFICATE-----") {
			return nil, ErrCertificate
		}
		p, rest := pem.Decode([]byte(data))
		if p == nil || p.Type != "CERTIFICATE" || len(p.Headers) != 0 {
			return nil, ErrCertificate
		}
		c, e := x509.ParseCertificate(p.Bytes)
		if e != nil {
			return nil, ErrCertificate
		}
		certificates = append(certificates, c)
		data = strings.TrimSpace(string(rest))
	}
	if len(certificates) == 0 || data != "" {
		return nil, ErrCertificate
	}
	return certificates, nil
}

func ValidateClient(chain []*x509.Certificate, roots *x509.CertPool, now time.Time) error {
	if len(chain) == 0 || len(chain) > 8 || roots == nil {
		return ErrCertificate
	}
	c := chain[0]
	if c.IsCA || c.KeyUsage&x509.KeyUsageDigitalSignature == 0 ||
		!slices.Equal(c.ExtKeyUsage, []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}) ||
		len(c.UnknownExtKeyUsage) != 0 {
		return ErrCertificate
	}
	switch k := c.PublicKey.(type) {
	case *ecdsa.PublicKey:
		if k.Curve != elliptic.P256() && k.Curve != elliptic.P384() && k.Curve != elliptic.P521() {
			return ErrCertificate
		}
	case *rsa.PublicKey:
		if k.N.BitLen() < 2048 || k.N.BitLen() > 4096 {
			return ErrCertificate
		}
	case ed25519.PublicKey:
	default:
		return ErrCertificate
	}
	intermediates := x509.NewCertPool()
	for _, issuer := range chain[1:] {
		intermediates.AddCert(issuer)
	}
	if _, e := c.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); e != nil {
		return ErrCertificate
	}
	return nil
}

func ManagedLeaf(chain []*x509.Certificate, authority *x509.Certificate, id string, now time.Time) error {
	roots := x509.NewCertPool()
	roots.AddCert(authority)
	if ValidateClient(chain, roots, now) != nil {
		return ErrCertificate
	}
	leaf := chain[0]
	if len(leaf.URIs) != 1 || leaf.URIs[0].String() != AgentURI(id).String() ||
		leaf.Subject.CommonName != id || leaf.NotAfter.After(authority.NotAfter) ||
		leaf.CheckSignatureFrom(authority) != nil {
		return ErrCertificate
	}
	return nil
}
