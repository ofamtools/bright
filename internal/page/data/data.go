// Package data is the Data page: the nouns on the left, and a table of every record of the
// selected noun on the right.
package data

import (
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
)

type Page struct {
	nouns      list.List
	rows       list.List
	nounsFocus bool
	search     *searchbox.Box
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page { return &Page{nounsFocus: true, search: searchbox.New()} },
		Keys: []page.Key{
			{Name: "tab", Mode: "normal", When: "focus==nouns", EndsCount: true, Intent: page.Command{Name: "table"}},
			{Name: "tab", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "nouns"}},
			{Name: "enter", Mode: "normal", When: "focus==nouns", EndsCount: true, Intent: page.Command{Name: "table"}},
			{Name: "enter", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "open"}},
		},
	}
}

// Noun is the command that shows the table of the noun at index, in the order of
// Snapshot.Schemas.
func Noun(index int) page.Command { return page.Command{Name: "noun", N: index} }

// Table is the command that puts the focus on the table.
func Table() page.Command { return page.Command{Name: "table"} }

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rows := p.records(s)
	f := page.Facts{Search: p.search.Facts(), NewKind: p.kind(s), Insets: true}
	if len(rows) > 0 {
		f.Focused, f.HasFocused = rows[p.rows.At(len(rows))], true
	}
	if p.nounsFocus {
		n := len(kinds(s))
		f.Cursor = page.Cursor{At: p.nouns.At(n), Size: n, Chrome: 4, RowHeight: 1}
		f.Extra = map[string]string{"focus": "nouns"}
	} else {
		f.Cursor = page.Cursor{At: p.rows.At(len(rows)), Size: len(rows), Chrome: 7, RowHeight: 1}
		f.Extra = map[string]string{"focus": "table"}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		if p.nounsFocus {
			p.selectNoun(in.Index, s)
		} else {
			p.rows.Select(in.Index, len(p.records(s)))
		}
	case page.Show:
		rows := p.records(s)
		if i := slices.IndexFunc(rows, func(r domain.Record) bool { return r.Ref() == in.Record.Ref() }); i >= 0 {
			p.rows.Select(i, len(rows))
		}
	case page.Column:
		p.nounsFocus = in.Step < 0
	case page.Search:
		if p.search.Do(in) {
			p.rows.Reset()
		}
	case page.Settle:
		if _, _, ok := split(in.W, in.H); ok {
			p.nouns.Settle(len(kinds(s)), max(1, in.H-nounsTop-1))
			p.rows.Settle(len(p.records(s)), max(1, in.H-rowsTop-1))
		}
	}
	return nil
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	switch c.Name {
	case "nouns":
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
	}
	return nil
}

func (p *Page) selectNoun(index int, s page.Snapshot) {
	p.nouns.Select(index, len(kinds(s)))
	p.rows.Reset()
}

// kind is the selected noun.
func (p *Page) kind(s page.Snapshot) string {
	all := kinds(s)
	return all[p.nouns.At(len(all))]
}

// records are the rows of the table. Only the page's own search narrows them.
func (p *Page) records(s page.Snapshot) []domain.Record { return s.Find(p.kind(s), p.search.Text()) }

// kinds lists the nouns. It is never empty: a store without schemas still has the built-in
// nouns.
func kinds(s page.Snapshot) []string {
	schemas := s.Schemas()
	if len(schemas) == 0 {
		return []string{"project", "task", "pane", "turn", "pipeline", "step", "document", "snippet", "question", "pr", "slack_message", "video", "link", "schedule", "pomodoro", "profile", "noun"}
	}
	out := make([]string, 0, len(schemas))
	for _, sc := range schemas {
		out = append(out, sc.Kind)
	}
	return out
}
