package buildinfo

import (
	"encoding/json"
	"runtime/debug"
	"strings"
	"testing"
)

func TestBuildIdentity(t *testing.T) {
	vcs := &debug.BuildInfo{Settings: []debug.BuildSetting{
		{Key: "vcs.revision", Value: "a7f32c1a7f32c1a7f32c1a7f32c1a7f32c1a7f32"},
		{Key: "vcs.modified", Value: "true"},
		{Key: "vcs.time", Value: "2026-12-04T01:02:03Z"},
		{Key: "private", Value: "secret-canary"},
	}}
	for _, tc := range []struct{ input, version, channel string }{
		{"", strings.TrimSpace(baseVersion) + "-dev", "development"},
		{"0.6.1", "0.6.1", "stable"},
		{"0.6.1-rc.1", "0.6.1-rc.1", "prerelease"},
		{"0.6.1-dev+a7f32c1", "0.6.1-dev+a7f32c1", "development"},
	} {
		info := snapshot(tc.input, "", "", "", vcs)
		if info.Version != tc.version || info.Channel != tc.channel || info.Commit != "a7f32c1" ||
			info.Modified == nil || !*info.Modified || info.BuildDate != "" {
			t.Fatalf("unexpected metadata for %q: %+v", tc.input, info)
		}
	}
	explicit := snapshot("0.6.1", "deadbeef", "2026-12-05T13:00:00+01:00", "false", vcs)
	if explicit.Modified == nil || *explicit.Modified || explicit.Commit != "deadbee" || explicit.BuildDate != "2026-12-05T12:00:00Z" {
		t.Fatal(explicit)
	}
}

func TestBuildIdentityOmitsUnavailableAndUnsafeValues(t *testing.T) {
	info := snapshot("https://private.invalid", "secret-canary", "C:/private", "secret-canary", nil)
	out, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	for _, omitted := range []string{"commit", "modified", "buildDate", "canary", "private"} {
		if strings.Contains(string(out), omitted) {
			t.Errorf("unexpected key or value %q in %s", omitted, out)
		}
	}
	if info.Channel != "development" || info.Application != "Alauda" {
		t.Fatal(info)
	}
}
