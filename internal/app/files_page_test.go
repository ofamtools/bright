package app

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bright/internal/keymap"
	"bright/internal/page/files"
)

func TestFilesPageOpensAndCyclesPrototypesPreservingState(t *testing.T) {
	a, _, _ := newFeedTestRig(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	notesPath := filepath.Join(root, "notes.md")
	if err := os.WriteFile(notesPath, []byte("# Notes\nhello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Open Files page via `g f`
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	if a.ui.page != pageFiles {
		t.Fatalf("expected g f to open pageFiles, got %s", a.ui.page)
	}

	p, ok := a.hosted.page(pageFiles)
	if !ok {
		t.Fatalf("pageFiles not registered in pageHost")
	}
	fp := p.(*files.Page)
	fp.SetDir(root)

	// Move down from docs/ to notes.md and mark it with space.
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	if fp.FocusedPath() != notesPath {
		t.Fatalf("expected focus on %s, got %s", notesPath, fp.FocusedPath())
	}
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	if !slices.Equal(fp.MarkedPaths(), []string{notesPath}) {
		t.Fatalf("expected notes.md marked, got %v", fp.MarkedPaths())
	}

	// Cycle through all 5 prototypes via `tab`, rendering each frame and verifying state carries over.
	seen := map[string]bool{fp.PrototypeID(): true}
	var sink bytes.Buffer
	for range 5 {
		a.HandleKeyForTest(keymap.Key{Name: "tab"})
		sink.Reset()
		a.RenderFrame(&sink)
		seen[fp.PrototypeID()] = true
		if fp.Dir() != root {
			t.Errorf("prototype %s lost dir: got %s, want %s", fp.PrototypeID(), fp.Dir(), root)
		}
		if fp.FocusedPath() != notesPath {
			t.Errorf("prototype %s lost focused path: got %s, want %s", fp.PrototypeID(), fp.FocusedPath(), notesPath)
		}
		if !slices.Equal(fp.MarkedPaths(), []string{notesPath}) {
			t.Errorf("prototype %s lost marks: got %v", fp.PrototypeID(), fp.MarkedPaths())
		}
		if !strings.Contains(sink.String(), "notes.md") {
			t.Errorf("prototype %s rendered frame missing notes.md", fp.PrototypeID())
		}
	}
	if len(seen) != 5 {
		t.Fatalf("expected 5 distinct prototypes, saw %v", seen)
	}
}
