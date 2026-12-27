package agents

import (
	"iter"
	"slices"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
)

type sideDockWorld struct {
	page.Snapshot
	layout   string
	panes    []page.Pane
	children map[string][]domain.Record
	recent   map[string][]string
	stored   map[domain.Ref]domain.Record
	flags    map[string]bool
	starred  map[string]bool
}

func (sideDockWorld) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (sideDockWorld) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w sideDockWorld) Workspace(taskID string) []page.Pane {
	if taskID == "" {
		return w.panes
	}
	var out []page.Pane
	for _, p := range w.panes {
		if p.Task == taskID {
			out = append(out, p)
		}
	}
	return out
}

func (w sideDockWorld) ChildPanes(paneID string) []domain.Record { return w.children[paneID] }
func (w sideDockWorld) RecentLines(paneID string, n int) []string {
	lines := w.recent[paneID]
	if len(lines) > n {
		return lines[len(lines)-n:]
	}
	return lines
}
func (w sideDockWorld) Record(ref domain.Ref) (domain.Record, bool) {
	rec, ok := w.stored[ref]
	return rec, ok
}
func (w sideDockWorld) Artifacts(string, string) []domain.Record { return nil }
func (w sideDockWorld) PaneLayout() string                       { return w.layout }
func (w sideDockWorld) Records(string) iter.Seq[domain.Record] {
	return slices.Values([]domain.Record(nil))
}
func (w sideDockWorld) Flag(name string, fallback bool) bool {
	if v, ok := w.flags[name]; ok {
		return v
	}
	return fallback
}
func (w sideDockWorld) TaskTitle(id string) string    { return id }
func (w sideDockWorld) Starred(r domain.Record) bool  { return w.starred[r.ID] }
func (w sideDockWorld) Style(string) (string, string) { return "L", "cyan" }
func (w sideDockWorld) ProjectMark(domain.Record) page.ProjectMark {
	return page.ProjectMark{Title: "NO PROJECT", Color: render.DefaultPalette().NoProject}
}

func makeChildPane(id, parentID, title, harness, cmd, status string) domain.Record {
	return domain.Record{
		Kind: "pane",
		ID:   id,
		Props: map[string]any{
			"parentId":  parentID,
			"title":     title,
			"harness":   harness,
			"command":   cmd,
			"runStatus": status,
		},
	}
}

func screenLines(sc *render.Screen) string {
	_, h := sc.Size()
	var sb strings.Builder
	for y := range h {
		sb.WriteString(renderAgentsRow(sc, y))
		sb.WriteByte('\n')
	}
	return sb.String()
}

func TestSideDockRendersChildrenToggleAndOptOut(t *testing.T) {
	pal := render.DefaultPalette()
	s := sideDockWorld{
		layout: "focus",
		panes: []page.Pane{
			makeTestPane("p-main", "Claude Agent", "running", "t-1"),
		},
		children: map[string][]domain.Record{
			"p-main": {
				makeChildPane("p-sh", "p-main", "Companion Shell", "shell", "zsh", "idle"),
				makeChildPane("p-ed", "p-main", "Editor · nvim", "shell", "sh -c nvim", "running"),
			},
		},
		recent: map[string][]string{
			"p-sh": {"$ git status -s"},
			"p-ed": {"NORMAL main.go"},
		},
		starred: map[string]bool{"p-ed": true},
		flags:   map[string]bool{settingSideDock: true},
	}

	p := Spec().New()
	sc, terms := draw(p, s, 96, 24)
	if len(terms) != 1 || terms[0].Pane != "p-main" {
		t.Fatalf("expected main pane p-main, got %+v", terms)
	}
	// Dock takes 3 rows (1 header + 2 child panes) at bottom of body (rows 21..23).
	if terms[0].Area.H != 17 {
		t.Fatalf("expected main terminal height reduced by 3-row side dock (H=17), got %+v", terms[0].Area)
	}
	full := screenLines(sc)
	for _, want := range []string{"SIDE PANES (2)", "Companion Shell", "Editor · nvim", "shell·zsh", "shell·nvim", "$ git status -s", "NORMAL main.go", "★"} {
		if !strings.Contains(full, want) {
			t.Fatalf("side dock output missing %q:\n%s", want, full)
		}
	}
	// Unfocused dock must NEVER paint pal.Focus or pal.FocusBg.
	for y := 21; y < 24; y++ {
		if rowHasFocusColor(sc, y, 96-sidebarW, pal) {
			t.Fatalf("unfocused side dock row %d must never use Focus colors", y)
		}
	}

	// Verify page-local key `D` exists and toggles the side dock off & back on.
	spec := Spec()
	foundD := false
	for _, k := range spec.Keys {
		if k.Name == "D" && k.Mode == "normal" && k.When == "focus!=sidebar" {
			foundD = true
		}
	}
	if !foundD {
		t.Fatalf("expected page-local key D (mode=normal, when=focus!=sidebar) in Spec().Keys")
	}

	effs := p.Do(ToggleSideDock(), s)
	if len(effs) == 0 {
		t.Fatalf("expected status effect on ToggleSideDock")
	}
	scHidden, termsHidden := draw(p, s, 96, 24)
	if termsHidden[0].Area.H != 20 {
		t.Fatalf("hiding side dock must restore full terminal height (H=20), got %+v", termsHidden[0].Area)
	}
	if strings.Contains(screenLines(scHidden), "SIDE PANES (2)") {
		t.Fatalf("hidden side dock must not render SIDE PANES panel")
	}
	if !strings.Contains(renderAgentsRow(scHidden, 0), "DOCK HIDDEN (2 · D)") {
		t.Fatalf("expected DOCK HIDDEN badge in top strip, got %q", renderAgentsRow(scHidden, 0))
	}

	// Toggle back on with D.
	p.Do(ToggleSideDock(), s)
	scShown, _ := draw(p, s, 96, 24)
	if !strings.Contains(screenLines(scShown), "SIDE PANES (2)") {
		t.Fatalf("toggling D again must re-show side dock")
	}

	// Opt-out via setting ui.agents_side_dock=false hides dock by default.
	sOff := s
	sOff.flags = map[string]bool{settingSideDock: false}
	pOff := Spec().New()
	scOff, termsOff := draw(pOff, sOff, 96, 24)
	if termsOff[0].Area.H != 20 || strings.Contains(screenLines(scOff), "SIDE PANES (2)") {
		t.Fatalf("ui.agents_side_dock=false must hide side dock by default, terms=%+v", termsOff)
	}
}

func TestSideDockFocusSelectionMouseAndExclusiveFocusChrome(t *testing.T) {
	pal := render.DefaultPalette()
	s := sideDockWorld{
		layout: "focus",
		panes: []page.Pane{
			makeTestPane("p-main", "Main Agent", "running", ""),
		},
		children: map[string][]domain.Record{
			"p-main": {
				makeChildPane("p-sh", "p-main", "Shell", "shell", "zsh", "idle"),
				makeChildPane("p-ed", "p-main", "Nvim", "shell", "nvim", "running"),
			},
		},
		flags: map[string]bool{settingSideDock: true},
	}

	p := Spec().New()
	// Vertical window motion down focuses the side dock.
	p.Do(page.Window{Vertical: true, Step: 1}, s)
	f := p.Facts(s)
	if f.Extra["focus"] != "side_dock" || f.Focused.ID != "p-sh" || f.Cursor.Size != 2 {
		t.Fatalf("expected focus in side_dock on p-sh, got %+v", f)
	}

	// j / Select(1) moves cursor inside side dock to p-ed.
	p.Do(page.Select{Index: 1}, s)
	f = p.Facts(s)
	if f.Extra["focus"] != "side_dock" || f.Focused.ID != "p-ed" || f.Cursor.At != 1 {
		t.Fatalf("expected side_dock selection p-ed, got %+v", f)
	}

	// Draw: side dock selected row paints Focus rail, while main terminal is unfocused!
	sc, terms := draw(p, s, 80, 24)
	if len(terms) != 1 || terms[0].Focused {
		t.Fatalf("main terminal must not be focused while side_dock has focus: %+v", terms)
	}
	if sc.CellAt(0, 23).Rune != '▌' || sc.CellAt(0, 23).FG != pal.Focus {
		t.Fatalf("selected side dock row must paint exclusive Focus rail, got %+v", sc.CellAt(0, 23))
	}
	if rowHasFocusColor(sc, 22, 80, pal) {
		t.Fatalf("unselected side dock row must not paint Focus colors")
	}

	// Vertical window motion up returns focus to terminals.
	p.Do(page.Window{Vertical: true, Step: -1}, s)
	if f := p.Facts(s); f.Extra["focus"] != "terminals" || f.Focused.ID != "p-main" {
		t.Fatalf("expected ctrl+w k to return focus to terminals, got %+v", f)
	}

	// Clicking a child pane row in the side dock selects and focuses it.
	sc, _ = draw(p, s, 80, 24)
	z, x, y, ok := findHit(sc, "page", "side_dock_pane", "p-ed", 1)
	if !ok {
		t.Fatal("expected side_dock_pane hit zone for p-ed")
	}
	clickZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["focus"] != "side_dock" || f.Focused.ID != "p-ed" {
		t.Fatalf("after clicking side_dock_pane p-ed: got %+v", f)
	}
}

func TestPendingArchivePaneHiddenOnAgents(t *testing.T) {
	s := sideDockWorld{
		layout: "grid",
		panes: []page.Pane{
			makeTestPane("p-1", "Keep", "running", ""),
			makeTestPane("p-2", "Pending", "running", ""),
		},
		stored: map[domain.Ref]domain.Record{
			{Kind: "pane", ID: "p-2"}: {
				Kind:  "pane",
				ID:    "p-2",
				Props: map[string]any{"archived": true, "pendingArchive": true},
			},
		},
	}
	p := Spec().New()
	f := p.Facts(s)
	if f.Cursor.Size != 1 || f.Focused.ID != "p-1" {
		t.Fatalf("pending-archive pane p-2 must be hidden from Agents workspace, got %+v", f)
	}
}
