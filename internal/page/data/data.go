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
	viewMode   map[string]string // per-noun view override: "tree" or "table"
	collapsed  map[string]bool   // folded tree nodes by Ref().String()
}

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page {
			return &Page{
				nounsFocus: true,
				search:     searchbox.New(),
				viewMode:   map[string]string{},
				collapsed:  map[string]bool{},
			}
		},
		Keys: []page.Key{
			{Name: "tab", Mode: "normal", When: "focus==nouns", EndsCount: true, Intent: page.Command{Name: "table"}},
			{Name: "tab", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "nouns"}},
			{Name: "enter", Mode: "normal", When: "focus==nouns", EndsCount: true, Intent: page.Command{Name: "table"}},
			{Name: "enter", Mode: "normal", When: "focus==table", EndsCount: true, Intent: page.Command{Name: "open"}},
			{Name: "f", Mode: "normal", When: "hasTree==true", EndsCount: true, Intent: page.Command{Name: "cycle_view"}},
			{Name: "space", Mode: "normal", When: "focus==table && view==tree", EndsCount: true, Intent: page.Command{Name: "toggle_fold"}},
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
			recs[i] = r.rec
		}
		return recs, tr, mode, hasTree
	}
	return raw, nil, mode, hasTree
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rows, _, mode, hasTree := p.displayRows(s)
	f := page.Facts{Search: p.search.Facts(), NewKind: p.kind(s), Insets: true}
	if len(rows) > 0 {
		f.Focused, f.HasFocused = rows[p.rows.At(len(rows))], true
	}
	extra := map[string]string{"view": mode}
	if hasTree {
		extra["hasTree"] = "true"
	}
	if p.nounsFocus {
		n := len(kinds(s))
		vt, vb := p.nouns.ViewRange(n)
		f.Cursor = page.Cursor{
			At: p.nouns.At(n), Size: n, Chrome: 4, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		}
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
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		if p.nounsFocus {
			p.selectNoun(in.Index, s)
		} else {
			p.rows.Select(in.Index, len(p.records(s)))
		}
	case page.JumpRoot:
		if !p.nounsFocus {
			_, tr, mode, _ := p.displayRows(s)
			if mode == "tree" && len(tr) > 0 {
				cur := p.rows.At(len(tr))
				next := list.JumpRootIndex(cur, len(tr), in.Delta, func(i int) bool {
					return tr[i].depth == 0
				})
				p.rows.Select(next, len(tr))
			}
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
	case "cycle_view":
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
	case "toggle_fold":
		_, tr, mode, _ := p.displayRows(s)
		if mode != "tree" || len(tr) == 0 {
			return nil
		}
		cur := tr[p.rows.At(len(tr))]
		if !cur.hasChildren {
			return nil
		}
		if p.collapsed == nil {
			p.collapsed = map[string]bool{}
		}
		key := cur.rec.Ref().String()
		p.collapsed[key] = !p.collapsed[key]
		return nil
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

// rawRecords are the underlying records of the selected noun narrowed by search.
func (p *Page) rawRecords(s page.Snapshot) []domain.Record {
	return s.Find(p.kind(s), p.search.Text())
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
		return []string{"project", "task", "pane", "turn", "pipeline", "step", "document", "snippet", "question", "pr", "slack_message", "video", "link", "schedule", "pomodoro", "profile", "noun"}
	}
	out := make([]string, 0, len(schemas))
	for _, sc := range schemas {
		out = append(out, sc.Kind)
	}
	return out
}
