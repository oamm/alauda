package buildinfo

import (
	_ "embed"
	"regexp"
	"runtime/debug"
	"strings"
	"time"
)

//go:embed VERSION
var baseVersion string

// Optional linker inputs. These describe the build, never its deployment.
var Version, Commit, Date, Modified, Type, Branch string

type Info struct {
	Application    string `json:"application"`
	Version        string `json:"version"`
	ProductVersion string `json:"productVersion"`
	BuildType      string `json:"buildType"`
	Channel        string `json:"channel"`
	Commit         string `json:"commit,omitempty"`
	BuildDate      string `json:"buildDate,omitempty"`
	Modified       *bool  `json:"modified,omitempty"`
	Branch         string `json:"branch,omitempty"`
}

var semver = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
var gitSHA = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
var numeric = regexp.MustCompile(`^[0-9]+$`)

func validVersion(s string) bool {
	if !semver.MatchString(s) {
		return false
	}
	core, _, _ := strings.Cut(s, "+")
	_, pre, _ := strings.Cut(core, "-")
	for _, part := range strings.Split(pre, ".") {
		if len(part) > 1 && part[0] == '0' && numeric.MatchString(part) {
			return false
		}
	}
	return true
}

func Current() Info {
	vcs, _ := debug.ReadBuildInfo()
	return snapshotIdentity(Version, Commit, Date, Modified, Type, Branch, vcs)
}

func snapshot(version, commit, date, modified string, vcs *debug.BuildInfo) Info {
	return snapshotIdentity(version, commit, date, modified, "", "", vcs)
}

func snapshotIdentity(version, commit, date, modified, kind, branch string, vcs *debug.BuildInfo) Info {
	out := Info{Application: "Alauda", Channel: "development"}
	if vcs != nil {
		for _, s := range vcs.Settings {
			switch s.Key {
			case "vcs.revision":
				if commit == "" {
					commit = s.Value
				}
			case "vcs.modified":
				if modified == "" {
					modified = s.Value
				}
			}
		}
	}
	if gitSHA.MatchString(commit) {
		out.Commit = commit[:7]
	}
	if at, err := time.Parse(time.RFC3339, date); err == nil {
		out.BuildDate = at.UTC().Format(time.RFC3339)
	}
	if modified == "true" || modified == "false" {
		value := modified == "true"
		out.Modified = &value
	}
	if len(branch) <= 1024 && !strings.ContainsAny(branch, "\r\n\x00") {
		out.Branch = branch
	}
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	valid := validVersion(version)
	if !valid {
		version = strings.TrimSpace(baseVersion)
	}
	if !validVersion(version) {
		out.Version, out.BuildType = "dev", "development"
		return out
	}
	core, metadata, _ := strings.Cut(version, "+")
	base, pre, _ := strings.Cut(core, "-")
	// Local/development identifiers are generated only from the product base and
	// verified metadata, never branch, feature or ticket names.
	if kind == "" {
		switch {
		case strings.HasPrefix(metadata, "local"):
			kind = "legacy-local"
		case pre == "dev" || strings.HasPrefix(pre, "dev."):
			kind = "development"
		case valid:
			kind = "local"
		default:
			kind = "development"
		}
	}
	if kind == "release" && (!valid || out.Modified != nil && *out.Modified) {
		kind = "local"
	}
	switch kind {
	case "release":
		out.Version = version
		out.BuildType = "release"
		if pre != "" {
			out.BuildType = "prerelease"
			for _, k := range []string{"alpha", "beta", "rc"} {
				if pre == k || strings.HasPrefix(pre, k+".") {
					out.BuildType = k
				}
			}
		}
	case "local", "legacy-local":
		out.Version = base
		// Preserve recognized prerelease bases, including their sequence.
		for _, k := range []string{"alpha", "beta", "rc"} {
			if pre == k || strings.HasPrefix(pre, k+".") {
				out.Version = core
			}
		}
		if kind == "legacy-local" {
			out.Version = version
		} else {
			out.Version += "+local"
			if out.BuildDate != "" {
				at, _ := time.Parse(time.RFC3339, out.BuildDate)
				out.Version += "." + at.Format("20060102")
			}
			if out.Commit != "" {
				out.Version += "." + out.Commit
			}
		}
		out.BuildType = "local"
	default:
		out.Version = base + "-dev"
		if out.Commit != "" {
			out.Version += "+" + out.Commit
		}
		out.BuildType = "development"
	}
	out.ProductVersion, _, _ = strings.Cut(out.Version, "+")
	if out.BuildType == "development" {
		out.ProductVersion = base
	}
	switch {
	case out.BuildType == "development":
		out.Channel = "development"
	case strings.Contains(out.ProductVersion, "-"):
		out.Channel = "prerelease"
	default:
		out.Channel = "stable"
	}
	return out
}
