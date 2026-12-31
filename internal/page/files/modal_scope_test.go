package files

import (
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type fakeSnap struct {
	records  map[string][]domain.Record
	byRef    map[domain.Ref]domain.Record
	flags    map[string]bool
	projects map[domain.Ref][]domain.Record
}

func newFakeSnap() *fakeSnap {
	return &fakeSnap{
		records:  map[string][]domain.Record{},
		byRef:    map[domain.Ref]domain.Record{},
		flags:    map[string]bool{"ui.scope_enabled": true},
		projects: map[domain.Ref][]domain.Record{},
	}
}

func (f *fakeSnap) add(rec domain.Record) {
	f.records[rec.Kind] = append(f.records[rec.Kind], rec)
	f.byRef[rec.Ref()] = rec
}

func (f *fakeSnap) setSetting(id string, value any) {
	rec := domain.Record{Kind: "setting", ID: id, Props: map[string]any{"value": value}}
	list := f.records["setting"]
	for i := range list {
		if list[i].ID == id {
			list[i] = rec
			f.byRef[rec.Ref()] = rec
			return
		}
	}
	f.add(rec)
}

func (f *fakeSnap) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values(f.records[kind])
}
func (f *fakeSnap) Record(ref domain.Ref) (domain.Record, bool) {
	r, ok := f.byRef[ref]
	return r, ok
}
func (f *fakeSnap) Latest(kind string, limit int) []domain.Record {
	list := f.records[kind]
	if limit > 0 && len(list) > limit {
		return list[:limit]
	}
	return list
}
func (f *fakeSnap) Find(string, string) []domain.Record          { return nil }
func (f *fakeSnap) Schemas() []domain.NounSchema                 { return nil }
func (f *fakeSnap) Count(kind string) int                        { return len(f.records[kind]) }
func (f *fakeSnap) Text(rec domain.Record, prop string) string   { return rec.StringProp(prop) }
func (f *fakeSnap) Current(ref domain.Ref) (domain.Record, bool) { return f.Record(ref) }
func (f *fakeSnap) Style(string) (string, string)                { return "▪", "cyan" }
func (f *fakeSnap) LivePanes() iter.Seq[domain.Record]           { return slices.Values([]domain.Record(nil)) }
func (f *fakeSnap) Workspace(string) []page.Pane                 { return nil }
func (f *fakeSnap) PaneLayout() string                           { return "grid" }
func (f *fakeSnap) Artifacts(string, string) []domain.Record     { return nil }
func (f *fakeSnap) Starred(domain.Record) bool                   { return false }
func (f *fakeSnap) Now() time.Time                               { return time.Now() }
func (f *fakeSnap) TaskTitle(string) string                      { return "" }
func (f *fakeSnap) PaneTitle(string) string                      { return "" }
func (f *fakeSnap) ProjectTitle(domain.Record) string            { return "" }
func (f *fakeSnap) ProjectMark(domain.Record) page.ProjectMark {
	return page.ProjectMark{Title: "NO PROJECT", Color: render.DefaultPalette().NoProject}
}
func (f *fakeSnap) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{}
}
func (f *fakeSnap) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }
func (f *fakeSnap) Pages() iter.Seq2[string, string]   { return func(func(string, string) bool) {} }
func (f *fakeSnap) Search() string                     { return "" }
func (f *fakeSnap) Flag(setting string, fallback bool) bool {
	if v, ok := f.flags[setting]; ok {
		return v
	}
	return fallback
}
func (f *fakeSnap) StepRecords(domain.Record) []domain.Record { return nil }
func (f *fakeSnap) Steps(domain.Record) []page.Step           { return nil }
func (f *fakeSnap) Run(domain.Record) page.RunInfo            { return page.RunInfo{} }
func (f *fakeSnap) FilterMode(string) domain.FilterModeSpec   { return domain.DefaultFilterModes()[0] }
func (f *fakeSnap) RecentLines(string, int) []string          { return nil }
func (f *fakeSnap) ChildPanes(string) []domain.Record         { return nil }
func (f *fakeSnap) PaneAlive(string) bool                     { return false }
func (f *fakeSnap) AlivePanes() []string                      { return nil }
func (f *fakeSnap) RecordsVersion(string) int64               { return 0 }
func (f *fakeSnap) PaneLatestTurn(string) time.Time           { return time.Time{} }
func (f *fakeSnap) LinkedTasks(domain.Ref) []string           { return nil }
func (f *fakeSnap) TrackedTasks(domain.Ref) []string          { return nil }
func (f *fakeSnap) Relations(string) []domain.Relation        { return nil }
func (f *fakeSnap) Replying() (domain.Ref, bool)              { return domain.Ref{}, false }
func (f *fakeSnap) Version() int64                            { return 1 }
func (f *fakeSnap) Epoch() int64                              { return 1 }
func (f *fakeSnap) Graph(domain.Ref, int) page.Graph          { return page.Graph{} }
func (f *fakeSnap) Label(ref domain.Ref) string               { return ref.ID }
func (f *fakeSnap) Projects(ref domain.Ref) []domain.Record   { return f.projects[ref] }
func (f *fakeSnap) MainSize() (int, int, int)                 { return 120, 32, 120 }
func (f *fakeSnap) TaskTree() []domain.Record                 { return nil }

func screenText(scr *render.Screen, w, h int) string {
	var out strings.Builder
	for y := range h {
		for x := range w {
			out.WriteRune(scr.CellAt(x, y).Rune)
		}
		out.WriteByte('\n')
	}
	return out.String()
}

func TestSpecsDefaultViewsAndSettingOverrides(t *testing.T) {
	fullSpec, modalSpec := Specs()
	full := fullSpec.New().(*Page)
	modal := modalSpec.New().(*Page)

	// Built-in defaults: Full Page -> Tree + Inspector ("tree"), Modal -> Dual Commander ("commander").
	if full.PrototypeID() != "tree" {
		t.Fatalf("Specs() full default view = %q, want %q", full.PrototypeID(), "tree")
	}
	if modal.PrototypeID() != "commander" {
		t.Fatalf("Specs() modal default view = %q, want %q", modal.PrototypeID(), "commander")
	}

	// Configured settings override defaults before the user explicitly switches views.
	snap := newFakeSnap()
	snap.setSetting("ui.files_page_default_view", "telescope")
	snap.setSetting("ui.files_modal_default_view", "miller")

	full.Do(page.Settle{W: 120, H: 32}, snap)
	modal.Do(page.Settle{W: 100, H: 28}, snap)

	if full.PrototypeID() != "telescope" {
		t.Fatalf("full page ignored ui.files_page_default_view: got %q, want %q", full.PrototypeID(), "telescope")
	}
	if modal.PrototypeID() != "miller" {
		t.Fatalf("modal ignored ui.files_modal_default_view: got %q, want %q", modal.PrototypeID(), "miller")
	}

	// Explicit user view switch sticks across future Settle calls.
	modal.Do(page.Command{Name: "proto_5"}, snap)
	modal.Do(page.Settle{W: 100, H: 28}, snap)
	if modal.PrototypeID() != "grid" {
		t.Fatalf("manual modal view switch overwritten on settle: got %q, want %q", modal.PrototypeID(), "grid")
	}
}

func TestSpecsSharedStateAcrossPageAndModal(t *testing.T) {
	root := setupTestTree(t)
	fullSpec, modalSpec := Specs()
	full := fullSpec.New().(*Page)
	modal := modalSpec.New().(*Page)

	alphaDir := filepath.Join(root, "alpha")
	guidePath := filepath.Join(alphaDir, "guide.md")

	// Navigate, focus, mark, and filter on the full page.
	full.SetDir(alphaDir)
	full.Do(page.Settle{W: 120, H: 32}, nil)
	full.Do(page.Select{Index: 1}, nil) // guide.md (after nested/)
	if full.FocusedPath() != guidePath {
		t.Fatalf("full focused = %s, want %s", full.FocusedPath(), guidePath)
	}
	full.Do(page.Command{Name: "mark"}, nil)
	full.Do(page.Search{Rune: 'g'}, nil)
	full.Do(page.Search{Rune: 'u'}, nil)

	// Opening the modal sees identical dir, focus, marks, and filter while keeping its own view ("commander").
	modal.Do(page.Show{}, nil)
	modal.Do(page.Settle{W: 100, H: 26}, nil)

	if modal.Dir() != alphaDir {
		t.Errorf("modal dir = %s, want %s", modal.Dir(), alphaDir)
	}
	if modal.FocusedPath() != guidePath {
		t.Errorf("modal focused = %s, want %s", modal.FocusedPath(), guidePath)
	}
	if !slices.Equal(modal.MarkedPaths(), []string{guidePath}) {
		t.Errorf("modal marks = %v, want [%s]", modal.MarkedPaths(), guidePath)
	}
	if got := modal.Facts(nil).Search.Text; got != "gu" {
		t.Errorf("modal filter = %q, want %q", got, "gu")
	}
	if full.PrototypeID() != "tree" || modal.PrototypeID() != "commander" {
		t.Errorf("expected independent views (tree, commander), got (%s, %s)", full.PrototypeID(), modal.PrototypeID())
	}

	// Clearing filter and navigating in modal updates the shared state seen by full page.
	modal.Do(page.Search{Op: "clear"}, nil)
	modal.Do(page.Command{Name: "up"}, nil)
	if full.Dir() != root {
		t.Errorf("full page did not reflect modal dir change: got %s, want %s", full.Dir(), root)
	}
	if got := full.Facts(nil).Search.Text; got != "" {
		t.Errorf("full page did not reflect modal filter clear: got %q", got)
	}
}

func TestModalEnterPickResultDirNavigationAndClose(t *testing.T) {
	root := setupTestTree(t)
	_, modalSpec := Specs()
	modal := modalSpec.New().(*Page)
	modal.SetDir(root)
	modal.Do(page.Settle{W: 100, H: 26}, nil)

	// Verify modal keys keep esc and 1-5 in Go (q, tab, v, enter, etc. route via dialog==files in bindings.json).
	hasKey := func(name, mode string) bool {
		for _, k := range modalSpec.Keys {
			if k.Name == name && k.Mode == mode {
				return true
			}
		}
		return false
	}
	for _, k := range []string{"esc", "1", "2", "3", "4", "5"} {
		if !hasKey(k, "normal") {
			t.Errorf("modalSpec.Keys missing normal key %q", k)
		}
	}
	if !hasKey("esc", "insert") {
		t.Errorf("modalSpec.Keys missing insert key %q", "esc")
	}
	if got := modal.Facts(nil).Guards["dialog"]; got != "files" {
		t.Errorf("modal Facts.Guards[dialog] = %q, want files", got)
	}

	// Focused on alpha/ (dir): enter opens alpha/ without Result or Close.
	effs := modal.Do(page.Command{Name: "open"}, nil)
	if modal.Dir() != filepath.Join(root, "alpha") {
		t.Fatalf("enter on dir in modal: dir = %s, want %s", modal.Dir(), filepath.Join(root, "alpha"))
	}
	for _, e := range effs {
		switch e.(type) {
		case page.Result, page.Close:
			t.Fatalf("enter on directory must not emit Result or Close, got %T", e)
		}
	}

	// Move to guide.md (index 1) and press enter -> emits page.Result{Picked} + page.Close{}.
	guidePath := filepath.Join(root, "alpha", "guide.md")
	modal.Do(page.Select{Index: 1}, nil)
	if modal.FocusedPath() != guidePath {
		t.Fatalf("expected guide.md focused, got %s", modal.FocusedPath())
	}
	effs = modal.Do(page.Command{Name: "open"}, nil)
	var picked *Picked
	var closed bool
	for _, e := range effs {
		switch ev := e.(type) {
		case page.Result:
			if v, ok := ev.Value.(Picked); ok {
				picked = &v
			}
		case page.Close:
			closed = true
		}
	}
	if picked == nil || picked.Path != guidePath || !slices.Equal(picked.Paths, []string{guidePath}) {
		t.Fatalf("enter on file Result = %+v, want Path=%s Paths=[%s]", picked, guidePath, guidePath)
	}
	if !closed {
		t.Fatalf("enter on file did not emit page.Close{}")
	}

	// Multi-mark in modal: enter returns all marked paths + Close.
	modal.SetDir(root)
	readmePath := filepath.Join(root, "README.md")
	mainPath := filepath.Join(root, "main.go")
	modal.Do(page.Select{Index: 2}, nil) // main.go
	modal.Do(page.Command{Name: "mark"}, nil)
	modal.Do(page.Command{Name: "mark"}, nil) // README.md
	effs = modal.Do(page.Command{Name: "open"}, nil)
	picked = nil
	closed = false
	for _, e := range effs {
		switch ev := e.(type) {
		case page.Result:
			if v, ok := ev.Value.(Picked); ok {
				picked = &v
			}
		case page.Close:
			closed = true
		}
	}
	wantMarked := []string{readmePath, mainPath}
	slices.Sort(wantMarked)
	if picked == nil || !slices.Equal(picked.Paths, wantMarked) || !closed {
		t.Fatalf("multi-mark enter Result=%+v closed=%v, want Paths=%v closed=true", picked, closed, wantMarked)
	}

	// esc and q both emit page.Close{}.
	for _, cmd := range []string{"escape", "close"} {
		effs = modal.Do(page.Command{Name: cmd}, nil)
		foundClose := false
		for _, e := range effs {
			if _, ok := e.(page.Close); ok {
				foundClose = true
			}
		}
		if !foundClose {
			t.Errorf("modal command %q did not emit page.Close{}", cmd)
		}
	}

	// Switching views with tab/v/1-5 works in modal.
	modal.Do(page.Command{Name: "proto_2"}, nil)
	if modal.PrototypeID() != "telescope" {
		t.Errorf("modal proto_2 = %q, want telescope", modal.PrototypeID())
	}
	modal.Do(page.Command{Name: "proto_next"}, nil)
	if modal.PrototypeID() != "tree" {
		t.Errorf("modal proto_next from telescope = %q, want tree", modal.PrototypeID())
	}
}

func TestActiveScopeBadgeNonFocusAndRootAlignment(t *testing.T) {
	projDir := setupTestTree(t)
	otherDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(otherDir, "other.txt"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	snap := newFakeSnap()
	snap.add(domain.Record{
		Kind: "project",
		ID:   "proj-bright",
		Props: map[string]any{
			"title": "Mabuchii Core",
			"cwd":   projDir,
		},
	})
	snap.add(domain.Record{
		Kind: "scope",
		ID:   "scope-bright",
		Props: map[string]any{
			"title":      "Mabuchii Work",
			"icon":       "◎",
			"color":      "violet",
			"projectIds": []string{"proj-bright"},
		},
	})
	snap.setSetting("scope.active", "scope-bright")

	fullSpec, modalSpec := Specs()
	full := fullSpec.New().(*Page)
	modal := modalSpec.New().(*Page)

	// Default root aligns automatically to the scoped project's cwd.
	full.Do(page.Settle{W: 120, H: 30}, snap)
	if full.Dir() != projDir {
		t.Fatalf("scoped default root = %s, want %s", full.Dir(), projDir)
	}
	if full.Facts(snap).Extra["hasScopeRoot"] != "true" {
		t.Fatalf("expected Extra[hasScopeRoot]=true when scope binds project cwd")
	}

	// Manual navigation away persists across subsequent Settle of the same scope,
	// and go_scope_root jumps cleanly back to the scoped project's directory.
	full.SetDir(otherDir)
	full.Do(page.Settle{W: 120, H: 30}, snap)
	if full.Dir() != otherDir {
		t.Fatalf("manual dir overwritten by same-scope settle: got %s, want %s", full.Dir(), otherDir)
	}
	full.Do(page.Command{Name: "go_scope_root"}, snap)
	if full.Dir() != projDir {
		t.Fatalf("go_scope_root did not jump to scoped project root: got %s, want %s", full.Dir(), projDir)
	}

	// Render both Full Page and Modal and verify Scope chip appears and NEVER uses pal.Focus!
	pal := render.DefaultPalette()
	for _, tc := range []struct {
		name      string
		p         *Page
		w, h      int
		headerRow int
		wantBadge string
	}{
		{"full", full, 120, 30, 0, "Mabuchii Work"},
		{"modal", modal, 100, 26, 1, "Mabuchii Work"},
	} {
		tc.p.Do(page.Settle{W: tc.w, H: tc.h}, snap)
		scr := render.NewScreen(tc.w, tc.h)
		tc.p.Draw(page.Canvas{
			Screen:  scr,
			Area:    render.Rect{X: 0, Y: 0, W: tc.w, H: tc.h},
			Palette: pal,
			Live:    true,
		}, snap)
		frame := screenText(scr, tc.w, tc.h)
		if !strings.Contains(frame, tc.wantBadge) {
			t.Fatalf("%s frame missing active scope chip %q:\n%s", tc.name, tc.wantBadge, frame)
		}
		if tc.name == "modal" && !strings.Contains(frame, "FILE PICKER") {
			t.Errorf("modal frame missing FILE PICKER header badge:\n%s", frame)
		}
		// Inspect the exact cells of the scope chip on headerRow: BG and FG must NEVER be pal.Focus.
		var rowRunes []rune
		for x := range tc.w {
			rowRunes = append(rowRunes, scr.CellAt(x, tc.headerRow).Rune)
		}
		rowStr := string(rowRunes)
		idx := strings.Index(rowStr, tc.wantBadge)
		if idx < 0 {
			t.Fatalf("%s header row %d missing %q: %q", tc.name, tc.headerRow, tc.wantBadge, rowStr)
		}
		colStart := len([]rune(rowStr[:idx]))
		colEnd := colStart + len([]rune(tc.wantBadge))
		for x := colStart; x < colEnd; x++ {
			cell := scr.CellAt(x, tc.headerRow)
			if cell.BG == pal.Focus || cell.FG == pal.Focus {
				t.Errorf("%s scope chip cell at (%d,%d) uses exclusive pal.Focus (FG=%v BG=%v)",
					tc.name, x, tc.headerRow, cell.FG, cell.BG)
			}
			if cell.BG.IsDefault() {
				t.Errorf("%s scope chip cell at (%d,%d) missing badge background color", tc.name, x, tc.headerRow)
			}
		}
	}

	// Task cwd fallback + safe fallback when scope has an invalid/missing path.
	taskDir := t.TempDir()
	snapTask := newFakeSnap()
	snapTask.add(domain.Record{
		Kind: "task",
		ID:   "task-1",
		Props: map[string]any{
			"title": "Scoped Task",
			"cwd":   taskDir,
		},
	})
	snapTask.add(domain.Record{
		Kind: "scope",
		ID:   "scope-task",
		Props: map[string]any{
			"title":   "Task Scope",
			"taskIds": []string{"task-1"},
		},
	})
	snapTask.setSetting("scope.active", "scope-task")
	full.Do(page.Settle{W: 120, H: 30}, snapTask)
	if full.Dir() != taskDir {
		t.Fatalf("task-scoped root = %s, want %s", full.Dir(), taskDir)
	}

	// Non-existent path in scope falls back safely to current directory.
	snapMissing := newFakeSnap()
	snapMissing.add(domain.Record{
		Kind: "project",
		ID:   "proj-missing",
		Props: map[string]any{
			"title": "Ghost Project",
			"cwd":   filepath.Join(otherDir, "does-not-exist-anywhere"),
		},
	})
	snapMissing.add(domain.Record{
		Kind: "scope",
		ID:   "scope-missing",
		Props: map[string]any{
			"title":      "Ghost Scope",
			"projectIds": []string{"proj-missing"},
		},
	})
	snapMissing.setSetting("scope.active", "scope-missing")
	full.Do(page.Settle{W: 120, H: 30}, snapMissing)
	if full.Dir() != taskDir {
		t.Fatalf("missing scope cwd should keep current dir %s, got %s", taskDir, full.Dir())
	}
}
