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

type scopedAgentsWorld struct {
	page.Snapshot
	layout    string
	panes     []page.Pane
	artifacts map[string][]domain.Record
	records   map[string][]domain.Record
	projects  map[domain.Ref][]domain.Record
	flags     map[string]bool
}

func (scopedAgentsWorld) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (scopedAgentsWorld) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w scopedAgentsWorld) Workspace(taskID string) []page.Pane {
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

func (w scopedAgentsWorld) Artifacts(paneID, _ string) []domain.Record { return w.artifacts[paneID] }
func (w scopedAgentsWorld) PaneLayout() string                         { return w.layout }
func (w scopedAgentsWorld) Search() string                             { return "" }
func (w scopedAgentsWorld) Version() int64                             { return 0 }
func (w scopedAgentsWorld) Epoch() int64                               { return 0 }
func (w scopedAgentsWorld) Records(kind string) iter.Seq[domain.Record] {
	return slices.Values(w.records[kind])
}
func (w scopedAgentsWorld) Record(ref domain.Ref) (domain.Record, bool) {
	for _, r := range w.records[ref.Kind] {
		if r.ID == ref.ID {
			return r, true
		}
	}
	return domain.Record{}, false
}
func (w scopedAgentsWorld) Latest(kind string, _ int) []domain.Record { return w.records[kind] }
func (w scopedAgentsWorld) Projects(ref domain.Ref) []domain.Record   { return w.projects[ref] }
func (w scopedAgentsWorld) LinkedTasks(domain.Ref) []string           { return nil }
func (w scopedAgentsWorld) TaskTitle(id string) string                { return id }
func (w scopedAgentsWorld) Starred(domain.Record) bool                { return false }
func (w scopedAgentsWorld) Style(string) (string, string)             { return "L", "cyan" }
func (w scopedAgentsWorld) ProjectMark(domain.Record) page.ProjectMark {
	return page.ProjectMark{Title: "NO PROJECT", Color: render.DefaultPalette().NoProject}
}
func (w scopedAgentsWorld) Flag(name string, fallback bool) bool {
	if v, ok := w.flags[name]; ok {
		return v
	}
	if name == domain.NestedPaneNavSetting {
		return false
	}
	return fallback
}

func renderAgentsRow(scr *render.Screen, y int) string {
	w, _ := scr.Size()
	var sb strings.Builder
	for x := 0; x < w; x++ {
		c := scr.CellAt(x, y)
		if c.Width == 0 {
			continue
		}
		r := c.Rune
		if r == 0 {
			r = ' '
		}
		sb.WriteRune(r)
	}
	return sb.String()
}

func TestAgentsActiveScopeFilteringLayoutOptOutAndNonFocusBadge(t *testing.T) {
	pMain := page.Pane{Record: domain.Record{Kind: "pane", ID: "p-main", Props: map[string]any{"title": "Main", "runStatus": "running"}}, Task: "t-other"}
	pSide := page.Pane{Record: domain.Record{Kind: "pane", ID: "p-side", Props: map[string]any{"title": "Side", "runStatus": "idle"}}, Task: "t-other"}
	pTask := page.Pane{Record: domain.Record{Kind: "pane", ID: "p-task", Props: map[string]any{"title": "TaskWorker", "runStatus": "running"}}, Task: "t-in"}
	pTag := page.Pane{Record: domain.Record{Kind: "pane", ID: "p-tag", Props: map[string]any{"title": "Tagged", "runStatus": "idle", "tags": []any{"ops"}}}, Task: "t-other"}
	pOut := page.Pane{Record: domain.Record{Kind: "pane", ID: "p-out", Props: map[string]any{"title": "Unrelated", "runStatus": "idle"}}, Task: "t-out"}

	artIn := domain.Record{Kind: "link", ID: "art-in", Props: map[string]any{"title": "Scoped PR", "paneId": "p-main"}}
	artOut := domain.Record{Kind: "link", ID: "art-out", Props: map[string]any{"title": "Other PR", "paneId": "p-out"}}

	scopeRec := domain.Record{
		ID:   "sc-ops",
		Kind: "scope",
		Props: map[string]any{
			"title":       "Ops Focus",
			"icon":        "◎",
			"color":       "cyan",
			"paneIds":     []any{"p-main"},
			"sidePaneIds": []any{"p-side"},
			"taskIds":     []any{"t-in"},
			"tags":        []any{"ops"},
			"layout":      "focus",
			"active":      true,
		},
	}

	s := scopedAgentsWorld{
		layout: "grid",
		panes:  []page.Pane{pMain, pSide, pTask, pTag, pOut},
		artifacts: map[string][]domain.Record{
			"p-main": {artIn, artOut},
		},
		records: map[string][]domain.Record{
			"scope":   {scopeRec},
			"setting": {{ID: "scope.active", Kind: "setting", Props: map[string]any{"value": "sc-ops"}}},
		},
		flags: map[string]bool{"ui.scope_enabled": true},
	}

	p := Spec().New()
	// Active scope matches 4 panes (p-main, p-side, p-task, p-tag), excludes p-out!
	if f := p.Facts(s); f.Cursor.Size != 4 || f.Focused.ID != "p-main" {
		t.Fatalf("scoped agents facts = size:%d focused:%s, want size:4 focused:p-main", f.Cursor.Size, f.Focused.ID)
	}
	// Sidebar artifacts also filtered by ScopeMatches (art-in kept, art-out excluded).
	p.Do(Sidebar(), s)
	if f := p.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "art-in" {
		t.Fatalf("scoped artifacts = size:%d focused:%s, want size:1 focused:art-in", f.Cursor.Size, f.Focused.ID)
	}
	p.Do(Terminals(), s)

	// Scope Layout="focus" overrides world layout="grid": Draw asks for only 1 focused terminal!
	pal := render.DefaultPalette()
	scr, terms := draw(p, s, 120, 28)
	if len(terms) != 1 || terms[0].Pane != "p-main" {
		t.Fatalf("scope layout=focus must draw 1 terminal (p-main), got %+v", terms)
	}

	// Header strip displays non-Focus scope badge ("◎ Ops Focus") in semantic color, never pal.Focus/pal.FocusBg!
	row0 := renderAgentsRow(scr, 0)
	if !strings.Contains(row0, "◎ Ops Focus") {
		t.Fatalf("expected active scope badge in agents header, got row0=%q", row0)
	}
	for x := 0; x < 120; x++ {
		cell := scr.CellAt(x, 0)
		if cell.FG == pal.Focus || cell.BG == pal.Focus || cell.BG == pal.FocusBg {
			t.Fatalf("agents header scope badge must never use Focus colors at x=%d: %+v", x, cell)
		}
	}

	// Opt-out via ui.scope_enabled=false restores all 5 panes, 2 artifacts, grid layout (4 terminals on page 1), and hides badge!
	s.flags["ui.scope_enabled"] = false
	if f := p.Facts(s); f.Cursor.Size != 5 {
		t.Fatalf("opt-out pane count = %d, want 5", f.Cursor.Size)
	}
	p.Do(Sidebar(), s)
	if f := p.Facts(s); f.Cursor.Size != 2 {
		t.Fatalf("opt-out artifact count = %d, want 2", f.Cursor.Size)
	}
	p.Do(Terminals(), s)
	scrOff, termsOff := draw(p, s, 120, 28)
	if len(termsOff) != 4 {
		t.Fatalf("opt-out grid layout must draw 4 terminals on page 1, got %d", len(termsOff))
	}
	if strings.Contains(renderAgentsRow(scrOff, 0), "◎ Ops Focus") {
		t.Fatalf("opt-out must hide scope badge, got row0=%q", renderAgentsRow(scrOff, 0))
	}
}

func TestAgentsArtifactsScrolloffWiredInSettle(t *testing.T) {
	s, p := world{artifacts: 40}, Spec().New()
	p.Do(Sidebar(), s)
	p.Do(page.Settle{W: 120, H: 24, Scrolloff: 3}, s)
	ap := p.(*Page)
	if got := ap.scrolloff; got != 3 {
		t.Fatalf("artifacts scrolloff = %d, want 3", got)
	}
	// Select preserves scrolloff when re-settling and keeps margin below the cursor.
	p.Do(page.Select{Index: 10}, s)
	if got := ap.scrolloff; got != 3 {
		t.Fatalf("artifacts scrolloff after Select = %d, want 3", got)
	}
	c := p.Facts(s).Cursor
	if c.ViewBottom < 13 {
		t.Fatalf("expected scrolloff=3 margin below index 10, got ViewTop=%d ViewBottom=%d", c.ViewTop, c.ViewBottom)
	}
}
