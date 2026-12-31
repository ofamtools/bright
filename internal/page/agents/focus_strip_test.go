package agents

import (
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type stripWorld struct {
	page.Snapshot
	layout   string
	panes    []page.Pane
	settings []domain.Record
	flags    map[string]bool
	starred  map[string]bool
	tasks    map[string]string
}

func (stripWorld) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (stripWorld) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w stripWorld) Workspace(taskID string) []page.Pane {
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

func (w stripWorld) Artifacts(string, string) []domain.Record { return nil }
func (w stripWorld) PaneLayout() string                       { return w.layout }
func (w stripWorld) Search() string                           { return "" }
func (w stripWorld) Version() int64                           { return 0 }
func (w stripWorld) Epoch() int64                             { return 0 }
func (w stripWorld) Records(kind string) iter.Seq[domain.Record] {
	if kind == "setting" {
		return slices.Values(w.settings)
	}
	return slices.Values([]domain.Record(nil))
}
func (w stripWorld) Flag(name string, fallback bool) bool {
	if v, ok := w.flags[name]; ok {
		return v
	}
	if name == settingSideDock || name == domain.NestedPaneNavSetting {
		return false
	}
	return fallback
}
func (w stripWorld) TaskTitle(id string) string {
	if t, ok := w.tasks[id]; ok {
		return t
	}
	return id
}
func (w stripWorld) Starred(rec domain.Record) bool { return w.starred[rec.ID] }
func (w stripWorld) Style(string) (string, string)  { return "L", "cyan" }
func (w stripWorld) ProjectMark(domain.Record) page.ProjectMark {
	return page.ProjectMark{Title: "NO PROJECT", Color: render.DefaultPalette().NoProject}
}

func makeTestPane(id, name, status, taskID string) page.Pane {
	return page.Pane{
		Record: domain.Record{
			Kind: "pane",
			ID:   id,
			Props: map[string]any{
				"title":     name,
				"runStatus": status,
			},
		},
		Task: taskID,
	}
}

func focusStripSetting(val any) domain.Record {
	return domain.Record{
		Kind:  "setting",
		ID:    settingFocusStrip,
		Props: map[string]any{"value": val},
	}
}

func drawWithLive(p page.Page, s page.Snapshot, w, h int, live bool) (*render.Screen, []page.Terminal) {
	var asked []page.Terminal
	sc := render.NewScreen(w, h)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{
		Screen: sc, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: live,
		Terminal: func(t page.Terminal) { asked = append(asked, t) },
	}, s)
	return sc, asked
}

func rowHasFocusColor(sc *render.Screen, y, w int, pal render.Palette) bool {
	for x := 0; x < w; x++ {
		c := sc.CellAt(x, y)
		if c.FG == pal.Focus || c.BG == pal.Focus || c.BG == pal.FocusBg {
			return true
		}
	}
	return false
}

func TestFocusStripDotsModeNavigationAndExclusiveFocusColor(t *testing.T) {
	pal := render.DefaultPalette()
	panes := []page.Pane{
		makeTestPane("p1", "Builder", "running", "t1"),
		makeTestPane("p2", "Review", "needs_input", "t2"),
		makeTestPane("p3", "Shell", "idle", ""),
	}
	s := stripWorld{
		layout:   "focus",
		panes:    panes,
		settings: []domain.Record{focusStripSetting("dots")},
	}
	p := Spec().New()

	// Initial pane 0 focused in focus layout.
	sc, terms := draw(p, s, 80, 24)
	if len(terms) != 1 || terms[0].Pane != "p1" {
		t.Fatalf("focus layout must render only active pane p1, got %+v", terms)
	}
	if terms[0].Area.Y != 4 || terms[0].Area.H != 19 {
		t.Fatalf("dots strip must occupy 1 line above focus terminal: got area %+v, want Y=4 H=19", terms[0].Area)
	}
	strip := renderAgentsRow(sc, 1)
	for _, want := range []string{"1/3", "●", "1:Builder", "?", "2:Review", "○", "3:Shell"} {
		if !strings.Contains(strip, want) {
			t.Fatalf("dots strip missing %q in row1=%q", want, strip)
		}
	}
	if !rowHasFocusColor(sc, 1, 80, pal) {
		t.Fatalf("focused terminals dots strip must highlight active pane with pal.Focus/FocusBg")
	}

	// Verify active pill has Focus FG + FocusBg + Underline, and inactive panes do NOT use Focus colors.
	idx1 := strings.Index(strip, "1:Builder")
	if idx1 < 0 {
		t.Fatalf("1:Builder not found in %q", strip)
	}
	// Map byte offset to cell X (strip has multi-byte runes before 1:Builder).
	cellX1 := len([]rune(strip[:idx1]))
	c1 := sc.CellAt(cellX1, 1)
	if c1.FG != pal.Focus || c1.BG != pal.FocusBg || c1.Attrs&vt.AttrUnderline == 0 {
		t.Fatalf("active pane label cell = %+v, want FG=Focus BG=FocusBg Underline", c1)
	}
	idx2 := strings.Index(strip, "2:Review")
	cellX2 := len([]rune(strip[:idx2]))
	c2 := sc.CellAt(cellX2, 1)
	if c2.FG == pal.Focus || c2.BG == pal.FocusBg {
		t.Fatalf("inactive pane label must never use Focus colors: %+v", c2)
	}

	// Navigate via j (Select), l (Column +1), h (Column -1) and confirm strip updates immediately.
	p.Do(page.Select{Index: 1}, s)
	sc, terms = draw(p, s, 80, 24)
	if len(terms) != 1 || terms[0].Pane != "p2" {
		t.Fatalf("after Select(1), expected p2, got %+v", terms)
	}
	if row1 := renderAgentsRow(sc, 1); !strings.Contains(row1, "2/3") {
		t.Fatalf("expected counter 2/3 after Select(1), got %q", row1)
	}

	p.Do(page.Column{Step: 1}, s)
	sc, terms = draw(p, s, 80, 24)
	if len(terms) != 1 || terms[0].Pane != "p3" {
		t.Fatalf("after Column(+1), expected p3, got %+v", terms)
	}
	if row1 := renderAgentsRow(sc, 1); !strings.Contains(row1, "3/3") {
		t.Fatalf("expected counter 3/3 after Column(+1), got %q", row1)
	}

	p.Do(page.Column{Step: -1}, s)
	sc, terms = draw(p, s, 80, 24)
	if len(terms) != 1 || terms[0].Pane != "p2" {
		t.Fatalf("after Column(-1), expected p2, got %+v", terms)
	}

	// Sidebar focus (or !Live) must NEVER paint pal.Focus or pal.FocusBg on the focus strip.
	p.Do(Sidebar(), s)
	scSide, _ := draw(p, s, 120, 24)
	if rowHasFocusColor(scSide, 1, 120-sidebarW, pal) {
		t.Fatalf("dots strip must not use pal.Focus/FocusBg when sidebar has focus")
	}
	p.Do(Terminals(), s)
	scModal, _ := drawWithLive(p, s, 80, 24, false)
	if rowHasFocusColor(scModal, 1, 80, pal) {
		t.Fatalf("dots strip must not use pal.Focus/FocusBg when canvas is not live")
	}
}

func TestFocusStripZoomAndOverflowArrows(t *testing.T) {
	panes := make([]page.Pane, 10)
	statuses := []string{"running", "needs_input", "idle", "exited", "failed"}
	for i := range panes {
		panes[i] = makeTestPane(fmt.Sprintf("p%d", i+1), fmt.Sprintf("Worker%02d", i+1), statuses[i%len(statuses)], "")
	}
	s := stripWorld{
		layout:   "grid",
		panes:    panes,
		settings: []domain.Record{focusStripSetting(true)}, // bool true -> "dots"
	}
	p := Spec().New()
	p.Do(Zoom(), s)

	// At first pane: right overflow arrow › only, no ‹.
	sc, terms := draw(p, s, 72, 24)
	if len(terms) != 1 || terms[0].Pane != "p1" {
		t.Fatalf("zoomed pane 0 must draw only p1, got %+v", terms)
	}
	row := renderAgentsRow(sc, 1)
	if !strings.Contains(row, "1/10") || !strings.Contains(row, "1:Worker01") {
		t.Fatalf("expected 1/10 and 1:Worker01, got %q", row)
	}
	if strings.Contains(row, "‹") || !strings.Contains(row, "›") {
		t.Fatalf("at start of 10 panes, expected › without ‹, got %q", row)
	}

	// In middle (pane index 5 -> 6/10): BOTH ‹ and › visible, active pane + neighbor visible.
	p.Do(Pane(5), s)
	sc, terms = draw(p, s, 72, 24)
	if len(terms) != 1 || terms[0].Pane != "p6" {
		t.Fatalf("zoomed pane 5 must draw only p6, got %+v", terms)
	}
	row = renderAgentsRow(sc, 1)
	if !strings.Contains(row, "6/10") || !strings.Contains(row, "6:Worker06") {
		t.Fatalf("expected 6/10 and 6:Worker06, got %q", row)
	}
	if !strings.Contains(row, "‹") || !strings.Contains(row, "›") {
		t.Fatalf("in middle of 10 panes, expected both ‹ and ›, got %q", row)
	}

	// At last pane (index 9 -> 10/10): left overflow arrow ‹ only, no ›.
	p.Do(Pane(9), s)
	sc, _ = draw(p, s, 72, 24)
	row = renderAgentsRow(sc, 1)
	if !strings.Contains(row, "10/10") || !strings.Contains(row, "10:Worker10") {
		t.Fatalf("expected 10/10 and 10:Worker10, got %q", row)
	}
	if !strings.Contains(row, "‹") || strings.Contains(row, "›") {
		t.Fatalf("at end of 10 panes, expected ‹ without ›, got %q", row)
	}
}

func TestFocusStripListModeHeaderAndCappedHeight(t *testing.T) {
	pal := render.DefaultPalette()
	panes := []page.Pane{
		makeTestPane("p1", "Frontend Builder", "running", "t-ui"),
		makeTestPane("p2", "Backend Reviewer", "needs_input", "t-api"),
		makeTestPane("p3", "Migration Runner", "idle", "t-db"),
		makeTestPane("p4", "Release Watcher", "running", "t-rel"),
		makeTestPane("p5", "Scratch Shell", "exited", ""),
	}
	s := stripWorld{
		layout:   "focus",
		panes:    panes,
		settings: []domain.Record{focusStripSetting("list")},
		starred:  map[string]bool{"p2": true},
		tasks:    map[string]string{"t-ui": "Build UI", "t-api": "Review API"},
	}
	p := Spec().New()
	p.Do(Pane(1), s)

	sc, terms := draw(p, s, 86, 26)
	if len(terms) != 1 || terms[0].Pane != "p2" {
		t.Fatalf("list mode in focus layout must render p2, got %+v", terms)
	}
	// List mode caps at 4 rows (y = 1..4), so pane box starts at y = 5, inner terminal at y = 7.
	if terms[0].Area.Y != 7 {
		t.Fatalf("4-row list header must place terminal inner at Y=7, got %+v", terms[0].Area)
	}
	row1 := renderAgentsRow(sc, 1)
	row2 := renderAgentsRow(sc, 2)
	if !strings.Contains(row1, "2/5") || !strings.Contains(row1, "↓") {
		t.Fatalf("row1 must show 2/5 and ↓ overflow hint, got %q", row1)
	}
	if !strings.Contains(row2, "★") || !strings.Contains(row2, "Backend Reviewer") || !strings.Contains(row2, "needs_input") || !strings.Contains(row2, "Review API") {
		t.Fatalf("active list row must show star, full pane name, status, and task, got %q", row2)
	}
	if sc.CellAt(0, 2).Rune != '▌' || sc.CellAt(0, 2).FG != pal.Focus {
		t.Fatalf("active list row must paint Focus rail when terminals focused, got %+v", sc.CellAt(0, 2))
	}
	if rowHasFocusColor(sc, 1, 86, pal) {
		t.Fatalf("non-active list row must not paint Focus colors")
	}

	// Sidebar focus removes Focus colors from all list strip rows.
	p.Do(Sidebar(), s)
	scSide, _ := draw(p, s, 120, 26)
	for y := 1; y <= 4; y++ {
		if rowHasFocusColor(scSide, y, 120-sidebarW, pal) {
			t.Fatalf("list strip row %d must not paint Focus colors when sidebar has focus", y)
		}
	}
}

func TestFocusStripRecordsStatusIndicators(t *testing.T) {
	panes := []page.Pane{
		makeTestPane("p1", "Builder", "running", ""),
		makeTestPane("p2", "Review", "needs_input", ""),
		makeTestPane("p3", "Shell", "idle", ""),
	}
	for _, mode := range []string{"dots", "list"} {
		t.Run(mode, func(t *testing.T) {
			s := stripWorld{
				layout:   "focus",
				panes:    panes,
				settings: []domain.Record{focusStripSetting(mode)},
			}
			p := Spec().New()
			sc, _ := draw(p, s, 80, 24)
			inds := sc.SnapshotIndicators()

			seen := map[string]domain.Ref{}
			for _, ind := range inds {
				if ind.BadgeRect.Y >= 1 && ind.BadgeRect.Y <= 4 && ind.OwnerRef.Kind == "pane" {
					seen[ind.Key] = ind.OwnerRef
				}
			}
			for key, wantID := range map[string]string{
				"status:running":     "p1",
				"status:needs_input": "p2",
				"status:idle":        "p3",
			} {
				ref, ok := seen[key]
				if !ok || ref.ID != wantID {
					t.Fatalf("mode=%s missing recorded strip indicator %q for %s (seen=%+v)", mode, key, wantID, seen)
				}
			}
		})
	}
}

func TestFocusStripOffOptOutAndSettingDefaults(t *testing.T) {
	panes := []page.Pane{
		makeTestPane("p1", "One", "running", ""),
		makeTestPane("p2", "Two", "idle", ""),
	}
	for _, offVal := range []any{"off", false, "false"} {
		s := stripWorld{
			layout:   "focus",
			panes:    panes,
			settings: []domain.Record{focusStripSetting(offVal)},
		}
		p := Spec().New()
		_, terms := draw(p, s, 80, 30)
		if len(terms) != 1 || terms[0].Area != (render.Rect{X: 1, Y: 3, W: 78, H: 26}) {
			t.Fatalf("opt-out (%v) must restore original focus terminal rect, got %+v", offVal, terms)
		}
	}

	// Real store snapshot (has other settings, no explicit ui.agents_focus_strip yet) defaults to "dots".
	sDefault := stripWorld{
		layout:   "focus",
		panes:    panes,
		settings: []domain.Record{{Kind: "setting", ID: "ui.scope_enabled", Props: map[string]any{"value": true}}},
	}
	if got := focusStripMode(sDefault); got != focusStripModeDots {
		t.Fatalf("default mode with seeded settings = %q, want %q", got, focusStripModeDots)
	}
	p := Spec().New()
	sc, terms := draw(p, sDefault, 80, 30)
	if len(terms) != 1 || terms[0].Area.Y != 4 || terms[0].Area.H != 25 {
		t.Fatalf("default dots strip must reserve 1 row above focus pane, got %+v", terms)
	}
	if row1 := renderAgentsRow(sc, 1); !strings.Contains(row1, "1:One") || !strings.Contains(row1, "2:Two") {
		t.Fatalf("default dots strip missing panes in row1=%q", row1)
	}

	// Single pane in non-focus, non-zoom grid does not waste a row on the strip.
	sSingleGrid := stripWorld{
		layout:   "grid",
		panes:    panes[:1],
		settings: []domain.Record{focusStripSetting("dots")},
	}
	_, termsSingle := draw(Spec().New(), sSingleGrid, 80, 30)
	if len(termsSingle) != 1 || termsSingle[0].Area != (render.Rect{X: 1, Y: 3, W: 78, H: 26}) {
		t.Fatalf("single pane in grid mode should not draw focus strip, got %+v", termsSingle)
	}

	// 3-pane grid focused on empty 4th slot renders +/3 safely with no pane falsely highlighted.
	sThree := stripWorld{
		layout: "grid",
		panes: []page.Pane{
			makeTestPane("p1", "One", "running", ""),
			makeTestPane("p2", "Two", "idle", ""),
			makeTestPane("p3", "Three", "needs_input", ""),
		},
		settings: []domain.Record{focusStripSetting("dots")},
	}
	pThree := Spec().New()
	pThree.Do(Pane(3), sThree)
	scThree, _ := draw(pThree, sThree, 80, 30)
	if row1 := renderAgentsRow(scThree, 1); !strings.Contains(row1, "+/3") {
		t.Fatalf("expected +/3 counter on empty 4th grid slot, got %q", row1)
	}
	if rowHasFocusColor(scThree, 1, 80, render.DefaultPalette()) {
		t.Fatalf("no pane pill should have Focus color when cursor is on empty 4th slot")
	}
}
