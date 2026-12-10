package config

import (
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/company/service-registry/internal/httpaccess"
)

func (s *ServerConfig) applyHTTPEnvironment() error {
	if value, present := os.LookupEnv("REGISTRY_HTTP_PORT"); present {
		port, err := strconv.Atoi(value)
		if err != nil {
			return errors.New("REGISTRY_HTTP_PORT must be a port or zero to disable the listener")
		}
		s.HTTPPort = port
	}
	if value, present := os.LookupEnv("REGISTRY_API_ALLOW_HTTP"); present {
		allow, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New("REGISTRY_API_ALLOW_HTTP must be a boolean")
		}
		s.API.AllowHTTP = allow
	}
	if value, present := os.LookupEnv("REGISTRY_API_ALLOWED_HTTP_NETWORKS"); present {
		s.API.Networks = []string{}
		if strings.TrimSpace(value) != "" {
			s.API.Networks = strings.Split(value, ",")
		}
	}
	if value, present := os.LookupEnv("REGISTRY_API_SOURCE_NETWORK_MODE"); present {
		s.API.Mode = strings.TrimSpace(value)
	}
	return s.validateHTTP()
}
func (s ServerConfig) validateHTTP() error {
	if s.HTTPPort < 0 || s.HTTPPort > 65535 {
		return errors.New("server.httpPort must be a port, or zero to disable the compatibility listener")
	}
	_, err := s.API.Canonical()
	if err != nil {
		return err
	}
	_, err = httpaccess.NewSourceResolver(s.TrustedProxies)
	return err
}
