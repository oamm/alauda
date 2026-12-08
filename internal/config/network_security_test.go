package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/company/service-registry/internal/health"
)

func emptyNetworkConfigFixture(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestNetworkSecurityConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name, yaml, mode string
		ceiling          bool
		invalid          bool
	}{
		{name: "new installation", yaml: "{}", mode: health.RuntimeManaged},
		{name: "legacy", yaml: "health:\n  allowedNetworks: [192.168.0.109/32]", mode: health.DeploymentManaged},
		{name: "explicit empty legacy", yaml: "health:\n  allowedNetworks: []", mode: health.DeploymentManaged},
		{name: "legacy retained ceiling", yaml: "health:\n  allowedNetworks: [192.168.0.109/32]\nnetworkSecurity:\n  managementMode: runtime-managed", mode: health.RuntimeManaged, ceiling: true},
		{name: "operator removes legacy ceiling", yaml: "health:\n  allowedNetworks: [192.168.0.109/32]\nnetworkSecurity:\n  managementMode: runtime-managed\n  deploymentCeiling:\n    enabled: false\n    allowedNetworks: []", mode: health.RuntimeManaged},
		{name: "explicit empty ceiling", yaml: "networkSecurity:\n  managementMode: runtime-managed\n  deploymentCeiling:\n    enabled: true\n    allowedNetworks: []", mode: health.RuntimeManaged, ceiling: true},
		{name: "invalid mode", yaml: "networkSecurity:\n  managementMode: typo", invalid: true},
		{name: "invalid CIDR", yaml: "networkSecurity:\n  deploymentCeiling:\n    enabled: true\n    allowedNetworks: [invalid]", invalid: true},
		{name: "ambiguous ceiling", yaml: "networkSecurity:\n  deploymentCeiling:\n    allowedNetworks: []", invalid: true},
		{name: "null root", yaml: "null", invalid: true},
		{name: "null health", yaml: "health: null", invalid: true},
		{name: "multiple documents", yaml: "{}\n---\nnetworkSecurity:\n  deploymentCeiling:\n    enabled: true", invalid: true},
		{name: "null ceiling", yaml: "networkSecurity:\n  deploymentCeiling: null", invalid: true},
		{name: "null legacy", yaml: "health:\n  allowedNetworks: null", invalid: true},
		{name: "misspelled ceiling", yaml: "networkSecurity:\n  deploymentCeling:\n    enabled: true", invalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := emptyNetworkConfigFixture(t)
			if err := os.WriteFile(path, []byte(tc.yaml), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("REGISTRY_CONFIG", path)
			cfg, err := Load()
			if tc.invalid {
				if err == nil {
					t.Fatal("invalid network configuration accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			d, err := cfg.NetworkDeployment()
			if err != nil || d.ManagementMode != tc.mode || d.CeilingEnabled != tc.ceiling {
				t.Fatalf("effective deployment %+v, %v", d, err)
			}
		})
	}
	t.Run("unavailable explicit configuration", func(t *testing.T) {
		t.Setenv("REGISTRY_CONFIG", filepath.Join(t.TempDir(), "missing.yaml"))
		if _, err := Load(); err == nil {
			t.Fatal("missing configuration became unrestricted")
		}
	})
	t.Run("environment overrides", func(t *testing.T) {
		t.Setenv("REGISTRY_CONFIG", emptyNetworkConfigFixture(t))
		t.Setenv("REGISTRY_NETWORK_MANAGEMENT_MODE", health.RuntimeManaged)
		t.Setenv("REGISTRY_NETWORK_CEILING_ENABLED", "true")
		t.Setenv("REGISTRY_NETWORK_CEILING_NETWORKS", "192.168.0.109/32,2001:db8::/64")
		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		d, _ := c.NetworkDeployment()
		if !d.CeilingEnabled || len(d.CeilingNetworks) != 2 {
			t.Fatal(d)
		}
		t.Setenv("REGISTRY_NETWORK_CEILING_ENABLED", "bad")
		if _, err := Load(); err == nil {
			t.Fatal("invalid boolean accepted")
		}
	})
}
