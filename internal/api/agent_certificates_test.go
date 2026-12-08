package api

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"github.com/company/service-registry/internal/auth"
	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/storage"
)

const fixtureCustodyKey = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE="

type certificateFixture struct {
	*agentFixture
	config *config.Config
}

func newCertificateFixture(t *testing.T, mode config.AgentCertificatesConfig, key string) certificateFixture {
	t.Helper()
	t.Setenv("ALAUDA_AGENT_CA_KEY", key)
	t.Setenv("ALAUDA_INFISICAL_CUSTODY_KEY", "")
	f := newPublicFixture(t)
	f.mux = http.NewServeMux()
	server := httptest.NewUnstartedServer(f.mux)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS12, ClientAuth: tls.RequestClientCert}
	server.StartTLS()
	t.Cleanup(server.Close)
	cfg := &config.Config{Auth: config.AuthConfig{Enabled: true}}
	cfg.Agents.Enabled = true
	cfg.Agents.CoreURL = server.URL
	cfg.Agents.Certificates = mode
	RegisterRoutesWithConfig(f.mux, f.db, cfg)
	return certificateFixture{&agentFixture{publicFixture: f, server: server}, cfg}
}

func fixtureCSR(t *testing.T, subject pkix.Name) (string, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: subject}, key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})), key
}

func fixtureClient(t *testing.T, server *httptest.Server, certificate string, key *ecdsa.PrivateKey) *http.Client {
	t.Helper()
	template := server.Client().Transport.(*http.Transport)
	tr := template.Clone()
	tr.TLSClientConfig = template.TLSClientConfig.Clone()
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := tls.X509KeyPair([]byte(certificate), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	if err != nil {
		t.Fatal(err)
	}
	tr.TLSClientConfig.Certificates = []tls.Certificate{identity}
	t.Cleanup(tr.CloseIdleConnections)
	return &http.Client{Transport: tr, Timeout: 5 * time.Second}
}

func certificateCall(client *http.Client, url, token string, seq int, in any) (int, []byte, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return 0, nil, err
	}
	r, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	r.Header.Set("Alauda-Protocol", agentwire.Protocol)
	r.Header.Set("Alauda-Sequence", strconv.Itoa(seq))
	r.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(r)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return resp.StatusCode, body, err
}

func (f certificateFixture) machine(t *testing.T, status int, c *http.Client, path, token string, seq int, in, out any) string {
	t.Helper()
	got, body, err := certificateCall(c, f.server.URL+agentwire.Prefix+path, token, seq, in)
	if err != nil || got != status {
		t.Fatalf("%s: got %d want %d (%v), body %.200s", path, got, status, err, body)
	}
	if out != nil && json.Unmarshal(body, out) != nil {
		t.Fatalf("%s: invalid response", path)
	}
	return string(body)
}

func (f certificateFixture) inviteManaged(t *testing.T) invitation {
	t.Helper()
	var invite invitation
	f.want(t, 201, "POST", agentsAPI+"/enrollments", f.token, 0, map[string]any{"name": "Managed fixture", "environmentId": f.environmentID, "mode": agentwire.Managed}, &invite)
	return invite
}

func (f certificateFixture) initialize(t *testing.T) {
	t.Helper()
	var response struct{ Initialized bool }
	f.want(t, 201, "POST", agentsAPI+"/certificate-authority/initialize", f.token, 0, map[string]bool{"confirmed": true}, &response)
	if !response.Initialized {
		t.Fatal("missing initialization confirmation")
	}
}

func fixtureEnrollment(csr string) agentwire.CertificateEnrollment {
	return agentwire.CertificateEnrollment{Enrollment: agentwire.Enrollment{Host: "fixture", Architecture: "amd64", Version: agentwire.Version}, CSR: csr}
}

func TestManagedAgentCertificateLifecycle(t *testing.T) {
	f := newCertificateFixture(t, config.AgentCertificatesConfig{Managed: true}, fixtureCustodyKey)
	f.want(t, 401, "POST", agentsAPI+"/certificate-authority/initialize", "", 0, map[string]bool{"confirmed": true}, nil)
	repo := auth.NewRepository(f.db)
	user, err := repo.CreateUser(t.Context(), auth.CreateUserInput{Username: "enrollment-fixture", Password: "fixture-only-password", Role: auth.RoleAdministrator})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := repo.CreateToken(t.Context(), auth.CreateTokenInput{UserID: user.ID, Name: "read", Scopes: []auth.Scope{"agents.read"}})
	if err != nil {
		t.Fatal(err)
	}
	f.want(t, 403, "POST", agentsAPI+"/certificate-authority/initialize", viewer.Secret, 0, map[string]bool{"confirmed": true}, nil)
	f.want(t, 400, "POST", agentsAPI+"/certificate-authority/initialize", f.token, 0, map[string]bool{"confirmed": false}, nil)
	f.initialize(t)
	f.want(t, 409, "POST", agentsAPI+"/certificate-authority/initialize", f.token, 0, map[string]bool{"confirmed": true}, nil)
	i := f.inviteManaged(t)
	csr, key := fixtureCSR(t, pkix.Name{})
	enrollment := fixtureEnrollment(csr)
	untrusted := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}, Timeout: 5 * time.Second}
	if _, _, err := certificateCall(untrusted, f.server.URL+agentwire.Prefix+"certificates/enroll", i.EnrollmentToken, 0, enrollment); err == nil {
		t.Fatal("Core used without server trust")
	}
	forged, _ := fixtureCSR(t, pkix.Name{CommonName: "another agent"})
	f.machine(t, 400, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment(forged), nil)
	extension, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{"unexpected.example.test"}}, key)
	if err != nil {
		t.Fatal(err)
	}
	withSAN := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: extension}))
	f.machine(t, 400, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment(withSAN), nil)

	f.machine(t, 400, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment("bad CSR"), nil)
	p, _ := pem.Decode([]byte(csr))
	p.Bytes[len(p.Bytes)-1] ^= 1
	f.machine(t, 400, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment(string(pem.EncodeToMemory(p))), nil)
	f.machine(t, 401, f.server.Client(), "certificates/enroll", "", 0, enrollment, nil)
	f.machine(t, 401, f.server.Client(), "enroll", i.EnrollmentToken, 0, enrollment.Enrollment, nil)
	var wg sync.WaitGroup
	winners := make(chan agentwire.CertificateIdentity, 2)
	for range 2 {
		wg.Go(func() {
			code, raw, err := certificateCall(f.server.Client(), f.server.URL+agentwire.Prefix+"certificates/enroll", i.EnrollmentToken, 0, enrollment)
			switch {
			case err != nil:
				t.Error(err)
			case code == 201:
				var result agentwire.CertificateIdentity
				if err = json.Unmarshal(raw, &result); err != nil {
					t.Error(err)
					return
				}
				winners <- result
			case code != 409:
				t.Errorf("unexpected enrollment code %d", code)
			}
		})
	}
	wg.Wait()
	close(winners)
	if len(winners) != 1 {
		t.Fatalf("enrollment won %d times", len(winners))
	}
	issued := <-winners
	if issued.ID != i.ID || issued.Environment != f.environmentID || issued.RenewalAt <= time.Now().Unix() {
		t.Fatal("incorrect server-bound identity")
	}
	c := fixtureClient(t, f.server, issued.Certificate, key)
	f.machine(t, 409, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, enrollment, nil)
	f.machine(t, 401, f.server.Client(), "auth/token", "", 0, nil, nil)
	var session agentwire.Session
	f.machine(t, 200, c, "auth/token", "", 0, nil, &session)
	beat := agentwire.Beat{Version: agentwire.Version, Readiness: "Restricted"}
	f.machine(t, 401, f.server.Client(), "heartbeat", session.Token, 1, beat, nil)
	f.machine(t, 204, c, "heartbeat", session.Token, 1, beat, nil)
	f.machine(t, 401, c, "heartbeat", session.Token, 1, beat, nil)
	f.machine(t, 409, c, "certificates/renew", "", 0, agentwire.CertificateRequest{CSR: csr}, nil)
	if _, err := f.db.Exec(t.Context(), "UPDATE monitoring_agents SET renewal_at=? WHERE id=?", time.Now().Add(-time.Minute).Unix(), i.ID); err != nil {
		t.Fatal(err)
	}
	f.machine(t, 400, c, "certificates/renew", "", 0, agentwire.CertificateRequest{CSR: csr}, nil)
	f.want(t, 200, "POST", agentsAPI+"/"+i.ID+"/disable", f.token, 0, nil, nil)
	f.machine(t, 403, c, "certificates/renew", "", 0, nil, nil)
	f.want(t, 200, "POST", agentsAPI+"/"+i.ID+"/enable", f.token, 0, nil, nil)
	f.want(t, 204, "PUT", agentsAPI+"/"+i.ID, f.token, 0, map[string]string{"name": "Updated probe display name"}, nil)
	var renamed storage.AgentView
	f.want(t, 200, "GET", agentsAPI+"/"+i.ID, f.token, 0, nil, &renamed)
	if renamed.Name != "Updated probe display name" {
		t.Fatal("new display name not returned")
	}
	newCSR, newKey := fixtureCSR(t, pkix.Name{})
	var next agentwire.CertificateIdentity
	f.machine(t, 201, c, "certificates/renew", "", 0, agentwire.CertificateRequest{CSR: newCSR}, &next)
	if next.Name != issued.Name {
		t.Fatal("display name change broke renewal identity of an enrolled Agent")
	}
	replacement := fixtureClient(t, f.server, next.Certificate, newKey)
	f.machine(t, 401, replacement, "auth/token", "", 0, nil, nil)
	f.machine(t, 204, c, "auth/status", "", 0, nil, nil)
	f.machine(t, 204, replacement, "certificates/activate", "", 0, nil, nil)
	f.machine(t, 204, replacement, "certificates/activate", "", 0, nil, nil)
	f.machine(t, 401, c, "auth/token", "", 0, nil, nil)
	f.machine(t, 401, replacement, "heartbeat", session.Token, 2, beat, nil)
	f.machine(t, 200, replacement, "auth/token", "", 0, nil, &session)
	f.want(t, 200, "POST", agentsAPI+"/"+i.ID+"/revoke", f.token, 0, nil, nil)
	f.machine(t, 410, replacement, "heartbeat", session.Token, 1, beat, nil)
	f.machine(t, 410, replacement, "certificates/renew", "", 0, nil, nil)
	f.want(t, 404, "POST", agentsAPI+"/"+i.ID+"/enable", f.token, 0, nil, nil)
	var recovered invitation
	f.want(t, 201, "POST", agentsAPI+"/"+i.ID+"/enrollment", f.token, 0, map[string]string{"action": "Replace"}, &recovered)
	if recovered.ID != i.ID || recovered.EnrollmentToken == i.EnrollmentToken {
		t.Fatal("recovery changed identity or reused token")
	}
	f.machine(t, 401, replacement, "auth/token", "", 0, nil, nil)
}

func TestDeletedManagedAgentCannotReconnect(t *testing.T) {
	f := newCertificateFixture(t, config.AgentCertificatesConfig{Managed: true}, fixtureCustodyKey)
	f.initialize(t)
	i := f.inviteManaged(t)
	csr, key := fixtureCSR(t, pkix.Name{})
	var active agentwire.CertificateIdentity
	f.machine(t, 201, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment(csr), &active)
	client := fixtureClient(t, f.server, active.Certificate, key)
	var session agentwire.Session
	f.machine(t, 200, client, "auth/token", "", 0, nil, &session)
	f.want(t, 204, "DELETE", agentsAPI+"/"+i.ID, f.token, 0, agentDeletionInput{Confirmed: true, ExpectedCheck: new(string)}, nil)
	f.machine(t, 410, client, "auth/token", "", 0, nil, nil)
	f.machine(t, 410, client, "heartbeat", session.Token, 1, agentwire.Beat{}, nil)
	f.machine(t, 401, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment(csr), nil)
}

func TestManagedEnrollmentRejectionsAndCARecovery(t *testing.T) {
	f := newCertificateFixture(t, config.AgentCertificatesConfig{Managed: true}, fixtureCustodyKey)
	f.initialize(t)
	pemText, envelope, err := f.db.AgentCA(t.Context())
	if err != nil || !strings.HasPrefix(envelope, "v1.") || strings.Contains(envelope, "PRIVATE KEY") {
		t.Fatal("unexpected CA custody")
	}
	other := newAgentCertificates(f.db, f.config.Agents.Certificates)
	ca, err := other.authority(t.Context())
	if err != nil || ca.publicPEM != pemText {
		t.Fatal("new Core instance lost CA identity")
	}
	if _, err = other.signingKey(ca); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ALAUDA_AGENT_CA_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	wrong := newAgentCertificates(f.db, f.config.Agents.Certificates)
	if _, err = wrong.signingKey(ca); !errors.Is(err, errAuthorityUnavailable) {
		t.Fatal("wrong custody key accepted", err)
	}
	t.Setenv("ALAUDA_AGENT_CA_KEY", fixtureCustodyKey)
	t.Setenv("ALAUDA_INFISICAL_CUSTODY_KEY", fixtureCustodyKey)
	if shared := newAgentCertificates(f.db, f.config.Agents.Certificates); shared.custody != nil {
		t.Fatal("Infisical key reused")
	}

	csr, key := fixtureCSR(t, pkix.Name{})
	if _, _, err = other.issue(t.Context(), "fixture", &key.PublicKey, ca.certificate.NotAfter.Add(time.Second)); !errors.Is(err, errAuthorityUnavailable) {
		t.Fatal("expired issuer used", err)
	}
	i := f.inviteManaged(t)
	if _, err = f.db.Exec(t.Context(), "UPDATE monitoring_agents SET enrollment_expires=? WHERE id=?", time.Now().Add(-time.Second).Unix(), i.ID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(f.machine(t, 409, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment(csr), nil), "EnrollmentTokenExpired") {
		t.Fatal("missing expiry diagnostic")
	}
	i = f.inviteManaged(t)
	f.want(t, 204, "POST", agentsAPI+"/"+i.ID+"/enrollment", f.token, 0, map[string]string{"action": "Revoke"}, nil)
	if !strings.Contains(f.machine(t, 409, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment(csr), nil), "EnrollmentTokenRevoked") {
		t.Fatal("missing revocation diagnostic")
	}
	i = f.inviteManaged(t)
	f.want(t, 200, "POST", agentsAPI+"/"+i.ID+"/disable", f.token, 0, nil, nil)
	if !strings.Contains(f.machine(t, 409, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment(csr), nil), "AgentDisabled") {
		t.Fatal("missing disabled diagnostic")
	}
	i = f.inviteManaged(t)
	if _, err = f.db.Exec(t.Context(), "UPDATE monitoring_agent_ca SET key_envelope='corrupt' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	f.machine(t, 503, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment(csr), nil)
	f.want(t, 409, "POST", agentsAPI+"/certificate-authority/initialize", f.token, 0, map[string]bool{"confirmed": true}, nil)
	if _, err = f.db.Exec(t.Context(), "UPDATE monitoring_agent_ca SET key_envelope=? WHERE id=1", envelope); err != nil {
		t.Fatal(err)
	}
	f.machine(t, 201, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment(csr), nil)
	f.machine(t, 409, f.server.Client(), "certificates/enroll", i.EnrollmentToken, 0, fixtureEnrollment(csr), nil)
	for _, path := range []string{agentsAPI + "/certificate-authority", agentsAPI + "/" + i.ID, agentsAPI + "/" + i.ID + "/audit"} {
		code, body, err := f.call("GET", path, f.token, 0, nil)
		if err != nil || code != 200 || strings.Contains(string(body), envelope) || strings.Contains(string(body), i.EnrollmentToken) || strings.Contains(string(body), "PRIVATE KEY") {
			t.Fatalf("sensitive snapshot or error on %s: %d %v", path, code, err)
		}
	}
}

func externalTestIssuer(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	_, key := fixtureCSR(t, pkix.Name{})
	serial, _ := agentSerial()
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "External fixture CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(30 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, key
}

func externalTestLeaf(t *testing.T, ca *x509.Certificate, signer *ecdsa.PrivateKey, usage x509.ExtKeyUsage, expires time.Time) (string, *ecdsa.PrivateKey) {
	t.Helper()
	_, key := fixtureCSR(t, pkix.Name{})
	serial, _ := agentSerial()
	template := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "External fixture"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: expires,
		ExtKeyUsage: []x509.ExtKeyUsage{usage}, KeyUsage: x509.KeyUsageDigitalSignature}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	return certificatePEM(der), key
}

func TestExternalAgentCertificateIdentityMapping(t *testing.T) {
	ca, signer := externalTestIssuer(t)
	root := filepath.Join(t.TempDir(), "client-roots.pem")
	if err := os.WriteFile(root, []byte(certificatePEM(ca.Raw)), 0600); err != nil {
		t.Fatal(err)
	}
	f := newCertificateFixture(t, config.AgentCertificatesConfig{ExternalCAFile: root}, "")
	good, key := externalTestLeaf(t, ca, signer, x509.ExtKeyUsageClientAuth, time.Now().Add(time.Hour))
	wrongPurpose, _ := externalTestLeaf(t, ca, signer, x509.ExtKeyUsageServerAuth, time.Now().Add(time.Hour))
	expired, _ := externalTestLeaf(t, ca, signer, x509.ExtKeyUsageClientAuth, time.Now().Add(-time.Minute))
	untrusted, untrustedKey := externalTestIssuer(t)
	wrongCA, _ := externalTestLeaf(t, untrusted, untrustedKey, x509.ExtKeyUsageClientAuth, time.Now().Add(time.Hour))
	for _, certificate := range []string{wrongPurpose, expired, wrongCA} {
		f.want(t, 400, "POST", agentsAPI+"/enrollments", f.token, 0, map[string]any{"name": "External fixture", "environmentId": f.environmentID, "mode": agentwire.External, "certificate": certificate}, nil)
	}
	c := fixtureClient(t, f.server, good, key)
	f.machine(t, 401, c, "auth/token", "", 0, nil, nil)
	var mapped struct {
		ID              string
		EnrollmentToken string
	}
	f.want(t, 201, "POST", agentsAPI+"/enrollments", f.token, 0, map[string]any{"name": "External fixture", "environmentId": f.environmentID, "mode": agentwire.External, "certificate": good}, &mapped)
	if mapped.ID == "" || mapped.EnrollmentToken != "" {
		t.Fatal("unexpected external enrollment response")
	}
	var id agentwire.CertificateIdentity
	f.machine(t, 200, c, "certificates/identity", "", 0, nil, &id)
	if id.ID != mapped.ID {
		t.Fatal("certificate mapped to a different agent")
	}
	f.machine(t, 401, c, "certificates/renew", "", 0, nil, nil)
	var session agentwire.Session
	f.machine(t, 200, c, "auth/token", "", 0, nil, &session)
	other, otherKey := externalTestLeaf(t, ca, signer, x509.ExtKeyUsageClientAuth, time.Now().Add(time.Hour))
	f.machine(t, 401, fixtureClient(t, f.server, other, otherKey), "jobs/poll", session.Token, 1, nil, nil)
	f.want(t, 204, "PUT", agentsAPI+"/"+id.ID+"/certificate", f.token, 0, map[string]string{"certificate": other}, nil)
	f.machine(t, 401, c, "auth/token", "", 0, nil, nil)
	f.want(t, 404, "PUT", agentsAPI+"/"+id.ID+"/certificate", f.token, 0, map[string]string{"certificate": good}, nil)
	f.machine(t, 200, fixtureClient(t, f.server, other, otherKey), "auth/token", "", 0, nil, nil)
}

func TestAgentCAUnavailableWithoutCustody(t *testing.T) {
	f := newCertificateFixture(t, config.AgentCertificatesConfig{Managed: true}, "")
	f.want(t, 503, "POST", agentsAPI+"/certificate-authority/initialize", f.token, 0, map[string]bool{"confirmed": true}, nil)
	i := f.invite(t)
	f.machine(t, 201, f.server.Client(), "enroll", i.EnrollmentToken, 0, fixtureEnrollment("").Enrollment, nil)
}

func TestAgentCertificateAuthorityPersistsAcrossDatabaseReopen(t *testing.T) {
	t.Setenv("ALAUDA_AGENT_CA_KEY", fixtureCustodyKey)
	t.Setenv("ALAUDA_INFISICAL_CUSTODY_KEY", "")
	path := fixtureDatabasePath(t)
	cfg := config.AgentCertificatesConfig{Managed: true}
	db, err := storage.NewDatabase(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err = storage.RunMigrations(t.Context(), db); err != nil {
		db.Close()
		t.Fatal(err)
	}
	first := newAgentCertificates(db, cfg)
	if err = first.initialize(t.Context(), storage.AdminActor{Name: "fixture"}, time.Now()); err != nil {
		db.Close()
		t.Fatal(err)
	}
	original, err := first.authority(t.Context())
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := storage.NewDatabase(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	recovered := newAgentCertificates(reopened, cfg)
	ca, err := recovered.authority(t.Context())
	if err != nil || ca.publicPEM != original.publicPEM {
		t.Fatal("CA changed after persistent storage reopened", err)
	}
	if _, err = recovered.signingKey(ca); err != nil {
		t.Fatal("cannot recover original CA custody", err)
	}
}
