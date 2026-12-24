// Package show is the Show page: one record, drawn by the view its noun names (the generic
// record.show unless the noun says otherwise), with breadcrumb drill-down.
package show

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/view"
)

// Page owns the shown record, breadcrumb stack and cursor, and what it last bound: the
// record's graph, its view filled in, and the breadcrumb line.
type Page struct {
	ref      domain.Ref
	stack    []domain.Ref
	prevPage string
	cursor   list.List

	graph       page.Graph
	bound       view.Bound
	crumb       string
	viewCache   view.Cache
	loadedRef   domain.Ref
	loadedEpoch int64
	loadedDepth int
	loaded      bool
}

// Spec registers the Show page and its local keys.
func Spec() page.Spec {
	keys := []page.Key{
		{Name: "enter", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "activate"}},
	}
	for _, name := range []string{"backspace", "ctrl+o", "alt+o", "ctrl+shift+o"} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: page.Command{Name: "back"}})
	}
	return page.Spec{New: func() page.Page { return &Page{} }, Keys: keys}
}

// Pop pops one entry from the Show breadcrumb stack (or returns to the previous page).
func Pop() page.Command { return page.Command{Name: "back"} }

// PickView opens the picker that chooses the view for the shown record's noun.
func PickView() page.Command { return page.Command{Name: "pick_view"} }

func (p *Page) depth(s page.Snapshot) int {
	if s.Flag("ui.show_2hop", true) {
		return 2
	}
	return 1
}

func (p *Page) fresh(s page.Snapshot) bool {
	return p.loaded && p.loadedRef == p.ref && p.loadedEpoch == s.Epoch() && p.loadedDepth == p.depth(s)
}

// refresh binds again when the record, the store or the depth has changed. An edited view
// or a newly chosen one is a store change too.
func (p *Page) refresh(s page.Snapshot) {
	if p.ref.Kind == "" || p.ref.ID == "" || p.fresh(s) {
		return
	}
	ep, d := s.Epoch(), p.depth(s)
	p.graph, p.bound, p.crumb = p.bind(s)
	p.loadedRef, p.loadedEpoch, p.loadedDepth, p.loaded = p.ref, ep, d, true
}

// current is what refresh would keep, without keeping it.
func (p *Page) current(s page.Snapshot) (page.Graph, view.Bound, string) {
	if p.ref.Kind == "" || p.ref.ID == "" {
		return page.Graph{}, view.Bound{}, ""
	}
	if p.fresh(s) {
		return p.graph, p.bound, p.crumb
	}
	return p.bind(s)
}

func (p *Page) bind(s page.Snapshot) (page.Graph, view.Bound, string) {
	g := s.Graph(p.ref, p.depth(s))
	trail := []string{p.prevPage}
	if trail[0] == "" || trail[0] == "show" {
		trail[0] = "focus"
	}
	for _, ref := range p.stack {
		trail = append(trail, s.Label(ref))
	}
	crumb := "← backspace back  ·  " + strings.Join(append(trail, g.Root.Title()), " › ")
	if g.Root.Kind == "" || g.Root.ID == "" {
		return g, view.Bound{}, crumb
	}
	facts := domain.Facts{Page: "show", FocusedKind: g.Root.Kind, FocusedID: g.Root.ID, HasFocus: true}
	return g, p.viewCache.For(s.Epoch(), view.Known(s, g), g.Root, "show", "", facts), crumb
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	g, b, _ := p.current(s)
	at := p.cursor.At(b.Len())
	vt, vb := p.cursor.ViewRange(b.Len())
	f := page.Facts{
		Cursor: page.Cursor{
			At: at, Size: b.Len(), Chrome: 8, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		},
		Insets: true,
		Extra: map[string]string{
			"refKind": p.ref.Kind,
			"refId":   p.ref.ID,
			"stack":   strconv.Itoa(len(p.stack)),
			"view":    b.View(),
		},
	}
	if len(p.stack) > 0 {
		f.Extra["stackTop"] = p.stack[len(p.stack)-1].String()
	}
	if p.ref.ID != "" {
		sIcon, sCol := s.Style(p.ref.Kind)
		sTitle := g.Root.Title()
		if sTitle == "" {
			sTitle = p.ref.ID
		}
		if len(sTitle) > 22 {
			sTitle = sTitle[:21] + "…"
		}
		f.Badge = page.Badge{Text: sIcon + " " + sTitle, Color: sCol}
	}
	if b.Len() > 0 {
		f.Focused, f.HasFocused = b.Spots()[at].Record(), true
	} else if g.Root.ID != "" {
		f.Focused, f.HasFocused = g.Root, true
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.OpenRecord:
		return p.open(in, s)
	case page.Select:
		p.refresh(s)
		p.cursor.Select(in.Index, p.bound.Len())
	case page.JumpRoot:
		p.refresh(s)
		n := p.bound.Len()
		if n > 0 {
			next := list.JumpRootIndex(p.cursor.At(n), n, in.Delta, func(i int) bool {
				return i == 0 || p.bound.SpotHeight(i, false, 80) > p.bound.SpotHeight(i, true, 80)
			})
			p.cursor.Select(next, n)
		}
	case page.Show:
		p.refresh(s)
		spots := p.bound.Spots()
		for i, sp := range spots {
			if sp.Record().Ref() == in.Record.Ref() && in.Record.Ref() != p.ref {
				p.cursor.Select(i, len(spots))
				return nil
			}
		}
		if in.Record.Ref() == p.ref && len(spots) > 0 && spots[p.cursor.At(len(spots))].Record().Ref() != p.ref {
			p.cursor.Select(0, len(spots))
		}
	case page.Settle:
		p.settle(in, s)
	case page.Command:
		return p.command(in, s)
	}
	return nil
}

func (p *Page) open(in page.OpenRecord, s page.Snapshot) []page.Effect {
	if in.Restore {
		if !in.Ref.IsZero() {
			p.ref = in.Ref
		}
		p.loaded = false
		p.refresh(s)
		return nil
	}
	if in.Ref.Kind == "" || in.Ref.ID == "" {
		return nil
	}
	if in.From != "" {
		p.prevPage = in.From
		p.stack = nil
	} else if p.ref.Kind != "" && p.ref != in.Ref {
		p.stack = append(p.stack, p.ref)
		if len(p.stack) > 32 {
			p.stack = p.stack[len(p.stack)-32:]
		}
	}
	p.ref = in.Ref
	p.cursor.Reset()
	p.loaded = false
	p.refresh(s)
	lbl := p.graph.Root.Title()
	if lbl == "" {
		lbl = in.Ref.String()
	}
	return []page.Effect{page.Status{
		Text: fmt.Sprintf("Show %s: %s (%d direct · %d 2-hop)", in.Ref.Kind, lbl, len(p.graph.Direct), len(p.graph.Indirect)),
	}}
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "back":
		return p.pop(s)
	case "activate":
		return p.activate(s)
	case "pick_view":
		return p.pickView(s)
	case "use_view":
		return []page.Effect{page.Run{Action: "view.use", Args: map[string]any{"kind": p.ref.Kind, "shape": "show", "view": in.Arg}}}
	}
	return nil
}

func (p *Page) pop(s page.Snapshot) []page.Effect {
	if len(p.stack) > 0 {
		prev := p.stack[len(p.stack)-1]
		p.stack = p.stack[:len(p.stack)-1]
		p.ref = prev
		p.cursor.Reset()
		p.loaded = false
		p.refresh(s)
		return []page.Effect{page.Status{Text: "Back -> " + p.graph.Root.Title()}}
	}
	back := p.prevPage
	if back == "" || back == "show" {
		back = "focus"
	}
	return []page.Effect{
		page.Back{Page: back},
		page.Status{Text: "Returned to " + back},
	}
}

// activate is enter on the spot with the cursor: what its layout says, or else the change
// set it shows, the record it leads to, or the form of its record.
func (p *Page) activate(s page.Snapshot) []page.Effect {
	p.refresh(s)
	spots := p.bound.Spots()
	if len(spots) == 0 {
		return nil
	}
	sp := spots[p.cursor.At(len(spots))]
	if id, args := sp.Action(); id != "" {
		return []page.Effect{page.Run{Action: id, Args: args}}
	}
	if cs, ok := sp.Change(); ok {
		return []page.Effect{page.ShowChange{Change: cs}}
	}
	if to := sp.Opens(); !to.IsZero() {
		return p.open(page.OpenRecord{Ref: to}, s)
	}
	if sp.Record().ID != "" {
		return []page.Effect{page.Form{Record: sp.Record()}}
	}
	return nil
}

// pickView lists every view, those made for this noun first. The generic one is always
// there: choosing it is the way back to the plain record page.
func (p *Page) pickView(s page.Snapshot) []page.Effect {
	if p.ref.Kind == "" {
		return nil
	}
	now := view.Choose(s, p.ref.Kind, "show", "")
	views := slices.Collect(s.Records("view"))
	if !slices.ContainsFunc(views, func(v domain.Record) bool { return v.ID == view.Generic }) {
		views = append(views, domain.Record{Kind: "view", ID: view.Generic, Props: map[string]any{"title": "Record page", "shape": "show"}})
	}
	rank := func(v domain.Record) int {
		isShow := v.StringProp("shape") == "show"
		switch {
		case v.StringProp("noun") == p.ref.Kind && isShow:
			return 0
		case v.ID == view.Generic:
			return 1
		case isShow:
			return 2
		}
		return 3
	}
	slices.SortStableFunc(views, func(a, b domain.Record) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.Title(), b.Title()))
	})
	pick := page.Pick{Title: "View for " + p.ref.Kind + " pages", Hint: "Any view can draw any record · " + view.Generic + " is the plain page", Arg: "use_view"}
	for _, v := range views {
		c := page.Choice{ID: v.ID, Label: v.Title(), Detail: v.StringProp("description"), Badge: cmp.Or(v.StringProp("noun"), "any") + " · " + v.StringProp("shape"), Color: "violet"}
		if v.ID == now {
			c.Badge, c.Color = "current", "emerald"
		}
		pick.Choices = append(pick.Choices, c)
	}
	return []page.Effect{pick}
}

func (p *Page) settle(in page.Settle, s page.Snapshot) {
	if in.W < minW || in.H < minH {
		return
	}
	p.refresh(s)
	n := p.bound.Len()
	if n == 0 {
		return
	}
	_, w := column(0, in.W)
	avail := max(1, in.H-5-p.bound.HeadHeight(w, view.DotRows(s.Dots(p.graph.Root))))
	p.cursor.ScrollHeights(n, avail, func(row int, first bool) int {
		return p.bound.SpotHeight(row, first, w)
	})
}
