package buildinfo

import (
	"encoding/json"
	"os"
	"runtime/debug"
	"strings"
	"testing"
)

func TestBuildIdentityContract(t *testing.T) {
	raw, err := os.ReadFile("identity-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name     string
		Input    map[string]string
		Expected struct{ Version, ProductVersion, BuildType, Channel string }
	}
	if err = json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			in := tc.Input
			info := snapshotIdentity(in["BUILD_VERSION"], in["BUILD_COMMIT"], in["BUILD_DATE"], in["BUILD_MODIFIED"], in["BUILD_TYPE"], in["BUILD_BRANCH"], nil)
			want := tc.Expected
			if !validVersion(strings.TrimPrefix(in["BUILD_VERSION"], "v")) {
				want.Version = strings.ReplaceAll(want.Version, "0.11.1", strings.TrimSpace(baseVersion))
				want.ProductVersion = strings.ReplaceAll(want.ProductVersion, "0.11.1", strings.TrimSpace(baseVersion))
			}
			if info.Version != want.Version || info.ProductVersion != want.ProductVersion || info.BuildType != want.BuildType || info.Channel != want.Channel {
				t.Fatalf("%+v; want %+v", info, want)
			}
			if !validVersion(info.Version) {
				t.Fatalf("invalid SemVer: %s", info.Version)
			}
		})
	}
}

func TestBuildIdentityVCSAndUnavailableMetadata(t *testing.T) {
	vcs := &debug.BuildInfo{Settings: []debug.BuildSetting{{Key: "vcs.revision", Value: "a7f32c1a7f32c1a7f32c1a7f32c1a7f32c1a7f32"}, {Key: "vcs.modified", Value: "true"}, {Key: "vcs.time", Value: "2026-12-04T01:02:03Z"}, {Key: "private", Value: "secret-canary"}}}
	info := snapshot("", "", "", "", vcs)
	if info.Commit != "a7f32c1" || info.Modified == nil || !*info.Modified || info.BuildDate != "" || info.BuildType != "development" || !strings.HasSuffix(info.Version, "-dev+a7f32c1") {
		t.Fatal(info)
	}
	explicit := snapshotIdentity("0.6.1", "deadbeef", "2026-12-05T13:00:00+01:00", "false", "release", "main", vcs)
	if explicit.Modified == nil || *explicit.Modified || explicit.Commit != "deadbee" || explicit.BuildDate != "2026-12-05T12:00:00Z" || explicit.Branch != "main" || explicit.BuildType != "release" {
		t.Fatal(explicit)
	}
	invalid := snapshotIdentity("https://private.invalid", "secret-canary", "C:/private", "secret-canary", "", "branch\ncanary", nil)
	out, err := json.Marshal(invalid)
	if err != nil {
		t.Fatal(err)
	}
	for _, omitted := range []string{"commit", "modified", "buildDate", "canary", "private", "branch"} {
		if strings.Contains(string(out), omitted) {
			t.Errorf("unexpected %q in %s", omitted, out)
		}
	}
	if invalid.Channel != "development" || invalid.Application != "Alauda" {
		t.Fatal(invalid)
	}
}
