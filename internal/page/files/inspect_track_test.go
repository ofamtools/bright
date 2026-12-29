package files

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestFocusedRecordExposesFullPathDirnameBasenameAcrossViews(t *testing.T) {
	root := setupTestTree(t)
	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	p.SetDir(root)
	p.Do(page.Settle{W: 120, H: 32}, nil)

	// Default first item is alpha/ (directory).
	f := p.Facts(nil)
	if !f.HasFocused {
		t.Fatal("expected Facts.HasFocused=true on focused directory")
	}
	if f.Focused.Kind != "dir" || f.Focused.ID != domain.DirRecordID(filepath.Join(root, "alpha")) {
		t.Fatalf("focused dir ref = %s, want dir:%s", f.Focused.Ref(), domain.DirRecordID(filepath.Join(root, "alpha")))
	}
	if f.Focused.StringProp("path") != filepath.Clean(filepath.Join(root, "alpha")) ||
		f.Focused.StringProp("dirname") != filepath.Clean(root) ||
		f.Focused.StringProp("basename") != "alpha" {
		t.Fatalf("focused dir props = %+v", f.Focused.Props)
	}

	// Move to main.go (index 2: alpha, beta, main.go, README.md).
	p.Do(page.Select{Index: 2}, nil)
	mainPath := filepath.Clean(filepath.Join(root, "main.go"))
	f = p.Facts(nil)
	if !f.HasFocused || f.Focused.Kind != "file" || f.Focused.ID != domain.FileRecordID(mainPath) {
		t.Fatalf("focused file ref = %s (has=%v), want file:%s", f.Focused.Ref(), f.HasFocused, domain.FileRecordID(mainPath))
	}
	if f.Focused.StringProp("path") != mainPath ||
		f.Focused.StringProp("dirname") != filepath.Clean(root) ||
		f.Focused.StringProp("basename") != "main.go" ||
		f.Focused.StringProp("ext") != ".go" {
		t.Fatalf("focused file props = %+v", f.Focused.Props)
	}

	// Tree Inspector card renders basename, dirname, full path, and quick action hints.
	scr := render.NewScreen(120, 32)
	p.Draw(page.Canvas{
		Screen:  scr,
		Area:    render.Rect{W: 120, H: 32},
		Palette: render.DefaultPalette(),
		Live:    true,
	}, nil)
	frame := screenText(scr, 120, 32)
	for _, want := range []string{"main.go", "dir", "path", "o mabuchii", "O OS", "r reveal"} {
		if !strings.Contains(frame, want) {
			t.Errorf("Tree Inspector frame missing %q:\n%s", want, frame)
		}
	}
}

func TestMarkingTracksFilesAndDirsViaStoreAndSyncsFromSnapshot(t *testing.T) {
	root := setupTestTree(t)
	alphaDir := filepath.Clean(filepath.Join(root, "alpha"))
	mainPath := filepath.Clean(filepath.Join(root, "main.go"))

	snap := newFakeSnap()
	snap.flags["files.track_marks"] = true
	// Pre-existing marked file from an earlier session.
	snap.add(domain.Record{
		Kind: "file",
		ID:   domain.FileRecordID(mainPath),
		Props: map[string]any{
			"title":    "main.go",
			"path":     mainPath,
			"dirname":  filepath.Clean(root),
			"basename": "main.go",
			"marked":   true,
		},
	})

	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	p.SetDir(root)
	p.Do(page.Settle{W: 120, H: 32}, snap)

	// Persisted mark from store is synced automatically on Settle.
	if !slices.Equal(p.MarkedPaths(), []string{mainPath}) {
		t.Fatalf("expected persisted mark [%s] synced, got %v", mainPath, p.MarkedPaths())
	}

	// Mark alpha/ directory -> emits dir.track with marked=true.
	effs := p.Do(page.Command{Name: "mark"}, snap)
	var ranDirTrack bool
	for _, e := range effs {
		if run, ok := e.(page.Run); ok && run.Action == "dir.track" {
			if run.Args["path"] == alphaDir && run.Args["marked"] == true {
				ranDirTrack = true
			}
		}
	}
	if !ranDirTrack {
		t.Fatalf("expected dir.track(marked=true) effect for %s, got %#v", alphaDir, effs)
	}

	// Opt-out via files.track_marks=false keeps local mark without emitting file.track/dir.track.
	snap.flags["files.track_marks"] = false
	effs = p.Do(page.Command{Name: "mark"}, snap) // beta/
	for _, e := range effs {
		if run, ok := e.(page.Run); ok && (run.Action == "file.track" || run.Action == "dir.track") {
			t.Fatalf("unexpected tracking effect when files.track_marks=false: %#v", run)
		}
	}
}
