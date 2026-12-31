package agents

import (
	"iter"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type colorWorld struct {
	page.Snapshot
	panes         []page.Pane
	marks         map[string]page.ProjectMark
	projectColors bool
}

func (colorWorld) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (colorWorld) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w colorWorld) Workspace(string) []page.Pane             { return w.panes }
func (w colorWorld) Artifacts(string, string) []domain.Record { return nil }
func (w colorWorld) PaneLayout() string                       { return "columns" }
func (w colorWorld) Records(string) iter.Seq[domain.Record] {
	return slices.Values([]domain.Record(nil))
}
func (w colorWorld) TaskTitle(id string) string    { return id }
func (w colorWorld) Search() string                { return "" }
func (w colorWorld) Version() int64                { return 0 }
func (w colorWorld) Epoch() int64                  { return 0 }
func (w colorWorld) Starred(domain.Record) bool    { return false }
func (w colorWorld) Style(string) (string, string) { return "L", "cyan" }
func (w colorWorld) Flag(setting string, fallback bool) bool {
	if setting == "ui.project_colors" {
		return w.projectColors
	}
	if setting == domain.NestedPaneNavSetting {
		return false
	}
	return fallback
}
func (w colorWorld) ProjectMark(rec domain.Record) page.ProjectMark {
	if m, ok := w.marks[rec.ID]; ok {
		return m
	}
	return page.ProjectMark{Title: "NO PROJECT", Color: render.DefaultPalette().NoProject}
}

func rowText(sc *render.Screen, y, x0, x1 int) string {
	var b strings.Builder
	for x := x0; x < x1; x++ {
		if r := sc.CellAt(x, y).Rune; r != 0 {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestPaneBorderColorsWithSettingOnAndOff(t *testing.T) {
	pal := render.DefaultPalette()
	panes := []page.Pane{
		{Record: domain.Record{Kind: "pane", ID: "p-bright", Props: map[string]any{"title": "Claude Code", "runStatus": "running"}}},
		{Record: domain.Record{Kind: "pane", ID: "p-other", Props: map[string]any{"title": "antigravity", "runStatus": "idle"}}},
		{Record: domain.Record{Kind: "pane", ID: "p-none", Props: map[string]any{"title": "Interactive Shell", "runStatus": "idle"}}},
	}
	marks := map[string]page.ProjectMark{
		"p-bright": {Title: "bright", Color: pal.Cyan, Assigned: true},
		"p-other":  {Title: "Talk Deck", Color: pal.Violet, Assigned: true},
		"p-none":   {Title: "NO PROJECT", Color: pal.NoProject, Assigned: false},
	}

	// 1. Setting ON (default): focused pane uses heavy border + solid project header + dark text;
	// unfocused panes use project color (or warning orange) for border, header text, and right label.
	wOn := colorWorld{panes: panes, marks: marks, projectColors: true}
	p := Spec().New()
	const w, h = 140, 24
	sc, _ := draw(p, wOn, w, h)

	// Tiles for 3 panes in columns (body width = 140 - 34 = 106 -> 3 columns of ~35 each, starting at y=1).
	// Pane 0 (focused, x=0): heavy top-left corner '┏' in pal.Cyan, '▌' bar at (0, 2) in pal.Cyan,
	// header row y=2 filled with pal.Cyan and dark text pal.Bg, and "◈ bright" on the right.
	if c := sc.CellAt(0, 1); c.Rune != '┏' || c.FG != pal.Cyan {
		t.Fatalf("focused pane top-left = (%q, %v), want ('┏', cyan=%v)", c.Rune, c.FG, pal.Cyan)
	}
	if c := sc.CellAt(0, 2); c.Rune != '▌' || c.FG != pal.Cyan {
		t.Fatalf("focused pane left bar = (%q, %v), want ('▌', cyan=%v)", c.Rune, c.FG, pal.Cyan)
	}
	if c := sc.CellAt(2, 2); c.BG != pal.Cyan || c.FG != pal.Bg {
		t.Fatalf("focused pane header cell = (fg=%v bg=%v), want (bg=%v, cyan=%v)", c.FG, c.BG, pal.Bg, pal.Cyan)
	}
	header0 := rowText(sc, 2, 0, 36)
	if !strings.Contains(header0, "◈ bright") {
		t.Fatalf("focused pane header %q missing right-side project label '◈ bright'", header0)
	}

	// Find column starts of pane 1 (Talk Deck / violet) and pane 2 (NO PROJECT / warning orange).
	var x1, x2 int
	for x := 1; x < w-sidebarW; x++ {
		if sc.CellAt(x, 1).Rune == '╭' {
			if x1 == 0 {
				x1 = x
			} else if x2 == 0 {
				x2 = x
			}
		}
	}
	if x1 == 0 || x2 == 0 {
		t.Fatalf("expected two unfocused panes with rounded corners, got x1=%d x2=%d", x1, x2)
	}
	if fg := sc.CellAt(x1, 1).FG; fg != pal.Violet {
		t.Fatalf("unfocused project pane border = %v, want violet %v", fg, pal.Violet)
	}
	if hdr1 := rowText(sc, 2, x1, x2); !strings.Contains(hdr1, "◈ Talk Deck") {
		t.Fatalf("unfocused project pane header %q missing '◈ Talk Deck'", hdr1)
	}
	if fg := sc.CellAt(x2, 1).FG; fg != pal.NoProject {
		t.Fatalf("unassigned pane border = %v, want NoProject orange %v", fg, pal.NoProject)
	}
	if hdr2 := rowText(sc, 2, x2, w-sidebarW); !strings.Contains(hdr2, "NO PROJECT") {
		t.Fatalf("unassigned pane header %q missing 'NO PROJECT'", hdr2)
	}

	// 2. Setting OFF: borders and headers revert to existing Focus/Border colors, no project labels.
	wOff := colorWorld{panes: panes, marks: marks, projectColors: false}
	pOff := Spec().New()
	scOff, _ := draw(pOff, wOff, w, h)
	if c := scOff.CellAt(0, 1); c.Rune != '╭' || c.FG != pal.Focus {
		t.Fatalf("setting off: focused pane top-left = (%q, %v), want ('╭', Focus=%v)", c.Rune, c.FG, pal.Focus)
	}
	if c := scOff.CellAt(2, 2); c.BG != pal.FocusBg {
		t.Fatalf("setting off: focused header BG = %v, want FocusBg %v", c.BG, pal.FocusBg)
	}
	if fg := scOff.CellAt(x1, 1).FG; fg != pal.Border {
		t.Fatalf("setting off: unfocused pane border = %v, want Border %v", fg, pal.Border)
	}
	if hdrOff := rowText(scOff, 2, 0, w-sidebarW); strings.Contains(hdrOff, "◈ bright") || strings.Contains(hdrOff, "NO PROJECT") {
		t.Fatalf("setting off: headers should omit project labels, got %q", hdrOff)
	}
}
