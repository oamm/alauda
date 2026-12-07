package servertls

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"slices"
	"time"
)

const (
	certificateLifetime = 90 * 24 * time.Hour
	RenewalWindow       = 30 * 24 * time.Hour
	clockSkew           = 5 * time.Minute
)

type authority struct {
	certificate *x509.Certificate
	key         *ecdsa.PrivateKey
	public      []byte
}

func newTemplate(name string, now, expires time.Time) (x509.Certificate, error) {
	// Uniform, positive serials that fit the RFC 5280 20-octet limit.
	serial, err := rand.Int(rand.Reader, new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 128), big.NewInt(1)))
	if err != nil {
		return x509.Certificate{}, err
	}
	serial.Add(serial, big.NewInt(1))
	return x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: name},
		NotBefore:             now.Add(-clockSkew),
		NotAfter:              expires,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature,
	}, nil
}

func createAuthority(now time.Time) (*authority, error) {
	template, err := newTemplate("Alauda server TLS authority", now, now.AddDate(10, 0, 0))
	if err != nil {
		return nil, err
	}
	template.IsCA = true
	template.MaxPathLenZero = true
	template.KeyUsage |= x509.KeyUsageCertSign | x509.KeyUsageCRLSign
	// Limit the managed trust domain to TLS server authentication.
	template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, key.Public(), key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &authority{cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}, nil
}

func parseAuthority(public, secret []byte, now time.Time) (*authority, error) {
	invalid := errors.New("managed TLS CA is invalid, mismatched or expired; restore its original certificate and key")
	certBlock, certRemainder := pem.Decode(public)
	keyBlock, keyRemainder := pem.Decode(secret)
	if certBlock == nil || certBlock.Type != "CERTIFICATE" || keyBlock == nil || keyBlock.Type != "PRIVATE KEY" ||
		len(bytes.TrimSpace(certRemainder)) != 0 || len(bytes.TrimSpace(keyRemainder)) != 0 {
		return nil, invalid
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil || !cert.IsCA || !cert.BasicConstraintsValid || cert.MaxPathLen != 0 || !cert.MaxPathLenZero ||
		cert.KeyUsage&x509.KeyUsageCertSign == 0 || len(cert.ExtKeyUsage) != 1 || cert.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth ||
		!bytes.Equal(cert.RawIssuer, cert.RawSubject) || cert.CheckSignatureFrom(cert) != nil ||
		now.Before(cert.NotBefore) || !now.Before(cert.NotAfter) {
		return nil, invalid
	}
	private, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	key, ok := private.(*ecdsa.PrivateKey)
	if err != nil || !ok || key.Curve != elliptic.P256() || !key.PublicKey.Equal(cert.PublicKey) {
		return nil, invalid
	}
	return &authority{cert, key, public}, nil
}

func encodeKey(key crypto.PrivateKey) ([]byte, error) {
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw}), nil
}

func (ca *authority) issue(hosts []string, now time.Time) ([]byte, *tls.Certificate, error) {
	expires := minTime(now.Add(certificateLifetime), ca.certificate.NotAfter)
	// Avoid issuing a certificate that is immediately due for renewal.
	if !expires.After(now.Add(RenewalWindow)) {
		return nil, nil, errors.New("managed TLS CA needs planned replacement before it can issue a server certificate")
	}
	template, err := newTemplate("Alauda", now, expires)
	if err != nil {
		return nil, nil, err
	}
	if template.NotBefore.Before(ca.certificate.NotBefore) {
		template.NotBefore = ca.certificate.NotBefore
	}
	template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	for _, host := range hosts {
		if ip := net.ParseIP(host); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, host)
		}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, ca.certificate, key.Public(), ca.key)
	if err != nil {
		return nil, nil, err
	}
	keyPEM, err := encodeKey(key)
	if err != nil {
		return nil, nil, err
	}
	defer clear(keyPEM)
	bundle := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), keyPEM...)
	pair, err := ca.parseServer(bundle, now)
	if err != nil {
		clear(bundle)
		return nil, nil, err
	}
	for _, host := range hosts {
		if err := pair.Leaf.VerifyHostname(host); err != nil {
			clear(bundle)
			return nil, nil, errors.New("issued TLS certificate does not cover its configured hosts")
		}
	}
	return bundle, pair, nil
}

func (ca *authority) parseServer(bundle []byte, now time.Time) (*tls.Certificate, error) {
	invalid := errors.New("managed TLS server certificate or key is invalid; restore the server bundle")
	certBlock, rest := pem.Decode(bundle)
	keyBlock, rest := pem.Decode(rest)
	if certBlock == nil || certBlock.Type != "CERTIFICATE" || keyBlock == nil || keyBlock.Type != "PRIVATE KEY" ||
		len(bytes.TrimSpace(rest)) != 0 {
		return nil, invalid
	}
	pair, err := tls.X509KeyPair(bundle, bundle)
	if err != nil || len(pair.Certificate) != 1 {
		return nil, invalid
	}
	leaf := pair.Leaf
	key, ok := pair.PrivateKey.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() || leaf.IsCA || len(leaf.ExtKeyUsage) != 1 ||
		leaf.ExtKeyUsage[0] != x509.ExtKeyUsageServerAuth ||
		leaf.KeyUsage != x509.KeyUsageDigitalSignature || leaf.NotAfter.After(ca.certificate.NotAfter) ||
		leaf.NotBefore.Before(ca.certificate.NotBefore) || now.Before(leaf.NotBefore) {
		return nil, invalid
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca.certificate)
	// Verify the historical chain even when an otherwise valid leaf needs renewal after expiration.
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, CurrentTime: minTime(now, leaf.NotAfter.Add(-time.Second))}); err != nil {
		return nil, invalid
	}
	return &pair, nil
}

func certificateHosts(c *x509.Certificate) []string {
	hosts := slices.Clone(c.DNSNames)
	for _, ip := range c.IPAddresses {
		hosts = append(hosts, ip.String())
	}
	slices.Sort(hosts)
	return hosts
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
