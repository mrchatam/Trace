// Package buildmeta exposes Trace process identity for CLI, MCP, and HTTP.
// Version may be injected at link time:
//
//	go build -ldflags "-X github.com/mrchatam/Trace/internal/buildmeta.Version=v1.2.3"
//
// Release binaries get Version from release-workflow ldflags (the git tag).
// Binaries from `go install github.com/mrchatam/Trace/cmd/trace@vX.Y.Z`
// have no ldflags, so String() falls back to the module version recorded
// in build info. When Version is the default "0.0.0-dev" and the binary
// has VCS build info, String() appends a short commit so agents can
// detect stale servers (#87).
package buildmeta

import (
	"runtime/debug"
	"strings"
)

// Version is the marketing/semver identity. Overridable via -ldflags -X.
var Version = "0.0.0-dev"

// String returns the version agents should compare for stale-server detection.
// Preference: explicit ldflags Version, then the module version from build
// info (`go install …@vX.Y.Z`), then "0.0.0-dev" plus short VCS revision
// when available so tip builds are not stuck at bare "0.0.0-dev".
func String() string {
	return resolve(Version, moduleVersion(), ShortCommit())
}

func resolve(ldflagsVersion, modVersion, sha string) string {
	v := strings.TrimSpace(ldflagsVersion)
	if v != "" && v != "0.0.0-dev" {
		return v
	}
	if mv := strings.TrimSpace(modVersion); isReleaseVersion(mv) {
		return mv
	}
	if sha != "" {
		return "0.0.0-dev+" + sha
	}
	return "0.0.0-dev"
}

// isReleaseVersion reports whether a module version is a real release
// version (vX.Y.Z, optionally prerelease) rather than "(devel)", a
// pseudo-version (v0.0.0-<timestamp>-<hash>, from branch installs and
// checkout builds), or a dirty checkout stamp. Those fall through to the
// 0.0.0-dev+<sha> form so checkout builds keep a stable, readable identity.
func isReleaseVersion(mv string) bool {
	if mv == "" || mv == "(devel)" || strings.Contains(mv, "+dirty") {
		return false
	}
	if strings.HasPrefix(mv, "v0.0.0-") {
		return false // pseudo-version
	}
	return strings.HasPrefix(mv, "v")
}

// moduleVersion returns the main module version from build info, or "".
// It is "(devel)" for builds from a local checkout.
func moduleVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info == nil {
		return ""
	}
	return info.Main.Version
}

// ShortCommit returns the short VCS revision from debug.ReadBuildInfo, or "".
func ShortCommit() string {
	info, ok := debug.ReadBuildInfo()
	if !ok || info == nil {
		return ""
	}
	var rev string
	var modified bool
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			rev = strings.TrimSpace(s.Value)
		case "vcs.modified":
			modified = s.Value == "true"
		}
	}
	if rev == "" {
		return ""
	}
	if len(rev) > 7 {
		rev = rev[:7]
	}
	if modified {
		return rev + "-dirty"
	}
	return rev
}

// Payload is the shared JSON identity for trace_version / GET /v1/version / CLI.
func Payload(extra map[string]any) map[string]any {
	m := map[string]any{
		"ok":      true,
		"name":    "trace",
		"version": String(),
	}
	if sha := ShortCommit(); sha != "" {
		m["commit"] = sha
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}
