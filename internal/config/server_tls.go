package config

import (
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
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
	options := servertls.Options{Mode: mode, Ingress: ingress, RequireNative: c.Agents.Enabled, Origins: s.TLSOrigins}
	if err != nil {
		return options, err
	}
	switch s.TLSOwnership {
	case "":
		options.ApplicationManaged = true
	case servertls.DeploymentManaged:
	case servertls.ApplicationManaged:
		if mode == servertls.Disabled && s.PublicBaseURL != "" && ingress.HTTPHost() == "" {
			return options, errors.New("HTTP browser administration requires an explicit HTTP public origin")
		}
		options.ApplicationManaged = true
	default:
		return options, errors.New("server.tlsOwnership must be deployment or application")
	}
	if s.TLSActivationCAFile != "" && mode == servertls.Manual && !options.ApplicationManaged {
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
		if options.ApplicationManaged {
			options.RequiredHosts = []string{hosts[0]}
			origins := []string{s.PublicBaseURL}
			if c.Agents.Enabled {
				origins = append(origins, c.Agents.CoreURL)
			}
			for _, origin := range origins {
				if origin == "" {
					continue
				}
				parsed, err := url.Parse(origin)
				if err != nil || parsed.Scheme != "https" {
					if s.TLSOwnership == "" {
						options.ApplicationManaged, options.RequiredHosts = false, nil
						options.DelegationIssue = "Core requires HTTPS public and Agent origins to delegate administration of its managed listener. Check server.publicBaseURL and agents.coreUrl."
						break
					}
					return options, errors.New("application-managed transport requires HTTPS public and Agent origins")
				}
				required, err := servertls.NormalizeHosts([]string{parsed.Hostname()})
				if err != nil || !slices.Contains(hosts, required[0]) {
					if s.TLSOwnership == "" {
						options.ApplicationManaged, options.RequiredHosts = false, nil
						options.DelegationIssue = "The public or Agent origin hostname is missing from server.tlsHosts. Core requires the bootstrap certificate to cover these identities before delegating administration."
						break
					}
					return options, errors.New("server.tlsHosts must include the configured public and Agent origin hostnames")
				}
				if !slices.Contains(options.RequiredHosts, required[0]) {
					options.RequiredHosts = append(options.RequiredHosts, required[0])
				}
			}
		}
		options.ActivationCAFile = s.TLSActivationCAFile
		options.AutoRenew = s.TLSAutoRenew == nil || *s.TLSAutoRenew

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
	if mode != servertls.Auto && options.ApplicationManaged {
		options.ActivationCAFile = s.TLSActivationCAFile
		names := slices.Clone(s.TLSHosts)
		if c.Agents.Enabled {
			if agent, err := url.Parse(c.Agents.CoreURL); err == nil && agent.Hostname() != "" {
				names = append(names, agent.Hostname())
				options.RequiredHosts = append(options.RequiredHosts, agent.Hostname())
			}
		}
		if origin, err := url.Parse(ingress.PublicBaseURL()); err == nil && origin.Hostname() != "" {
			names = append(names, origin.Hostname())
		}
		if len(names) == 0 && mode != servertls.Manual {
			names = []string{"127.0.0.1", "localhost"}
			if bind := s.Address; bind != "" && !net.ParseIP(bind).IsUnspecified() {
				names = append(names, bind)
			}
		}
		if len(names) > 0 {
			options.Hosts, err = servertls.NormalizeHosts(names)
			if err != nil {
				return options, err
			}
			options.RequiredHosts, _ = servertls.NormalizeHosts(append(options.RequiredHosts, options.Hosts[0]))
		}
	}
	if options.ApplicationManaged || mode == servertls.Auto {
		options.Directory = s.TLSDirectory
		if options.Directory == "" {
			path := c.Storage.Path
			if path == "" || path == ":memory:" {
				path = "./data/registry.db"
			}
			options.Directory = filepath.Join(filepath.Dir(path), "tls")
		}
	}
	return options, nil
}

func (s *ServerConfig) applyTLSEnvironment() error {
	s.TLSOrigins = map[string]string{
		"mode":      "legacy inference",
		"ownership": "default",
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
	if s.TLSOwnership != "" {
		s.TLSOrigins["ownership"] = "deployment configuration"
	}
	if value := os.Getenv("REGISTRY_TLS_OWNERSHIP"); value != "" {
		s.TLSOwnership = value
		s.TLSOrigins["ownership"] = "environment variable"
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
