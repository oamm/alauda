package config

import (
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/company/service-registry/internal/servertls"
)

// TLSMode preserves the listener selected by existing configurations.
func (s ServerConfig) TLSMode() string {
	if s.TLSModeSetting != "" {
		return s.TLSModeSetting
	}
	if s.TLSCert != "" || s.TLSKey != "" {
		return servertls.Manual
	}
	return servertls.Disabled
}

func (s ServerConfig) NativeTLS() bool {
	switch s.TLSMode() {
	case servertls.Auto:
		return true
	case servertls.Manual:
		return s.TLSCert != "" && s.TLSKey != ""
	default:
		return false
	}
}

func (c *Config) ServerTLS() (servertls.Options, error) {
	s := c.Server
	mode := s.TLSMode()
	ingress, err := servertls.NewIngress(mode, s.PublicBaseURL, s.TrustedProxies)
	options := servertls.Options{Mode: mode, Ingress: ingress}
	if err != nil {
		return options, err
	}
	if s.TLSActivationCAFile != "" && mode == servertls.Manual {
		return options, errors.New("server.tlsActivationCAFile requires managed TLS")
	}
	switch options.Mode {
	case servertls.Auto:
		if s.TLSCert != "" || s.TLSKey != "" {
			return options, errors.New("server.tlsMode auto cannot use manual certificate or key files")
		}
		configuredHosts := s.TLSHosts
		if s.DevMode {
			configuredHosts = append([]string{"localhost", "127.0.0.1", "::1"}, s.TLSHosts...)
			if bind := s.Address; bind != "" && !net.ParseIP(bind).IsUnspecified() {
				configuredHosts = append(configuredHosts, bind)
			}
			if origin, err := url.Parse(c.Agents.CoreURL); c.Agents.Enabled && err == nil && origin.Hostname() != "" {
				configuredHosts = append(configuredHosts, origin.Hostname())
			}
		}
		hosts, err := servertls.NormalizeHosts(configuredHosts)
		if err != nil {
			return options, err
		}
		options.Hosts = hosts
		options.ActivationCAFile = s.TLSActivationCAFile
		options.AutoRenew = s.TLSAutoRenew == nil || *s.TLSAutoRenew
		options.Directory = s.TLSDirectory
		if options.Directory == "" {
			path := c.Storage.Path
			if path == "" || path == ":memory:" {
				path = "./data/registry.db"
			}
			options.Directory = filepath.Join(filepath.Dir(path), "tls")
		}
	case servertls.Manual:
		if !s.NativeTLS() {
			return options, errors.New("server.tlsMode manual requires both server.tlsCert and server.tlsKey")
		}
		options.CertFile, options.KeyFile = s.TLSCert, s.TLSKey
	case servertls.Disabled, servertls.External:
		// Inactive certificate settings are retained for a later deployment change.
	default:
		return options, errors.New("server.tlsMode must be disabled, auto, manual, or external")
	}
	return options, nil
}

func (s *ServerConfig) applyTLSEnvironment() error {
	s.TLSOrigins = map[string]string{
		"mode":      "legacy inference",
		"hosts":     "deployment configuration",
		"directory": "application data directory",
		"autoRenew": "default",
	}
	if s.TLSModeSetting != "" {
		s.TLSOrigins["mode"] = "deployment configuration"
	}
	if s.TLSDirectory != "" {
		s.TLSOrigins["directory"] = "deployment configuration"
	}
	if s.TLSAutoRenew != nil {
		s.TLSOrigins["autoRenew"] = "deployment configuration"
	}
	if value := os.Getenv("REGISTRY_TLS_MODE"); value != "" {
		s.TLSModeSetting = value
		s.TLSOrigins["mode"] = "environment variable"
	}
	if s.PublicBaseURL != "" {
		s.TLSOrigins["publicBaseURL"] = "deployment configuration"
	}
	if len(s.TrustedProxies) > 0 {
		s.TLSOrigins["trustedProxies"] = "deployment configuration"
	}
	if value := os.Getenv("REGISTRY_PUBLIC_BASE_URL"); value != "" {
		s.PublicBaseURL = value
		s.TLSOrigins["publicBaseURL"] = "environment variable"
	}
	if value := os.Getenv("REGISTRY_TRUSTED_PROXIES"); value != "" {
		s.TrustedProxies = strings.Split(value, ",")
		s.TLSOrigins["trustedProxies"] = "environment variable"
	}
	if value := os.Getenv("REGISTRY_TLS_HOSTS"); value != "" {
		s.TLSHosts = strings.Split(value, ",")
		s.TLSOrigins["hosts"] = "environment variable"
	}
	if value := os.Getenv("REGISTRY_TLS_DIRECTORY"); value != "" {
		s.TLSDirectory = value
		s.TLSOrigins["directory"] = "environment variable"
	}
	if value := os.Getenv("REGISTRY_TLS_ACTIVATION_CA_FILE"); value != "" {
		s.TLSActivationCAFile = value
	}
	if value := os.Getenv("REGISTRY_TLS_AUTO_RENEW"); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New("REGISTRY_TLS_AUTO_RENEW must be a boolean")
		}
		s.TLSAutoRenew = &enabled
		s.TLSOrigins["autoRenew"] = "environment variable"
	}
	return nil
}
