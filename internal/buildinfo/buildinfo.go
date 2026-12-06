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

// Optional linker inputs. Unset values use the module's own VCS settings.
var Version, Commit, Date, Modified string

type Info struct {
	Application string `json:"application"`
	Version     string `json:"version"`
	Channel     string `json:"channel"`
	Commit      string `json:"commit,omitempty"`
	BuildDate   string `json:"buildDate,omitempty"`
	Modified    *bool  `json:"modified,omitempty"`
}

var semver = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)
var gitSHA = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

func Current() Info {
	vcs, _ := debug.ReadBuildInfo()
	return snapshot(Version, Commit, Date, Modified, vcs)
}

func snapshot(version, commit, date, modified string, vcs *debug.BuildInfo) Info {
	out := Info{Application: "Alauda", Channel: "development"}
	if !semver.MatchString(version) {
		base := strings.TrimSpace(baseVersion)
		out.Version = "dev"
		if semver.MatchString(base) {
			out.Version = base + "-dev"
		}
	} else {
		out.Version = version
		core, _, _ := strings.Cut(version, "+")
		_, prerelease, found := strings.Cut(core, "-")
		switch {
		case !found:
			out.Channel = "stable"
		case prerelease == "dev" || strings.HasPrefix(prerelease, "dev."):
			out.Channel = "development"
		default:
			out.Channel = "prerelease"
		}
	}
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
	return out
}
