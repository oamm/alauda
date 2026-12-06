//go:build linux

package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

// This uses real TLS in both directions and exercises the private on-disk
// identity through a failed activation and retry without invoking systemd.
func TestCertificateEnrollmentAndRenewalRecovery(t *testing.T) {
	paths(t)
	now := time.Now().UTC()
	signer, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fixture client authority"},
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(72 * time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, &signer.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	ca, err = x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	publicCA := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	record := agentwire.CertificateIdentity{ID: uuid.NewString(), Name: "Fixture agent", Environment: uuid.NewString()}
	invitation := "sr_" + strings.Repeat("i", 43)
	var enrollments, activations, issued atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, agentwire.Prefix)
		if path != "certificates/enroll" && agentwire.ManagedLeaf(r.TLS.PeerCertificates, ca, record.ID, time.Now()) != nil {
			w.WriteHeader(401)
			return
		}
		out := record
		var request agentwire.CertificateRequest
		switch path {
		case "certificates/enroll":
			if r.Header.Get("Authorization") != "Bearer "+invitation {
				w.WriteHeader(401)
				return
			}
			enrollments.Add(1)
			var in agentwire.CertificateEnrollment
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil || in.Host == "" {
				t.Error("invalid enrollment request")
				w.WriteHeader(400)
				return
			}
			request.CSR = in.CSR
		case "certificates/renew":
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error("invalid renewal request")
				w.WriteHeader(400)
				return
			}
			out.ActivationUntil = now.Add(5 * time.Minute).Unix()
		case "certificates/activate":
			if activations.Add(1) == 1 {
				w.WriteHeader(503)
				return
			}
			w.WriteHeader(204)
			return
		case "certificates/identity":
			_ = json.NewEncoder(w).Encode(out)
			return
		default:
			t.Error("unexpected test endpoint")
			w.WriteHeader(404)
			return
		}
		block, _ := pem.Decode([]byte(request.CSR))
		if block == nil {
			t.Error("request omitted CSR")
			w.WriteHeader(400)
			return
		}
		csr, err := x509.ParseCertificateRequest(block.Bytes)
		if err != nil || csr.CheckSignature() != nil {
			t.Error("invalid CSR proof")
			w.WriteHeader(400)
			return
		}
		leaf := &x509.Certificate{
			SerialNumber: big.NewInt(int64(issued.Add(1)) + 1), Subject: pkix.Name{CommonName: out.ID}, URIs: []*url.URL{agentwire.AgentURI(out.ID)},
			NotBefore: now.Add(-time.Minute), NotAfter: now.Add(24 * time.Hour), BasicConstraintsValid: true,
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		}
		cert, err := x509.CreateCertificate(rand.Reader, leaf, ca, csr.PublicKey, signer)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		out.Certificate = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert}))
		out.Authority = publicCA
		out.RenewalAt = now.Add(time.Hour).Unix()
		w.WriteHeader(201)
		_ = json.NewEncoder(w).Encode(out)
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.RequestClientCert}
	server.StartTLS()
	t.Cleanup(server.Close)
	certFile := filepath.Join(t.TempDir(), "core-ca.pem")
	if err = os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}

	input(t, invitation)
	err = enrollCertificate(t.Context(), []string{"--core", server.URL, "--token-stdin", "--server-ca", certFile + ".missing"}, false)
	if err == nil || enrollments.Load() != 0 {
		t.Fatal("enrollment used unavailable server trust")
	}
	err = enrollCertificate(t.Context(), []string{"--core", server.URL, "--token-stdin", "--server-ca", certFile}, false)
	if err != nil {
		t.Fatal(err)
	}
	if enrollments.Load() != 1 {
		t.Fatal("expected one enrollment")
	}
	if err = enrollCertificate(t.Context(), []string{"--core", server.URL}, false); err == nil {
		t.Fatal("existing active identity replaced")
	}

	var initial localIdentity
	if err = readFile(identity, false, &initial); err != nil || initial.ID != record.ID || initial.Credential != "" {
		t.Fatal("managed identity was not persisted", err)
	}
	channel, err := initial.channel()
	if err != nil {
		t.Fatal(err)
	}
	defer channel.client.CloseIdleConnections()
	if _, err = renewIdentity(t.Context(), channel, initial); err == nil {
		t.Fatal("failed activation replaced the identity")
	}
	var stored localIdentity
	if err = readFile(identity, false, &stored); err != nil || stored != initial {
		t.Fatal("failed activation changed the installed identity", err)
	}
	if err = readFile(identity+".pending", false, &stored); err != nil || stored.Certificate == initial.Certificate {
		t.Fatal("validated candidate was not retained", err)
	}
	replacement, err := renewIdentity(t.Context(), channel, initial)
	if err != nil || replacement.ID != initial.ID || replacement.PrivateKey == initial.PrivateKey || replacement.Certificate == initial.Certificate {
		t.Fatal("activation retry did not promote a fresh identity", err)
	}
	stored = localIdentity{}
	if err = readFile(identity, false, &stored); err != nil || stored != replacement {
		t.Fatal("active identity not replaced atomically", err)
	}
	if _, err = os.Lstat(identity + ".pending"); !os.IsNotExist(err) {
		t.Fatal("staged credentials retained after activation")
	}

	// Exercise the separate certificate-file bootstrap without transmitting
	// an enrollment bearer or accepting permissive local key permissions.
	paths(t)
	folder := t.TempDir()
	publicPath, privatePath := filepath.Join(folder, "client.pem"), filepath.Join(folder, "key.pem")
	if err = os.WriteFile(publicPath, []byte(replacement.Certificate), 0644); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(privatePath, []byte(replacement.PrivateKey), 0644); err != nil {
		t.Fatal(err)
	}
	args := []string{"--core", server.URL, "--server-ca", certFile, "--certificate", publicPath, "--key", privatePath}
	if err = enrollCertificate(t.Context(), args, true); err == nil {
		t.Fatal("insecure private key permissions accepted")
	}
	if err = os.Chmod(privatePath, 0600); err != nil {
		t.Fatal(err)
	}
	if err = enrollCertificate(t.Context(), args, true); err != nil {
		t.Fatal(err)
	}
	stored = localIdentity{}
	if err = readFile(identity, false, &stored); err != nil || stored.ID != record.ID || stored.Mode != agentwire.External || stored.RenewalAt != 0 || enrollments.Load() != 1 {
		t.Fatal("external association did not preserve its identity mode", err)
	}
}
