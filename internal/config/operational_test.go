package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOperationalBootstrapSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("server:\n  logLevel: warn\nhealth:\n  checkInterval: 20s\n  workerCount: 4\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REGISTRY_CONFIG", path)
	t.Setenv("REGISTRY_LOG_LEVEL", "error")
	t.Setenv("REGISTRY_HEALTH_WORKERS", "8")
	t.Setenv("REGISTRY_ENFORCE_OPERATIONAL", "health.workerCount")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	state := cfg.OperationalState()
	if state.Bootstrap[LogLevelProperty] != "error" || state.Origins[LogLevelProperty] != "Environment variable" ||
		state.Bootstrap[CheckIntervalProperty] != "20" || state.Origins[CheckIntervalProperty] != "Configuration file" ||
		state.Bootstrap[WorkerCountProperty] != "8" || !state.Enforced[WorkerCountProperty] {
		t.Fatal("environment precedence and YAML provenance did not survive configuration resolution")
	}
	t.Setenv("REGISTRY_ENFORCE_OPERATIONAL", "storage.connectionString")
	if _, err := Load(); err == nil {
		t.Fatal("accepted enforcement for a property outside the operational registry")
	}
}
