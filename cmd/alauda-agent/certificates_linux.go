//go:build linux

package main

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"syscall"
	"time"

	"github.com/company/service-registry/internal/agentwire"
	"golang.org/x/sys/unix"
)

type localIdentity struct {
	agentwire.Identity
	Mode            string `json:"mode,omitempty"`
	Certificate     string `json:"certificate,omitempty"`
	PrivateKey      string `json:"privateKey,omitempty"`
	Authority       string `json:"authority,omitempty"`
	ServerCA        string `json:"serverCA,omitempty"`
	RenewalAt       int64  `json:"renewalAt,omitempty"`
	ActivationUntil int64  `json:"activationUntil,omitempty"`
}

func privateInput(path string, secret bool) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("Cannot read provisioned certificate material")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 65536 {
		return nil, errors.New("Invalid provisioned certificate file")
	}
	if secret && (info.Mode().Perm()&077 != 0 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid())) {
		return nil, errors.New("Private key file must be owned by the agent user and inaccessible to other users")
	}
	raw, err := io.ReadAll(io.LimitReader(f, 65537))
	if err != nil || len(raw) > 65536 {
		return nil, errors.New("Invalid provisioned certificate file")
	}
	return raw, nil
}

func (id localIdentity) channel() (*channel, error) {
	c, err := newChannel(id.Core)
	if err != nil {
		return nil, err
	}
	t := c.client.Transport.(*http.Transport).TLSClientConfig
	if id.ServerCA != "" {
		raw, err := privateInput(id.ServerCA, false)
		if err != nil {
			return nil, errors.New(agentwire.CoreTLSValidationFailed)
		}
		certs, err := agentwire.Certificates(string(raw), 16)
		if err != nil {
			return nil, errors.New(agentwire.CoreTLSValidationFailed)
		}
		t.RootCAs = x509.NewCertPool()
		for _, cert := range certs {
			if !cert.IsCA {
				return nil, errors.New(agentwire.CoreTLSValidationFailed)
			}
			t.RootCAs.AddCert(cert)
		}
	}
	if id.Mode == agentwire.Managed || id.Mode == agentwire.External {
		key, err := tls.X509KeyPair([]byte(id.Certificate), []byte(id.PrivateKey))
		if err != nil || id.Credential != "" {
			return nil, errors.New(agentwire.IdentityUnreadable)
		}
		t.Certificates = []tls.Certificate{key}
	} else if id.Mode != "" && id.Mode != agentwire.Legacy {
		return nil, errors.New(agentwire.IdentityUnreadable)
	}
	return c, nil
}

func newAgentKey() (key, csr string, err error) {
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	raw, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return "", "", err
	}
	defer clear(raw)
	req, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, private)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: raw})),
		string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: req})), nil
}

func validRemoteIdentity(out agentwire.CertificateIdentity) bool {
	return agentwire.ID(out.ID) && agentwire.ID(out.Environment) && agentwire.Label.MatchString(out.Name)
}

func (id localIdentity) acceptManaged(out agentwire.CertificateIdentity, key string, renewal bool, now time.Time) (localIdentity, error) {
	invalid := errors.New("Invalid managed enrollment or renewal response")
	if !validRemoteIdentity(out) || renewal && (id.ID != out.ID || id.Name != out.Name || id.Environment != out.Environment || id.Authority != out.Authority) {
		return localIdentity{}, invalid
	}
	leaf, err := agentwire.Certificates(out.Certificate, 1)
	if err != nil {
		return localIdentity{}, invalid
	}
	ca, err := agentwire.Certificates(out.Authority, 1)
	if err != nil || ca[0].CheckSignatureFrom(ca[0]) != nil ||
		agentwire.ManagedLeaf(leaf, ca[0], out.ID, now) != nil ||
		out.RenewalAt <= now.Unix() || out.RenewalAt >= leaf[0].NotAfter.Unix() {
		return localIdentity{}, invalid
	}
	if renewal && (out.ActivationUntil <= now.Unix() || out.ActivationUntil > now.Add(6*time.Minute).Unix()) ||
		!renewal && out.ActivationUntil != 0 {
		return localIdentity{}, invalid
	}
	if _, err = tls.X509KeyPair([]byte(out.Certificate), []byte(key)); err != nil {
		return localIdentity{}, invalid
	}
	id.Identity = agentwire.Identity{ID: out.ID, Name: out.Name, Environment: out.Environment, Core: id.Core}
	id.Mode, id.Certificate, id.Authority, id.PrivateKey = agentwire.Managed, out.Certificate, out.Authority, key
	id.RenewalAt, id.ActivationUntil = out.RenewalAt, out.ActivationUntil
	return id, nil
}

func enrollCertificate(ctx context.Context, args []string, external bool) error {
	if _, err := os.Lstat(identity); !os.IsNotExist(err) {
		return errors.New("Leave the existing identity before enrolling")
	}
	if _, err := os.Lstat(identity + ".pending"); !os.IsNotExist(err) {
		return errors.New("Resolve the pending identity before enrolling")
	}
	flags := flag.NewFlagSet("enroll", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	origin := flags.String("core", "", "trusted Core HTTPS origin")
	anchor := flags.String("server-ca", "", "externally provisioned Core CA PEM")
	stdin := flags.Bool("token-stdin", false, "read token from standard input")
	inline := flags.String("token", "", "one-time enrollment token")
	certPath := flags.String("certificate", "", "external client certificate chain")
	keyPath := flags.String("key", "", "external client private key")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *origin == "" ||
		external && (*certPath == "" || *keyPath == "" || *stdin || optionProvided(flags, "token")) ||
		!external && (*certPath != "" || *keyPath != "" || *stdin && optionProvided(flags, "token")) {
		return errors.New("Use enroll --core HTTPS_ORIGIN [--server-ca PATH] [--token TOKEN | --token-stdin] or enroll-external --core HTTPS_ORIGIN --certificate PATH --key PATH [--server-ca PATH]")
	}
	id := localIdentity{Identity: agentwire.Identity{Core: *origin}, ServerCA: *anchor}
	if external {
		cert, err := privateInput(*certPath, false)
		if err != nil {
			return err
		}
		key, err := privateInput(*keyPath, true)
		if err != nil {
			return err
		}
		defer clear(key)
		if len(cert)+len(key) > 12000 {
			return errors.New("External certificate chain and key exceed the local identity size limit")
		}
		id.Mode, id.Certificate, id.PrivateKey = agentwire.External, string(cert), string(key)
	}
	c, err := id.channel()
	if err != nil {
		return err
	}
	defer c.client.CloseIdleConnections()
	id.Core = c.origin
	var out agentwire.CertificateIdentity
	path, token := "certificates/identity", ""
	var request any
	var private string
	if !external {
		path = "certificates/enroll"
		token, err = enrollmentToken(*inline, optionProvided(flags, "token"), *stdin)
		if err != nil {
			return err
		}
		var csr string
		private, csr, err = newAgentKey()
		if err != nil {
			return errors.New("Could not generate an agent private key")
		}
		host, _ := os.Hostname()
		if !agentwire.Label.MatchString(host) {
			host = "linux-agent"
		}
		request = agentwire.CertificateEnrollment{Enrollment: agentwire.Enrollment{Host: host, Architecture: runtime.GOARCH, Version: agentwire.Version}, CSR: csr}
	}
	code, err := c.send(ctx, path, token, request, &out)
	if err != nil {
		if code == 0 {
			return errors.New("Enrollment unavailable. Verify the Core origin, server certificate trust, and connectivity. If Core consumed the token, revoke the identity and request a replacement")
		}
		return err
	}
	if external {
		if !validRemoteIdentity(out) {
			return errors.New("Invalid external enrollment response")
		}
		id.ID, id.Name, id.Environment = out.ID, out.Name, out.Environment
	} else {
		id, err = id.acceptManaged(out, private, false, time.Now())
		if err != nil {
			return err
		}
	}
	if err = save(identity, id, true); err != nil {
		return errors.New("Could not persist the identity. For managed enrollment revoke the identity in Core and request a replacement token")
	}
	_ = os.Remove(state + "/revoked.json")
	fmt.Println("Identity installed", id.ID)
	return nil
}

func renewIdentity(ctx context.Context, c *channel, id localIdentity) (localIdentity, error) {
	lock, err := lockFile(state + "/identity.lock")
	if err != nil {
		return id, err
	}
	defer lock.Close()
	var active localIdentity
	if readFile(identity, false, &active) != nil || active != id {
		return id, errors.New("Agent identity changed during renewal")
	}
	pendingPath := identity + ".pending"
	var pending localIdentity
	err = readFile(pendingPath, false, &pending)
	if err != nil && !os.IsNotExist(err) {
		return id, errors.New("Unreadable staged agent identity")
	}
	hasPending := err == nil
	if hasPending {
		if pending.Mode != agentwire.Managed || pending.ID != id.ID || pending.Environment != id.Environment ||
			pending.Core != id.Core || pending.ServerCA != id.ServerCA || pending.Authority != id.Authority {
			return id, errors.New("Staged agent identity does not match")
		}
		if pending.Certificate == id.Certificate {
			if err = os.Remove(pendingPath); err != nil {
				return id, err
			}
			hasPending = false
		}
	}
	if !hasPending {
		key, csr, err := newAgentKey()
		if err != nil {
			return id, err
		}
		var out agentwire.CertificateIdentity
		if _, err = c.send(ctx, "certificates/renew", "", agentwire.CertificateRequest{CSR: csr}, &out); err != nil {
			return id, err
		}
		pending, err = id.acceptManaged(out, key, true, time.Now())
		if err != nil {
			return id, err
		}
		if err = save(pendingPath, pending, true); err != nil {
			return id, errors.New("Could not stage the replacement identity")
		}
	}
	candidate, err := pending.channel()
	if err != nil {
		return id, err
	}
	defer candidate.client.CloseIdleConnections()
	code, err := candidate.send(ctx, "certificates/activate", "", nil, nil)
	if err != nil {
		if code == 401 && time.Now().Unix() >= pending.ActivationUntil {
			_ = os.Remove(pendingPath)
		}
		return id, err
	}
	pending.ActivationUntil = 0
	if err = save(identity, pending, false); err != nil {
		return id, errors.New("Replacement activation succeeded. Local identity promotion will be retried")
	}
	_ = os.Remove(pendingPath)
	return pending, nil
}
