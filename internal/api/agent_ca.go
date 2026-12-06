package api

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/storage"
)

const authorityCommonName = "Alauda Agent Client CA"

var errAuthorityUnavailable = errors.New("Managed agent certificate authority unavailable")

type agentCertificates struct {
	db                   *storage.Database
	config               config.AgentCertificatesConfig
	custody              cipher.AEAD
	keyID                string
	externalRoots        *x509.CertPool
	externalFingerprints []string
	lifetime             time.Duration
	renewal              time.Duration
	minutes              int
}

func newAgentCertificates(db *storage.Database, cfg config.AgentCertificatesConfig) *agentCertificates {
	a := &agentCertificates{db: db, config: cfg}
	a.lifetime, a.renewal, a.minutes, _ = cfg.Policy()
	if cfg.Managed {
		a.custody, a.keyID = agentCACustody(os.Getenv("ALAUDA_AGENT_CA_KEY"), os.Getenv("ALAUDA_INFISICAL_CUSTODY_KEY"))
	}
	if cfg.ExternalCAFile != "" {
		a.externalRoots, a.externalFingerprints = externalAgentRoots(cfg.ExternalCAFile)
	}
	return a
}

func externalAgentRoots(path string) (*x509.CertPool, []string) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 65536 {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(data) > 65536 {
		return nil, nil
	}
	certs, err := agentwire.Certificates(string(data), 16)
	if err != nil {
		return nil, nil
	}
	roots := x509.NewCertPool()
	fingerprints := make([]string, 0, len(certs))
	for _, c := range certs {
		if !c.IsCA || c.KeyUsage&x509.KeyUsageCertSign == 0 {
			return nil, nil
		}
		roots.AddCert(c)
		fingerprints = append(fingerprints, agentwire.Fingerprint(c))
	}
	sort.Strings(fingerprints)
	return roots, fingerprints
}

func agentCACustody(encoded, infisical string) (cipher.AEAD, string) {
	key, err := base64.StdEncoding.DecodeString(encoded)
	defer clear(key)
	if err != nil || len(key) != 32 {
		return nil, ""
	}
	other, _ := base64.StdEncoding.DecodeString(infisical)
	defer clear(other)
	digest := sha256.Sum256(key)
	if digest == sha256.Sum256(other) {
		return nil, ""
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, ""
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ""
	}
	return aead, fmt.Sprintf("v1.%x.", digest[:8])
}

func agentSerial() (*big.Int, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err == nil {
		serial.Add(serial, big.NewInt(1))
	}
	return serial, err
}

func certificatePEM(der []byte) string {
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}

func (a *agentCertificates) initialize(ctx context.Context, actor storage.AdminActor, now time.Time) error {
	if !a.config.Managed || a.lifetime == 0 || a.custody == nil {
		return errAuthorityUnavailable
	}
	_, _, err := a.db.AgentCA(ctx)
	if !errors.Is(err, sql.ErrNoRows) {
		if err == nil {
			return storage.ErrAdminConflict
		}
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := agentSerial()
	if err != nil {
		return err
	}
	template := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: authorityCommonName},
		NotBefore: now.UTC().Truncate(time.Second), NotAfter: now.UTC().AddDate(5, 0, 0).Truncate(time.Second),
		BasicConstraintsValid: true, IsCA: true, MaxPathLen: 0, MaxPathLenZero: true,
		KeyUsage: x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	defer clear(raw)
	nonce := make([]byte, a.custody.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	context := agentCAKeyContext(der)
	envelope := a.keyID + base64.RawStdEncoding.EncodeToString(a.custody.Seal(nonce, nonce, raw, context))
	return a.db.CreateAgentCA(ctx, actor, certificatePEM(der), envelope)
}

func agentCAKeyContext(der []byte) []byte {
	hash := sha256.Sum256(der)
	return append([]byte("alauda:agent-client-ca:v1:"), hash[:]...)
}

type agentAuthority struct {
	certificate *x509.Certificate
	publicPEM   string
	envelope    string
}

func (a *agentCertificates) authority(ctx context.Context) (agentAuthority, error) {
	cert, key, err := a.db.AgentCA(ctx)
	if err != nil {
		return agentAuthority{}, err
	}
	parsed, err := agentwire.Certificates(cert, 1)
	if err != nil {
		return agentAuthority{}, errAuthorityUnavailable
	}
	c := parsed[0]
	public, ok := c.PublicKey.(*ecdsa.PublicKey)
	if !ok || public.Curve != elliptic.P256() || c.Subject.CommonName != authorityCommonName ||
		!c.IsCA || !c.BasicConstraintsValid || !c.MaxPathLenZero ||
		c.KeyUsage != x509.KeyUsageCertSign || len(c.ExtKeyUsage) != 1 ||
		c.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || c.CheckSignatureFrom(c) != nil {
		return agentAuthority{}, errAuthorityUnavailable
	}
	return agentAuthority{c, cert, key}, nil
}

func (a *agentCertificates) signingKey(ca agentAuthority) (*ecdsa.PrivateKey, error) {
	if a.custody == nil || !strings.HasPrefix(ca.envelope, a.keyID) {
		return nil, errAuthorityUnavailable
	}
	sealed, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(ca.envelope, a.keyID))
	n := a.custody.NonceSize()
	if err != nil || len(sealed) < n+a.custody.Overhead() {
		return nil, errAuthorityUnavailable
	}
	raw, err := a.custody.Open(nil, sealed[:n], sealed[n:], agentCAKeyContext(ca.certificate.Raw))
	defer clear(raw)
	if err != nil {
		return nil, errAuthorityUnavailable
	}
	value, err := x509.ParsePKCS8PrivateKey(raw)
	key, ok := value.(*ecdsa.PrivateKey)
	if err != nil || !ok || !key.PublicKey.Equal(ca.certificate.PublicKey) {
		return nil, errAuthorityUnavailable
	}
	return key, nil
}

func agentCSR(raw string) (*ecdsa.PublicKey, error) {
	trimmed := strings.TrimSpace(raw)
	p, rest := pem.Decode([]byte(trimmed))
	if !strings.HasPrefix(trimmed, "-----BEGIN CERTIFICATE REQUEST-----") || p == nil ||
		p.Type != "CERTIFICATE REQUEST" || len(p.Headers) != 0 || strings.TrimSpace(string(rest)) != "" {
		return nil, agentwire.ErrCertificate
	}
	csr, err := x509.ParseCertificateRequest(p.Bytes)
	if err != nil || csr.CheckSignature() != nil || len(csr.Subject.Names) != 0 ||
		len(csr.Extensions) != 0 || len(csr.Attributes) != 0 {
		return nil, agentwire.ErrCertificate
	}
	key, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || key.Curve != elliptic.P256() || csr.SignatureAlgorithm != x509.ECDSAWithSHA256 {
		return nil, agentwire.ErrCertificate
	}
	return key, nil
}

func (a *agentCertificates) issue(ctx context.Context, id string, key *ecdsa.PublicKey, now time.Time) (storage.AgentCertificate, string, error) {
	if !a.config.Managed || a.lifetime == 0 {
		return storage.AgentCertificate{}, "", errAuthorityUnavailable
	}
	ca, err := a.authority(ctx)
	if err != nil {
		return storage.AgentCertificate{}, "", errAuthorityUnavailable
	}
	expires := now.Add(a.lifetime).Truncate(time.Second)
	// Stop issuance before the CA can issue a certificate shorter than policy.
	if now.Before(ca.certificate.NotBefore) || expires.After(ca.certificate.NotAfter) {
		return storage.AgentCertificate{}, "", errAuthorityUnavailable
	}
	signer, err := a.signingKey(ca)
	if err != nil {
		return storage.AgentCertificate{}, "", err
	}
	serial, err := agentSerial()
	if err != nil {
		return storage.AgentCertificate{}, "", err
	}
	template := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: id}, URIs: []*url.URL{agentwire.AgentURI(id)},
		NotBefore: now.UTC().Truncate(time.Second), NotAfter: expires,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.certificate, key, signer)
	if err != nil {
		return storage.AgentCertificate{}, "", err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return storage.AgentCertificate{}, "", err
	}
	return storage.AgentCertificate{PEM: certificatePEM(der), Fingerprint: agentwire.Fingerprint(leaf), KeyFingerprint: agentwire.KeyFingerprint(leaf), Expires: expires.Unix(), RenewalAt: expires.Add(-a.renewal).Unix()}, ca.publicPEM, nil
}
