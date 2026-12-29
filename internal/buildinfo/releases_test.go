package buildinfo

import (
	"os"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestStoreReleaseComparesWithTheOneBefore(t *testing.T) {
	dir := t.TempDir()
	build := func(version string, keys ...string) domain.Builtins {
		b := domain.Builtins{Version: version}
		for _, k := range keys {
			b.Keys = append(b.Keys, domain.Builtin{ID: k, Key: k, When: "a && !b"})
		}
		return b
	}
	if _, stored, err := StoreRelease(dir, build("v1.0.0", "a")); err != nil || !stored {
		t.Fatalf("the first one is what the next is compared with: %v %v", stored, err)
	}
	for i, want := range []bool{true, false} { // twice is safe
		diff, stored, err := StoreRelease(dir, build("v1.0.1", "a", "b"))
		if err != nil || stored != want || len(diff.Keys) != 1 || diff.Keys[0].Now.ID != "b" || diff.Since != "v1.0.0" {
			t.Fatalf("run %d: %+v %v %v", i+1, diff, stored, err)
		}
	}
	before, _ := os.ReadFile(filepath.Join(dir, releasesFile))
	for _, wrong := range []domain.Builtins{build("v1.0.1", "a"), build("v1.0.0", "a"), build("next", "a")} {
		if _, _, err := StoreRelease(dir, wrong); err == nil {
			t.Errorf("%s with %d keys must be refused", wrong.Version, len(wrong.Keys))
		}
	}
	if after, _ := os.ReadFile(filepath.Join(dir, releasesFile)); string(after) != string(before) {
		t.Fatal("a refused release changes nothing")
	}
}

// From v0.3.129 on, every release in changelog.json must have its keys, settings,
// actions, pages and nouns compared in releases.json (via `bright release compare`).
func TestEveryReleaseSinceQueueIsCompared(t *testing.T) {
	first, ok := parseSemver("v0.3.129")
	if !ok {
		t.Fatal("invalid baseline version")
	}
	for _, entry := range Changelog() {
		v, ok := parseSemver(entry.Version)
		if !ok || compareSemver(v, first) < 0 {
			continue
		}
		if _, found := Release(entry.Version); !found {
			t.Errorf("%s is in changelog.json without a comparison in %s; run: go run ./cmd/bright release compare --version %s", entry.Version, releasesFile, entry.Version)
		}
	}
}
