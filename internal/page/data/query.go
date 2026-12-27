package data

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	queryMenuAddFilter   = "add_filter"
	queryMenuCellFilter  = "cell_filter"
	queryMenuToggleMatch = "toggle_match"
	queryMenuSortAny     = "sort_any"
	queryMenuRemoveOne   = "remove_filter"
	queryMenuClearAll    = "clear_filters"
	queryMenuSave        = "save_query"
	queryMenuLoad        = "load_saved"
	queryMenuSchema      = "toggle_schema"
)

// LoadQuery is the command that loads a saved `query` record into Data Explorer.
func LoadQuery(id string) page.Command { return page.Command{Name: "load_query", Arg: id} }

func (p *Page) activeConditions(kind string) []domain.QueryCondition {
	if p.conditions == nil {
		return nil
	}
	return p.conditions[kind]
}

func (p *Page) activeMatchMode(kind string) string {
	if p.matchMode == nil {
		return domain.QueryMatchAll
	}
	return domain.NormalizeQueryMatch(p.matchMode[kind])
}

func (p *Page) currentQuery(s page.Snapshot) domain.Query {
	kind := p.kind(s)
	q := domain.Query{
		Kind:       kind,
		Search:     strings.TrimSpace(p.search.Text()),
		Conditions: slices.Clone(p.activeConditions(kind)),
		Match:      p.activeMatchMode(kind),
	}
	if col := p.sortCol[kind]; col != "" && p.sortDir[kind] != 0 {
		q.SortBy = col
		q.Desc = p.sortDir[kind] < 0
	}
	return q
}

func (p *Page) filterByQuery(kind string, rows []domain.Record) []domain.Record {
	conds := p.activeConditions(kind)
	if len(conds) == 0 {
		return rows
	}
	q := domain.Query{
		Kind:       kind,
		Conditions: conds,
		Match:      p.activeMatchMode(kind),
	}
	out := make([]domain.Record, 0, len(rows))
	for _, rec := range rows {
		if q.MatchesConditions(rec) {
			out = append(out, rec)
		}
	}
	return out
}

func (p *Page) allFilterFields(s page.Snapshot, sc domain.NounSchema, rows []domain.Record, activeCol string) []string {
	var fields []string
	seen := map[string]bool{}
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		fields = append(fields, name)
	}
	add(activeCol)
	add(sc.EffectiveLabelProp())
	for _, col := range sc.Columns {
		add(col)
	}
	for _, ps := range sc.Properties {
		add(ps.Name)
	}
	var extras []string
	for _, rec := range rows {
		for k := range rec.Props {
			if !seen[k] {
				extras = append(extras, k)
			}
		}
	}
	sort.Strings(extras)
	for _, k := range extras {
		add(k)
	}
	for _, core := range []string{"id", "kind", "createdAt", "updatedAt"} {
		add(core)
	}
	return fields
}

func (p *Page) openQueryMenu(s page.Snapshot) []page.Effect {
	kind := p.kind(s)
	rows := p.records(s)
	cols := p.activeColumns(s, rows)
	conds := p.activeConditions(kind)
	matchLbl := "ALL (AND)"
	if p.activeMatchMode(kind) == domain.QueryMatchAny {
		matchLbl = "ANY (OR)"
	}

	choices := []page.Choice{
		{ID: queryMenuAddFilter, Label: "+ Add property filter…", Detail: "Filter by any JSON property or column (=, !=, contains, >, <, exists, empty, in)", Badge: "F", Color: "cyan"},
	}
	if len(rows) > 0 && len(cols) > 0 {
		rec := rows[p.rows.At(len(rows))]
		col := cols[p.activeColIndex(cols)]
		val := strings.TrimSpace(cellRawText(rec, col))
		detail := fmt.Sprintf("Match %s empty", col)
		if val != "" {
			detail = fmt.Sprintf("Match %s = %s", col, val)
		}
		choices = append(choices, page.Choice{
			ID:     queryMenuCellFilter,
			Label:  "= Filter by focused cell",
			Detail: detail,
			Badge:  col,
			Color:  "emerald",
		})
	}
	choices = append(choices,
		page.Choice{ID: queryMenuSortAny, Label: "⇅ Sort by any property…", Detail: "Pick any schema or extra JSON property to sort ascending/descending", Badge: "~", Color: "blue"},
		page.Choice{ID: queryMenuToggleMatch, Label: "⇄ Toggle match mode", Detail: "Currently matching " + matchLbl + " conditions", Badge: strings.ToUpper(p.activeMatchMode(kind)), Color: "violet"},
	)
	if len(conds) > 0 {
		choices = append(choices,
			page.Choice{ID: queryMenuRemoveOne, Label: "− Remove a filter condition…", Detail: fmt.Sprintf("%d active condition(s)", len(conds)), Color: "amber"},
			page.Choice{ID: queryMenuClearAll, Label: "✕ Clear all query filters", Detail: fmt.Sprintf("Remove all %d condition(s) on %s", len(conds), kind), Badge: "X", Color: "rose"},
		)
	}
	choices = append(choices,
		page.Choice{ID: queryMenuSave, Label: "★ Save current query…", Detail: domain.FormatQuerySummary(p.currentQuery(s)), Badge: "S", Color: "amber"},
		page.Choice{ID: queryMenuLoad, Label: "⌕ Load saved query…", Detail: fmt.Sprintf("%d saved query record(s)", s.Count("query")), Badge: "Q", Color: "cyan"},
		page.Choice{ID: queryMenuSchema, Label: "▤ Toggle Schema Inspector", Detail: fmt.Sprintf("Inspect %s columns, types, and references", kind), Badge: "V", Color: "blue"},
	)

	return []page.Effect{page.Pick{
		Title:   fmt.Sprintf("Query Builder · %s", kind),
		Hint:    "Filter, sort, save, or load JSON property queries",
		Choices: choices,
		Arg:     "query_menu_pick",
	}}
}

func (p *Page) applyQueryMenuPick(choice string, s page.Snapshot) []page.Effect {
	switch choice {
	case queryMenuAddFilter:
		return p.openFilterFieldPicker(s)
	case queryMenuCellFilter:
		return p.filterByFocusedCell(s)
	case queryMenuToggleMatch:
		return p.toggleMatchMode(s)
	case queryMenuSortAny:
		return p.openSortFieldPicker(s)
	case queryMenuRemoveOne:
		return p.openRemoveFilterPicker(s)
	case queryMenuClearAll:
		return p.clearQueryFilters(s)
	case queryMenuSave:
		return p.promptSaveQuery(s)
	case queryMenuLoad:
		return p.openSavedQueryPicker(s)
	case queryMenuSchema:
		return p.toggleSchema(s)
	}
	return nil
}

func (p *Page) openFilterFieldPicker(s page.Snapshot) []page.Effect {
	sc := p.schema(s)
	allRows := s.Find(sc.Kind, "")
	cols := p.activeColumns(s, allRows)
	activeCol := ""
	if len(cols) > 0 {
		activeCol = cols[p.activeColIndex(cols)]
	}
	var sample domain.Record
	if len(allRows) > 0 {
		sample = allRows[0]
	}
	fields := p.allFilterFields(s, sc, allRows, activeCol)
	choices := make([]page.Choice, 0, len(fields))
	for _, f := range fields {
		tLbl := propertyTypeLabel(sc, sample, f)
		ch := page.Choice{
			ID:     f,
			Label:  f,
			Detail: tLbl,
			Badge:  tLbl,
			Color:  "cyan",
		}
		if ps, ok := sc.PropertySpec(f); ok && ps.Description != "" {
			ch.Detail = ps.Description
		}
		if f == activeCol {
			ch.Badge = "focused"
			ch.Color = "emerald"
		}
		choices = append(choices, ch)
	}
	return []page.Effect{page.Pick{
		Title:   fmt.Sprintf("Filter %s · Choose Property", sc.Kind),
		Hint:    "Any schema property, JSON prop, or core column",
		Choices: choices,
		Arg:     "query_pick_field",
	}}
}

func (p *Page) applyFilterFieldPick(field string, s page.Snapshot) []page.Effect {
	field = strings.TrimSpace(field)
	if field == "" {
		return nil
	}
	p.pendingQueryField = field
	ops := domain.QueryOps()
	choices := make([]page.Choice, 0, len(ops))
	for _, op := range ops {
		choices = append(choices, page.Choice{
			ID:     op.Op,
			Label:  op.Label,
			Detail: op.Detail,
			Badge:  op.Op,
			Color:  "blue",
		})
	}
	return []page.Effect{page.Pick{
		Title:   fmt.Sprintf("Filter %s.%s · Operator", p.kind(s), field),
		Hint:    "Choose comparison operator",
		Choices: choices,
		Arg:     "query_pick_op",
	}}
}

func (p *Page) applyFilterOpPick(op string, s page.Snapshot) []page.Effect {
	field := p.pendingQueryField
	norm := domain.NormalizeQueryOp(op)
	if field == "" || norm == "" {
		return nil
	}
	p.pendingQueryOp = norm
	if !domain.QueryOpNeedsValue(norm) {
		return p.appendCondition(domain.QueryCondition{Field: field, Op: norm}, s)
	}

	sc := p.schema(s)
	ps, _ := sc.PropertySpec(field)
	if norm == domain.QueryOpEq || norm == domain.QueryOpNeq {
		if ps.Type == domain.PropBool {
			return []page.Effect{page.Pick{
				Title: fmt.Sprintf("%s.%s %s", sc.Kind, field, norm),
				Hint:  "Choose boolean value",
				Choices: []page.Choice{
					{ID: "true", Label: "true", Badge: "bool", Color: "emerald"},
					{ID: "false", Label: "false", Badge: "bool", Color: "rose"},
				},
				Arg: "query_pick_value",
			}}
		}
		if ps.Type == domain.PropEnum && len(ps.Options) > 0 {
			choices := make([]page.Choice, 0, len(ps.Options))
			for _, opt := range ps.Options {
				choices = append(choices, page.Choice{ID: opt, Label: opt, Badge: "enum", Color: opt})
			}
			return []page.Effect{page.Pick{
				Title:   fmt.Sprintf("%s.%s %s", sc.Kind, field, norm),
				Hint:    "Choose enum value",
				Choices: choices,
				Arg:     "query_pick_value",
			}}
		}
		if ps.Type == domain.PropRef && ps.TargetKind != "" {
			targets := s.Find(ps.TargetKind, "")
			if len(targets) > 0 {
				choices := make([]page.Choice, 0, len(targets))
				for _, t := range targets {
					choices = append(choices, page.Choice{
						ID:     t.ID,
						Label:  cmp.Or(t.Title(), t.ID),
						Detail: t.ID,
						Badge:  ps.TargetKind,
						Color:  "cyan",
					})
				}
				return []page.Effect{page.Pick{
					Title:   fmt.Sprintf("%s.%s %s", sc.Kind, field, norm),
					Hint:    "Choose linked " + ps.TargetKind,
					Choices: choices,
					Arg:     "query_pick_value",
				}}
			}
		}
	}

	hint := fmt.Sprintf("Enter value for %s %s …", field, norm)
	if norm == domain.QueryOpIn {
		hint = fmt.Sprintf("Comma-separated values for %s in (a, b, c)", field)
	}
	return []page.Effect{page.Prompt{
		Title: fmt.Sprintf("Filter %s · %s %s", sc.Kind, field, norm),
		Hint:  hint,
		Arg:   "query_pick_value",
	}}
}

func (p *Page) applyFilterValue(val string, s page.Snapshot) []page.Effect {
	field, op := p.pendingQueryField, p.pendingQueryOp
	p.pendingQueryField, p.pendingQueryOp = "", ""
	if field == "" || op == "" {
		return nil
	}
	cond := domain.QueryCondition{Field: field, Op: op, Value: strings.TrimSpace(val)}
	return p.appendCondition(cond, s)
}

func (p *Page) appendCondition(cond domain.QueryCondition, s page.Snapshot) []page.Effect {
	norm, ok := cond.Normalized()
	if !ok {
		return []page.Effect{page.Status{Text: "Filter requires a value", IsErr: true}}
	}
	kind := p.kind(s)
	if p.conditions == nil {
		p.conditions = map[string][]domain.QueryCondition{}
	}
	p.conditions[kind] = append(p.conditions[kind], norm)
	delete(p.savedQuery, kind)
	p.rows.Reset()
	rows := p.records(s)
	return []page.Effect{page.Status{Text: fmt.Sprintf("Added filter: %s (%d matching)", domain.FormatQueryCondition(norm), len(rows))}}
}

func (p *Page) filterByFocusedCell(s page.Snapshot) []page.Effect {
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
	raw := strings.TrimSpace(cellRawText(rec, col))
	if raw == "" {
		return p.appendCondition(domain.QueryCondition{Field: col, Op: domain.QueryOpEmpty}, s)
	}
	return p.appendCondition(domain.QueryCondition{Field: col, Op: domain.QueryOpEq, Value: raw}, s)
}

func (p *Page) toggleMatchMode(s page.Snapshot) []page.Effect {
	kind := p.kind(s)
	if p.matchMode == nil {
		p.matchMode = map[string]string{}
	}
	next := domain.QueryMatchAny
	if p.activeMatchMode(kind) == domain.QueryMatchAny {
		next = domain.QueryMatchAll
	}
	p.matchMode[kind] = next
	p.rows.Reset()
	rows := p.records(s)
	return []page.Effect{page.Status{Text: fmt.Sprintf("Query match mode: %s (%d matching)", strings.ToUpper(next), len(rows))}}
}

func (p *Page) openRemoveFilterPicker(s page.Snapshot) []page.Effect {
	kind := p.kind(s)
	conds := p.activeConditions(kind)
	if len(conds) == 0 {
		return []page.Effect{page.Status{Text: "No active query filters on " + kind}}
	}
	choices := make([]page.Choice, 0, len(conds)+1)
	for i, c := range conds {
		choices = append(choices, page.Choice{
			ID:     strconv.Itoa(i),
			Label:  domain.FormatQueryCondition(c),
			Detail: "Remove this filter condition",
			Badge:  fmt.Sprintf("#%d", i+1),
			Color:  "amber",
		})
	}
	choices = append(choices, page.Choice{
		ID:     "all",
		Label:  "Clear all filters",
		Detail: fmt.Sprintf("Remove all %d condition(s)", len(conds)),
		Color:  "rose",
	})
	return []page.Effect{page.Pick{
		Title:   fmt.Sprintf("Remove Filter · %s", kind),
		Hint:    "Choose a condition to remove",
		Choices: choices,
		Arg:     "query_remove_pick",
	}}
}

func (p *Page) applyRemoveFilterPick(arg string, s page.Snapshot) []page.Effect {
	if arg == "all" {
		return p.clearQueryFilters(s)
	}
	idx, err := strconv.Atoi(arg)
	kind := p.kind(s)
	conds := p.activeConditions(kind)
	if err != nil || idx < 0 || idx >= len(conds) {
		return nil
	}
	removed := domain.FormatQueryCondition(conds[idx])
	next := slices.Delete(slices.Clone(conds), idx, idx+1)
	if len(next) == 0 {
		delete(p.conditions, kind)
	} else {
		p.conditions[kind] = next
	}
	delete(p.savedQuery, kind)
	p.rows.Reset()
	return []page.Effect{page.Status{Text: fmt.Sprintf("Removed filter: %s (%d matching)", removed, len(p.records(s)))}}
}

func (p *Page) clearQueryFilters(s page.Snapshot) []page.Effect {
	kind := p.kind(s)
	n := len(p.activeConditions(kind))
	if n == 0 {
		return []page.Effect{page.Status{Text: "No active query filters on " + kind}}
	}
	delete(p.conditions, kind)
	delete(p.matchMode, kind)
	delete(p.savedQuery, kind)
	p.rows.Reset()
	return []page.Effect{page.Status{Text: fmt.Sprintf("Cleared %d query filter(s) on %s", n, kind)}}
}

func (p *Page) openSortFieldPicker(s page.Snapshot) []page.Effect {
	sc := p.schema(s)
	allRows := s.Find(sc.Kind, "")
	cols := p.activeColumns(s, allRows)
	activeCol := ""
	if len(cols) > 0 {
		activeCol = cols[p.activeColIndex(cols)]
	}
	fields := p.allFilterFields(s, sc, allRows, activeCol)
	curSort := p.sortCol[sc.Kind]
	choices := make([]page.Choice, 0, len(fields)+1)
	if curSort != "" {
		choices = append(choices, page.Choice{
			ID:     "__clear__",
			Label:  "(clear sort)",
			Detail: "Restore default pinned/starred ordering",
			Color:  "muted",
		})
	}
	for _, f := range fields {
		badge := "asc"
		color := "blue"
		if f == curSort {
			if p.sortDir[sc.Kind] > 0 {
				badge = "▲ asc (flip to desc)"
				color = "emerald"
			} else if p.sortDir[sc.Kind] < 0 {
				badge = "▼ desc (clear)"
				color = "amber"
			}
		}
		choices = append(choices, page.Choice{
			ID:    f,
			Label: f,
			Badge: badge,
			Color: color,
		})
	}
	return []page.Effect{page.Pick{
		Title:   fmt.Sprintf("Sort %s · Choose Property", sc.Kind),
		Hint:    "Sort by any schema property, JSON prop, or core column",
		Choices: choices,
		Arg:     "query_sort_pick",
	}}
}

func (p *Page) applySortFieldPick(field string, s page.Snapshot) []page.Effect {
	kind := p.kind(s)
	if field == "__clear__" {
		delete(p.sortCol, kind)
		delete(p.sortDir, kind)
		return []page.Effect{page.Status{Text: fmt.Sprintf("Cleared %s sort", kind)}}
	}
	if p.sortCol == nil {
		p.sortCol = map[string]string{}
	}
	if p.sortDir == nil {
		p.sortDir = map[string]int{}
	}
	switch {
	case p.sortCol[kind] != field:
		p.sortCol[kind] = field
		p.sortDir[kind] = 1
	case p.sortDir[kind] == 1:
		p.sortDir[kind] = -1
	default:
		delete(p.sortCol, kind)
		delete(p.sortDir, kind)
		return []page.Effect{page.Status{Text: fmt.Sprintf("Cleared %s sort", kind)}}
	}
	arrow := "▲"
	if p.sortDir[kind] < 0 {
		arrow = "▼"
	}
	return []page.Effect{page.Status{Text: fmt.Sprintf("Sorted %s by %s %s", kind, field, arrow)}}
}

func (p *Page) promptSaveQuery(s page.Snapshot) []page.Effect {
	q := p.currentQuery(s)
	return []page.Effect{page.Prompt{
		Title:   fmt.Sprintf("Save %s Query", q.Kind),
		Hint:    "Name this query (" + domain.FormatQuerySummary(q) + ")",
		Initial: domain.FormatQuerySummary(q),
		Arg:     "query_save_submit",
	}}
}

func (p *Page) saveQueryWithTitle(title string, s page.Snapshot) []page.Effect {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil
	}
	q := p.currentQuery(s)
	props := domain.QueryRecordProps(title, "", q)
	if p.savedQuery == nil {
		p.savedQuery = map[string]string{}
	}
	p.savedQuery[q.Kind] = title
	return []page.Effect{
		page.Run{Action: "query.save", Args: props},
	}
}

func (p *Page) openSavedQueryPicker(s page.Snapshot) []page.Effect {
	curKind := p.kind(s)
	recs := slices.Collect(s.Records("query"))
	if len(recs) == 0 {
		return []page.Effect{page.Status{Text: "No saved queries yet — press F to filter and S to save one"}}
	}
	// Put queries targeting the current noun first, then alphabetically by title.
	slices.SortStableFunc(recs, func(a, b domain.Record) int {
		aSame := a.StringProp("targetKind") == curKind
		bSame := b.StringProp("targetKind") == curKind
		if aSame != bSame {
			if aSame {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(a.Title()), strings.ToLower(b.Title()))
	})
	choices := make([]page.Choice, 0, len(recs))
	for _, r := range recs {
		q := domain.QueryFromRecord(r)
		tk := cmp.Or(q.Kind, "all")
		color := "cyan"
		if tk == curKind {
			color = "emerald"
		}
		choices = append(choices, page.Choice{
			ID:     r.ID,
			Label:  cmp.Or(r.Title(), r.ID),
			Detail: domain.FormatQuerySummary(q),
			Badge:  tk,
			Color:  color,
		})
	}
	return []page.Effect{page.Pick{
		Title:   "Saved Queries",
		Hint:    "Apply a saved JSON property query in Data Explorer",
		Choices: choices,
		Arg:     "load_query",
	}}
}

func (p *Page) loadSavedQuery(id string, s page.Snapshot) []page.Effect {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil
	}
	rec, ok := s.Record(domain.Ref{Kind: "query", ID: id})
	if !ok {
		for r := range s.Records("query") {
			if r.ID == id {
				rec, ok = r, true
				break
			}
		}
	}
	if !ok {
		return []page.Effect{page.Status{Text: "Saved query not found", IsErr: true}}
	}
	q := domain.QueryFromRecord(rec)
	allKinds := kinds(s)
	if q.Kind != "" {
		if idx := slices.Index(allKinds, q.Kind); idx >= 0 {
			p.selectNoun(idx, s)
		}
	}
	kind := p.kind(s)
	p.nounsFocus = false
	if p.conditions == nil {
		p.conditions = map[string][]domain.QueryCondition{}
	}
	if p.matchMode == nil {
		p.matchMode = map[string]string{}
	}
	if p.savedQuery == nil {
		p.savedQuery = map[string]string{}
	}
	if p.sortCol == nil {
		p.sortCol = map[string]string{}
	}
	if p.sortDir == nil {
		p.sortDir = map[string]int{}
	}
	if len(q.Conditions) > 0 {
		p.conditions[kind] = slices.Clone(q.Conditions)
	} else {
		delete(p.conditions, kind)
	}
	p.matchMode[kind] = domain.NormalizeQueryMatch(q.Match)
	p.savedQuery[kind] = cmp.Or(rec.Title(), rec.ID)
	p.search.Return(q.Search)
	if q.SortBy != "" {
		p.sortCol[kind] = q.SortBy
		if q.Desc {
			p.sortDir[kind] = -1
		} else {
			p.sortDir[kind] = 1
		}
	} else {
		delete(p.sortCol, kind)
		delete(p.sortDir, kind)
	}
	p.rows.Reset()
	rows := p.records(s)
	p.settleColumns(s, rows)
	return []page.Effect{page.Status{Text: fmt.Sprintf("Applied query %q · %d matching", rec.Title(), len(rows))}}
}

func (p *Page) toggleSchema(s page.Snapshot) []page.Effect {
	p.schemaOpen = !p.schemaOpen
	if p.schemaOpen {
		p.peekExpanded = false
		return []page.Effect{page.Status{Text: fmt.Sprintf("Schema inspector open for %s (V close · W all cols)", p.kind(s))}}
	}
	return []page.Effect{page.Status{Text: "Schema inspector closed"}}
}

// drawQueryBar renders active JSON property filter chips on r.Y+2 (never using pal.Focus).
func (p *Page) drawQueryBar(
	c page.Canvas,
	tblX, y, rightLimit int,
	kind string,
) {
	pal := c.Palette
	conds := p.activeConditions(kind)
	if len(conds) == 0 || rightLimit <= tblX+4 {
		return
	}
	x := tblX
	label := "QUERY"
	if title := p.savedQuery[kind]; title != "" {
		label = "QUERY: " + title
	}
	x = c.Screen.DrawBadge(x, y, rightLimit, label, pal.Bg, pal.Cyan, true) + 1
	if len(conds) > 1 && x < rightLimit {
		mLbl := strings.ToUpper(p.activeMatchMode(kind))
		x = c.Screen.DrawBadge(x, y, rightLimit, mLbl, pal.Bg, pal.Violet, true) + 1
	}
	for _, cond := range conds {
		if x >= rightLimit-4 {
			break
		}
		chip := domain.FormatQueryCondition(cond)
		x = c.Screen.DrawBadge(x, y, rightLimit, chip, pal.Bg, pal.Amber, false) + 1
	}
	if x < rightLimit-8 {
		c.Screen.DrawTruncated(x+1, y, rightLimit-x-1, "F +add · X clear · S save", pal.Muted, pal.Bg, 0)
	}
}

// drawSchemaPanel renders a compact inspectable schema summary drawer at the bottom of the table.
func (p *Page) drawSchemaPanel(
	c page.Canvas,
	r render.Rect,
	sc domain.NounSchema,
	rows []domain.Record,
) {
	pal := c.Palette
	bg := pal.Surface
	c.Screen.FillRect(r, ' ', pal.Text, bg, 0)
	c.Screen.DrawHLine(r.X, r.Y, r.W, pal.Blue, bg)

	head := fmt.Sprintf(" SCHEMA %s (%d properties · label:%s", sc.Kind, len(sc.Properties), sc.EffectiveLabelProp())
	if sc.ParentProp != "" {
		head += " · parent:" + sc.ParentProp
	}
	if sc.MinorMode != "" {
		head += " · mode:" + sc.MinorMode
	}
	head += ") "
	hint := " V close · F filter · W all cols "
	hintW := runewidth.StringWidth(hint)
	c.Screen.DrawTruncated(r.X+1, r.Y, max(0, r.W-hintW-2), head, pal.Blue, bg, vt.AttrBold)
	if r.W > hintW+4 {
		c.Screen.DrawText(r.X+r.W-hintW-1, r.Y, hintW, hint, pal.Muted, bg, 0)
	}

	// Format every declared property cleanly (name [type/ref/options]) wrapped across body lines.
	summarySet := map[string]bool{sc.EffectiveLabelProp(): true, "id": true}
	for _, col := range sc.Columns {
		summarySet[col] = true
	}
	var entries []string
	for _, ps := range sc.Properties {
		t := string(ps.Type)
		if t == "" {
			t = "string"
		}
		if ps.Type == domain.PropRef && ps.TargetKind != "" {
			t = "ref->" + ps.TargetKind
		} else if ps.Type == domain.PropEnum && len(ps.Options) > 0 {
			t = "enum(" + strings.Join(ps.Options, "|") + ")"
		}
		mark := ""
		if summarySet[ps.Name] {
			mark = "★"
		}
		entries = append(entries, fmt.Sprintf("%s%s[%s]", mark, ps.Name, t))
	}
	// Also note any ad-hoc JSON props present in loaded rows.
	var adhoc []string
	seen := map[string]bool{}
	for _, ps := range sc.Properties {
		seen[ps.Name] = true
	}
	for _, rec := range rows[:min(len(rows), 200)] {
		for k := range rec.Props {
			if !seen[k] {
				seen[k] = true
				adhoc = append(adhoc, k)
			}
		}
	}
	sort.Strings(adhoc)
	lines := []string{}
	if len(entries) > 0 {
		lines = append(lines, "Properties (★ summary): "+strings.Join(entries, " · "))
	}
	if len(adhoc) > 0 {
		lines = append(lines, "Extra JSON props: "+strings.Join(adhoc, ", "))
	}
	bodyLines := max(1, r.H-1)
	wrapped := wrapSchemaLines(strings.Join(lines, "\n"), max(1, r.W-4), bodyLines)
	for i, line := range wrapped {
		fg := pal.Text
		if strings.HasPrefix(line, "Extra JSON props:") {
			fg = pal.Cyan
		}
		c.Screen.DrawTruncated(r.X+2, r.Y+1+i, max(1, r.W-4), line, fg, bg, 0)
	}
}

func wrapSchemaLines(text string, w, maxLines int) []string {
	if text == "" {
		return []string{"(no declared properties)"}
	}
	var out []string
	for _, para := range strings.Split(text, "\n") {
		cur := para
		for len(out) < maxLines {
			if runewidth.StringWidth(cur) <= w {
				out = append(out, cur)
				break
			}
			cut := runewidth.Truncate(cur, w, "")
			out = append(out, cut)
			cur = strings.TrimSpace(cur[len(cut):])
			if cur == "" {
				break
			}
		}
		if len(out) >= maxLines {
			break
		}
	}
	return out
}
