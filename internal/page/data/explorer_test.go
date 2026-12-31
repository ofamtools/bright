package data

import (
	"iter"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/grid"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type explorerWorld struct {
	page.Snapshot
	schemas []domain.NounSchema
	recs    map[string][]domain.Record
	flags   map[string]bool
	labels  map[string]string
}

func (explorerWorld) Version() int64 { return testSnapVer.Add(1) }
func (explorerWorld) Epoch() int64   { return 0 }
func (explorerWorld) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	return nil, render.DotRenderOptions{Style: domain.DotStyleOff, FocusIdx: -1}
}
func (explorerWorld) FocusedDot() (domain.DotSpec, bool) { return domain.DotSpec{}, false }

func (w explorerWorld) Schemas() []domain.NounSchema            { return w.schemas }
func (w explorerWorld) Find(kind, _ string) []domain.Record     { return w.recs[kind] }
func (w explorerWorld) Count(kind string) int                   { return len(w.recs[kind]) }
func (w explorerWorld) Starred(rec domain.Record) bool          { return rec.BoolProp("starred") }
func (w explorerWorld) Record(domain.Ref) (domain.Record, bool) { return domain.Record{}, false }
func (w explorerWorld) Records(string) iter.Seq[domain.Record] {
	return slices.Values([]domain.Record(nil))
}
func (w explorerWorld) Flag(k string, fallback bool) bool {
	if v, ok := w.flags[k]; ok {
		return v
	}
	return fallback
}
func (w explorerWorld) Text(rec domain.Record, prop string) string {
	switch prop {
	case "id":
		return rec.ID
	case "kind":
		return rec.Kind
	}
	raw := rec.StringProp(prop)
	if lbl, ok := w.labels[raw]; ok {
		return lbl
	}
	if v, ok := rec.Prop(prop); ok {
		return domain.FormatValue(v)
	}
	return ""
}

func newExplorerWorld() explorerWorld {
	return explorerWorld{
		schemas: []domain.NounSchema{
			{
				Kind:        "task",
				LabelProp:   "title",
				Icon:        "☑",
				Color:       "blue",
				Description: "Actionable work items.",
				ParentProp:  "parentId",
				Columns:     []string{"title", "status", "priority", "starred", "parentId"},
				Properties: []domain.PropertySpec{
					{Name: "title", Type: domain.PropString},
					{Name: "status", Type: domain.PropEnum, Options: []string{"todo", "in_progress", "review", "done"}},
					{Name: "priority", Type: domain.PropInt},
					{Name: "starred", Type: domain.PropBool},
					{Name: "parentId", Type: domain.PropRef, TargetKind: "task"},
					{Name: "path", Type: domain.PropPath},
					{Name: "notes", Type: domain.PropText},
				},
			},
			{
				Kind:      "setting",
				LabelProp: "title",
				Icon:      "⚙",
				Color:     "cyan",
				Columns:   []string{"title", "value", "category"},
				Properties: []domain.PropertySpec{
					{Name: "title", Type: domain.PropString},
					{Name: "value", Type: domain.PropString},
					{Name: "category", Type: domain.PropString},
				},
			},
		},
		recs: map[string][]domain.Record{
			"task": {
				{Kind: "task", ID: "task-1", Props: map[string]any{
					"title":    "Ship DB Explorer",
					"status":   "in_progress",
					"priority": 2,
					"starred":  true,
					"parentId": "task-0",
					"path":     "/Users/unixsuperhero/proj/bright/gemini-neon/internal/page/data/explorer_long_path.go",
					"notes":    "First line of detailed notes\nSecond line for multi-line peek\nThird line extra context",
					"customX":  "ad-hoc-value",
				}},
				{Kind: "task", ID: "task-0", Props: map[string]any{
					"title":    "Root Milestone",
					"status":   "todo",
					"priority": 10,
					"starred":  false,
					"path":     "/short/path",
				}},
				{Kind: "task", ID: "task-2", Props: map[string]any{
					"title":    "Archive Cleanup",
					"status":   "done",
					"priority": 1,
					"starred":  false,
					"path":     "/another/path",
				}},
			},
			"setting": {
				{Kind: "setting", ID: "ui.data_cell_focus", Props: map[string]any{
					"title":     "Cell-First Table Focus",
					"value":     true,
					"valueType": "bool",
					"category":  "ui",
				}},
				{Kind: "setting", ID: "ui.pane_on_exit", Props: map[string]any{
					"title":     "Pane Exit Behavior",
					"value":     "remove",
					"valueType": "enum",
					"options":   []any{"remove", "detach"},
					"category":  "agents",
				}},
			},
		},
		flags: map[string]bool{},
		labels: map[string]string{
			"task-0": "Root Milestone",
		},
	}
}

func renderText(sc *render.Screen) string {
	w, h := sc.Size()
	var sb strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := sc.CellAt(x, y)
			if c.Width == 0 {
				continue
			}
			r := c.Rune
			if r == 0 {
				r = ' '
			}
			sb.WriteRune(r)
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func TestCellFirstDefaultOptOutAndScopeCycling(t *testing.T) {
	s := newExplorerWorld()
	p := Spec().New()
	p.Do(Table(), s)

	// Default scope is cell when ui.data_cell_focus is unset (fallback true).
	if f := p.Facts(s); f.Extra["scope"] != "cell" || f.Extra["column"] != "title" {
		t.Fatalf("expected default cell scope on title, got %+v", f.Extra)
	}

	// Cycle: cell -> row -> column -> cell.
	p.Do(page.Command{Name: "cycle_scope"}, s)
	if got := p.Facts(s).Extra["scope"]; got != "row" {
		t.Fatalf("after 1st cycle_scope got %q, want row", got)
	}
	p.Do(page.Command{Name: "cycle_scope"}, s)
	if got := p.Facts(s).Extra["scope"]; got != "column" {
		t.Fatalf("after 2nd cycle_scope got %q, want column", got)
	}
	p.Do(page.Command{Name: "cycle_scope"}, s)
	if got := p.Facts(s).Extra["scope"]; got != "cell" {
		t.Fatalf("after 3rd cycle_scope got %q, want cell", got)
	}

	// Opt-out setting ui.data_cell_focus=false defaults to row mode!
	sOptOut := newExplorerWorld()
	sOptOut.flags["ui.data_cell_focus"] = false
	p2 := Spec().New()
	p2.Do(Table(), sOptOut)
	if got := p2.Facts(sOptOut).Extra["scope"]; got != "row" {
		t.Fatalf("ui.data_cell_focus=false must default to row, got %q", got)
	}
	// Still allows cycling row -> column -> cell.
	p2.Do(page.Command{Name: "cycle_scope"}, sOptOut)
	if got := p2.Facts(sOptOut).Extra["scope"]; got != "column" {
		t.Fatalf("row -> column failed, got %q", got)
	}
	p2.Do(page.Command{Name: "cycle_scope"}, sOptOut)
	if got := p2.Facts(sOptOut).Extra["scope"]; got != "cell" {
		t.Fatalf("column -> cell failed, got %q", got)
	}
}

func TestColumnNavigationAndNounsSidebarReturn(t *testing.T) {
	s := newExplorerWorld()
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 24}, s)

	// Start in nouns; l enters table at col 0 ("title").
	if f := p.Facts(s); f.Extra["focus"] != "nouns" {
		t.Fatalf("expected nouns focus initially, got %+v", f.Extra)
	}
	p.Do(page.Column{Step: 1}, s)
	if f := p.Facts(s); f.Extra["focus"] != "table" || f.Extra["column"] != "title" {
		t.Fatalf("l from nouns must enter table at title, got %+v", f.Extra)
	}

	// Move right across columns: title -> status -> priority -> starred -> parentId -> id (clamp).
	wantCols := []string{"status", "priority", "starred", "parentId", "id", "id"}
	for _, want := range wantCols {
		p.Do(page.Column{Step: 1}, s)
		if got := p.Facts(s).Extra["column"]; got != want {
			t.Fatalf("l moved to %q, want %q", got, want)
		}
	}

	// ctrl+w h (page.Window{Step: -1}) jumps directly to nouns from any column; ctrl+w l returns to table.
	p.Do(page.Window{Step: -1}, s)
	if got := p.Facts(s).Extra["focus"]; got != "nouns" {
		t.Fatalf("Window(-1) must jump to nouns, got %q", got)
	}
	p.Do(page.Window{Step: 1}, s)
	if f := p.Facts(s); f.Extra["focus"] != "table" || f.Extra["column"] != "id" {
		t.Fatalf("Window(+1) must return to table keeping column id, got %+v", f.Extra)
	}

	// Moving left steps back to col 0 ("title"), then one more h returns to nouns!
	for i := 0; i < 5; i++ {
		p.Do(page.Column{Step: -1}, s)
	}
	if f := p.Facts(s); f.Extra["focus"] != "table" || f.Extra["column"] != "title" {
		t.Fatalf("expected back at col 0 title, got %+v", f.Extra)
	}
	p.Do(page.Column{Step: -1}, s)
	if got := p.Facts(s).Extra["focus"]; got != "nouns" {
		t.Fatalf("h at col 0 must return to nouns, got %q", got)
	}
}

func TestDirectCellEditingAcrossPropertyTypes(t *testing.T) {
	s := newExplorerWorld()
	p := Spec().New()
	p.Do(Table(), s)
	p.Do(page.Settle{W: 120, H: 24}, s)

	// 1. String column ("title") -> opens typed Reapply form focused on "title".
	fx := p.Do(page.Command{Name: "edit_cell"}, s)
	if len(fx) != 1 {
		t.Fatalf("edit_cell on title returned %#v", fx)
	}
	re, ok := fx[0].(page.Reapply)
	if !ok || re.Focus != "title" || re.Change.Ref != (domain.Ref{Kind: "task", ID: "task-1"}) {
		t.Fatalf("expected Reapply focused on title, got %#v", fx[0])
	}

	// 2. Enum column ("status") -> opens fuzzy Pick with options + "current" badge -> Patch on apply.
	p.Do(page.Column{Step: 1}, s) // status
	fx = p.Do(page.Command{Name: "edit_cell"}, s)
	if len(fx) != 1 {
		t.Fatalf("edit_cell on status returned %#v", fx)
	}
	pick, ok := fx[0].(page.Pick)
	if !ok || pick.Arg != "apply_cell_pick" || len(pick.Choices) != 4 {
		t.Fatalf("expected enum Pick with 4 options, got %#v", fx[0])
	}
	if pick.Choices[1].ID != "in_progress" || pick.Choices[1].Badge != "current" {
		t.Fatalf("expected current option badged, got %+v", pick.Choices[1])
	}
	applyFx := p.Do(page.Command{Name: "apply_cell_pick", Arg: "done"}, s)
	patch, ok := applyFx[0].(page.Patch)
	if !ok || patch.Ref != (domain.Ref{Kind: "task", ID: "task-1"}) || patch.Props["status"] != "done" {
		t.Fatalf("expected Patch status=done, got %#v", applyFx)
	}

	// 3. Int column ("priority") -> Reapply focused on "priority".
	p.Do(page.Column{Step: 1}, s) // priority
	fx = p.Do(page.Command{Name: "edit_cell"}, s)
	if re, ok := fx[0].(page.Reapply); !ok || re.Focus != "priority" {
		t.Fatalf("expected Reapply focused on priority, got %#v", fx)
	}

	// 4. Bool column ("starred") -> instant Patch toggle (true -> false)!
	p.Do(page.Column{Step: 1}, s) // starred
	fx = p.Do(page.Command{Name: "edit_cell"}, s)
	if patch, ok := fx[0].(page.Patch); !ok || patch.Props["starred"] != false {
		t.Fatalf("expected bool cell to toggle starred=false via Patch, got %#v", fx)
	}

	// 5. Ref column ("parentId") -> Pick with (none) clear option + Create="task" -> Patch on pick or clear.
	p.Do(page.Column{Step: 1}, s) // parentId
	fx = p.Do(page.Command{Name: "edit_cell"}, s)
	refPick, ok := fx[0].(page.Pick)
	if !ok || refPick.Create != "task" || len(refPick.Choices) != 4 || refPick.Choices[0].ID != clearPickToken {
		t.Fatalf("expected ref Pick with (none) + 3 tasks, got %#v", fx)
	}
	clearFx := p.Do(page.Command{Name: "apply_cell_pick", Arg: clearPickToken}, s)
	if patch, ok := clearFx[0].(page.Patch); !ok || patch.Props["parentId"] != "" {
		t.Fatalf("selecting (none) must clear parentId, got %#v", clearFx)
	}

	// 6. Trailing ID column ("id") -> still inspectable & editable via Reapply (zero read-only cols!).
	p.Do(page.Column{Step: 1}, s) // id
	fx = p.Do(page.Command{Name: "edit_cell"}, s)
	if re, ok := fx[0].(page.Reapply); !ok || re.Focus != "id" {
		t.Fatalf("expected id column to stay editable via Reapply, got %#v", fx)
	}

	// 7. Setting noun dynamic valueType: bool setting toggles immediately, enum setting opens Pick!
	p.Do(Noun(1), s)              // setting
	p.Do(page.Column{Step: 1}, s) // value column
	fx = p.Do(page.Command{Name: "edit_cell"}, s)
	if patch, ok := fx[0].(page.Patch); !ok || patch.Ref.ID != "ui.data_cell_focus" || patch.Props["value"] != false {
		t.Fatalf("bool setting value cell must toggle directly via Patch, got %#v", fx)
	}
	p.Do(page.Select{Index: 1}, s) // ui.pane_on_exit (enum)
	fx = p.Do(page.Command{Name: "edit_cell"}, s)
	if sp, ok := fx[0].(page.Pick); !ok || len(sp.Choices) != 2 {
		t.Fatalf("enum setting value cell must open 2-choice Pick, got %#v", fx)
	}
}

func TestExpandableColumnsAllColumnsAndHorizontalScroll(t *testing.T) {
	const w, h = 120, 22
	s := newExplorerWorld()
	p := Spec().New()
	p.Do(Table(), s)
	p.Do(page.Settle{W: w, H: h}, s)

	// Toggle All Columns (W) -> exposes path, notes, customX, kind, id (zero hidden properties!).
	p.Do(page.Command{Name: "toggle_all_cols"}, s)
	if f := p.Facts(s); f.Extra["allCols"] != "true" {
		t.Fatalf("expected allCols=true, got %+v", f.Extra)
	}

	// Navigate to "path" column (beyond initial viewport width -> triggers horizontal scroll!).
	for i := 0; i < 12; i++ {
		if p.Facts(s).Extra["column"] == "path" {
			break
		}
		p.Do(page.Column{Step: 1}, s)
	}
	if got := p.Facts(s).Extra["column"]; got != "path" {
		t.Fatalf("could not navigate to path column, landed on %q", got)
	}
	p.Do(page.Settle{W: w, H: h}, s)
	if p.(*Page).colOffset == 0 {
		t.Fatalf("expected horizontal scroll colOffset > 0 when navigating to off-screen path column")
	}

	// Before expand, draw and measure path column width; after E expand, width grows to show long path!
	dp := p.(*Page)
	rows := dp.records(s)
	cols := dp.activeColumns(s, rows)
	pathIdx := dp.activeColIndex(cols)
	bodyW := dp.effectiveBodyW()
	beforeW := dp.computeWidths(s, cols, rows, bodyW)[pathIdx]

	p.Do(page.Command{Name: "toggle_expand_col"}, s)
	if f := p.Facts(s); f.Extra["colExpanded"] != "true" {
		t.Fatalf("expected colExpanded=true after E, got %+v", f.Extra)
	}
	afterW := dp.computeWidths(s, cols, rows, bodyW)[pathIdx]
	if afterW <= beforeW {
		t.Fatalf("expanding path column must widen it: before=%d after=%d", beforeW, afterW)
	}

	// Draw expanded column and verify the full long path + scroll/wide indicators appear!
	pal := render.DefaultPalette()
	sc := render.NewScreen(w, h)
	sc.BeginFrame(pal.Bg)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	txt := renderText(sc)
	if !strings.Contains(txt, "explorer_long_path.go") {
		t.Fatalf("expected expanded path column to show full long filename:\n%s", txt)
	}
	if !strings.Contains(txt, "◀ +") {
		t.Fatalf("expected left horizontal scroll indicator in meta strip:\n%s", txt)
	}
	if !strings.Contains(txt, "WIDE") {
		t.Fatalf("expected WIDE indicator for expanded column:\n%s", txt)
	}

	// Manual widen/narrow/reset (+/- / =).
	p.Do(page.Command{Name: "toggle_expand_col"}, s)
	if p.Facts(s).Extra["colExpanded"] != "" {
		t.Fatalf("second E must collapse column")
	}
	baseW := dp.computeWidths(s, cols, rows, bodyW)[pathIdx]
	p.Do(page.Command{Name: "widen_col"}, s)
	if gotW := dp.computeWidths(s, cols, rows, bodyW)[pathIdx]; gotW != min(bodyW, baseW+grid.Step) {
		t.Fatalf("widen_col = %d, want %d", gotW, min(bodyW, baseW+grid.Step))
	}
	p.Do(page.Command{Name: "narrow_col"}, s)
	if gotW := dp.computeWidths(s, cols, rows, bodyW)[pathIdx]; gotW != baseW {
		t.Fatalf("narrow_col = %d, want %d", gotW, baseW)
	}
	p.Do(page.Command{Name: "reset_col"}, s)
	if len(dp.customWidths["task"]) != 0 {
		t.Fatalf("reset_col must clear custom width override")
	}

	// Ad-hoc property customX is also reachable in allCols mode!
	foundCustom := false
	for i := 0; i < len(cols); i++ {
		if p.Facts(s).Extra["column"] == "customX" {
			foundCustom = true
			break
		}
		p.Do(page.Column{Step: 1}, s)
	}
	if !foundCustom {
		t.Fatalf("expected ad-hoc property customX in all-columns mode, cols=%v", cols)
	}
}

func TestCellPeekBarAndMultiLineInspector(t *testing.T) {
	const w, h = 110, 22
	s := newExplorerWorld()
	p := Spec().New()
	p.Do(Table(), s)
	p.Do(page.Settle{W: w, H: h}, s)

	// Move to parentId (ref column): bottom peek bar shows human label + raw ID + ref->task!
	for i := 0; i < 4; i++ {
		p.Do(page.Column{Step: 1}, s)
	}
	if got := p.Facts(s).Extra["column"]; got != "parentId" {
		t.Fatalf("expected parentId col, got %q", got)
	}
	sc := render.NewScreen(w, h)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
	txt := renderText(sc)
	if !strings.Contains(txt, "parentId [ref->task]") || !strings.Contains(txt, "Root Milestone (task-0)") {
		t.Fatalf("expected peek bar to show ref type and resolved+raw value:\n%s", txt)
	}

	// Open multi-line Cell Inspector (K) on notes column (in all-cols mode).
	p.Do(page.Command{Name: "toggle_all_cols"}, s)
	for i := 0; i < 10; i++ {
		if p.Facts(s).Extra["column"] == "notes" {
			break
		}
		p.Do(page.Column{Step: 1}, s)
	}
	p.Do(page.Command{Name: "toggle_peek"}, s)
	if p.Facts(s).Extra["peek"] != "true" {
		t.Fatalf("expected peek=true after K")
	}
	sc2 := render.NewScreen(w, h)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{Screen: sc2, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
	txt2 := renderText(sc2)
	for _, want := range []string{"INSPECT task:task-1", "First line of detailed notes", "Second line for multi-line peek"} {
		if !strings.Contains(txt2, want) {
			t.Fatalf("expected Cell Inspector to contain %q:\n%s", want, txt2)
		}
	}
}

func TestColumnSortingNumericAndTreeGuard(t *testing.T) {
	s := newExplorerWorld()
	p := Spec().New()
	p.Do(Table(), s)

	// Move to priority (int: 2, 10, 1). Asc must sort numerically: 1 (task-2), 2 (task-1), 10 (task-0)!
	p.Do(page.Column{Step: 2}, s) // priority
	p.Do(page.Command{Name: "cycle_sort"}, s)
	if f := p.Facts(s); f.Extra["sortCol"] != "priority" || f.Extra["sortDir"] != "asc" {
		t.Fatalf("expected priority asc sort, got %+v", f.Extra)
	}
	// Focused record (task-1) stays focused after sorting, now at index 1.
	if f := p.Facts(s); f.Focused.ID != "task-1" || f.Cursor.At != 1 {
		t.Fatalf("expected task-1 preserved at index 1, got id=%s at=%d", f.Focused.ID, f.Cursor.At)
	}
	p.Do(page.Select{Index: 0}, s)
	if got := p.Facts(s).Focused.ID; got != "task-2" {
		t.Fatalf("first row asc priority = %s, want task-2 (priority 1)", got)
	}

	// Second cycle_sort -> desc: 10 (task-0), 2 (task-1), 1 (task-2).
	p.Do(page.Command{Name: "cycle_sort"}, s)
	p.Do(page.Select{Index: 0}, s)
	if got := p.Facts(s).Focused.ID; got != "task-0" {
		t.Fatalf("first row desc priority = %s, want task-0 (priority 10)", got)
	}

	// Third cycle_sort -> clears sort.
	p.Do(page.Command{Name: "cycle_sort"}, s)
	if f := p.Facts(s); f.Extra["sortCol"] != "" || f.Extra["sortDir"] != "" {
		t.Fatalf("third cycle_sort must clear sort, got %+v", f.Extra)
	}

	// Switching to Tree view (f) coexists cleanly and sort reports table-only hint.
	p.Do(page.Command{Name: "cycle_view"}, s)
	fx := p.Do(page.Command{Name: "cycle_sort"}, s)
	if len(fx) != 1 {
		t.Fatalf("expected status effect in tree view, got %#v", fx)
	}
	if st, ok := fx[0].(page.Status); !ok || !strings.Contains(st.Text, "table view") {
		t.Fatalf("expected table-view sort hint, got %#v", fx[0])
	}
}

func TestFocusChromeHighlightsCellRowAndColumnDistinctly(t *testing.T) {
	const w, h = 110, 20
	pal := render.DefaultPalette()
	s := newExplorerWorld()
	p := Spec().New()
	p.Do(Table(), s)
	p.Do(page.Column{Step: 1}, s) // status column (col 1) on row 0 (task-1)
	p.Do(page.Settle{W: w, H: h}, s)

	sideW, _, _ := split(w, h)
	tblX := sideW + 2
	bodyX := tblX + 1 + render.StarGutterWidth
	row0Y := rowsTop
	row1Y := rowsTop + 1

	// 1. Cell mode: col 1 on row 0 has FocusBg + Bold + Underline; col 0 on row 0 is SurfaceHi (NOT FocusBg); row 1 col 1 is NOT FocusBg.
	scCell := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scCell, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	widths := p.(*Page).computeWidths(s, p.(*Page).activeColumns(s, p.(*Page).records(s)), p.(*Page).records(s), p.(*Page).effectiveBodyW())
	col1X := bodyX + widths[0]

	if c := scCell.CellAt(col1X, row0Y); c.BG != pal.FocusBg || c.Attrs&vt.AttrBold == 0 || c.Attrs&vt.AttrUnderline == 0 {
		t.Fatalf("cell mode focused cell (%d,%d) must use FocusBg+Bold+Underline, got %+v", col1X, row0Y, c)
	}
	if c := scCell.CellAt(bodyX, row0Y); c.BG == pal.FocusBg {
		t.Fatalf("cell mode unfocused cell in focused row must NOT use FocusBg, got %+v", c)
	}
	if c := scCell.CellAt(col1X, row1Y); c.BG == pal.FocusBg {
		t.Fatalf("cell mode other row in focused col must NOT use FocusBg, got %+v", c)
	}
	// Star gutter on row 0 must remain intact with Amber ★!
	if c := scCell.CellAt(tblX+1, row0Y); c.Rune != '★' || c.FG != pal.Amber {
		t.Fatalf("star gutter corrupted in cell mode: %+v", c)
	}

	// 2. Row mode: entire focused row (both col 0 and col 1) uses FocusBg.
	p.Do(page.Command{Name: "cycle_scope"}, s)
	scRow := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scRow, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	if c0, c1 := scRow.CellAt(bodyX, row0Y), scRow.CellAt(col1X, row0Y); c0.BG != pal.FocusBg || c1.BG != pal.FocusBg {
		t.Fatalf("row mode must fill entire row with FocusBg: col0=%+v col1=%+v", c0, c1)
	}

	// 3. Column mode: col 1 header has Focus BG, AND col 1 on both row 0 and row 1 uses FocusBg!
	p.Do(page.Command{Name: "cycle_scope"}, s)
	scCol := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scCol, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	if hdr := scCol.CellAt(col1X, rowsTop-1); hdr.BG != pal.Focus || hdr.FG != pal.Bg {
		t.Fatalf("column mode header must use Focus BG / Bg FG, got %+v", hdr)
	}
	if r0, r1 := scCol.CellAt(col1X, row0Y), scCol.CellAt(col1X, row1Y); r0.BG != pal.FocusBg || r1.BG != pal.FocusBg {
		t.Fatalf("column mode must fill active column across rows with FocusBg: r0=%+v r1=%+v", r0, r1)
	}

	// 4. Unfocused table (nouns sidebar focused): ZERO pal.Focus / pal.FocusBg in table area!
	p.Do(page.Command{Name: "nouns"}, s)
	scUnf := render.NewScreen(w, h)
	p.Draw(page.Canvas{Screen: scUnf, Area: render.Rect{W: w, H: h}, Palette: pal, Live: true}, s)
	for y := 0; y < h; y++ {
		for x := tblX; x < w; x++ {
			c := scUnf.CellAt(x, y)
			if c.FG == pal.Focus || c.BG == pal.Focus || c.BG == pal.FocusBg {
				t.Fatalf("unfocused table must not draw focus chrome at (%d,%d): %+v", x, y, c)
			}
		}
	}
}

func TestDefaultSortFloatsPinnedThenStarredAndExplicitSortOverrides(t *testing.T) {
	s := explorerWorld{
		schemas: []domain.NounSchema{
			{
				Kind:    "document",
				Columns: []string{"title", "pinned", "starred"},
				Properties: []domain.PropertySpec{
					{Name: "title", Type: domain.PropString},
					{Name: "pinned", Type: domain.PropBool},
					{Name: "starred", Type: domain.PropBool},
				},
			},
		},
		recs: map[string][]domain.Record{
			"document": {
				{Kind: "document", ID: "d-plain-1", Props: map[string]any{"title": "Alpha Plain"}},
				{Kind: "document", ID: "d-star-1", Props: map[string]any{"title": "Delta Star", "starred": true}},
				{Kind: "document", ID: "d-pin-1", Props: map[string]any{"title": "Zulu Pin", "pinned": true, "starred": true}},
				{Kind: "document", ID: "d-plain-2", Props: map[string]any{"title": "Bravo Plain"}},
				{Kind: "document", ID: "d-star-2", Props: map[string]any{"title": "Echo Star", "starred": true}},
				{Kind: "document", ID: "d-pin-2", Props: map[string]any{"title": "Yankee Pin", "pinned": true}},
			},
		},
	}

	p := Spec().New().(*Page)
	p.Do(Table(), s)

	rowIDs := func() []string {
		recs := p.records(s)
		out := make([]string, len(recs))
		for i, r := range recs {
			out[i] = r.ID
		}
		return out
	}

	// Default ordering (no explicit sort): pinned -> starred -> plain, preserving relative order in each tier.
	wantDefault := []string{"d-pin-1", "d-pin-2", "d-star-1", "d-star-2", "d-plain-1", "d-plain-2"}
	if got := rowIDs(); !slices.Equal(got, wantDefault) {
		t.Fatalf("default order = %v, want %v", got, wantDefault)
	}

	// Explicit column sort on "title" asc overrides pinned/starred tiering.
	p.Do(page.Command{Name: "cycle_sort"}, s)
	wantAsc := []string{"d-plain-1", "d-plain-2", "d-star-1", "d-star-2", "d-pin-2", "d-pin-1"}
	if got := rowIDs(); !slices.Equal(got, wantAsc) {
		t.Fatalf("title asc order = %v, want %v", got, wantAsc)
	}

	// Desc then clear restores default pinned -> starred -> plain ordering.
	p.Do(page.Command{Name: "cycle_sort"}, s)
	p.Do(page.Command{Name: "cycle_sort"}, s)
	if got := rowIDs(); !slices.Equal(got, wantDefault) {
		t.Fatalf("after clearing sort = %v, want %v", got, wantDefault)
	}
}
