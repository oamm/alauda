package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHTTPAPIBootstrapEnvironment(t *testing.T) {
	t.Setenv("REGISTRY_HTTP_PORT", "9702")
	t.Setenv("REGISTRY_API_ALLOW_HTTP", "true")
	t.Setenv("REGISTRY_API_ALLOWED_HTTP_NETWORKS", "192.168.0.1, fd00::/64")
	var server ServerConfig
	server.Port = 9700
	if err := server.applyHTTPEnvironment(); err != nil || !server.API.AllowHTTP || server.HTTPPort != 9702 || len(server.API.Networks) != 2 {
		t.Fatal(server, err)
	}
	t.Setenv("REGISTRY_API_ALLOWED_HTTP_NETWORKS", "100.107.180.164")
	if err := server.applyHTTPEnvironment(); err == nil {
		t.Fatal("bootstrap accepted shared source without opt-in")
	}
	t.Setenv("REGISTRY_API_SOURCE_NETWORK_MODE", "private-and-shared")
	if err := server.applyHTTPEnvironment(); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"0.0.0.0/0", "8.8.8.8", "192.168.1.1,192.168.1.1/32"} {
		t.Setenv("REGISTRY_API_ALLOWED_HTTP_NETWORKS", value)
		if err := server.applyHTTPEnvironment(); err == nil {
			t.Fatal("invalid bootstrap accepted", value)
		}
	}
	t.Setenv("REGISTRY_API_ALLOWED_HTTP_NETWORKS", "")
	if err := server.applyHTTPEnvironment(); err != nil || len(server.API.Networks) != 0 {
		t.Fatal("explicit empty bootstrap failed", err)
	}
	t.Setenv("REGISTRY_HTTP_PORT", "9700")
	if err := server.applyHTTPEnvironment(); err != nil {
		t.Fatal("port collision must preserve the primary listener and report unavailable capability", err)
	}
	t.Setenv("REGISTRY_HTTP_PORT", "0")
	t.Setenv("REGISTRY_API_ALLOW_HTTP", "invalid")
	if err := server.applyHTTPEnvironment(); err == nil {
		t.Fatal("invalid boolean accepted")
	}
}
func TestHTTPAPIBootstrapYAML(t *testing.T) {
	path := filepath.Join(t.TempDir(), "http.yaml")
	if err := os.WriteFile(path, []byte("server:\n  httpPort: 9702\n  api:\n    allowHttp: true\n    allowedHttpNetworks: [192.168.0.109]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REGISTRY_CONFIG", path)
	cfg, err := Load()
	if err != nil || cfg.Server.HTTPPort != 9702 || !cfg.Server.API.AllowHTTP {
		t.Fatal(cfg, err)
	}
}

func TestHTTPDefaultDoesNotOpenExistingStandalonePort(t *testing.T) {
	if defaultConfig().Server.HTTPPort != 0 {
		t.Fatal("standalone upgrade would bind an unconfigured HTTP port")
	}
}
func TestHTTPProxyBootstrapHonorsEnvironmentOverride(t *testing.T) {
	path := filepath.Join(t.TempDir(), "proxy.yaml")
	if err := os.WriteFile(path, []byte("server:\n  trustedProxies: [invalid-stale-value]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REGISTRY_CONFIG", path)
	t.Setenv("REGISTRY_TRUSTED_PROXIES", "192.168.0.10/32")
	if _, err := Load(); err != nil {
		t.Fatal("bootstrap validated before higher-precedence proxy override", err)
	}
}
