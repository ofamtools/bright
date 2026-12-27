// Package config is the Config page: one tab for each noun that sets bright up.
package config

import (
	"slices"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
)

type Page struct {
	tab           int
	rows          list.List
	lastW         int
	lastH         int
	search        *searchbox.Box
	shown         domain.Ref // the record that enter went to: listed whatever the search
	scopeOverride string
	colIdx        int
	expandedCols  map[string]map[int]bool
	customWidths  map[string]map[int]int
	pendingRef    domain.Ref
	pendingProp   string
}

type tab struct {
	label, kind string
	title       string // the property that search ranks first
}

func tabs() []tab {
	return []tab{
		{"Modes", "mode", "title"},
		{"Bindings", "binding", "label"},
		{"Themes", "theme", "title"},
		{"Settings", "setting", "title"},
		{"Profiles", "profile", "title"},
		{"Schedules", "schedule", "title"},
		{"Pomodoros", "pomodoro", "title"},
		{"Filter Modes", "filter_mode", "name"},
		{"Programs", "harness", "title"},
	}
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page {
			return &Page{
				search:       searchbox.New(),
				expandedCols: map[string]map[int]bool{},
				customWidths: map[string]map[int]int{},
			}
		},
		Keys: []page.Key{
			{Name: "tab", Mode: "normal", EndsCount: true, Intent: page.Column{Step: 1}},
			{Name: "enter", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "activate"}},
			{Name: "m", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "cycle_scope"}},
			{Name: "<", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "cell_left"}},
			{Name: ">", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "cell_right"}},
			{Name: "O", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "edit_cell"}},
			{Name: "ctrl+e", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "edit_cell"}},
			{Name: "E", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "toggle_expand_col"}},
			{Name: "+", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "widen_col"}},
			{Name: "-", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "narrow_col"}},
			{Name: "=", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "reset_col"}},
		},
	}
}

// Tab is the command that shows the tab at index.
func Tab(index int) page.Command { return page.Command{Name: "tab", N: index} }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	t := tabs()[p.tab]
	rows := p.records(s)
	at := p.rows.At(len(rows))
	vt, vb := p.rows.ViewRange(len(rows))
	mode := searchbox.Mode(s, t.kind)
	extra := map[string]string{
		"filterTargetKind": t.kind,
		"filterMode":       mode.ID,
		"filterModeLabel":  mode.Name,
		"scope":            p.activeScope(s),
		"column":           p.colName(t, p.colIdx),
	}
	if p.expandedCols[t.kind][p.colIdx] {
		extra["colExpanded"] = "true"
	}
	if strings.TrimSpace(p.search.Text()) != "" {
		extra["filtering"] = "true"
	}
	f := page.Facts{
		Search:  p.search.Facts(),
		ModeFor: t.kind, MarksMatches: true,
		Cursor: page.Cursor{
			At: at, Size: len(rows), Chrome: 5, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		},
		Extra: extra,
	}
	if len(rows) > 0 {
		f.Focused, f.HasFocused = rows[at], true
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		switch in.Name {
		case "tab":
			p.show(in.N)
		case "activate":
			if rows := p.records(s); len(rows) > 0 {
				return activate(rows[p.rows.At(len(rows))])
			}
		case "cycle_scope":
			return p.cycleScope(s)
		case "cell_left":
			return p.moveCell(-1, s)
		case "cell_right":
			return p.moveCell(1, s)
		case "edit_cell":
			return p.editCell(s)
		case "apply_cell_pick":
			return p.applyCellPick(in.Arg)
		case "toggle_expand_col":
			return p.toggleExpandCol(s)
		case "widen_col":
			return p.adjustColWidth(s, 8)
		case "narrow_col":
			return p.adjustColWidth(s, -8)
		case "reset_col":
			return p.resetColWidth(s)
		}
	case page.Reveal:
		p.reveal(in.Record, s)
	case page.Select:
		p.shown = domain.Ref{}
		rows := p.records(s)
		p.rows.Select(in.Index, len(rows))
		if fits(p.lastW, p.lastH) {
			p.rows.Settle(len(rows), max(1, p.lastH-rowsTop-1))
		}
	case page.Click:
		switch in.Kind {
		case "tab":
			p.show(in.Index)
		case offLimitsMark:
			if rows := p.records(s); in.Index < len(rows) {
				p.rows.Select(in.Index, len(rows))
				return switchOffLimits(rows[in.Index])
			}
		case "row":
			rows := p.records(s)
			p.rows.Select(in.Index, len(rows))
			if in.Sub >= 0 && in.Sub < numCols {
				p.colIdx = in.Sub
			}
			if fits(p.lastW, p.lastH) {
				p.rows.Settle(len(rows), max(1, p.lastH-rowsTop-1))
			}
		}
	case page.Column:
		p.show(p.tab + in.Step)
	case page.Search:
		if p.search.Do(in) {
			p.rows.Reset()
		}
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		if fits(in.W, in.H) {
			p.rows.Settle(len(p.records(s)), max(1, in.H-rowsTop-1))
		}
	}
	return nil
}

// show goes to a tab, counting on past the last one to the first.
func (p *Page) show(index int) {
	n := len(tabs())
	p.tab = (index%n + n) % n
	p.rows.Reset()
}

// reveal goes to the tab of a record and puts the cursor on it, also under a search.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	tab := slices.IndexFunc(tabs(), func(t tab) bool { return t.kind == rec.Kind })
	if tab < 0 {
		return
	}
	p.show(tab)
	p.shown = rec.Ref()
	rows := p.records(s)
	if at := slices.IndexFunc(rows, func(r domain.Record) bool { return r.Ref() == rec.Ref() }); at >= 0 {
		p.rows.Select(at, len(rows))
		if fits(p.lastW, p.lastH) {
			p.rows.Settle(len(rows), max(1, p.lastH-rowsTop-1))
		}
	}
}

// activate toggles or applies a record, or opens its form when there is nothing to toggle.
func activate(rec domain.Record) []page.Effect {
	run := func(action string, args map[string]any) []page.Effect {
		return []page.Effect{page.Run{Action: action, Args: args}}
	}
	switch rec.Kind {
	case "mode":
		return run("ui.minor_mode.toggle", map[string]any{"mode": rec.ID})
	case "theme":
		return run("record.set", map[string]any{"kind": "setting", "id": "ui.theme", "key": "value", "value": rec.ID})
	case "profile":
		return []page.Effect{page.UseProfile{ID: rec.ID}, page.Status{Text: "Active profile -> " + rec.Title()}}
	case "schedule":
		return run("schedule.toggle", map[string]any{"id": rec.ID})
	case "pomodoro":
		return run("pomodoro.toggle", map[string]any{"id": rec.ID})
	}
	return []page.Effect{page.Form{Record: rec}}
}

func loadFilterModeRecords(s page.Snapshot) []domain.Record {
	if s != nil {
		if stored := s.Latest("filter_mode", 200); len(stored) > 0 {
			sort.SliceStable(stored, func(i, j int) bool {
				oi, oj := stored[i].IntProp("order"), stored[j].IntProp("order")
				if oi != oj {
					return oi < oj
				}
				return stored[i].ID < stored[j].ID
			})
			return stored
		}
	}
	return domain.DefaultFilterModeRecords()
}

// records are the rows of the tab that match the page's unified filter matcher.
func (p *Page) records(s page.Snapshot) []domain.Record {
	t := tabs()[p.tab]
	var rows []domain.Record
	if t.kind == "filter_mode" {
		rows = loadFilterModeRecords(s)
	} else if s != nil {
		rows = slices.Collect(s.Records(t.kind))
		if t.kind == "setting" {
			sort.SliceStable(rows, func(i, j int) bool {
				ti := strings.ToLower(strings.TrimSpace(rows[i].Title()))
				tj := strings.ToLower(strings.TrimSpace(rows[j].Title()))
				if ti != tj {
					return ti < tj
				}
				return rows[i].ID < rows[j].ID
			})
		}
	}
	matcher := p.search.Matcher(s, t.kind)
	if matcher.IsEmpty() {
		return rows
	}
	type scored struct {
		rec   domain.Record
		score int
	}
	hits := make([]scored, 0, len(rows))
	for _, rec := range rows {
		if sc, ok := matcher.MatchRecord(rec, t.title); ok || rec.Ref() == p.shown {
			hits = append(hits, scored{rec: rec, score: sc})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		return hits[i].score > hits[j].score
	})
	out := make([]domain.Record, len(hits))
	for i, h := range hits {
		out[i] = h.rec
	}
	return out
}

// Found are the rows of the open tab that match.
func (p *Page) Found(s page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	return searchbox.FoundRecords(p.records(s), match), true
}
