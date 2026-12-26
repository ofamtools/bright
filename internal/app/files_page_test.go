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

func TestFilesPageInspectsAndTracksMarkedFilesAndDirs(t *testing.T) {
	a, st, _ := newFeedTestRig(t)
	root := t.TempDir()
	docsDir := filepath.Join(root, "docs")
	if err := os.MkdirAll(docsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	notesPath := filepath.Join(root, "notes.md")
	if err := os.WriteFile(notesPath, []byte("# Notes\nhello bright\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Open Files page via `g f` and point at root.
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	fp := a.hosted.pages[pageFiles].(*files.Page)
	fp.SetDir(root)

	// Focused dir is inspectable in Bright's Inspector (never "No focused item").
	rec, ok := a.focusedRecord()
	if !ok || rec.Kind != "dir" || rec.StringProp("path") != filepath.Clean(docsDir) || rec.StringProp("basename") != "docs" || rec.StringProp("dirname") != filepath.Clean(root) {
		t.Fatalf("focused dir record = %+v (ok=%v)", rec, ok)
	}
	var frame bytes.Buffer
	a.RenderFrame(&frame)
	if strings.Contains(frame.String(), "No focused item") {
		t.Fatalf("Inspector reported 'No focused item' on Files page")
	}
	if !strings.Contains(frame.String(), "minor.dir") {
		t.Errorf("Inspector missing minor.dir on focused directory")
	}

	// Press space on docs/ -> tracks `dir` in SQLite with marked=true and advances to notes.md.
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	ctx := a.ctxBG()
	storedDir, err := st.Get(ctx, rec.Ref())
	if err != nil {
		t.Fatalf("expected marked dir persisted in store: %v", err)
	}
	if !storedDir.BoolProp("marked") || storedDir.StringProp("dirname") != filepath.Clean(root) || storedDir.StringProp("basename") != "docs" {
		t.Fatalf("stored dir props = %+v", storedDir.Props)
	}

	// Now focused on notes.md -> press space to mark & track `file` record.
	fileRec, ok := a.focusedRecord()
	if !ok || fileRec.Kind != "file" || fileRec.StringProp("path") != filepath.Clean(notesPath) {
		t.Fatalf("expected focus on notes.md file record, got %+v (ok=%v)", fileRec, ok)
	}
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	storedFile, err := st.Get(ctx, fileRec.Ref())
	if err != nil {
		t.Fatalf("expected marked file persisted in store: %v", err)
	}
	if !storedFile.BoolProp("marked") || storedFile.StringProp("dirname") != filepath.Clean(root) || storedFile.StringProp("basename") != "notes.md" || storedFile.StringProp("ext") != ".md" {
		t.Fatalf("stored file props = %+v", storedFile.Props)
	}

	// Copy dirname (`D`) and basename (`B`) and full path (`Y`) work via minor.file bindings.
	a.HandleKeyForTest(keymap.Key{Name: "D", Rune: 'D'})
	if !strings.Contains(a.ui.statusMsg, filepath.Clean(root)) {
		t.Errorf("D copy dirname status = %q, want dirname %q", a.ui.statusMsg, filepath.Clean(root))
	}
	a.HandleKeyForTest(keymap.Key{Name: "B", Rune: 'B'})
	if !strings.Contains(a.ui.statusMsg, "notes.md") {
		t.Errorf("B copy basename status = %q, want notes.md", a.ui.statusMsg)
	}

	// `o` opens the focused file in Bright's Show page with live content preview.
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	if a.ui.page != pageShow {
		t.Fatalf("expected `o` on file to open Show page, got %s", a.ui.page)
	}
	frame.Reset()
	a.RenderFrame(&frame)
	if !strings.Contains(frame.String(), "hello bright") {
		t.Errorf("Show page for file missing live content preview:\n%s", frame.String())
	}

	// `O` (open in OS) and `r` (reveal) run cleanly from Show page too (NO_EXEC guarded).
	a.HandleKeyForTest(keymap.Key{Name: "O", Rune: 'O'})
	if !strings.Contains(a.ui.statusMsg, "Opened in OS:") {
		t.Errorf("O status = %q, want 'Opened in OS:'", a.ui.statusMsg)
	}
	a.HandleKeyForTest(keymap.Key{Name: "r", Rune: 'r'})
	if !strings.Contains(a.ui.statusMsg, "Revealed in OS:") {
		t.Errorf("r status = %q, want 'Revealed in OS:'", a.ui.statusMsg)
	}
}
