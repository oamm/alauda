package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestServerTLSDeploymentPrecedence(t *testing.T) {
	for _, name := range []string{"REGISTRY_TLS_CERT", "REGISTRY_TLS_KEY", "REGISTRY_TLS_MODE", "REGISTRY_TLS_HOSTS", "REGISTRY_TLS_DIRECTORY", "REGISTRY_TLS_AUTO_RENEW"} {
		t.Setenv(name, "")
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("server:\n  tlsMode: auto\n  tlsHosts: [localhost]\n  tlsAutoRenew: true\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REGISTRY_CONFIG", path)
	t.Setenv("REGISTRY_TLS_HOSTS", "127.0.0.1, ::1")
	t.Setenv("REGISTRY_TLS_AUTO_RENEW", "false")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	options, err := cfg.ServerTLS()
	if err != nil || !cfg.Server.NativeTLS() || options.AutoRenew || len(options.Hosts) != 2 || cfg.Server.TLSOrigins["hosts"] != "environment variable" {
		t.Fatal("environment did not override deployment defaults")
	}
	t.Setenv("REGISTRY_TLS_MODE", "disabled")
	cfg, err = Load()
	if err != nil || cfg.Server.NativeTLS() {
		t.Fatal("explicit HTTP opt-in was ignored")
	}
	t.Setenv("REGISTRY_TLS_AUTO_RENEW", "maybe")
	if _, err := Load(); err == nil {
		t.Fatal("accepted invalid renewal policy")
	}
}

func TestServerTLSDevelopmentKeepsConfiguredHosts(t *testing.T) {
	cfg := defaultConfig()
	cfg.Server.DevMode = true
	cfg.Server.TLSModeSetting = "auto"
	cfg.Server.Address = "0.0.0.0"
	cfg.Server.TLSHosts = []string{"core.example.test", "192.0.2.12"}
	cfg.Agents.Enabled = true
	cfg.Agents.CoreURL = "https://agent-facing.example.test:9700"
	options, err := cfg.ServerTLS()
	want := []string{"127.0.0.1", "192.0.2.12", "::1", "agent-facing.example.test", "core.example.test", "localhost"}
	if err != nil || !slices.Equal(options.Hosts, want) {
		t.Fatalf("managed TLS SANs = %v, want %v (error %v)", options.Hosts, want, err)
	}
}

func TestServerTLSLegacyInference(t *testing.T) {
	cfg := defaultConfig()
	if cfg.Server.NativeTLS() {
		t.Fatal("legacy HTTP changed")
	}
	cfg.Server.TLSCert = "server.crt"
	if _, err := cfg.ServerTLS(); err == nil {
		t.Fatal("accepted incomplete key pair")
	}
	cfg.Server.TLSKey = "server.key"
	if _, err := cfg.ServerTLS(); err != nil || !cfg.Server.NativeTLS() {
		t.Fatal("legacy TLS changed")
	}
}
