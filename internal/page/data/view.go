package data

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/grid"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	nounsTop = 3 // lines above the first noun
	rowsTop  = 5 // lines above the first record
)

func newPage() *Page {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("data view.json: " + err.Error())
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p := &Page{
		nounsFocus: true, search: searchbox.New(), ruler: render.NewScreen(1, 1),
		viewMode: map[string]string{}, collapsed: map[string]bool{}, expandedCols: map[string]map[string]bool{},
		customWidths: map[string]map[string]int{}, allCols: map[string]bool{}, sortCol: map[string]string{},
		sortDir: map[string]int{}, conditions: map[string][]domain.QueryCondition{}, matchMode: map[string]string{}, savedQuery: map[string]string{},
	}
	p.host = declarative.New(declarative.Spec{
		View: parts["page"], Arrange: presenter.NewList, MinW: 40, MinH: 10, Chrome: 4, Margin: true,
		Stamp: p.pageStamp, Read: p.readNouns, Do: p.do,
		Painters: map[string]declarative.Painter{
			"tableArea": func(at declarative.Place) {
				sub := at.Canvas
				sub.Area = at.Rect
				p.tableHost.Draw(sub, at.Snapshot)
			},
		},
	})
	p.tableHost = declarative.New(declarative.Spec{
		View: parts["table"], Arrange: presenter.NewList,
		Stamp: p.pageStamp,
		Read: func(s page.Snapshot) declarative.Reading {
			return declarative.Reading{Values: func() []value.Field { return p.pageValues(s) }}
		},
		Do: noop,
		Painters: map[string]declarative.Painter{
			"tableGrid": p.paintTableGrid, "dots": p.paintDots,
			"queryBar": func(at declarative.Place) {
				p.queryHost.Draw(page.Canvas{Screen: at.Canvas.Screen, Area: at.Rect, Palette: at.Canvas.Palette, Live: at.Canvas.Live}, at.Snapshot)
			},
		},
	})
	p.queryHost = declarative.New(declarative.Spec{View: parts["query"], Arrange: presenter.NewList, Stamp: p.queryStamp, Read: p.readQueryBar, Do: noop})
	return p
}

func (p *Page) pageStamp(s page.Snapshot) string {
	ver := int64(0)
	if s != nil {
		ver = page.Version(s)
	}
	return fmt.Sprintf("%d %d %d %d %t %t %d %d %d %q %s %t %t",
		ver, p.stateSeq, p.lastW, p.lastH, p.live, p.nounsFocus,
		p.host.At(), p.colIdx, p.colOffset, p.search.Text(),
		p.scopeOverride, p.peekExpanded, p.schemaOpen)
}

func (p *Page) queryStamp(s page.Snapshot) string {
	ver := int64(0)
	if s != nil {
		ver = page.Version(s, "binding", "setting")
	}
	return fmt.Sprintf("%d %d %d", ver, p.stateSeq, p.host.At())
}

func (p *Page) syncNouns(s page.Snapshot) {
	if page.UnifiedSideNav(s) {
		p.nounsFocus = false
	}
	p.host.Refresh(s)
	if !p.nounChosen {
		all := kinds(s)
		if at, ok := p.host.Current(); ok && at == 0 && len(all) > 1 && s.Count(all[0]) == 0 {
			for _, k := range all {
				if s.Count(k) > 0 {
					p.host.Focus(k)
					p.nounChosen = true
					p.stateSeq++
					return
				}
			}
		}
	}
}

// split divides the width into the noun list and the table. It is false when the area is too small.
func split(w, h int) (side, table int, ok bool) {
	side = 24
	if w < 70 {
		side = 18
	}
	return side, w - side - 4, w >= 40 && h >= 10
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.lastW, p.lastH, p.live = c.Area.W, c.Area.H, c.Live
	p.syncNouns(s)
	p.host.Draw(c, s)
}

func (p *Page) readNouns(s page.Snapshot) declarative.Reading {
	schemas := map[string]domain.NounSchema{}
	for _, sc := range s.Schemas() {
		schemas[sc.Kind] = sc
	}
	all := kinds(s)
	sideW, _, _ := split(p.lastW, p.lastH)
	if sideW == 0 {
		sideW = 24
	}
	lines := make([]declarative.Line, len(all))
	for i, k := range all {
		kind, sc, hasSC := k, schemas[k], false
		sc, hasSC = schemas[kind]
		lines[i] = declarative.Line{
			Key: kind,
			Values: func() []value.Field {
				icon, tone := "◆", "cyan"
				if hasSC {
					icon, tone = cmp.Or(sc.Icon, icon), cmp.Or(sc.Color, tone)
				}
				label := kind
				if maxW := max(1, sideW-10); runewidth.StringWidth(label) > maxW {
					label = runewidth.Truncate(label, maxW, "…")
				}
				return []value.Field{declarative.Toned("icon", icon, tone), declarative.Text("kind", label), declarative.Text("count", strconv.Itoa(s.Count(kind)))}
			},
		}
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field { return p.pageValues(s) }}
}

func (p *Page) pageValues(s page.Snapshot) []value.Field {
	unified := page.UnifiedSideNav(s)
	sideW, tblW, _ := splitFor(p.lastW, p.lastH, unified)
	if tblW <= 0 {
		tblW = max(20, p.lastW-sideW-4)
	}
	sc := p.schema(s)
	kind := sc.Kind
	rows, _, mode, hasTree := p.displayRows(s)
	scope := p.activeScope(s)
	activeScope, hasActiveScope := page.ActiveScope(s)
	scopedNoun := hasActiveScope && !isScopeExemptNoun(kind)
	filter, conds := strings.TrimSpace(p.search.Text()), p.activeConditions(kind)
	nounsFocused, tableFocused := p.live && p.nounsFocus, p.live && !p.nounsFocus

	hdr := fmt.Sprintf("%s %s (%d records)", sc.Icon, kind, len(rows))
	if filter != "" || len(conds) > 0 {
		hdr = fmt.Sprintf("%s %s (%d/%d matching)", sc.Icon, kind, len(rows), s.Count(kind))
	} else if scopedNoun {
		hdr = fmt.Sprintf("%s %s (%d/%d in scope)", sc.Icon, kind, len(rows), s.Count(kind))
	}
	leadBadge := ""
	if tableFocused {
		leadBadge = grid.ScopeLabel(scope) + " · FOCUSED"
		if mode == "tree" {
			leadBadge = "TREE · " + leadBadge
		}
		leadBadge = " " + leadBadge + " "
	} else if hasTree {
		leadBadge = map[bool]string{true: " TREE ", false: " TABLE "}[mode == "tree"]
	}
	scopeBadge, scopeColor := "", "violet"
	if hasActiveScope {
		scopeBadge = " " + cmp.Or(activeScope.Icon, domain.DefaultScopeIcon) + " " + cmp.Or(render.Truncate(activeScope.Title, 20), activeScope.ID) + " "
		scopeColor = scopeColorToken(activeScope.Color)
	}
	filterBadge := ""
	if filter != "" {
		clearHint := page.Hint("clear", "esc")
		if s.Flag(domain.UnifiedFilterModesSetting, true) {
			ml, _ := p.search.Matcher(s, kind).PillBadge(page.FilterModeKey(s, "normal"))
			sk := cmp.Or(page.ActionKey(s, "ui.search.open", "/"), "/")
			filterBadge = " " + page.JoinHints(ml, fmt.Sprintf("%s%s (%d/%d)", sk, filter, len(rows), s.Count(kind)), clearHint) + " "
		} else {
			filterBadge = " " + page.JoinHints("FILTER: "+filter, clearHint) + " "
		}
	}
	viewHint := ""
	if hasTree {
		if mode == "tree" {
			viewHint = page.JoinHints(
				page.Hint("table", dataKey(s, "cycle_view", "f")),
				page.Hint("fold", dataKey(s, "toggle_fold", "space")),
			)
		} else {
			viewHint = page.Hint("tree", dataKey(s, "cycle_view", "f"))
		}
	}
	focusHint := page.JoinHints(
		page.HintWith(" / ", "focus", page.MotionKey(s, "column", 1, "l"), dataKey(s, "table", "enter")),
		page.Hint("filter", page.ActionKey(s, "ui.search.open", "/")),
		viewHint,
	)
	headerText := hdr
	if focusHint != "" {
		headerText = hdr + "  (" + focusHint + ")"
	}
	if tableFocused {
		headerText = page.JoinHints(hdr, viewHint,
			page.Hint("query", dataKey(s, "query_menu", "q")),
			page.Hint("mode", dataKey(s, "cycle_scope", "m")),
			page.Hint("edit", dataKey(s, "edit_cell", "O")),
			page.Hint("expand", dataKey(s, "toggle_expand_col", "E")),
			page.Hint("peek", dataKey(s, "toggle_peek", "K")),
		)
	}
	var focusedRec domain.Record
	hasFocusedRec, dotsW := len(rows) > 0, 0
	if hasFocusedRec {
		focusedRec = rows[p.rows.At(len(rows))]
		dotsW = max(0, tblW-page.DrawRightDots(p.ruler, 16, tblW, -1, focusedRec, 0, render.Palette{}, s))
	}
	cols := p.activeColumns(s, rows)
	activeCol, bodyW := p.activeColIndex(cols), max(10, tblW-1-render.StarGutterWidth)
	widths := p.computeWidths(s, cols, rows, bodyW)
	view := grid.Visible(widths, bodyW, grid.Offset(widths, bodyW, activeCol, p.colOffset))
	colLeft, colMeta, colRight := p.columnMetaParts(s, sc, cols, activeCol, widths, view, focusedRec, hasFocusedRec)

	peekExtra := p.peekExtraLines(p.lastH)
	showSchema := p.schemaOpen && peekExtra > 0
	showInspector := hasFocusedRec && len(cols) > 0 && !p.schemaOpen && peekExtra > 0
	showPeek := hasFocusedRec && len(cols) > 0 && peekExtra == 0
	fields := []value.Field{
		declarative.Flag("unifiedSideNav", unified),
		declarative.Flag("nounsFocused", nounsFocused), declarative.Flag("tableFocused", tableFocused),
		declarative.Flag("hasLeadBadge", leadBadge != ""), declarative.Text("leadBadge", leadBadge),
		declarative.Flag("hasScope", hasActiveScope), declarative.Text("scopeBadge", scopeBadge), declarative.Text("scopeColor", scopeColor),
		declarative.Flag("hasFilter", filter != ""), declarative.Text("filterBadge", filterBadge), declarative.Text("headerText", headerText),
		declarative.Flag("showQueryBar", s.Flag("ui.data_query_bar", true) && len(conds) > 0),
		declarative.Flag("hasDesc", sc.Description != ""), declarative.Text("desc", sc.Description),
		{Name: "dotsW", Value: value.IntOf(dotsW)},
		declarative.Text("colLeft", colLeft), declarative.Text("colMeta", colMeta), declarative.Text("colRight", colRight),
		declarative.Flag("showSchema", showSchema), declarative.Flag("showInspector", showInspector), declarative.Flag("showPeek", showPeek),
	}
	if showPeek {
		fields = append(fields, declarative.Words("peekWords", p.peekWords(sc, focusedRec, cols[activeCol], activeCol, len(cols), scope, s)...))
	}
	if showInspector {
		fields = append(fields, p.inspectorFields(tblW, sc, focusedRec, cols[activeCol], activeCol, len(cols), scope, s)...)
	}
	if showSchema {
		fields = append(fields, p.schemaFields(s, tblW, sc, rows)...)
	}
	return fields
}

func dataKey(s page.Snapshot, cmd, fb string) string {
	return page.CommandKey(s, "data", cmd, 0, fb)
}

func (p *Page) columnMetaParts(s page.Snapshot, sc domain.NounSchema, cols []string, activeCol int, widths []int, view grid.View, rec domain.Record, hasRec bool) (left, meta, right string) {
	if len(cols) == 0 {
		return "", "", ""
	}
	kind, col := sc.Kind, cols[activeCol]
	if view.Right && len(view.Cols) > 0 {
		if hiddenR := len(cols) - 1 - view.Cols[len(view.Cols)-1]; hiddenR > 0 {
			right = fmt.Sprintf("+%d cols ▶", hiddenR)
		} else {
			right = "more ▶"
		}
	}
	if view.Left && len(view.Cols) > 0 {
		left = fmt.Sprintf("◀ +%d ", view.Cols[0])
	}
	parts := []string{fmt.Sprintf("col %d/%d · %s [%s]", activeCol+1, len(cols), col, propertyTypeLabel(sc, rec, col))}
	if activeCol < len(widths) {
		parts = append(parts, fmt.Sprintf("w:%d", widths[activeCol]))
	}
	if p.isColExpanded(kind, col) {
		parts = append(parts, "WIDE")
	}
	if p.allCols[kind] {
		parts = append(parts, "ALL COLS")
	}
	if scCol := p.sortCol[kind]; scCol != "" && p.sortDir[kind] != 0 {
		parts = append(parts, fmt.Sprintf("sort:%s %s", scCol, map[bool]string{true: "▼", false: "▲"}[p.sortDir[kind] < 0]))
	}
	if len(p.activeConditions(kind)) == 0 {
		if qh := page.JoinHints(
			page.Hint("+filter", dataKey(s, "query_add_filter", "F")),
			page.Hint("query", dataKey(s, "query_menu", "q")),
			page.Hint("saved", dataKey(s, "query_load_saved", "Q")),
		); qh != "" {
			parts = append(parts, qh)
		}
	}
	if !hasRec {
		parts = append(parts, "empty")
	}
	return left, strings.Join(parts, " · "), right
}

func (p *Page) peekWords(sc domain.NounSchema, rec domain.Record, col string, activeCol, totalCols int, scope string, s page.Snapshot) []declarative.Word {
	out := []declarative.Word{
		{Text: grid.ScopeLabel(scope), Tone: "cyan", Bold: true, Cut: true},
		{Text: fmt.Sprintf(" %d/%d ", activeCol+1, totalCols), Tone: "muted", Cut: true},
		{Text: col, Tone: "blue", Bold: true, Cut: true},
		{Text: " [" + propertyTypeLabel(sc, rec, col) + "]", Tone: "muted", Cut: true},
	}
	if p.isColExpanded(sc.Kind, col) {
		out = append(out, declarative.Word{Text: " WIDE", Tone: "amber", Bold: true, Cut: true})
	}
	val, tone := formatPeekValue(s, rec, col), "text"
	if val == "(empty)" {
		tone = "muted"
	}
	return append(out, declarative.Word{Text: " │ ", Tone: "border", Cut: true}, declarative.Word{Text: val, Tone: tone})
}

func (p *Page) inspectorFields(w int, sc domain.NounSchema, rec domain.Record, col string, activeCol, totalCols int, scope string, s page.Snapshot) []value.Field {
	head := fmt.Sprintf(" INSPECT %s:%s · %s [%s] (%d/%d · %s) ", rec.Kind, rec.ID, col, propertyTypeLabel(sc, rec, col), activeCol+1, totalCols, scope)
	hint := page.JoinHints(
		page.Hint("edit", dataKey(s, "edit_cell", "O")),
		page.Hint("expand", dataKey(s, "toggle_expand_col", "E")),
		page.Hint("close", dataKey(s, "toggle_peek", "K")),
	)
	if hint != "" {
		hint = " " + hint + " "
	}
	hintW := runewidth.StringWidth(hint)
	if w <= hintW+4 {
		hint = ""
	}
	if maxW := max(0, w-hintW-2); runewidth.StringWidth(head) > maxW {
		head = runewidth.Truncate(head, maxW, "…")
	}
	rawVal := s.Text(rec, col)
	if raw := cellRawText(rec, col); raw != "" && raw != rawVal {
		rawVal += "\nraw: " + raw
	}
	if ps, ok := propertySpecFor(sc, rec, col); ok && len(ps.Options) > 0 {
		rawVal += "\noptions: " + strings.Join(ps.Options, ", ")
	}
	wrapped := grid.Wrap(rawVal, max(1, w-4), peekExtraH)
	fields := []value.Field{declarative.Text("inspectHead", head), declarative.Text("inspectHint", hint)}
	for i := range peekExtraH {
		line := ""
		if i < len(wrapped) {
			line = wrapped[i]
		}
		dim := line == "(empty)" || strings.HasPrefix(line, "raw: ") || strings.HasPrefix(line, "options: ")
		fields = append(fields, declarative.Text(fmt.Sprintf("inspect%d", i), line), declarative.Flag(fmt.Sprintf("inspect%dDim", i), dim))
	}
	return fields
}

func (p *Page) schemaFields(s page.Snapshot, w int, sc domain.NounSchema, rows []domain.Record) []value.Field {
	head := fmt.Sprintf(" SCHEMA %s (%d properties · label:%s", sc.Kind, len(sc.Properties), sc.EffectiveLabelProp())
	if sc.ParentProp != "" {
		head += " · parent:" + sc.ParentProp
	}
	if sc.MinorMode != "" {
		head += " · mode:" + sc.MinorMode
	}
	head += ") "
	hint := page.JoinHints(
		page.Hint("menu closes", dataKey(s, "query_menu", "q")),
		page.Hint("filter", dataKey(s, "query_add_filter", "F")),
		page.Hint("all cols", dataKey(s, "toggle_all_cols", "W")),
	)
	if hint != "" {
		hint = " " + hint + " "
	}
	hintW := runewidth.StringWidth(hint)
	if w <= hintW+4 {
		hint = ""
	}
	if maxW := max(0, w-hintW-2); runewidth.StringWidth(head) > maxW {
		head = runewidth.Truncate(head, maxW, "…")
	}
	summarySet, seen := map[string]bool{sc.EffectiveLabelProp(): true, "id": true}, map[string]bool{}
	for _, col := range sc.Columns {
		summarySet[col] = true
	}
	var entries, adhoc, lines []string
	for _, ps := range sc.Properties {
		seen[ps.Name] = true
		t := cmp.Or(string(ps.Type), "string")
		if ps.Type == domain.PropRef && ps.TargetKind != "" {
			t = "ref->" + ps.TargetKind
		} else if ps.Type == domain.PropEnum && len(ps.Options) > 0 {
			t = "enum(" + strings.Join(ps.Options, "|") + ")"
		}
		entries = append(entries, map[bool]string{true: "★"}[summarySet[ps.Name]]+ps.Name+"["+t+"]")
	}
	for _, rec := range rows[:min(len(rows), 200)] {
		for k := range rec.Props {
			if !seen[k] {
				seen[k], adhoc = true, append(adhoc, k)
			}
		}
	}
	sort.Strings(adhoc)
	if len(entries) > 0 {
		lines = append(lines, "Properties (★ summary): "+strings.Join(entries, " · "))
	}
	if len(adhoc) > 0 {
		lines = append(lines, "Extra JSON props: "+strings.Join(adhoc, ", "))
	}
	wrapped := wrapSchemaLines(strings.Join(lines, "\n"), max(1, w-4), peekExtraH)
	fields := []value.Field{declarative.Text("schemaHead", head), declarative.Text("schemaHint", hint)}
	for i := range peekExtraH {
		line, tone := "", "text"
		if i < len(wrapped) {
			line = wrapped[i]
		}
		if strings.HasPrefix(line, "Extra JSON props:") {
			tone = "cyan"
		}
		fields = append(fields, declarative.Toned(fmt.Sprintf("schema%d", i), line, tone))
	}
	return fields
}

func (p *Page) readQueryBar(s page.Snapshot) declarative.Reading {
	kind := p.kind(s)
	conds := p.activeConditions(kind)
	var lines []declarative.Line
	add := func(key, label, tone string, bold, isHint bool) {
		lines = append(lines, declarative.Line{
			Key: key,
			Values: func() []value.Field {
				return []value.Field{declarative.Text("label", label), declarative.Text("tone", tone), declarative.Flag("bold", bold), declarative.Flag("isHint", isHint)}
			},
		})
	}
	label := " QUERY "
	if title := p.savedQuery[kind]; title != "" {
		label = " QUERY: " + title + " "
	}
	add("head", label, "cyan", true, false)
	if len(conds) > 1 {
		add("match", " "+strings.ToUpper(p.activeMatchMode(kind))+" ", "violet", true, false)
	}
	for i, cond := range conds {
		add(fmt.Sprintf("c%d", i), " "+domain.FormatQueryCondition(cond)+" ", "amber", false, false)
	}
	if qh := page.JoinHints(
		page.Hint("+add", dataKey(s, "query_add_filter", "F")),
		page.Hint("clear, save", dataKey(s, "query_menu", "q")),
	); qh != "" {
		add("hint", " "+qh, "", false, true)
	}
	return declarative.Reading{Lines: lines}
}

func (p *Page) paintDots(at declarative.Place) {
	if rows := p.records(at.Snapshot); len(rows) > 0 {
		page.DrawRightDots(at.Canvas.Screen, at.Rect.X+16, at.Rect.X+at.Rect.W, at.Rect.Y, rows[p.rows.At(len(rows))], at.Canvas.Palette.Bg, at.Canvas.Palette, at.Snapshot)
	}
}

func (p *Page) paintTableGrid(at declarative.Place) {
	c, s, pal := at.Canvas, at.Snapshot, at.Canvas.Palette
	tblX, tblW, headY, focused, kind := at.Rect.X, at.Rect.W, at.Rect.Y, c.Live && !p.nounsFocus, p.kind(s)
	rows, tr, _, _ := p.displayRows(s)
	cols := p.activeColumns(s, rows)
	activeCol, bodyW := p.activeColIndex(cols), max(10, tblW-1-render.StarGutterWidth)
	widths := p.computeWidths(s, cols, rows, bodyW)
	view := grid.Visible(widths, bodyW, grid.Offset(widths, bodyW, activeCol, p.colOffset))
	look := grid.Look{X: tblX, W: tblW, View: view, Row: p.rows.At(len(rows)), Col: activeCol, Scope: p.activeScope(s), Focused: focused}

	look.Header(c, headY, func(ci int) grid.Head { return p.head(kind, cols[ci], pal) })
	y := headY + 1
	if len(rows) == 0 {
		emptyBG := pal.Bg
		if focused {
			emptyBG = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: tblX, Y: y, W: tblW, H: 1}, ' ', pal.Text, emptyBG, 0)
			c.Screen.SetCell(tblX, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: emptyBG, Width: 1})
		}
		activeScope, hasActiveScope := page.ActiveScope(s)
		filter, conds := strings.TrimSpace(p.search.Text()), p.activeConditions(kind)
		msg := "No records yet — press n to create one."
		if len(conds) > 0 {
			msg = fmt.Sprintf("No %s records match the active query (%d filter(s)) — press q to edit or clear it.", kind, len(conds))
		} else if filter != "" {
			msg = fmt.Sprintf("No %s records match %q — press esc to clear filter.", kind, filter)
		} else if hasActiveScope && !isScopeExemptNoun(kind) {
			msg = fmt.Sprintf("No %s records in scope %q — press g w to switch scope or n to create.", kind, activeScope.Title)
		}
		c.Screen.DrawTruncated(tblX+2, y, tblW-3, msg, pal.Muted, emptyBG, vt.AttrItalic)
		return
	}

	avail, rowsBottom, cur, inView, rendered := max(1, at.Rect.H-1), at.Rect.Y+at.Rect.H, look.Row, p.rows, 0
	if h := c.Inset.Height(rows[cur].Ref(), tblW, max(1, avail-1)); h > 0 {
		inView.Settle(len(rows), max(1, avail-h))
	}
	start := inView.Top()
	for ri := start; ri < len(rows) && y < rowsBottom; ri++ {
		rec, starred := rows[ri], s.Starred(rows[ri])
		rendered++
		look.Line(c, y, grid.Line{Index: ri, ID: rec.ID, Starred: starred}, func(ci int) grid.Value {
			v := grid.Value{Text: cellTextSingleLine(s, rec, cols[ci]), Column: cols[ci]}
			v.FG, v.Attrs = cellStyle(cols[ci], ci, v.Text, starred, pal)
			if ci == 0 && ri < len(tr) {
				tr[ri].mark(&v, pal)
			}
			return v
		})
		c.Screen.MarkRecord(rec, render.Rect{X: tblX, Y: y, W: tblW, H: 1})
		y++
		if ri == cur {
			y += c.Inset.Draw(rec.Ref(), render.Rect{X: tblX, Y: y, W: tblW, H: max(1, avail-1)})
		}
	}
	c.Screen.DrawScrollBadge(tblX+tblW, headY-3, start, rendered, len(rows), pal, pal.Bg)
}

func (p *Page) head(kind, col string, pal render.Palette) grid.Head {
	h := grid.Head{Text: strings.ToUpper(col), FG: pal.Blue}
	if dir := p.sortDir[kind]; p.sortCol[kind] == col && dir != 0 {
		h.FG, h.Text = pal.Emerald, h.Text+map[bool]string{true: " ▲", false: " ▼"}[dir > 0]
	}
	if p.isColExpanded(kind, col) {
		h.FG = pal.Amber
	}
	return h
}

func formatPeekValue(s page.Snapshot, rec domain.Record, col string) string {
	val, raw := cellTextSingleLine(s, rec, col), strings.ReplaceAll(cellRawText(rec, col), "\n", " ↵ ")
	if val == "" {
		return cmp.Or(raw, "(empty)")
	}
	if raw != "" && raw != val {
		return fmt.Sprintf("%s (%s)", val, raw)
	}
	return val
}

func cellStyle(col string, ci int, val string, starred bool, pal render.Palette) (vt.Color, vt.Attr) {
	switch col {
	case "id":
		return pal.Muted, 0
	case "key":
		return pal.Amber, 0
	case "mode":
		return map[bool]vt.Color{true: pal.Emerald, false: pal.Cyan}[strings.HasPrefix(val, "minor.")], 0
	case "enabled", "starred", "pinned", "unread", "archived":
		return map[bool]vt.Color{true: pal.Emerald, false: pal.Rose}[val == "true"], 0
	case "status", "laneStatus", "checks", "runStatus", "priority":
		return pal.SemanticColor(val), 0
	}
	if ci == 0 {
		return render.StarredText(starred, pal.Text, 0, pal)
	}
	return pal.Text, 0
}

func scopeColorToken(name string) string {
	switch c := strings.ToLower(strings.TrimSpace(name)); c {
	case "cyan", "sky", "blue", "indigo", "violet", "plum", "magenta", "orchid", "pink", "rose", "crimson", "orange", "amber", "gold", "lime", "emerald", "jade", "teal", "slate", "zinc":
		return c
	}
	return "violet"
}

func wrapSchemaLines(text string, w, maxLines int) []string {
	if text == "" {
		return []string{"(no declared properties)"}
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		for cur := para; len(out) < maxLines && cur != ""; {
			if runewidth.StringWidth(cur) <= w {
				out = append(out, cur)
				break
			}
			cut := runewidth.Truncate(cur, w, "")
			out, cur = append(out, cut), strings.TrimSpace(cur[len(cut):])
		}
	}
	return out
}

type kept struct {
	Kind       string                             `json:"kind"`
	OnNouns    bool                               `json:"onNouns"`
	Row        list.Kept                          `json:"row"`
	Search     string                             `json:"search,omitempty"`
	Views      map[string]string                  `json:"views,omitempty"`
	Folded     map[string]bool                    `json:"folded,omitempty"`
	Scope      string                             `json:"scope,omitempty"`
	Column     string                             `json:"column,omitempty"`
	Offset     int                                `json:"offset,omitempty"`
	Peek       bool                               `json:"peek,omitempty"`
	Expanded   map[string]map[string]bool         `json:"expanded,omitempty"`
	Widths     map[string]map[string]int          `json:"widths,omitempty"`
	AllCols    map[string]bool                    `json:"allCols,omitempty"`
	SortCol    map[string]string                  `json:"sortCol,omitempty"`
	SortDir    map[string]int                     `json:"sortDir,omitempty"`
	Conditions map[string][]domain.QueryCondition `json:"conditions,omitempty"`
	MatchMode  map[string]string                  `json:"matchMode,omitempty"`
	SavedQuery map[string]string                  `json:"savedQuery,omitempty"`
	SchemaOpen bool                               `json:"schemaOpen,omitempty"`
}

func refAt(rows []domain.Record) func(int) string {
	return func(i int) string { return rows[i].Ref().String() }
}

func (p *Page) Keep(s page.Snapshot) any {
	p.syncNouns(s)
	kind, rows := p.kind(s), p.records(s)
	k := kept{
		Kind: kind, OnNouns: p.nounsFocus, Row: p.rows.Keep(len(rows), refAt(rows)),
		Search: p.search.Text(), Views: p.viewMode, Folded: p.collapsed, Scope: p.scopeOverride,
		Offset: p.colOffset, Peek: p.peekExpanded, Expanded: p.expandedCols, Widths: p.customWidths,
		AllCols: p.allCols, SortCol: p.sortCol, SortDir: p.sortDir,
		Conditions: p.conditions, MatchMode: p.matchMode, SavedQuery: p.savedQuery, SchemaOpen: p.schemaOpen,
	}
	if cols := p.activeColumns(s, rows); len(cols) > 0 {
		k.Column = cols[p.activeColIndex(cols)]
	}
	raw, _ := json.Marshal(k)
	var v value.FieldValue
	_ = v.UnmarshalJSON(raw)
	return p.host.Keep(s, value.Field{Name: "data", Value: v})
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	p.host.Resume(raw, s)
	var wrap struct {
		Data kept `json:"data"`
	}
	var k kept
	if page.ReadKept(raw, &wrap) && wrap.Data.Kind != "" {
		k = wrap.Data
	} else if !page.ReadKept(raw, &k) || k.Kind == "" {
		return
	}
	if !slices.Contains(kinds(s), k.Kind) {
		return
	}
	p.host.Focus(k.Kind)
	p.nounChosen, p.nounsFocus = true, k.OnNouns
	p.search.Return(k.Search)
	maps.Copy(p.viewMode, k.Views)
	maps.Copy(p.collapsed, k.Folded)
	maps.Copy(p.expandedCols, k.Expanded)
	maps.Copy(p.customWidths, k.Widths)
	maps.Copy(p.allCols, k.AllCols)
	maps.Copy(p.sortCol, k.SortCol)
	maps.Copy(p.sortDir, k.SortDir)
	maps.Copy(p.conditions, k.Conditions)
	maps.Copy(p.matchMode, k.MatchMode)
	maps.Copy(p.savedQuery, k.SavedQuery)
	p.scopeOverride, p.peekExpanded, p.schemaOpen = k.Scope, k.Peek, k.SchemaOpen
	rows := p.records(s)
	p.rows.Return(k.Row, len(rows), refAt(rows))
	if at := slices.Index(p.activeColumns(s, rows), k.Column); at >= 0 {
		p.colIdx, p.colOffset = at, max(0, k.Offset)
	}
	p.stateSeq++
}
