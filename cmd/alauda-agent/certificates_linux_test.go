//go:build linux

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/google/uuid"
)

func TestManagedAgentLocalIdentityValidationAndAtomicStorage(t *testing.T) {
	now := time.Now().UTC()
	id := localIdentity{Identity: agentwire.Identity{Core: "https://core.example.test"}}
	out := agentwire.CertificateIdentity{ID: uuid.NewString(), Name: "Fixture agent", Environment: uuid.NewString(), RenewalAt: now.Add(time.Hour).Unix()}
	signer, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Local fixture issuer"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(72 * time.Hour),
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &signer.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	ca, err = x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	out.Authority = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
	key, csr, err := newAgentKey()
	if err != nil {
		t.Fatal(err)
	}
	p, _ := pem.Decode([]byte(csr))
	request, err := x509.ParseCertificateRequest(p.Bytes)
	if err != nil || request.CheckSignature() != nil {
		t.Fatal("invalid local proof of possession", err)
	}
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: out.ID}, URIs: []*url.URL{agentwire.AgentURI(out.ID)},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(24 * time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, ca, request.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	out.Certificate = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	accepted, err := id.acceptManaged(out, key, false, now)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "identity.json")
	if err = save(path, accepted, true); err != nil {
		t.Fatal(err)
	}
	otherKey, _, err := newAgentKey()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = id.acceptManaged(out, otherKey, false, now); err == nil {
		t.Fatal("accepted a certificate for a different private key")
	}
	out.ID = uuid.NewString()
	if _, err = accepted.acceptManaged(out, key, true, now); err == nil {
		t.Fatal("accepted an identity substitution")
	}
	if err = save(path, localIdentity{}, true); err == nil {
		t.Fatal("existing identity replaced without authorization")
	}
	var restored localIdentity
	if err = readFile(path, false, &restored); err != nil || restored != accepted {
		t.Fatal("failed replacement damaged identity", err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("identity permissions are not private", err)
	}
}
