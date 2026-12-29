// Package data is the Data page: the nouns on the left, and a cell-first DB explorer
// table (or tree) of every record of the selected noun on the right.
package data

import (
	"cmp"
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/grid"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
)

const (
	clearPickToken = "__bright_clear_ref__"
	peekExtraH     = 4
)

type Page struct {
	host, tableHost, queryHost *declarative.Host
	rows                       list.List
	nounsFocus                 bool
	nounChosen                 bool
	search                     *searchbox.Box
	viewMode                   map[string]string // per-noun view override: "tree" or "table"
	collapsed                  map[string]bool   // folded tree nodes by Ref().String()
	lastW, lastH               int
	live                       bool
	ruler                      *render.Screen

	scopeOverride string                     // "", "cell", "row", or "column"
	colIdx        int                        // focused column index in active column list
	colOffset     int                        // leftmost visible column index for horizontal scroll
	lastBodyW     int                        // last known table body width from Settle
	expandedCols  map[string]map[string]bool // kind -> col -> expanded
	customWidths  map[string]map[string]int  // kind -> col -> explicit width
	allCols       map[string]bool            // kind -> show all schema + extra properties
	peekExpanded  bool                       // multi-line cell value inspector open
	sortCol       map[string]string          // kind -> sorted column name
	sortDir       map[string]int             // kind -> 1 (asc), -1 (desc), 0 (none)

	pendingRef        domain.Ref
	pendingProp       string
	pendingClearToken string

	conditions        map[string][]domain.QueryCondition // kind -> active JSON query conditions
	matchMode         map[string]string                  // kind -> "and" or "or"
	savedQuery        map[string]string                  // kind -> active saved query title
	schemaOpen        bool                               // inline schema inspector drawer open
	pendingQueryField string
	pendingQueryOp    string
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Pair(cycles.View, "hasTree==true", "cycle_view", "cycle_view")),
		Keys: []page.Key{
			{Name: "tab", Mode: "normal", When: "focus==nouns", EndsCount: true, Intent: page.Command{Name: "table"}},
			{Name: "tab", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "nouns"}},
			{Name: "enter", Mode: "normal", When: "focus==nouns", EndsCount: true, Intent: page.Command{Name: "table"}},
			{Name: "enter", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "open"}},
			{Name: "f", Mode: "normal", When: "hasTree==true", EndsCount: true, Intent: page.Command{Name: "cycle_view"}},
			{Name: "space", Mode: "normal", When: "focus==table && view==tree", EndsCount: true, Intent: page.Command{Name: "toggle_fold"}},
			{Name: "m", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "cycle_scope"}},
			{Name: "O", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "edit_cell"}},
			{Name: "ctrl+e", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "edit_cell"}},
			{Name: "E", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "toggle_expand_col"}},
			{Name: "K", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "toggle_peek"}},
			{Name: "W", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "toggle_all_cols"}},
			{Name: "+", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "widen_col"}},
			{Name: "-", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "narrow_col"}},
			{Name: "=", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "reset_col"}},
			{Name: "~", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "cycle_sort"}},
			{Name: "alt+s", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "cycle_sort"}},
			{Name: "q", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "query_menu"}},
			{Name: "F", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "query_add_filter"}},
			{Name: "Q", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "query_load_saved"}},
		},
	}
}

// Noun is the command that shows the table of the noun at index, in the order of
// Snapshot.Schemas.
func Noun(index int) page.Command { return page.Command{Name: "noun", N: index} }

// Table is the command that puts the focus on the table.
func Table() page.Command { return page.Command{Name: "table"} }

func (p *Page) schema(s page.Snapshot) domain.NounSchema {
	k := p.kind(s)
	for _, sc := range s.Schemas() {
		if sc.Kind == k {
			return sc
		}
	}
	return domain.NounSchema{Kind: k}
}

func (p *Page) activeScope(s page.Snapshot) string {
	switch p.scopeOverride {
	case grid.Cell, grid.Row, grid.Column:
		return p.scopeOverride
	}
	if s.Flag("ui.data_cell_focus", true) {
		return grid.Cell
	}
	return grid.Row
}

func (p *Page) activeView(s page.Snapshot) (mode, parentProp string, hasTree bool) {
	sc := p.schema(s)
	raw := p.rawRecords(s)
	pp := parentPropOf(sc, raw)
	if pp == "" {
		return "table", "", false
	}
	if m := p.viewMode[sc.Kind]; m == "tree" || m == "table" {
		return m, pp, true
	}
	if s.Flag("ui.data_tree_default", false) {
		return "tree", pp, true
	}
	return "table", pp, true
}

func (p *Page) displayRows(s page.Snapshot) ([]domain.Record, []treeRow, string, bool) {
	raw := p.rawRecords(s)
	mode, pp, hasTree := p.activeView(s)
	if mode == "tree" && pp != "" {
		tr := buildTreeRows(raw, pp, p.collapsed)
		recs := make([]domain.Record, len(tr))
		for i, r := range tr {
			recs[i] = r.record()
		}
		return recs, tr, mode, hasTree
	}
	return p.sortedRecords(raw, s), nil, mode, hasTree
}

func recordPriorityTier(r domain.Record, s page.Snapshot) int {
	if r.BoolProp("pinned") {
		return 0
	}
	if s.Starred(r) {
		return 1
	}
	return 2
}

func (p *Page) sortedRecords(raw []domain.Record, s page.Snapshot) []domain.Record {
	if len(raw) < 2 {
		return raw
	}
	kind := p.kind(s)
	col := p.sortCol[kind]
	dir := p.sortDir[kind]
	out := slices.Clone(raw)
	if col == "" || dir == 0 {
		slices.SortStableFunc(out, func(a, b domain.Record) int {
			return cmp.Compare(recordPriorityTier(a, s), recordPriorityTier(b, s))
		})
		return out
	}
	sc := p.schema(s)
	ps, _ := sc.PropertySpec(col)
	slices.SortStableFunc(out, func(a, b domain.Record) int {
		c := compareRecordsByCol(a, b, col, ps, s)
		if dir < 0 {
			return -c
		}
		return c
	})
	return out
}

func (p *Page) activeColumns(s page.Snapshot, rows []domain.Record) []string {
	kind := p.kind(s)
	return columnsFor(p.schema(s), rows, p.allCols[kind])
}

func (p *Page) activeColIndex(cols []string) int {
	if len(cols) == 0 {
		return 0
	}
	return grid.Clamp(p.colIdx, 0, len(cols)-1)
}

func (p *Page) peekExtraLines(h int) int {
	if (p.peekExpanded || p.schemaOpen) && h >= 15 {
		return peekExtraH
	}
	return 0
}

func (p *Page) visibleRowCount(h int) int {
	return max(1, h-rowsTop-1-p.peekExtraLines(h))
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	p.syncNouns(s)
	rows, _, mode, hasTree := p.displayRows(s)
	cols := p.activeColumns(s, rows)
	ci := p.activeColIndex(cols)
	kind := p.kind(s)
	scope := p.activeScope(s)

	f := page.Facts{Search: p.search.Facts(), ModeFor: kind, NewKind: kind, Insets: true}
	if len(rows) > 0 {
		f.Focused, f.HasFocused = rows[p.rows.At(len(rows))], true
	} else if s.Count("noun") > 0 {
		if nRec, ok := s.Record(domain.Ref{Kind: "noun", ID: kind}); ok {
			f.Focused, f.HasFocused = nRec, true
		}
	}
	extra := map[string]string{
		"view":  mode,
		"scope": scope,
	}
	if len(cols) > 0 {
		col := cols[ci]
		extra["column"] = col
		if p.isColExpanded(kind, col) {
			extra["colExpanded"] = "true"
		}
	}
	if p.allCols[kind] {
		extra["allCols"] = "true"
	}
	if p.peekExpanded {
		extra["peek"] = "true"
	}
	if p.schemaOpen {
		extra["schemaOpen"] = "true"
	}
	if conds := p.activeConditions(kind); len(conds) > 0 {
		extra["queryFilters"] = fmt.Sprintf("%d", len(conds))
		extra["queryMatch"] = p.activeMatchMode(kind)
	}
	if scCol := p.sortCol[kind]; scCol != "" && p.sortDir[kind] != 0 {
		extra["sortCol"] = scCol
		if p.sortDir[kind] > 0 {
			extra["sortDir"] = "asc"
		} else {
			extra["sortDir"] = "desc"
		}
	}
	if hasTree {
		extra["hasTree"] = "true"
	}
	if p.nounsFocus {
		c := p.host.Facts(s).Cursor
		c.InHistory = false
		f.Cursor = c
		extra["focus"] = "nouns"
	} else {
		vt, vb := p.rows.ViewRange(len(rows))
		f.Cursor = page.Cursor{
			At: p.rows.At(len(rows)), Size: len(rows), Chrome: 7, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		}
		extra["focus"] = "table"
	}
	f.Extra = extra
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.syncNouns(s)
	return p.host.Do(in, s)
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.SideNavSelect:
		p.selectSideNav(in, s)
		return nil, true
	case page.Command:
		return p.command(in, s), true
	case page.Select:
		if p.nounsFocus {
			p.selectNoun(in.Index, s)
		} else {
			p.rows.Select(in.Index, len(p.records(s)))
		}
		return nil, true
	case page.JumpRoot:
		if !p.nounsFocus {
			_, tr, mode, _ := p.displayRows(s)
			if mode == "tree" && len(tr) > 0 {
				cur := p.rows.At(len(tr))
				next := list.JumpRootIndex(cur, len(tr), in.Delta, func(i int) bool {
					return tr[i].level() == 0
				})
				p.rows.Select(next, len(tr))
			}
		}
		return nil, true
	case page.Show:
		rows := p.records(s)
		if i := slices.IndexFunc(rows, func(r domain.Record) bool { return r.Ref() == in.Record.Ref() }); i >= 0 {
			p.rows.Select(i, len(rows))
		}
		return nil, true
	case page.Column:
		p.moveColumn(in.Step, s)
		return nil, true
	case page.Window:
		if !in.Vertical && !page.UnifiedSideNav(s) {
			p.nounsFocus = in.Step < 0
		}
		return nil, true
	case page.Click:
		return p.click(in, s), true
	case page.Wheel:
		p.wheel(in, s)
		return nil, true
	case page.Search:
		if p.search.Do(in) {
			p.rows.Reset()
		}
		return nil, true
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		if _, tableW, ok := splitFor(in.W, in.H, page.UnifiedSideNav(s)); ok {
			rows := p.records(s)
			p.rows.SetScrollPastEnd(page.ScrollsPastEnd(s))
			p.rows.SettleWithScrolloff(len(rows), p.visibleRowCount(in.H), in.Scrolloff)
			p.lastBodyW = max(10, tableW-1-render.StarGutterWidth)
			p.settleColumns(s, rows)
		}
		return nil, false
	}
	return nil, true
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "region":
		switch in.ID {
		case "nouns":
			p.nounsFocus = true
		case "table":
			p.nounsFocus = false
		}
	case "noun":
		all := kinds(s)
		p.nounsFocus = true
		if len(all) == 0 {
			return nil
		}
		curKind := p.kind(s)
		next := grid.Clamp(in.Index, 0, len(all)-1)
		if in.ID != "" {
			if idx := slices.Index(all, in.ID); idx >= 0 {
				next = idx
			}
		}
		if all[next] != curKind {
			p.selectNoun(next, s)
		} else {
			p.nounChosen = true
			p.host.Focus(all[next])
		}
	case "row", "cell":
		p.nounsFocus = false
		rows := p.records(s)
		p.rows.Select(in.Index, len(rows))
		if in.Kind == "cell" && in.Sub >= 0 {
			cols := p.activeColumns(s, rows)
			if len(cols) > 0 {
				p.colIdx = grid.Clamp(in.Sub, 0, len(cols)-1)
				p.settleColumns(s, rows)
			}
		}
	}
	return nil
}

func (p *Page) wheel(in page.Wheel, s page.Snapshot) {
	if in.Delta == 0 {
		return
	}
	step := 1
	if in.Delta < 0 {
		step = -1
	}
	overNouns := in.Kind == "noun" || (in.Kind == "region" && in.ID == "nouns")
	overTable := in.Kind == "row" || in.Kind == "cell" || (in.Kind == "region" && in.ID == "table")
	if overNouns || (!overTable && p.nounsFocus) {
		p.nounsFocus = true
		all := kinds(s)
		if len(all) == 0 {
			return
		}
		cur, _ := p.host.Current()
		next := grid.Clamp(cur+step, 0, len(all)-1)
		if next != cur {
			p.selectNoun(next, s)
		}
		return
	}
	p.nounsFocus = false
	rows := p.records(s)
	if len(rows) == 0 {
		return
	}
	p.rows.ScrollPast(in.Delta, len(rows))
	p.rows.Select(p.rows.At(len(rows))+step, len(rows))
}

func (p *Page) moveColumn(step int, s page.Snapshot) {
	if step == 0 {
		return
	}
	if p.nounsFocus {
		if step > 0 {
			p.nounsFocus = false
			p.settleColumns(s, p.records(s))
		}
		return
	}

	rows := p.records(s)
	cols := p.activeColumns(s, rows)
	unified := page.UnifiedSideNav(s)
	if len(cols) == 0 {
		if step < 0 && !unified {
			p.nounsFocus = true
		}
		return
	}

	scope := p.activeScope(s)
	if scope == grid.Row {
		if step < 0 {
			if p.colOffset > 0 {
				p.colOffset = max(0, p.colOffset+step)
				p.colIdx = grid.Clamp(p.colIdx, p.colOffset, len(cols)-1)
			} else if !unified {
				p.nounsFocus = true
			}
			return
		}
		widths := p.computeWidths(s, cols, rows, p.effectiveBodyW())
		if grid.Visible(widths, p.effectiveBodyW(), p.colOffset).Right {
			p.colOffset = grid.Clamp(p.colOffset+step, 0, len(cols)-1)
			if p.colIdx < p.colOffset {
				p.colIdx = p.colOffset
			}
		}
		return
	}

	// Cell and Column modes move across columns; moving left from column 0 returns to nouns.
	cur := p.activeColIndex(cols)
	if step < 0 && cur == 0 {
		if !unified {
			p.nounsFocus = true
		}
		return
	}
	p.colIdx = grid.Clamp(cur+step, 0, len(cols)-1)
	p.settleColumns(s, rows)
}

func (p *Page) effectiveBodyW() int {
	if p.lastBodyW > 0 {
		return p.lastBodyW
	}
	return 80
}

func (p *Page) computeWidths(s page.Snapshot, cols []string, rows []domain.Record, bodyW int) []int {
	kind := p.kind(s)
	autoExpand := s.Flag("ui.table_auto_expand_col", true)
	hasFocus := !p.nounsFocus && p.activeScope(s) != grid.Row
	return columnWidths(cols, p.schema(s), rows, s, bodyW, p.expandedCols[kind], p.customWidths[kind], p.allCols[kind], autoExpand, p.activeColIndex(cols), hasFocus)
}

func (p *Page) settleColumns(s page.Snapshot, rows []domain.Record) {
	cols := p.activeColumns(s, rows)
	if len(cols) == 0 {
		p.colIdx = 0
		p.colOffset = 0
		return
	}
	p.colIdx = grid.Clamp(p.colIdx, 0, len(cols)-1)
	widths := p.computeWidths(s, cols, rows, p.effectiveBodyW())
	p.colOffset = grid.Offset(widths, p.effectiveBodyW(), p.colIdx, p.colOffset)
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	switch c.Name {
	case "nouns":
		if page.UnifiedSideNav(s) {
			return []page.Effect{page.FocusNav{}}
		}
		p.nounsFocus = true
	case "table":
		p.nounsFocus = false
	case "noun":
		p.selectNoun(c.N, s)
		p.nounsFocus = false
	case "open":
		if rows := p.records(s); len(rows) > 0 {
			return []page.Effect{page.Open{Ref: rows[p.rows.At(len(rows))].Ref()}}
		}
	case "cycle_view":
		return p.cycleView(s)
	case "toggle_fold":
		return p.toggleFold(s)
	case "cycle_scope":
		return p.cycleScope(s)
	case "edit_cell":
		return p.editCell(s)
	case "apply_cell_pick":
		return p.applyCellPick(c.Arg)
	case "toggle_expand_col":
		return p.toggleExpandCol(s)
	case "toggle_peek":
		p.peekExpanded = !p.peekExpanded
		if p.peekExpanded {
			p.schemaOpen = false
			return []page.Effect{page.Status{Text: "Cell inspector open (K to close · O edit)"}}
		}
		return []page.Effect{page.Status{Text: "Cell inspector closed"}}
	case "toggle_schema":
		return p.toggleSchema(s)
	case "query_menu":
		return p.openQueryMenu(s)
	case "query_menu_pick":
		return p.applyQueryMenuPick(c.Arg, s)
	case "query_add_filter":
		return p.openFilterFieldPicker(s)
	case "query_pick_field":
		return p.applyFilterFieldPick(c.Arg, s)
	case "query_pick_op":
		return p.applyFilterOpPick(c.Arg, s)
	case "query_pick_value":
		return p.applyFilterValue(c.Arg, s)
	case "query_remove_pick":
		return p.applyRemoveFilterPick(c.Arg, s)
	case "query_clear_filters":
		return p.clearQueryFilters(s)
	case "query_sort_pick":
		return p.applySortFieldPick(c.Arg, s)
	case "query_save":
		return p.promptSaveQuery(s)
	case "query_save_submit":
		return p.saveQueryWithTitle(c.Arg, s)
	case "query_load_saved":
		return p.openSavedQueryPicker(s)
	case "load_query":
		return p.loadSavedQuery(c.Arg, s)
	case "toggle_all_cols":
		return p.toggleAllCols(s)
	case "widen_col":
		return p.adjustColWidth(s, grid.Step)
	case "narrow_col":
		return p.adjustColWidth(s, -grid.Step)
	case "reset_col":
		return p.resetColWidth(s)
	case "cycle_sort":
		return p.cycleSort(s)
	}
	return nil
}

func (p *Page) cycleView(s page.Snapshot) []page.Effect {
	rows, _, mode, hasTree := p.displayRows(s)
	if !hasTree {
		return nil
	}
	var focused domain.Ref
	if len(rows) > 0 {
		focused = rows[p.rows.At(len(rows))].Ref()
	}
	next := "tree"
	if mode == "tree" {
		next = "table"
	}
	if p.viewMode == nil {
		p.viewMode = map[string]string{}
	}
	p.viewMode[p.kind(s)] = next
	newRows := p.records(s)
	if !focused.IsZero() {
		if i := slices.IndexFunc(newRows, func(r domain.Record) bool { return r.Ref() == focused }); i >= 0 {
			p.rows.Select(i, len(newRows))
		}
	}
	return []page.Effect{page.Status{Text: p.kind(s) + " view: " + next + " (f to cycle)"}}
}

func (p *Page) toggleFold(s page.Snapshot) []page.Effect {
	_, tr, mode, _ := p.displayRows(s)
	if mode != "tree" || len(tr) == 0 {
		return nil
	}
	cur := tr[p.rows.At(len(tr))]
	if !cur.foldable() {
		return nil
	}
	if p.collapsed == nil {
		p.collapsed = map[string]bool{}
	}
	key := cur.record().Ref().String()
	p.collapsed[key] = !p.collapsed[key]
	return nil
}

func (p *Page) cycleScope(s page.Snapshot) []page.Effect {
	cur := p.activeScope(s)
	next := grid.NextScope(cur)
	p.scopeOverride = next
	p.settleColumns(s, p.records(s))
	return []page.Effect{page.Status{Text: fmt.Sprintf("Table focus: %s (m to cycle cell/row/column)", next)}}
}

func (p *Page) editCell(s page.Snapshot) []page.Effect {
	rows := p.records(s)
	if len(rows) == 0 {
		return nil
	}
	cols := p.activeColumns(s, rows)
	if len(cols) == 0 {
		return nil
	}
	rec := rows[p.rows.At(len(rows))]
	col := cols[p.activeColIndex(cols)]
	sc := p.schema(s)
	ps, _ := propertySpecFor(sc, rec, col)

	// 1. Boolean cell: instant 1-key toggle via Patch.
	_, isRawBool := rec.Props[col].(bool)
	if ps.Type == domain.PropBool || (ps.Type == "" && isRawBool) {
		next := !rec.BoolProp(col)
		return []page.Effect{
			page.Patch{Ref: rec.Ref(), Props: map[string]any{col: next}, Status: true},
			page.Status{Text: fmt.Sprintf("Set %s.%s = %v", cmp.Or(rec.Title(), rec.ID), col, next)},
		}
	}

	// 2. Enum cell: crisp fuzzy picker that patches just this property.
	if ps.Type == domain.PropEnum && len(ps.Options) > 0 {
		cur := rec.StringProp(col)
		choices := make([]page.Choice, 0, len(ps.Options))
		for _, opt := range ps.Options {
			ch := page.Choice{ID: opt, Label: opt, Badge: "enum", Color: opt}
			if opt == cur {
				ch.Badge = "current"
				ch.Color = "emerald"
			}
			choices = append(choices, ch)
		}
		p.pendingRef = rec.Ref()
		p.pendingProp = col
		p.pendingClearToken = ""
		return []page.Effect{page.Pick{
			Title:   fmt.Sprintf("Set %s · %s", cmp.Or(rec.Title(), rec.ID), col),
			Hint:    fmt.Sprintf("Pick %s value", col),
			Choices: choices,
			Arg:     "apply_cell_pick",
		}}
	}

	// 3. Ref cell: fuzzy record picker (with clear option + inline create).
	if ps.Type == domain.PropRef && ps.TargetKind != "" {
		cur := rec.StringProp(col)
		targets := s.Find(ps.TargetKind, "")
		choices := make([]page.Choice, 0, len(targets)+1)
		choices = append(choices, page.Choice{
			ID:     clearPickToken,
			Label:  "(none)",
			Detail: "Clear " + col,
			Color:  "muted",
		})
		for _, target := range targets {
			ch := page.Choice{
				ID:     target.ID,
				Label:  cmp.Or(target.Title(), target.ID),
				Detail: target.ID,
				Badge:  ps.TargetKind,
				Color:  "cyan",
			}
			if target.ID == cur {
				ch.Badge = "current"
				ch.Color = "emerald"
			}
			choices = append(choices, ch)
		}
		p.pendingRef = rec.Ref()
		p.pendingProp = col
		p.pendingClearToken = clearPickToken
		return []page.Effect{page.Pick{
			Title:   fmt.Sprintf("Pick %s for %s.%s", ps.TargetKind, cmp.Or(rec.Title(), rec.ID), col),
			Hint:    fmt.Sprintf("ref -> %s", ps.TargetKind),
			Choices: choices,
			Create:  ps.TargetKind,
			Arg:     "apply_cell_pick",
		}}
	}

	// 4. All other properties (string, text, int, path, url, json, tags, id, kind, custom):
	// open the full typed record form focused directly on this cell's property.
	return []page.Effect{page.Reapply{
		Change: domain.ChangeSet{Ref: rec.Ref(), After: rec},
		Focus:  col,
	}}
}

func (p *Page) applyCellPick(arg string) []page.Effect {
	if p.pendingRef.IsZero() || p.pendingProp == "" {
		return nil
	}
	ref, prop, clearTok := p.pendingRef, p.pendingProp, p.pendingClearToken
	p.pendingRef = domain.Ref{}
	p.pendingProp = ""
	p.pendingClearToken = ""

	val := arg
	if clearTok != "" && val == clearTok {
		val = ""
	}
	return []page.Effect{
		page.Patch{Ref: ref, Props: map[string]any{prop: val}, Status: true},
		page.Status{Text: fmt.Sprintf("Set %s.%s = %s", ref.ID, prop, cmp.Or(val, "(empty)"))},
	}
}

func (p *Page) isColExpanded(kind, col string) bool {
	return p.expandedCols[kind][col]
}

func (p *Page) toggleExpandCol(s page.Snapshot) []page.Effect {
	rows := p.records(s)
	cols := p.activeColumns(s, rows)
	if len(cols) == 0 {
		return nil
	}
	kind := p.kind(s)
	col := cols[p.activeColIndex(cols)]
	if p.expandedCols == nil {
		p.expandedCols = map[string]map[string]bool{}
	}
	if p.expandedCols[kind] == nil {
		p.expandedCols[kind] = map[string]bool{}
	}
	next := !p.expandedCols[kind][col]
	p.expandedCols[kind][col] = next
	p.settleColumns(s, rows)
	if next {
		return []page.Effect{page.Status{Text: fmt.Sprintf("Expanded column %s (E collapse · +/- resize)", col)}}
	}
	return []page.Effect{page.Status{Text: fmt.Sprintf("Collapsed column %s", col)}}
}

func (p *Page) toggleAllCols(s page.Snapshot) []page.Effect {
	kind := p.kind(s)
	rows := p.records(s)
	oldCols := p.activeColumns(s, rows)
	curColName := ""
	if len(oldCols) > 0 {
		curColName = oldCols[p.activeColIndex(oldCols)]
	}
	if p.allCols == nil {
		p.allCols = map[string]bool{}
	}
	p.allCols[kind] = !p.allCols[kind]
	newCols := p.activeColumns(s, rows)
	if curColName != "" {
		if idx := slices.Index(newCols, curColName); idx >= 0 {
			p.colIdx = idx
		}
	}
	p.settleColumns(s, rows)
	if p.allCols[kind] {
		return []page.Effect{page.Status{Text: fmt.Sprintf("%s: showing all %d columns (h/l scroll · W summary)", kind, len(newCols))}}
	}
	return []page.Effect{page.Status{Text: fmt.Sprintf("%s: showing %d summary columns (W all)", kind, len(newCols))}}
}

func (p *Page) adjustColWidth(s page.Snapshot, delta int) []page.Effect {
	rows := p.records(s)
	cols := p.activeColumns(s, rows)
	if len(cols) == 0 {
		return nil
	}
	kind := p.kind(s)
	ci := p.activeColIndex(cols)
	col := cols[ci]
	bodyW := p.effectiveBodyW()
	widths := p.computeWidths(s, cols, rows, bodyW)
	nextW := grid.Clamp(widths[ci]+delta, grid.MinWidth, bodyW)

	if p.expandedCols != nil && p.expandedCols[kind] != nil {
		delete(p.expandedCols[kind], col)
	}
	if p.customWidths == nil {
		p.customWidths = map[string]map[string]int{}
	}
	if p.customWidths[kind] == nil {
		p.customWidths[kind] = map[string]int{}
	}
	p.customWidths[kind][col] = nextW
	p.settleColumns(s, rows)
	return []page.Effect{page.Status{Text: fmt.Sprintf("Column %s width: %d (= reset)", col, nextW)}}
}

func (p *Page) resetColWidth(s page.Snapshot) []page.Effect {
	rows := p.records(s)
	cols := p.activeColumns(s, rows)
	if len(cols) == 0 {
		return nil
	}
	kind := p.kind(s)
	col := cols[p.activeColIndex(cols)]
	if p.expandedCols[kind] != nil {
		delete(p.expandedCols[kind], col)
	}
	if p.customWidths[kind] != nil {
		delete(p.customWidths[kind], col)
	}
	p.settleColumns(s, rows)
	return []page.Effect{page.Status{Text: fmt.Sprintf("Reset column %s width", col)}}
}

func (p *Page) cycleSort(s page.Snapshot) []page.Effect {
	rows, _, mode, _ := p.displayRows(s)
	if mode == "tree" {
		return []page.Effect{page.Status{Text: "Sort applies in table view (press f for table)"}}
	}
	cols := p.activeColumns(s, rows)
	if len(cols) == 0 {
		return nil
	}
	kind := p.kind(s)
	col := cols[p.activeColIndex(cols)]

	var focused domain.Ref
	if len(rows) > 0 {
		focused = rows[p.rows.At(len(rows))].Ref()
	}

	if p.sortCol == nil {
		p.sortCol = map[string]string{}
	}
	if p.sortDir == nil {
		p.sortDir = map[string]int{}
	}
	switch {
	case p.sortCol[kind] != col:
		p.sortCol[kind] = col
		p.sortDir[kind] = 1
	case p.sortDir[kind] == 1:
		p.sortDir[kind] = -1
	default:
		delete(p.sortCol, kind)
		delete(p.sortDir, kind)
	}

	newRows := p.records(s)
	if !focused.IsZero() {
		if i := slices.IndexFunc(newRows, func(r domain.Record) bool { return r.Ref() == focused }); i >= 0 {
			p.rows.Select(i, len(newRows))
		}
	}
	if dir := p.sortDir[kind]; dir != 0 {
		arrow := "▲"
		if dir < 0 {
			arrow = "▼"
		}
		return []page.Effect{page.Status{Text: fmt.Sprintf("Sorted %s by %s %s (~ to cycle)", kind, col, arrow)}}
	}
	return []page.Effect{page.Status{Text: fmt.Sprintf("Cleared %s sort", kind)}}
}

func (p *Page) selectNoun(index int, s page.Snapshot) {
	p.nounChosen = true
	all := kinds(s)
	p.host.Focus(all[grid.Clamp(index, 0, len(all)-1)])
	p.rows.Reset()
	p.colIdx = 0
	p.colOffset = 0
	p.pendingRef = domain.Ref{}
	p.pendingProp = ""
	p.pendingClearToken = ""
}

// kind is the selected noun.
func (p *Page) kind(s page.Snapshot) string {
	all := kinds(s)
	at, _ := p.host.Current()
	return all[grid.Clamp(at, 0, len(all)-1)]
}

// isScopeExemptNoun reports whether kind is a config/meta noun that must stay
// unfiltered by workspace scopes so users can always inspect and edit scopes
// and system definitions in Data Explorer.
func isScopeExemptNoun(kind string) bool {
	switch kind {
	case "scope", "setting", "noun", "view", "mode", "binding", "theme", "harness", "profile", "filter_mode", "prompt", "verb", "query":
		return true
	default:
		return false
	}
}

// rawRecords are the underlying records of the selected noun narrowed by search,
// active workspace scope, and Query Builder conditions (config/meta nouns stay unfiltered by scope).
func (p *Page) rawRecords(s page.Snapshot) []domain.Record {
	kind := p.kind(s)
	rows := s.Find(kind, p.search.Text())
	if !isScopeExemptNoun(kind) {
		if _, ok := page.ActiveScope(s); ok {
			out := make([]domain.Record, 0, len(rows))
			for _, rec := range rows {
				if page.ScopeMatches(s, rec) {
					out = append(out, rec)
				}
			}
			rows = out
		}
	}
	return p.filterByQuery(kind, rows)
}

// records are the displayed rows in the active view (Tree or Table).
func (p *Page) records(s page.Snapshot) []domain.Record {
	rows, _, _, _ := p.displayRows(s)
	return rows
}

// kinds lists the nouns. It is never empty: a store without schemas still has the built-in
// nouns.
func kinds(s page.Snapshot) []string {
	schemas := s.Schemas()
	if len(schemas) == 0 {
		return []string{"project", "task", "pane", "turn", "pipeline", "step", "document", "snippet", "decision", "question", "pr", "slack_message", "video", "link", "schedule", "pomodoro", "profile", "noun"}
	}
	out := make([]string, 0, len(schemas))
	for _, sc := range schemas {
		out = append(out, sc.Kind)
	}
	return out
}

// Found are the records that match, or none beside them in the list of nouns.
func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	if p.nounsFocus {
		return nil, true
	}
	return searchbox.FoundRecords(p.records(s), match), true
}
