// Package config is the Config page: one tab for each noun that sets bright up.
package config

import (
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
)

type Page struct {
	tab    int
	rows   list.List
	lastW  int
	lastH  int
	search *searchbox.Box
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
	}
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page { return &Page{search: searchbox.New()} },
		Keys: []page.Key{
			{Name: "tab", Mode: "normal", EndsCount: true, Intent: page.Column{Step: 1}},
			{Name: "enter", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "activate"}},
		},
	}
}

// Tab is the command that shows the tab at index.
func Tab(index int) page.Command { return page.Command{Name: "tab", N: index} }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rows := p.records(s)
	at := p.rows.At(len(rows))
	vt, vb := p.rows.ViewRange(len(rows))
	f := page.Facts{
		Search: p.search.Facts(),
		Cursor: page.Cursor{
			At: at, Size: len(rows), Chrome: 5, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		},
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
		}
	case page.Select:
		rows := p.records(s)
		p.rows.Select(in.Index, len(rows))
		if fits(p.lastW, p.lastH) {
			p.rows.Settle(len(rows), max(1, p.lastH-rowsTop-1))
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

// records are the rows of the tab that match the page's own search.
func (p *Page) records(s page.Snapshot) []domain.Record {
	t := tabs()[p.tab]
	rows := slices.Collect(s.Records(t.kind))
	needle := strings.ToLower(strings.TrimSpace(p.search.Text()))
	if needle == "" {
		return rows
	}
	return slices.DeleteFunc(rows, func(rec domain.Record) bool {
		_, ok := domain.MatchRecord(rec, t.title, needle)
		return !ok
	})
}
