package buildinfo

import (
	"fmt"
	"runtime"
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
		Name:      "bright",
		Version:   Version,
		Commit:    Commit,
		BuildDate: BuildDate,
		GoVersion: runtime.Version(),
		Platform:  runtime.GOOS + "/" + runtime.GOARCH,
		RepoURL:   "https://github.com/ofamtools/bright",
		Summary:   "Zero-lag multi-agent TUI, terminal multiplexer, extensible schema-free admin dashboard & MCP server",
	}
}

// VersionLine returns a concise single-line version banner.
func (i Info) VersionLine() string {
	return fmt.Sprintf("%s %s (%s, %s, %s)", i.Name, i.Version, i.Commit, i.BuildDate, i.Platform)
}
