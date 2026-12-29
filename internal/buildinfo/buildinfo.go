package buildinfo

import (
	"fmt"
	"runtime"
	"strings"
)

// Set via -ldflags at release build time.
var (
	Version   = "dev"
	Commit    = "none"
	BuildDate = "unknown"
)

// Info is an immutable snapshot of build and runtime metadata.
type Info struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Commit    string `json:"commit"`
	BuildDate string `json:"buildDate"`
	GoVersion string `json:"goVersion"`
	Platform  string `json:"platform"`
	RepoURL   string `json:"repoUrl"`
	Summary   string `json:"summary"`
}

// Current returns the immutable build metadata snapshot.
func Current() Info {
	return Info{
		Name:      "mabuchii",
		Version:   Version,
		Commit:    Commit,
		BuildDate: BuildDate,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
		RepoURL:   "https://github.com/ofamtools/mabuchii",
		Summary:   "Zero-lag multi-agent TUI, terminal multiplexer, extensible schema-free admin dashboard & MCP server",
	}
}

// Release is the version of a released build, such as v0.3.86, and empty for any other build.
func (i Info) Release() string {
	if v, ok := parseSemver(i.Version); !ok || v.pre != "" || !strings.HasPrefix(i.Version, "v") || strings.Contains(i.Version, "+") {
		return ""
	}
	return i.Version
}

// IsOwnRemote is true for a git remote of the repo of Mabuchii (or legacy Bright) itself:
// git@host:owner/name.git is the same as https://host/owner/name.
func IsOwnRemote(remote string) bool {
	if remote == "" {
		return false
	}
	plain := func(url string) string {
		if _, rest, ok := strings.Cut(url, "://"); ok {
			url = rest
		}
		if _, rest, ok := strings.Cut(url, "@"); ok {
			url = rest
		}
		return strings.ToLower(strings.TrimSuffix(strings.Replace(url, ":", "/", 1), ".git"))
	}
	got := plain(remote)
	return got == plain(Current().RepoURL) || got == plain("https://github.com/ofamtools/bright")
}

// NewerThanRunning is true for a release that came after this one. No release is newer than a
// development build.
func NewerThanRunning(version string) bool {
	here, ok := parseSemver(Current().Release())
	v, known := parseSemver(version)
	return ok && known && compareSemver(v, here) > 0
}

// Newer is true when release a came after release b.
func Newer(a, b string) bool {
	x, okX := parseSemver(a)
	y, okY := parseSemver(b)
	return okX && okY && compareSemver(x, y) > 0
}

// VersionLine returns a concise single-line version banner.
func (i Info) VersionLine() string {
	return fmt.Sprintf("%s %s (%s, %s, %s)", i.Name, i.Version, i.Commit, i.BuildDate, i.Platform)
}
