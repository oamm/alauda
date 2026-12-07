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

func TestExternalTLSConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("server:\n  tlsMode: manual\n  tlsCert: stale.crt\n  tlsKey: stale.key\n  publicBaseURL: https://old.example.test\n  trustedProxies: [192.0.2.1]\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REGISTRY_CONFIG", path)
	t.Setenv("REGISTRY_TLS_MODE", "external")
	t.Setenv("REGISTRY_PUBLIC_BASE_URL", "https://new.example.test:443/")
	t.Setenv("REGISTRY_TRUSTED_PROXIES", "2001:db8::2, 192.0.2.3")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	options, err := cfg.ServerTLS()
	if err != nil || options.NativeTLS() || cfg.Server.NativeTLS() || options.CertFile != "" || options.KeyFile != "" ||
		options.AutoRenew || options.Ingress.PublicBaseURL() != "https://new.example.test" ||
		!slices.Equal(options.Ingress.TrustedProxies(), []string{"2001:db8::2/128", "192.0.2.3/32"}) ||
		cfg.Server.TLSOrigins["publicBaseURL"] != "environment variable" || cfg.Server.TLSOrigins["trustedProxies"] != "environment variable" {
		t.Fatalf("unexpected effective external TLS configuration: %v", err)
	}
	for _, tc := range []struct{ url, proxies string }{
		{"http://new.example.test", "192.0.2.3"},
		{"https://new.example.test/path", "192.0.2.3"},
		{"https://user@new.example.test", "192.0.2.3"},
		{"https://[::1]:65536", "192.0.2.3"},
		{"https://new.example.test", "0.0.0.0/0"},
		{"https://new.example.test", "proxy.local"},
		{"https://new.example.test", "fe80::1%eth0"},
	} {
		t.Setenv("REGISTRY_PUBLIC_BASE_URL", tc.url)
		t.Setenv("REGISTRY_TRUSTED_PROXIES", tc.proxies)
		if _, err := Load(); err == nil {
			t.Fatalf("accepted invalid external TLS configuration: %+v", tc)
		}
	}
	cfg.Server.TrustedProxies = nil
	if _, err := cfg.ServerTLS(); err == nil {
		t.Fatal("external TLS requires trusted proxies")
	}
	cfg.Server.TLSModeSetting = "disabled"
	cfg.Server.PublicBaseURL = "http://[::1]:9700"
	options, err = cfg.ServerTLS()
	if err != nil || options.NativeTLS() || options.Ingress.HTTPHost() != "[::1]:9700" {
		t.Fatal("explicit HTTP listener requires no certificate files", err)
	}
}
