package buildinfo

import (
	"strings"
	"testing"
)

func TestChangelogEmbeddedAndLatestFirst(t *testing.T) {
	entries := Changelog()
	if len(entries) < 5 {
		t.Fatalf("expected embedded changelog entries, got %d", len(entries))
	}
	for i, e := range entries {
		if !strings.HasPrefix(e.Version, "v") {
			t.Errorf("entry[%d] invalid version %q", i, e.Version)
		}
		if strings.TrimSpace(e.Summary) == "" {
			t.Errorf("entry[%d] (%s) missing summary", i, e.Version)
		}
		if len(e.Changes) == 0 {
			t.Errorf("entry[%d] (%s) missing itemized changes", i, e.Version)
		}
		if i > 0 {
			prev, okPrev := parseSemver(entries[i-1].Version)
			cur, okCur := parseSemver(e.Version)
			if !okPrev || !okCur || compareSemver(prev, cur) <= 0 {
				t.Errorf("changelog must be strictly descending: %s followed by %s", entries[i-1].Version, e.Version)
			}
		}
	}
}
