package buildinfo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// ChangesAfter are the entries of the changelog for releases after version, or all of them
// without one.
func ChangesAfter(version string) []ChangelogEntry {
	return slices.DeleteFunc(Changelog(), func(e ChangelogEntry) bool {
		return version != "" && !Newer(e.Version, version)
	})
}

// WriteChangelog writes entries as the changelog file has them, so that another Mabuchii can
// read them.
func WriteChangelog(w io.Writer, entries []ChangelogEntry) error {
	type release struct {
		Version string   `json:"version"`
		Date    string   `json:"date"`
		Summary string   `json:"summary"`
		Changes []Change `json:"changes"`
	}
	out := make([]release, len(entries))
	for i, e := range entries {
		out[i] = release{e.Version, e.Date, e.Summary, e.Details}
	}
	return json.NewEncoder(w).Encode(out)
}

// InstalledChanges asks the program at exePath what it has that this release does not. The
// program answers from what is built into it and touches no database.
func InstalledChanges(ctx context.Context, exePath, after string) ([]ChangelogEntry, error) {
	if strings.TrimSpace(exePath) == "" || isGoTestBinary(exePath) {
		return nil, errors.New("no installed program to ask")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exePath, "release", "changes", "--after", after)
	cmd.WaitDelay = 200 * time.Millisecond
	raw, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ask %s for its changes: %w", exePath, err)
	}
	var out []ChangelogEntry
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("read the changes of %s: %w", exePath, err)
	}
	return out, nil
}
