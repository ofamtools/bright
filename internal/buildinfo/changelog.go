package buildinfo

import (
	_ "embed"
	"encoding/json"
	"slices"
	"sync"
)

//go:embed changelog.json
var changelogJSON []byte

// ChangelogEntry is one release in the embedded changelog, ordered latest-first.
type ChangelogEntry struct {
	Version string   `json:"version"`
	Date    string   `json:"date"`
	Summary string   `json:"summary"`
	Changes []string `json:"changes"`
}

var (
	changelogOnce    sync.Once
	changelogEntries []ChangelogEntry
)

// Changelog returns a copy of the embedded release changelog (latest version first).
func Changelog() []ChangelogEntry {
	changelogOnce.Do(func() {
		_ = json.Unmarshal(changelogJSON, &changelogEntries)
	})
	out := make([]ChangelogEntry, len(changelogEntries))
	for i, e := range changelogEntries {
		e.Changes = slices.Clone(e.Changes)
		out[i] = e
	}
	return out
}
