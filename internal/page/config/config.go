// Package config is the Config page: one tab for each noun that sets bright up. How it looks is
// in view.json.
package config

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/grid"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var view []byte

const rowsTop = 3 // lines above the first row

type Page struct {
	host           *declarative.Host
	tab            int
	lastW, lastH   int
	search         *searchbox.Box
	shown          domain.Ref // the record that enter went to: listed whatever the search
	categoryFilter string     // optional Settings category filter from unified left rail
	scopeOverride  string
	colIdx         int
	expandedCols   map[string]map[int]bool
	customWidths   map[string]map[int]int
	pendingRef     domain.Ref
	pendingProp    string
	rows           []domain.Record
	widths         [numCols]int
	matcher        domain.FilterMatcher
	highlight      bool
	offLimits      domain.OffLimits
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
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.Columns(cycles.Subtab)),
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

func newPage() *Page {
	p := &Page{
		search:       searchbox.New(),
		expandedCols: map[string]map[int]bool{},
		customWidths: map[string]map[int]int{},
	}
	p.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewList, MinW: 30, MinH: 10, Chrome: 5, Stays: true,
		Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"tabs": p.paintTabs, "header": p.paintHeader, "cells": p.paintCells,
		},
	})
	return p
}

// Tab is the command that shows the tab at index.
func Tab(index int) page.Command { return page.Command{Name: "tab", N: index} }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	t := tabs()[p.tab]
	f := p.host.Facts(s)
	f.Search, f.ModeFor, f.MarksMatches = p.search.Facts(), t.kind, true
	f.Cursor.InHistory = false
	mode := searchbox.Mode(s, t.kind)
	extra := map[string]string{
		"filterTargetKind": t.kind, "filterMode": mode.ID, "filterModeLabel": mode.Name,
		"scope": p.activeScope(s), "column": p.colName(t, p.colIdx),
	}
	if p.expandedCols[t.kind][p.colIdx] {
		extra["colExpanded"] = "true"
	}
	if strings.TrimSpace(p.search.Text()) != "" {
		extra["filtering"] = "true"
	}
	f.Extra = extra
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect { return p.host.Do(in, s) }

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.lastW, p.lastH = c.Area.W, c.Area.H
	p.host.Draw(c, s)
}

func (p *Page) Keep(s page.Snapshot) any {
	own := []value.Field{declarative.Text("tab", tabs()[p.tab].kind)}
	if txt := p.search.Text(); txt != "" {
		own = append(own, declarative.Text("search", txt))
	}
	if !p.shown.IsZero() {
		own = append(own, value.Field{Name: "shown", Value: value.ObjectOf(declarative.Text("Kind", p.shown.Kind), declarative.Text("ID", p.shown.ID))})
	}
	return p.host.Keep(s, own...)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Tab    string     `json:"tab"`
		Search string     `json:"search"`
		Shown  domain.Ref `json:"shown"`
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	for i, t := range tabs() {
		if t.kind == k.Tab {
			p.show(i)
			p.search.Return(k.Search)
			p.shown = k.Shown
			p.host.Resume(raw, s)
			return
		}
	}
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Command:
		switch in.Name {
		case "open":
			return nil, true
		case "tab":
			p.show(in.N)
		case "activate":
			if f := p.host.Facts(s); f.HasFocused {
				return activate(f.Focused), true
			}
		case "cycle_scope":
			return p.cycleScope(s), true
		case "cell_left":
			return p.moveCell(-1, s), true
		case "cell_right":
			return p.moveCell(1, s), true
		case "edit_cell":
			return p.editCell(s), true
		case "apply_cell_pick":
			return p.applyCellPick(in.Arg), true
		case "toggle_expand_col":
			return p.toggleExpandCol(s), true
		case "widen_col":
			return p.adjustColWidth(s, 8), true
		case "narrow_col":
			return p.adjustColWidth(s, -8), true
		case "reset_col":
			return p.resetColWidth(s), true
		}
		return nil, true
	case page.SideNavSelect:
		p.selectSideNav(in)
		return nil, true
	case page.Reveal:
		p.reveal(in.Record, s)
		return nil, true
	case page.Select:
		p.shown = domain.Ref{}
	case page.Click:
		switch in.Kind {
		case "tab":
			p.show(in.Index)
		case offLimitsMark:
			if in.Index >= 0 && in.Index < len(p.rows) {
				p.host.Focus(p.rows[in.Index].ID)
				return switchOffLimits(p.rows[in.Index]), true
			}
		case "row":
			if in.Sub >= 0 && in.Sub < numCols {
				p.colIdx = in.Sub
			}
			if in.Index >= 0 && in.Index < len(p.rows) {
				p.host.Focus(p.rows[in.Index].ID)
			}
		}
		return nil, true
	case page.Column:
		p.show(p.tab + in.Step)
		return nil, true
	case page.Search:
		if p.search.Do(in) {
			p.host.Reset()
		}
		return nil, true
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
	case page.Wheel:
		return nil, true
	}
	return nil, false
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	t := tabs()[p.tab]
	p.rows = p.records(s)
	p.matcher = p.search.Matcher(s, t.kind)
	p.highlight = p.search.HighlightEnabled(s)
	p.offLimits = domain.OffLimits{}
	if marksOffLimits(t.kind) {
		p.offLimits = page.OffLimits(s)
	}
	availW := max(24, p.lastW-6-4)
	p.widths = p.computeWidths(s, t, p.rows, availW)
	rowScope := p.activeScope(s) == grid.Row
	out := declarative.Reading{Values: func() []value.Field { return []value.Field{declarative.Flag("rowScope", rowScope)} }}
	for i, rec := range p.rows {
		idx, r := i, rec
		out.Lines = append(out.Lines, declarative.Line{
			Key: r.ID, Record: r,
			Values: func() []value.Field {
				icon, col := s.Style(r.Kind)
				return []value.Field{
					declarative.Flag("starred", s.Starred(r)),
					declarative.Flag("alt", idx%2 == 1),
					declarative.Toned("icon", icon, cmp.Or(col, "dim")),
				}
			},
		})
	}
	return out
}

// show goes to a tab, counting on past the last one to the first.
func (p *Page) show(index int) {
	n := len(tabs())
	p.tab = (index%n + n) % n
	p.categoryFilter = ""
	p.host.Reset()
}

// reveal goes to the tab of a record and puts the cursor on it, also under a search.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	tab := slices.IndexFunc(tabs(), func(t tab) bool { return t.kind == rec.Kind })
	if tab < 0 {
		return
	}
	p.show(tab)
	p.shown = rec.Ref()
	p.host.Refresh(s)
	p.host.Focus(rec.ID)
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
			if p.categoryFilter != "" {
				wantOrder := domain.SettingCategoryOrder(p.categoryFilter)
				rows = slices.DeleteFunc(rows, func(r domain.Record) bool {
					return domain.SettingCategoryOrder(r.StringProp("category")) != wantOrder
				})
			}
			sort.SliceStable(rows, func(i, j int) bool {
				oi, oj := domain.SettingCategoryOrder(rows[i].StringProp("category")), domain.SettingCategoryOrder(rows[j].StringProp("category"))
				if oi != oj {
					return oi < oj
				}
				ti, tj := strings.ToLower(strings.TrimSpace(rows[i].Title())), strings.ToLower(strings.TrimSpace(rows[j].Title()))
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
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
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
