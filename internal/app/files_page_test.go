package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/files"
	"ofam.dev/mabuchii/internal/page/form"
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
	if err := os.WriteFile(notesPath, []byte("# Notes\nhello mabuchii\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Open Files page via `g f` and point at root.
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "f", Rune: 'f'})
	fp := a.hosted.pages[pageFiles].(*files.Page)
	fp.SetDir(root)

	// Focused dir is inspectable in Mabuchii's Inspector (never "No focused item").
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

	// Press space on docs/ -> marks locally in memory (default files.track_marks=false) and advances to notes.md.
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	ctx := a.ctxBG()
	if _, err := st.Get(ctx, rec.Ref()); err == nil {
		t.Fatalf("browsing/marking docs/ must stay in-memory by default (not persisted in SQLite)")
	}

	// Now focused on notes.md -> press space to mark in memory without creating a SQLite record.
	fileRec, ok := a.focusedRecord()
	if !ok || fileRec.Kind != "file" || fileRec.StringProp("path") != filepath.Clean(notesPath) {
		t.Fatalf("expected focus on notes.md file record, got %+v (ok=%v)", fileRec, ok)
	}
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	if _, err := st.Get(ctx, fileRec.Ref()); err == nil {
		t.Fatalf("marking notes.md must stay in-memory by default (not persisted in SQLite)")
	}

	// Copy dirname (`D`) and basename (`B`) and full path (`Y`) work via minor.file bindings in memory.
	a.HandleKeyForTest(keymap.Key{Name: "D", Rune: 'D'})
	if !strings.Contains(a.ui.statusMsg, filepath.Clean(root)) {
		t.Errorf("D copy dirname status = %q, want dirname %q", a.ui.statusMsg, filepath.Clean(root))
	}
	a.HandleKeyForTest(keymap.Key{Name: "B", Rune: 'B'})
	if !strings.Contains(a.ui.statusMsg, "notes.md") {
		t.Errorf("B copy basename status = %q, want notes.md", a.ui.statusMsg)
	}

	// `o` opens the focused file in Mabuchii's Show page with live content preview, still in memory.
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	if a.ui.page != pageShow {
		t.Fatalf("expected `o` on file to open Show page, got %s", a.ui.page)
	}
	if _, err := st.Get(ctx, fileRec.Ref()); err == nil {
		t.Fatalf("opening file Show page must keep untracked file in-memory only")
	}
	frame.Reset()
	a.RenderFrame(&frame)
	if !strings.Contains(frame.String(), "hello mabuchii") {
		t.Errorf("Show page for file missing live content preview:\n%s", frame.String())
	}

	// Taking a real user action (`*` star) seamlessly materializes the file record into SQLite!
	a.HandleKeyForTest(keymap.Key{Name: "*", Rune: '*'})
	storedFile, err := st.Get(ctx, fileRec.Ref())
	if err != nil {
		t.Fatalf("starring file must materialize it in SQLite: %v", err)
	}
	if !storedFile.BoolProp("starred") || storedFile.StringProp("dirname") != filepath.Clean(root) || storedFile.StringProp("basename") != "notes.md" || storedFile.StringProp("ext") != ".md" {
		t.Fatalf("materialized file props = %+v", storedFile.Props)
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

// An untracked file is only in memory. Its first new property saves it.
func TestAddCustomPropertyToUntrackedFileSavesIt(t *testing.T) {
	h := newUI(t)
	path := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(path, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.press("g", "f")
	h.a.hosted.pages[pageFiles].(*files.Page).SetDir(filepath.Dir(path))
	rec, ok := h.a.focusedRecord()
	if !ok || rec.Kind != "file" {
		t.Fatalf("focused record = %+v, want the file", rec)
	}
	h.press("e", "G", "enter")
	h.fill("sprint", "Property Name")
	h.fill("Winter", "Value")
	if _, err := h.st.Get(context.Background(), rec.Ref()); err == nil {
		t.Fatal("the file was saved before the property was submitted")
	}
	h.press("ctrl+s")
	if got := h.get("file", rec.ID).StringProp("sprint"); got != "Winter" {
		t.Errorf("sprint = %q, want Winter (status %q)", got, h.a.ui.statusMsg)
	}
}

// In the editorial layout e turns a yes/no property over without a form. That saves the file too.
func TestTurningOverAPropertyOfAnUntrackedFileSavesIt(t *testing.T) {
	h := newUI(t)
	h.setSetting(form.LayoutSetting, form.LayoutEditorial)
	path := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(path, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.press("g", "f")
	h.a.hosted.pages[pageFiles].(*files.Page).SetDir(filepath.Dir(path))
	rec, ok := h.a.focusedRecord()
	if !ok || rec.Kind != "file" {
		t.Fatalf("focused record = %+v, want the file", rec)
	}
	h.a.executeActionForTarget("record.show", nil, rec, true)
	property := func() string { f, _ := h.a.hostedFacts(); return f.Extra["property"] }
	for i := 0; i < 80 && property() != "marked"; i++ {
		h.press("j")
	}
	if property() != "marked" {
		t.Fatalf("the cursor never came to marked, it is on %q\n%s", property(), h.screen())
	}
	if _, err := h.st.Get(context.Background(), rec.Ref()); err == nil {
		t.Fatal("the file was saved by only looking at it")
	}
	h.press("e")
	if !h.get("file", rec.ID).BoolProp("marked") {
		t.Errorf("marked is not on (status %q)", h.a.ui.statusMsg)
	}
}
