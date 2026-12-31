package files

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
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

func TestViewportMatchesPaintedWindowAcrossAllPrototypes(t *testing.T) {
	root := t.TempDir()
	for i := range 25 {
		name := filepath.Join(root, "file-"+string(rune('a'+i/10))+string(rune('0'+i%10))+".txt")
		if err := os.WriteFile(name, []byte("hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	p := newTestPage(t, root)
	pal := render.DefaultPalette()

	const w, h = 120, 16
	for idx := range len(prototypes) {
		p.Do(page.Command{Name: "proto_" + prototypes[idx].num}, nil)
		p.Do(page.Select{Index: 20}, nil)
		p.Do(page.Settle{W: w, H: h}, nil)
		f := p.Facts(nil)
		if !f.Cursor.HasViewport {
			t.Fatalf("proto %s missing HasViewport", p.PrototypeID())
		}
		if f.Cursor.ViewTop <= 0 || f.Cursor.ViewTop > f.Cursor.At || f.Cursor.At > f.Cursor.ViewBottom || f.Cursor.ViewBottom >= f.Cursor.Size {
			t.Fatalf("proto %s invalid scrolled viewport (%d..%d at=%d size=%d)",
				p.PrototypeID(), f.Cursor.ViewTop, f.Cursor.ViewBottom, f.Cursor.At, f.Cursor.Size)
		}

		// Draw and verify the items at ViewTop and ViewBottom are painted.
		scr := render.NewScreen(w, h)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, nil)
		var out strings.Builder
		for y := range h {
			for x := range w {
				out.WriteRune(scr.CellAt(x, y).Rune)
			}
			out.WriteByte('\n')
		}
		frame := out.String()
		items := p.items()
		topName := items[f.Cursor.ViewTop].name
		botName := items[f.Cursor.ViewBottom].name
		if !strings.Contains(frame, topName) || !strings.Contains(frame, botName) {
			t.Errorf("proto %s viewport (%d..%d) did not paint %q and %q",
				p.PrototypeID(), f.Cursor.ViewTop, f.Cursor.ViewBottom, topName, botName)
		}

		// Pressing H (Select ViewTop) must NOT shift the viewport!
		p.Do(page.Select{Index: f.Cursor.ViewTop}, nil)
		p.Do(page.Settle{W: w, H: h}, nil)
		f2 := p.Facts(nil)
		if f2.Cursor.ViewTop != f.Cursor.ViewTop || f2.Cursor.ViewBottom != f.Cursor.ViewBottom {
			t.Errorf("proto %s H shifted viewport from (%d..%d) to (%d..%d)",
				p.PrototypeID(), f.Cursor.ViewTop, f.Cursor.ViewBottom, f2.Cursor.ViewTop, f2.Cursor.ViewBottom)
		}
	}
}

func TestJumpRootInTreePrototype(t *testing.T) {
	root := setupTestTree(t)
	p := newTestPage(t, root)
	p.Do(page.Command{Name: "proto_3"}, nil) // protoTree
	// Expand alpha and alpha/nested.
	p.Do(page.Command{Name: "enter"}, nil) // expands alpha
	p.Do(page.Select{Index: 1}, nil)       // nested (inside alpha)
	p.Do(page.Command{Name: "enter"}, nil) // expands nested
	// Tree items: alpha(0,d0), nested(1,d1), deep.go(2,d2), guide.md(3,d1), beta(4,d0), main.go(5,d0), README.md(6,d0)
	// Start on deep.go (depth 2).
	p.Do(page.Select{Index: 2}, nil)
	if filepath.Base(p.FocusedPath()) != "deep.go" {
		t.Fatalf("expected deep.go at index 2, got %s", p.FocusedPath())
	}
	// { jumps up to enclosing root alpha.
	p.Do(page.JumpRoot{Delta: -1}, nil)
	if filepath.Base(p.FocusedPath()) != "alpha" {
		t.Fatalf("{ from deep.go = %s, want alpha", p.FocusedPath())
	}
	// { at first root clamps at alpha.
	p.Do(page.JumpRoot{Delta: -1}, nil)
	if filepath.Base(p.FocusedPath()) != "alpha" {
		t.Fatalf("{ at alpha = %s, want alpha", p.FocusedPath())
	}
	// } from alpha skips nested/deep.go/guide.md and lands on beta.
	p.Do(page.JumpRoot{Delta: 1}, nil)
	if filepath.Base(p.FocusedPath()) != "beta" {
		t.Fatalf("} from alpha = %s, want beta", p.FocusedPath())
	}
	// 2} from beta jumps 2 roots forward to README.md (or last root), clamping cleanly.
	p.Do(page.JumpRoot{Delta: 2}, nil)
	lastRoot := p.FocusedPath()
	p.Do(page.JumpRoot{Delta: 5}, nil)
	if p.FocusedPath() != lastRoot {
		t.Fatalf("5} past end moved from %s to %s", lastRoot, p.FocusedPath())
	}
	// From deep.go, } jumps to beta.
	p.Do(page.Select{Index: 2}, nil)
	p.Do(page.JumpRoot{Delta: 1}, nil)
	if filepath.Base(p.FocusedPath()) != "beta" {
		t.Fatalf("} from deep.go = %s, want beta", p.FocusedPath())
	}
}

func TestClickRowsRegionsAndPrototypeTabs(t *testing.T) {
	root := setupTestTree(t)
	p := newTestPage(t, root)
	pal := render.DefaultPalette()

	const w, h = 120, 24
	p.Do(page.Settle{W: w, H: h}, nil)
	sc := render.NewScreen(w, h)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, nil)

	var itemHit, previewRegion, gridTab render.HitZone
	for y := range h {
		for x := range w {
			hz, ok := sc.HitAt(x, y)
			if !ok {
				continue
			}
			if hz.Kind == "row" && hz.ID == "item" && hz.Index == 2 && itemHit.Kind == "" {
				itemHit = hz
			}
			if hz.Kind == "region" && hz.ID == "preview" && previewRegion.Kind == "" {
				previewRegion = hz
			}
			if hz.Kind == "tab" && hz.ID == "grid" && gridTab.Kind == "" {
				gridTab = hz
			}
		}
	}
	if itemHit.Kind == "" || previewRegion.Kind == "" || gridTab.Kind == "" {
		t.Fatalf("missing hits: item=%+v preview=%+v gridTab=%+v", itemHit, previewRegion, gridTab)
	}

	// Clicking preview switches focus region; clicking item row switches back to list and selects row 2.
	p.Do(page.Click{Kind: previewRegion.Kind, ID: previewRegion.ID}, nil)
	if got := p.Facts(nil).Extra["focus"]; got != "preview" {
		t.Fatalf("after clicking preview region: focus=%q, want preview", got)
	}
	p.Do(page.Click{Kind: itemHit.Kind, ID: itemHit.ID, Index: itemHit.Index}, nil)
	if f := p.Facts(nil); f.Extra["focus"] != "list" || f.Cursor.At != 2 {
		t.Fatalf("after clicking row 2: focus=%q at=%d, want list/2", f.Extra["focus"], f.Cursor.At)
	}

	// Clicking grid prototype tab switches prototype to grid and paints clickable card tiles.
	p.Do(page.Click{Kind: gridTab.Kind, ID: gridTab.ID, Index: gridTab.Index}, nil)
	if p.PrototypeID() != "grid" {
		t.Fatalf("after clicking grid tab: proto=%q, want grid", p.PrototypeID())
	}
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, nil)
	var cardHit render.HitZone
	for y := range h {
		for x := range w {
			if hz, ok := sc.HitAt(x, y); ok && hz.Kind == "row" && hz.ID == "item" && hz.Index == 1 {
				cardHit = hz
				break
			}
		}
	}
	if cardHit.Kind != "row" {
		t.Fatal("grid prototype missing clickable card hit zone for index 1")
	}
	p.Do(page.Click{Kind: cardHit.Kind, ID: cardHit.ID, Index: cardHit.Index}, nil)
	if got := p.Facts(nil).Cursor.At; got != 1 {
		t.Fatalf("after clicking grid card 1: at=%d, want 1", got)
	}
}

func TestFilesExposesNestedNavAndHandlesEscCommand(t *testing.T) {
	root := setupTestTree(t)
	p := newTestPage(t, root)
	if f := p.Facts(nil); f.Extra["nestedNav"] != "true" {
		t.Fatalf("full files page nestedNav = %q, want true", f.Extra["nestedNav"])
	}
	effs := p.Do(page.Command{Name: "esc"}, nil)
	if len(effs) != 1 {
		t.Fatalf("esc effects = %#v, want [page.Back{}]", effs)
	}
	if _, ok := effs[0].(page.Back); !ok {
		t.Fatalf("esc effect = %T, want page.Back", effs[0])
	}
}
