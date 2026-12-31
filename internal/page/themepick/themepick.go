// Package themepick is a 2-pane visual theme picker: selectable themes on the left,
// and live color swatches plus a miniature rendered UI preview on the right.
package themepick

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-edit/textedit"
)

// Ask configures a 2-pane theme picker dialog.
type Ask struct {
	Title      string
	Themes     []domain.Record
	Current    string
	AllowEmpty bool
	Insert     bool
}

// Results emitted via page.Result.
type (
	Picked    struct{ ID string }
	Cancelled struct{}
)

type entry struct {
	id    string
	title string
	rec   domain.Record
	empty bool
}

type Page struct {
	title      string
	current    string
	allowEmpty bool
	entries    []entry
	buf        *textedit.Buffer
	rows       list.List
	insert     bool
	lastW      int
	lastH      int
	host       *declarative.Host
	see        *sight
}

func Spec(ask Ask) page.Spec {
	return page.Spec{
		New: func() page.Page {
			p := &Page{
				title:      cmp.Or(strings.TrimSpace(ask.Title), "Pick Color Theme"),
				current:    strings.TrimSpace(ask.Current),
				allowEmpty: ask.AllowEmpty,
				buf:        textedit.New(""),
				insert:     ask.Insert,
			}
			p.loadEntries(ask.Themes)
			return p.initHost()
		},
		Keys: keys(),
	}
}

func (p *Page) loadEntries(themes []domain.Record) {
	entries := make([]entry, 0, len(themes)+1)
	if p.allowEmpty {
		entries = append(entries, entry{id: "", title: "(none — inherit global)", empty: true})
	}
	sorted := slices.Clone(themes)
	slices.SortStableFunc(sorted, func(a, b domain.Record) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Title()), strings.ToLower(b.Title())), cmp.Compare(a.ID, b.ID))
	})
	for _, th := range sorted {
		entries = append(entries, entry{id: th.ID, title: cmp.Or(th.Title(), th.ID), rec: th})
	}
	p.entries = entries
	for i, e := range entries {
		if e.id == p.current {
			p.rows.Select(i, len(entries))
			break
		}
	}
}

func keys() []page.Key {
	cmd := func(name string) page.Command { return page.Command{Name: name} }
	rows := []page.Key{
		{Name: "esc", Mode: "insert", Intent: cmd("normal")},
		{Name: "enter", Mode: "insert", Intent: cmd("normal")},
		{Name: "enter", Mode: "normal", Intent: cmd("confirm")},
		{Name: "esc", Mode: "normal", Intent: cmd("close")},
		{Name: "q", Mode: "normal", Intent: cmd("close")},
	}
	for _, k := range []string{"/", "i", "a", "A"} {
		rows = append(rows, page.Key{Name: k, Mode: "normal", Intent: cmd("insert")})
	}
	return rows
}

func (p *Page) ensureEntries(s page.Snapshot) {
	if len(p.entries) == 0 && s != nil {
		p.loadEntries(slices.Collect(s.Records("theme")))
	}
}

func (p *Page) filterMode(s page.Snapshot) domain.FilterModeSpec {
	if s == nil {
		return domain.ResolveFilterMode(nil, "")
	}
	return s.FilterMode("*")
}

func (p *Page) filtered(s page.Snapshot) []entry {
	q := strings.TrimSpace(p.buf.String())
	if q == "" {
		return p.entries
	}
	matcher := domain.CompileFilterMode(p.filterMode(s), q)
	if matcher.IsEmpty() {
		return p.entries
	}
	var out []entry
	for _, e := range p.entries {
		hay := e.title + " " + e.id + " " + e.rec.StringProp("bg") + " " + e.rec.StringProp("accent")
		if _, ok := matcher.MatchFields(e.title, e.id, hay); ok {
			out = append(out, e)
		}
	}
	return out
}

// twoPaneWidth is the inner width from which the preview stands beside the list, not below it.
const twoPaneWidth = 56

// bodyChrome is every line of the box outside the body: border, title, filter bar, space, footer.
const bodyChrome = 6

// listHeight is how many of the body's lines the list of n themes takes, its heading included.
func listHeight(w, bodyH, n int) int {
	if w-4 >= twoPaneWidth {
		return bodyH
	}
	return min(bodyH, max(3, min(bodyH/2, n+1)))
}

func (p *Page) visibleRows(n int) int {
	return max(1, listHeight(p.lastW, max(1, p.lastH-bodyChrome), n)-1)
}

func (p *Page) settle(n int) {
	if p.lastH > 0 {
		p.rows.Settle(n, p.visibleRows(n))
	} else {
		p.rows.Select(p.rows.At(n), n)
	}
}

// laidOut is a copy of the page settled for a box, so that drawing changes nothing.
func (p *Page) laidOut(w, h, n int) *Page {
	v := *p
	v.lastW, v.lastH = w, h
	v.settle(n)
	return &v
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	items := p.filtered(s)
	vt, vb := p.rows.ViewRange(len(items))
	return page.Facts{
		Editing:  p.insert,
		ModeFor:  "*",
		Caret:    p.buf.Cursor(),
		TextLen:  p.buf.Len(),
		EditText: p.buf.String(),
		Cursor: page.Cursor{
			At:          p.rows.At(len(items)),
			Size:        len(items),
			Chrome:      max(bodyChrome+1, p.lastH-p.visibleRows(len(items))),
			RowHeight:   1,
			ViewTop:     vt,
			ViewBottom:  vb,
			HasViewport: true,
		},
	}
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.ensureEntries(s)
	items := p.filtered(s)
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.rows.SetScrolloff(in.Scrolloff)
		p.rows.SetScrollPastEnd(page.ScrollsPastEnd(s))
		p.settle(len(items))
	case page.Type:
		if p.insert {
			if !searchbox.TypeRune(p.buf, in.Rune) {
				return nil
			}
			p.rows.Reset()
			p.settle(len(p.filtered(s)))
		}
	case page.ReplaceText:
		p.buf.ReplaceBeforeCaret(in.Back, in.Text)
		p.rows.Reset()
		p.settle(len(p.filtered(s)))
	case page.Edit:
		if !p.insert {
			return nil
		}
		switch in.Op {
		case "previous":
			p.rows.WrapMove(-1, len(items))
			p.settle(len(items))
		case "next":
			p.rows.WrapMove(1, len(items))
			p.settle(len(items))
		default:
			if p.buf.ApplyReadline(in.Op) {
				p.rows.Reset()
				p.settle(len(p.filtered(s)))
			}
		}
	case page.Select:
		p.rows.Select(in.Index, len(items))
		p.settle(len(items))
	case page.Click:
		if in.Kind == "theme" {
			if idx, err := strconv.Atoi(in.ID); err == nil && idx >= 0 && idx < len(items) {
				p.rows.Select(idx, len(items))
				p.settle(len(items))
				if in.Double {
					return p.command("confirm", items)
				}
			}
		}
	case page.Wheel:
		p.rows.ScrollPast(in.Delta, len(items))
		p.rows.Move(in.Delta, len(items))
		p.settle(len(items))
	case page.Command:
		return p.command(in.Name, items)
	}
	return nil
}

func (p *Page) command(name string, items []entry) []page.Effect {
	switch name {
	case "normal":
		p.insert = false
		p.settle(len(items))
	case "insert":
		p.buf.ApplyReadline("end")
		p.insert = true
	case "down":
		p.rows.Move(1, len(items))
		p.settle(len(items))
	case "up":
		p.rows.Move(-1, len(items))
		p.settle(len(items))
	case "first":
		p.rows.Select(0, len(items))
		p.settle(len(items))
	case "last":
		p.rows.Select(max(0, len(items)-1), len(items))
		p.settle(len(items))
	case "confirm":
		if len(items) == 0 {
			return nil
		}
		chosen := items[p.rows.At(len(items))]
		return []page.Effect{page.Close{}, page.Result{Value: Picked{ID: chosen.id}}}
	case "close":
		return []page.Effect{page.Close{}, page.Result{Value: Cancelled{}}}
	}
	return nil
}
