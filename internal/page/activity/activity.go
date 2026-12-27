// Package activity is the unified chronological Activity & Background History page:
// a reverse-chronological timeline of summary reports, pipeline runs, agent turns,
// and captured signals with category filtering, search, and a right-hand detail preview.
package activity

import (
	"slices"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/view"
)

// The views that say what Activity shows of a turn: in its row, and in the detail.
const (
	turnLineView = "turn.line"
	turnOpenView = "turn.open"
)

// Page holds the strictly encapsulated UI state for the Activity page.
type Page struct {
	rows         list.List
	category     category
	search       *searchbox.Box
	lastW, lastH int
	wake         time.Time
	reports      domain.ReportTurns // the turn that each report on screen is about
}

// WakeAt asks for a redraw while the duration of a running pipeline is on the screen.
func (p *Page) WakeAt() time.Time { return p.wake }

// Spec registers the Activity page and its non-clashing page-local keybindings.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page { return &Page{search: searchbox.New()} },
		Keys: []page.Key{
			{Name: "enter", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "open"}},
			{Name: "f", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "filter"}},
			{Name: "tab", Mode: "normal", EndsCount: true, Intent: page.Column{Step: 1}},
			{Name: "backtab", Mode: "normal", EndsCount: true, Intent: page.Column{Step: -1}},
			{Name: "r", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "refresh"}},
			{Name: "R", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "refresh_all"}},
		},
	}
}

// Category returns a command that switches directly to category index (0=All..4=Signals).
func Category(index int) page.Command { return page.Command{Name: "category", N: index} }

func (p *Page) searchText() string {
	if p.search == nil {
		return ""
	}
	return p.search.Text()
}

func (p *Page) searchFacts() *page.SearchBox {
	if p.search == nil {
		return &page.SearchBox{}
	}
	return p.search.Facts()
}

func (p *Page) timeline(s page.Snapshot) timeline {
	return collectTitled(s, p.category, p.searchText(), func(rec domain.Record) string { return p.titleOf(rec, s) })
}

// viewsOf are the IDs of the views that draw a row and the detail beside it, "" where no
// view does.
func (p *Page) viewsOf(rec domain.Record, s page.Snapshot) (row, detail string) {
	switch rec.Kind {
	case "turn":
		row = view.ShapedID(s, rec.Kind, "line", turnLineView)
		if _, _, shown := splitLayout(render.Rect{W: p.lastW, H: p.lastH}); shown {
			detail = view.ShapedID(s, rec.Kind, "open", turnOpenView)
		}
	case "summary_report":
		turn, about := p.reports.Newest(s.Epoch(), rec, s.Records("turn"))
		row = view.ReportTitleView(s, turn, about)
	}
	return row, detail
}

func (p *Page) settle(s page.Snapshot) {
	if !fits(p.lastW, p.lastH) {
		return
	}
	tl := p.timeline(s)
	p.rows.Settle(len(tl.entries), listAvail(p.lastH))
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	extra := map[string]string{"category": p.category.key()}
	if !enabled(s) {
		extra["disabled"] = "true"
		return page.Facts{
			Badge:  page.Badge{Text: "≡ Activity (off)", Color: "muted"},
			Search: p.searchFacts(), ModeFor: "*",
			Cursor: page.Cursor{Chrome: listChrome, RowHeight: 1, HasViewport: true, InHistory: true},
			Extra:  extra,
		}
	}

	tl := p.timeline(s)
	n := len(tl.entries)
	at := p.rows.At(n)
	vt, vb := p.rows.ViewRange(n)
	f := page.Facts{
		Badge:  page.Badge{Text: "≡ Activity · " + p.category.label(), Color: "cyan"},
		Search: p.searchFacts(), ModeFor: "*",
		Cursor: page.Cursor{
			At:          at,
			Size:        n,
			Chrome:      listChrome,
			RowHeight:   1,
			ViewTop:     vt,
			ViewBottom:  vb,
			HasViewport: true,
			InHistory:   true,
		},
		Extra: extra,
	}
	if n > 0 {
		f.Focused, f.HasFocused = tl.entries[at].rec, true
		f.Extra["focused"] = "true"
		f.View, f.DetailView = p.viewsOf(f.Focused, s)
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Select:
		tl := p.timeline(s)
		p.rows.Select(in.Index, len(tl.entries))
		p.settle(s)
	case page.Click:
		switch in.Kind {
		case "tab":
			return p.setCategory(in.Index, s)
		case "row":
			tl := p.timeline(s)
			p.rows.Select(in.Index, len(tl.entries))
			p.settle(s)
		}
	case page.JumpRoot:
		tl := p.timeline(s)
		if n := len(tl.entries); n > 0 {
			cur := p.rows.At(n)
			next := list.JumpRootIndex(cur, n, in.Delta, func(i int) bool {
				return i == 0 || entryDay(tl.entries[i]) != entryDay(tl.entries[i-1])
			})
			p.rows.Select(next, n)
			p.settle(s)
		}
	case page.Column:
		return p.setCategory(int(p.category)+in.Step, s)
	case page.Show:
		if !enabled(s) || in.Record.Ref().IsZero() {
			return nil
		}
		ref := in.Record.Ref()
		tl := p.timeline(s)
		idx := slices.IndexFunc(tl.entries, func(e entry) bool { return e.rec.Ref() == ref })
		if idx < 0 && p.category != catAll {
			p.category = catAll
			tl = p.timeline(s)
			idx = slices.IndexFunc(tl.entries, func(e entry) bool { return e.rec.Ref() == ref })
		}
		if idx >= 0 {
			p.rows.Select(idx, len(tl.entries))
			p.settle(s)
		}
	case page.Search:
		if p.search == nil {
			p.search = searchbox.New()
		}
		if p.search.Do(in) {
			p.rows.Reset()
		}
		p.settle(s)
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.settle(s)
	case page.Command:
		return p.command(in, s)
	case page.Finished:
		if in.Err != nil {
			return []page.Effect{page.Status{Text: in.Action + ": " + in.Err.Error(), IsErr: true}}
		}
	}
	return nil
}

func (p *Page) setCategory(index int, s page.Snapshot) []page.Effect {
	p.category = wrapCategory(index)
	p.rows.Reset()
	p.settle(s)
	return []page.Effect{page.Status{Text: "Activity filter -> " + p.category.label()}}
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	switch c.Name {
	case "open":
		if !enabled(s) {
			return []page.Effect{page.Open{Ref: domain.Ref{Kind: "setting", ID: "ui.activity_page"}}}
		}
		tl := p.timeline(s)
		if len(tl.entries) == 0 {
			return nil
		}
		rec := tl.entries[p.rows.At(len(tl.entries))].rec
		return []page.Effect{page.Open{Ref: rec.Ref()}}
	case "filter":
		return p.setCategory(int(p.category)+1, s)
	case "category":
		return p.setCategory(c.N, s)
	case "refresh":
		return p.refreshFocused(s)
	case "refresh_all":
		return []page.Effect{page.Run{Action: "summary.refresh"}}
	}
	return nil
}

func (p *Page) refreshFocused(s page.Snapshot) []page.Effect {
	if !enabled(s) {
		return []page.Effect{page.Status{Text: "Activity page disabled (setting:ui.activity_page=false)"}}
	}
	tl := p.timeline(s)
	if len(tl.entries) == 0 {
		return []page.Effect{page.Run{Action: "summary.refresh"}}
	}
	rec := tl.entries[p.rows.At(len(tl.entries))].rec
	switch rec.Kind {
	case "run":
		if pipeID := rec.StringProp("pipelineId"); pipeID != "" {
			args := map[string]any{"id": pipeID}
			if taskID := rec.StringProp("taskId"); taskID != "" {
				args["taskId"] = taskID
			}
			return []page.Effect{page.Run{Action: "pipeline.run", Args: args}}
		}
	case "summary_report", "turn":
		if paneID := rec.StringProp("paneId"); paneID != "" {
			return []page.Effect{page.Run{Action: "summary.refresh", Args: map[string]any{"paneId": paneID}}}
		}
	}
	return []page.Effect{page.Run{Action: "summary.refresh"}}
}
