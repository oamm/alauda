package server

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/company/service-registry/internal/config"
	"github.com/company/service-registry/internal/servertls"
)

// Probe verifies the configured listener and returns its local origin on success.
func Probe(ctx context.Context, cfg *config.Config) (string, error) {
	options, err := cfg.ServerTLS()
	if err != nil {
		return "", err
	}
	address := cfg.Server.Address
	switch address {
	case "", "0.0.0.0":
		address = "127.0.0.1"
	case "::":
		address = "::1"
	}
	target := net.JoinHostPort(address, strconv.Itoa(cfg.Server.Port))
	scheme := "http"
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	overlay, err := servertls.ProbeSettings(options)
	if err != nil {
		return "", err
	}
	if overlay != nil {
		options.Mode = overlay.Mode
		options.Hosts = overlay.Hosts
	}
	if options.NativeTLS() {
		scheme = "https"
		if overlay != nil && overlay.Mode == servertls.Manual {
			if len(overlay.Hosts) == 0 {
				return "", errors.New("missing probe identity")
			}
			var roots *x509.CertPool
			if options.ActivationCAFile != "" {
				roots = x509.NewCertPool()
				if err := servertls.AddActivationRoots(roots, options.ActivationCAFile); err != nil {
					return "", err
				}
			}
			transport.TLSClientConfig = &tls.Config{ServerName: overlay.Hosts[0], RootCAs: roots, MinVersion: tls.VersionTLS12}
		} else if err := configureProbeTrust(options, transport); err != nil {
			return "", err
		}
	}
	origin := scheme + "://" + target
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/readyz", nil)
	if err != nil {
		return "", errors.New("invalid local readiness address")
	}
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return "", errors.New("local readiness probe could not connect and verify the configured transport")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", errors.New("Core is not ready")
	}
	return origin, nil
}

func configureProbeTrust(options servertls.Options, t *http.Transport) error {
	path := options.CertFile
	if options.Mode == servertls.Auto {
		// This is a local deployment file. It is never fetched from the listener.
		path = filepath.Join(options.Directory, "ca.crt")
	}
	public, err := os.ReadFile(path)
	if err != nil {
		return errors.New("local readiness trust file is unavailable")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(public) {
		return errors.New("local readiness trust file is invalid")
	}
	name := ""
	if options.Mode == servertls.Auto {
		if len(options.Hosts) == 0 {
			return errors.New("missing managed probe identity")
		}
		name = options.Hosts[0]
		if !options.ApplicationManaged && options.ActivationCAFile != "" {
			if err := servertls.AddActivationRoots(roots, options.ActivationCAFile); err != nil {
				return err
			}
		}
	} else {
		// Pin the operator-mounted leaf for this local process probe. Normal
		// clients use their own CA configuration and published host identity.
		block, _ := pem.Decode(public)
		if block == nil || block.Type != "CERTIFICATE" {
			return errors.New("manual TLS readiness probe requires a PEM certificate")
		}
		cert, err := x509.ParseCertificate(block.Bytes)
		if err != nil {
			return errors.New("manual TLS readiness certificate is invalid")
		}
		switch {
		case len(cert.IPAddresses) > 0:
			name = cert.IPAddresses[0].String()
		case len(cert.DNSNames) > 0 && cert.DNSNames[0] != "":
			name = cert.DNSNames[0]
			if len(name) > 2 && name[0:2] == "*." {
				name = "alauda-probe." + name[2:]
			}
		default:
			return errors.New("manual TLS readiness probe requires a certificate with a DNS or IP SAN")
		}
	}
	t.TLSClientConfig = &tls.Config{RootCAs: roots, ServerName: name, MinVersion: tls.VersionTLS12}
	return nil
}
