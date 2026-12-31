package agents

import (
	"encoding/json"
	"iter"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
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
func (w sideDockWorld) Search() string                           { return "" }
func (w sideDockWorld) Version() int64                           { return 0 }
func (w sideDockWorld) Epoch() int64                             { return 0 }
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
	if name == domain.NestedPaneNavSetting {
		return false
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
	for _, want := range []string{"ACTIVE PANES (2)", "Companion Shell", "Editor · nvim", "shell·zsh", "shell·nvim", "$ git status -s", "NORMAL main.go", "★"} {
		if !strings.Contains(full, want) {
			t.Fatalf("dock output missing %q:\n%s", want, full)
		}
	}
	// Unfocused dock must NEVER paint pal.Focus or pal.FocusBg.
	for y := 21; y < 24; y++ {
		if rowHasFocusColor(sc, y, 96-sidebarW, pal) {
			t.Fatalf("unfocused side dock row %d must never use Focus colors", y)
		}
	}

	// D (visibility) and alt+d (scope) live in minor.page.agents; verify Facts.Guards exposes focus.
	if f := p.Facts(s); f.Guards["focus"] != "terminals" {
		t.Fatalf("expected focus=terminals in Facts.Guards for minor.page.agents D/alt+d, got %v", f.Guards)
	}

	effs := p.Do(ToggleSideDock(), s)
	if len(effs) == 0 {
		t.Fatalf("expected status effect on ToggleSideDock")
	}
	scHidden, termsHidden := draw(p, s, 96, 24)
	if termsHidden[0].Area.H != 20 {
		t.Fatalf("hiding side dock must restore full terminal height (H=20), got %+v", termsHidden[0].Area)
	}
	if strings.Contains(screenLines(scHidden), "ACTIVE PANES (2)") {
		t.Fatalf("hidden dock must not render ACTIVE PANES panel")
	}
	if !strings.Contains(renderAgentsRow(scHidden, 0), "DOCK HIDDEN (2 · D)") {
		t.Fatalf("expected DOCK HIDDEN badge in top strip, got %q", renderAgentsRow(scHidden, 0))
	}

	// Toggle back on with D.
	p.Do(ToggleSideDock(), s)
	scShown, _ := draw(p, s, 96, 24)
	if !strings.Contains(screenLines(scShown), "ACTIVE PANES (2)") {
		t.Fatalf("toggling D again must re-show dock")
	}

	// Opt-out via setting ui.agents_side_dock=false hides dock by default.
	sOff := s
	sOff.flags = map[string]bool{settingSideDock: false}
	pOff := Spec().New()
	scOff, termsOff := draw(pOff, sOff, 96, 24)
	if termsOff[0].Area.H != 20 || strings.Contains(screenLines(scOff), "ACTIVE PANES (2)") {
		t.Fatalf("ui.agents_side_dock=false must hide dock by default, terms=%+v", termsOff)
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

func TestAgentsDockAllActiveDefaultAndScopeSwitching(t *testing.T) {
	s := sideDockWorld{
		layout: "focus",
		panes: []page.Pane{
			makeTestPane("p-main", "Main Agent", "running", "t-1"),
			makeTestPane("p-work", "Worker Pane", "running", "t-2"),
			makeTestPane("p-rev", "Reviewer Pane", "needs_input", "t-2"),
			makeTestPane("p-exit", "Exited Shell", "exited", "t-2"),
			makeTestPane("p-arch", "Archived Pane", "running", "t-2"),
		},
		children: map[string][]domain.Record{
			"p-main": {
				makeChildPane("p-sh", "p-main", "Companion Shell", "shell", "zsh", "idle"),
			},
		},
		stored: map[domain.Ref]domain.Record{
			{Kind: "pane", ID: "p-arch"}: {Kind: "pane", ID: "p-arch", Props: map[string]any{"archived": true}},
		},
		flags: map[string]bool{settingSideDock: true},
	}

	p := Spec().New()
	sc, _ := draw(p, s, 100, 24)
	full := screenLines(sc)
	for _, want := range []string{"ACTIVE PANES (3)", "Worker Pane", "Reviewer Pane", "Companion Shell"} {
		if !strings.Contains(full, want) {
			t.Fatalf("default all_active dock missing %q:\n%s", want, full)
		}
	}
	for _, unwanted := range []string{"Exited Shell", "Archived Pane"} {
		if strings.Contains(full, unwanted) {
			t.Fatalf("default all_active dock must exclude %q:\n%s", unwanted, full)
		}
	}
	if f := p.Facts(s); f.Extra["dockScope"] != dockScopeAll {
		t.Fatalf("default dockScope = %q, want %q", f.Extra["dockScope"], dockScopeAll)
	}

	// Focus dock and verify it selects active workspace panes too.
	p.Do(page.Window{Vertical: true, Step: 1}, s)
	if f := p.Facts(s); f.Extra["focus"] != "side_dock" || f.Focused.ID != "p-work" || f.Cursor.Size != 3 {
		t.Fatalf("expected all_active dock focus on p-work (size 3), got %+v", f)
	}

	// Toggle scope to side_panes via alt+d command: only companion child shell remains.
	if effs := p.Do(ToggleSideDockScope(), s); len(effs) == 0 {
		t.Fatal("expected status effect on ToggleSideDockScope")
	}
	scSide, _ := draw(p, s, 100, 24)
	sideFull := screenLines(scSide)
	if !strings.Contains(sideFull, "SIDE PANES (1)") || !strings.Contains(sideFull, "Companion Shell") {
		t.Fatalf("side_panes scope must show SIDE PANES (1) with Companion Shell:\n%s", sideFull)
	}
	if strings.Contains(sideFull, "Worker Pane") {
		t.Fatalf("side_panes scope must exclude non-child workspace panes:\n%s", sideFull)
	}
	if f := p.Facts(s); f.Extra["dockScope"] != dockScopeChildren || f.Focused.ID != "p-sh" {
		t.Fatalf("expected side_panes dockScope focused on p-sh, got %+v", f)
	}

	// Keep/Resume preserves dock scope override.
	raw, err := json.Marshal(p.(*Page).Keep(s))
	if err != nil {
		t.Fatalf("marshal kept: %v", err)
	}
	pResumed := Spec().New()
	pResumed.(*Page).Resume(raw, s)
	if got := pResumed.Facts(s).Extra["dockScope"]; got != dockScopeChildren {
		t.Fatalf("resumed dockScope = %q, want %q", got, dockScopeChildren)
	}

	// Setting ui.agents_dock_scope=side_panes opts into side panes by default.
	sSetting := s
	sSetting.stored = map[domain.Ref]domain.Record{
		{Kind: "pane", ID: "p-arch"}:            {Kind: "pane", ID: "p-arch", Props: map[string]any{"archived": true}},
		{Kind: "setting", ID: settingDockScope}: {Kind: "setting", ID: settingDockScope, Props: map[string]any{"value": dockScopeChildren}},
	}
	pSetting := Spec().New()
	scSetting, _ := draw(pSetting, sSetting, 100, 24)
	if !strings.Contains(screenLines(scSetting), "SIDE PANES (1)") {
		t.Fatalf("setting ui.agents_dock_scope=side_panes must render SIDE PANES (1):\n%s", screenLines(scSetting))
	}
}
