package buildinfo

import (
	"os"
	"path/filepath"
	"testing"

	"bright/internal/domain"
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
