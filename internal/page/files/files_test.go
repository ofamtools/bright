package files

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"bright/internal/page"
	"bright/internal/render"
)

func setupTestTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, "alpha", "nested"), 0o755))
	must(os.MkdirAll(filepath.Join(root, "beta"), 0o755))
	must(os.WriteFile(filepath.Join(root, "alpha", "guide.md"), []byte("# Guide\nline 2\nline 3\n"), 0o644))
	must(os.WriteFile(filepath.Join(root, "alpha", "nested", "deep.go"), []byte("package nested\nfunc Deep() {}\n"), 0o644))
	must(os.WriteFile(filepath.Join(root, "beta", "notes.txt"), []byte("hello beta\n"), 0o644))
	must(os.WriteFile(filepath.Join(root, "README.md"), []byte("# Root Readme\nwelcome\n"), 0o644))
	must(os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\nfunc main() {}\n"), 0o644))
	must(os.WriteFile(filepath.Join(root, ".secret"), []byte("hidden\n"), 0o644))
	return root
}

func newTestPage(t *testing.T, dir string) *Page {
	t.Helper()
	spec := Spec()
	p := spec.New().(*Page)
	p.SetDir(dir)
	p.Do(page.Settle{W: 120, H: 32}, nil)
	return p
}

func TestStateCarriesOverAcrossAllFivePrototypes(t *testing.T) {
	root := setupTestTree(t)
	p := newTestPage(t, root)

	// Navigate into alpha, focus guide.md, mark it, toggle hidden & sort, and apply a search query.
	alphaDir := filepath.Join(root, "alpha")
	p.SetDir(alphaDir)
	guidePath := filepath.Join(alphaDir, "guide.md")

	// Move to guide.md (after nested/ dir) and mark it.
	p.Do(page.Select{Index: 1}, nil)
	if p.FocusedPath() != guidePath {
		t.Fatalf("expected focused %s, got %s", guidePath, p.FocusedPath())
	}
	p.Do(page.Command{Name: "mark"}, nil)
	p.Do(page.Command{Name: "toggle_hidden"}, nil)
	p.Do(page.Command{Name: "cycle_sort"}, nil)
	p.Do(page.Search{Rune: 'g'}, nil)
	p.Do(page.Search{Rune: 'u'}, nil)

	wantDir := p.Dir()
	wantFocused := p.FocusedPath()
	wantMarked := p.MarkedPaths()
	wantSearch := p.Facts(nil).Search.Text
	if wantFocused != guidePath || len(wantMarked) != 1 || wantMarked[0] != guidePath || wantSearch != "gu" {
		t.Fatalf("unexpected initial state: dir=%s focused=%s marked=%v search=%q", wantDir, wantFocused, wantMarked, wantSearch)
	}

	// Cycle through all 5 prototypes and back to Miller: every data point must carry over intact!
	seen := map[string]bool{p.PrototypeID(): true}
	for i := 0; i < len(prototypes); i++ {
		p.Do(page.Command{Name: "proto_next"}, nil)
		p.Do(page.Settle{W: 120, H: 32}, nil)
		seen[p.PrototypeID()] = true

		if p.Dir() != wantDir {
			t.Errorf("proto %s lost dir: got %s, want %s", p.PrototypeID(), p.Dir(), wantDir)
		}
		if p.FocusedPath() != wantFocused {
			t.Errorf("proto %s lost focusedPath: got %s, want %s", p.PrototypeID(), p.FocusedPath(), wantFocused)
		}
		if !slices.Equal(p.MarkedPaths(), wantMarked) {
			t.Errorf("proto %s lost marked paths: got %v, want %v", p.PrototypeID(), p.MarkedPaths(), wantMarked)
		}
		if got := p.Facts(nil).Search.Text; got != wantSearch {
			t.Errorf("proto %s lost search query: got %q, want %q", p.PrototypeID(), got, wantSearch)
		}
	}
	if len(seen) != len(prototypes) {
		t.Fatalf("expected to cycle through all %d prototypes, saw %v", len(prototypes), seen)
	}
}

func TestNavigateEnterUpAndDirectJumpPrototypes(t *testing.T) {
	root := setupTestTree(t)
	p := newTestPage(t, root)

	// First entry is alpha/ (dirs sorted first). Enter it.
	p.Do(page.Command{Name: "enter"}, nil)
	if p.Dir() != filepath.Join(root, "alpha") {
		t.Fatalf("expected to enter alpha, got %s", p.Dir())
	}

	// Go up restores cursor onto alpha/.
	p.Do(page.Command{Name: "up"}, nil)
	if p.Dir() != root {
		t.Fatalf("expected parent %s, got %s", root, p.Dir())
	}
	if p.FocusedPath() != filepath.Join(root, "alpha") {
		t.Fatalf("expected cursor restored to alpha, got %s", p.FocusedPath())
	}

	// Direct jump keys 1..5 switch prototypes and keep focused path.
	for i, cmd := range []string{"proto_5", "proto_3", "proto_2", "proto_4", "proto_1"} {
		p.Do(page.Command{Name: cmd}, nil)
		if p.FocusedPath() != filepath.Join(root, "alpha") {
			t.Fatalf("step %d (%s) lost focus: got %s", i, cmd, p.FocusedPath())
		}
	}
	if p.PrototypeID() != "miller" {
		t.Fatalf("expected proto_1 to select miller, got %s", p.PrototypeID())
	}
}

func TestDrawAllFivePrototypesWideAndNarrow(t *testing.T) {
	root := setupTestTree(t)
	p := newTestPage(t, root)
	p.Do(page.Command{Name: "mark"}, nil) // mark alpha so basket/gutters render
	pal := render.DefaultPalette()

	for _, size := range []struct{ w, h int }{{130, 34}, {64, 18}} {
		for idx := 0; idx < len(prototypes); idx++ {
			p.Do(page.Command{Name: "proto_next"}, nil)
			p.Do(page.Settle{W: size.w, H: size.h}, nil)
			scr := render.NewScreen(size.w, size.h)
			p.Draw(page.Canvas{
				Screen:  scr,
				Area:    render.Rect{X: 0, Y: 0, W: size.w, H: size.h},
				Palette: pal,
				Live:    true,
			}, nil)
			var out strings.Builder
			for y := 0; y < size.h; y++ {
				for x := 0; x < size.w; x++ {
					out.WriteRune(scr.CellAt(x, y).Rune)
				}
				out.WriteByte('\n')
			}
			frame := out.String()
			if !strings.Contains(frame, "alpha") {
				t.Errorf("proto %s (%dx%d) missing 'alpha' in rendered frame", p.PrototypeID(), size.w, size.h)
			}
		}
	}
}
