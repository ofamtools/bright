// Package show is the Show page: one record, drawn by the view its noun names (the generic
// record.show unless the noun says otherwise), with breadcrumb drill-down.
package show

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/filelist"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/navstage"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/page/show/actionbar"
	"ofam.dev/mabuchii/internal/page/show/inherit"
	"ofam.dev/mabuchii/internal/page/show/relgraph"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	minW, minH = 24, 10
	maxContent = 104
)

// Page owns the shown record, breadcrumb stack and cursor, and what it last bound: the
// record's graph, its view filled in, and the breadcrumb line.
type Page struct {
	host            *declarative.Host
	ref             domain.Ref
	stack           []domain.Ref
	stackOverrides  []string
	prevPage        string
	originView      string
	viewOverride    string
	originOverrides map[string]string
	nounShowViews   map[string]string
	cursor          list.List
	search          *searchbox.Box
	head            actionbar.Bar  // head containers: action badges and dot strip
	inherit         inherit.Bar    // non-intrusive inheritance suggestion chips
	relGraph        relgraph.Panel // traversable relationship pill/dot graph
	rail            navstage.Rail  // the list of sections, with a view of the template nav
	kept            []int          // where the spots that pass the filter are among all of them

	graph              page.Graph
	bound              view.Bound
	crumb              string
	resolvedSource     string
	viewCache          view.Cache
	schemas            []domain.NounSchema
	schemasByKind      map[string]domain.NounSchema
	schemasEpoch       int64
	schemasLoaded      bool
	loadedRef          domain.Ref
	loadedEpoch        int64
	loadedDepth        int
	loadedNounDefault  bool
	loadedActionBadges bool
	loadedRelGraph     bool
	loadedRelInherit   bool
	loadedCompactProps bool
	loadedFilter       string
	loadedDirty        int64
	loaded             bool

	drawGraph    page.Graph
	drawBound    view.Bound
	drawCrumb    string
	drawFilter   string
	drawContentW int
	drawEmptyPad int
}

// Spec registers the Show page and its local keys.
func Spec() page.Spec {
	keys := []page.Key{
		{Name: "enter", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "activate"}},
		{Name: "space", Mode: "normal", When: "inActionBar || inInheritBar || inRelGraph", EndsCount: true, Intent: page.Command{Name: "activate_space"}},
		{Name: "tab", Mode: "normal", When: "hasRelGraph || hasInherit", EndsCount: true, Intent: page.Command{Name: "cycle_panels", N: 1}},
		{Name: "backtab", Mode: "normal", When: "hasRelGraph || hasInherit", EndsCount: true, Intent: page.Command{Name: "cycle_panels", N: -1}},
	}
	for _, name := range []string{"k", "up"} {
		keys = append(keys,
			page.Key{Name: name, Mode: "normal", When: "inRelGraph", EndsCount: true, Intent: page.Command{Name: "rel_up"}},
			page.Key{Name: name, Mode: "normal", When: "inInheritBar", EndsCount: true, Intent: page.Command{Name: "inherit_up"}},
			page.Key{Name: name, Mode: "normal", When: "atDotEdge && !counting", Intent: page.Command{Name: "reach_dots"}},
			page.Key{Name: name, Mode: "normal", When: "atActionEdge && !counting", Intent: page.Command{Name: "reach_actions"}},
			page.Key{Name: name, Mode: "normal", When: "inDotBar", EndsCount: true, Intent: page.Command{Name: "stay_in_dots"}},
			page.Key{Name: name, Mode: "normal", When: "inActionBar", EndsCount: true, Intent: page.Command{Name: "stay_in_actions"}})
	}
	for _, name := range []string{"j", "down"} {
		keys = append(keys,
			page.Key{Name: name, Mode: "normal", When: "inRelGraph", EndsCount: true, Intent: page.Command{Name: "rel_down"}},
			page.Key{Name: name, Mode: "normal", When: "inInheritBar", EndsCount: true, Intent: page.Command{Name: "inherit_down"}},
			page.Key{Name: name, Mode: "normal", When: "inDotBar", EndsCount: true, Intent: page.Command{Name: "leave_dots"}},
			page.Key{Name: name, Mode: "normal", When: "inActionBar", EndsCount: true, Intent: page.Command{Name: "leave_actions"}})
	}
	for _, name := range []string{"backspace", "ctrl+o", "alt+o", "ctrl+shift+o"} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: page.Command{Name: "back"}})
	}
	return page.Spec{New: func() page.Page { return newPage() }, Keys: keys, Cycles: cycles.All(cycles.Stepping(cycles.View, "pick_view"))}
}

func newPage() *Page {
	p := &Page{search: searchbox.New()}
	p.initHost()
	return p
}

func (p *Page) initHost() {
	if p.host != nil {
		return
	}
	p.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList, MinW: minW, MinH: minH, Chrome: 8,
		Stamp: func(page.Snapshot) string { return strconv.Itoa(p.drawEmptyPad) },
		Read:  p.readEmpty,
		Do:    func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, true },
		Painters: map[string]declarative.Painter{
			"rail": func(at declarative.Place) {
				onDots, onActions, _ := p.head.DrawState(at.Snapshot, p.drawGraph.Root, p.drawBound)
				if secs := p.drawBound.Sections(); p.rail.Shown() && len(secs) > 0 {
					p.rail.Draw(at.Canvas.Screen, at.Rect, navItems(secs, at.Canvas.Palette), sectionAt(secs, p.cursor.At(p.drawBound.Len())), at.Canvas.Live && !onDots && !onActions, at.Canvas.Palette)
				}
			},
			"body": p.drawBody,
		},
	})
}

func column(x, w int) (padX, contentW int) {
	if w-8 > maxContent {
		return x + (w-maxContent)/2, maxContent
	}
	return x + 4, w - 8
}

func (p *Page) readEmpty(page.Snapshot) declarative.Reading {
	r := declarative.Reading{Values: func() []value.Field {
		empty := p.drawBound.Len() == 0
		return []value.Field{
			declarative.Flag("showRail", p.rail.Shown()), {Name: "contentW", Value: value.IntOf(p.drawContentW)},
			declarative.Text("crumb", p.drawCrumb), declarative.Flag("missing", empty && p.drawGraph.Root.ID == ""),
			declarative.Flag("noMatch", empty && p.drawGraph.Root.ID != "" && p.drawFilter != ""),
		}
	}}
	if p.drawEmptyPad > 0 {
		for i := range p.drawEmptyPad {
			r.Lines = append(r.Lines, declarative.Line{Key: "p" + strconv.Itoa(i)})
		}
		r.Lines = append(r.Lines, declarative.Line{Key: "m", Values: func() []value.Field {
			return []value.Field{declarative.Text("msg", "Nothing here matches. esc shows all.")}
		}})
	}
	return r
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.initHost()
	_, r := p.rail.Split(c.Area)
	if r.W < minW || r.H < minH {
		return
	}
	g, b, crumb := p.current(s)
	_, contentW := column(r.X, r.W)
	p.drawGraph, p.drawBound, p.drawCrumb, p.drawFilter, p.drawContentW, p.drawEmptyPad = g, b, crumb, p.filter(s), contentW, 0
	if b.Len() == 0 && g.Root.ID != "" && p.drawFilter != "" {
		dots, opts := s.Dots(g.Root)
		headH := b.HeadHeight(contentW, view.DotRows(dots, opts))
		p.drawEmptyPad = headH + c.Inset.Height(g.Root.Ref(), contentW, r.H-2-headH-6) + 1
	}
	p.host.Refresh(s)
	p.host.Draw(c, s)
}

func (p *Page) drawBody(at declarative.Place) {
	c, s, g, b, pal := at.Canvas, at.Snapshot, p.drawGraph, p.drawBound, at.Canvas.Palette
	onBar, onActions, actionIdx := p.head.DrawState(s, g.Root, b)
	panelActive := p.inherit.Active() || p.relGraph.Active()
	dots, opts := s.Dots(g.Root)
	inset := p.panelInset(c, g.Root.Ref(), b, pal)
	f := view.Frame{
		Screen: c.Screen, Area: at.Rect, Palette: pal, Cursor: p.cursor.At(b.Len()),
		Live: c.Live && !onBar && !onActions && !panelActive && !p.rail.Focused(), DotBar: c.Live && onBar,
		Actions: view.ActionFocus{Active: c.Live && onActions, Index: actionIdx}, Inset: inset, Dots: dots, DotOptions: opts,
	}
	if dot, ok := s.FocusedDot(); ok {
		f.FocusedDot = &dot
	}
	if b.Len() == 0 {
		b.Draw(f)
		return
	}
	y := at.Rect.Y + b.HeadHeight(at.Rect.W, view.DotRows(dots, opts))
	rootInset := inset.Height(g.Root.Ref(), at.Rect.W, at.Rect.Y+at.Rect.H+1-y-6)
	y += rootInset + 1
	f.Top = p.top(c, b, at.Rect.W, max(1, at.Rect.Y+at.Rect.H-1-y), rootInset, f.Cursor)
	drawn := b.Draw(f)
	bottom, spotY, room := at.Rect.Y+at.Rect.H, y, max(1, at.Rect.Y+at.Rect.H-1-y)
	for i := max(0, f.Top); i < f.Top+drawn && i < b.Len() && spotY < bottom; i++ {
		h := b.SpotHeight(i, i == f.Top, at.Rect.W)
		rowTop, rowH := spotY, h
		if i > f.Top && b.SpotHeight(i, false, at.Rect.W) > b.SpotHeight(i, true, at.Rect.W) {
			rowTop, rowH = rowTop+1, rowH-1
		}
		if rowTop < bottom && rowH > 0 {
			c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: at.Rect.X - 1, Y: rowTop, W: at.Rect.W + 2, H: min(rowH, bottom-rowTop)}, Scope: "page", Kind: "row", ID: "spot", Index: i})
		}
		spotY += h
		if i == f.Cursor {
			spotY += inset.Height(b.Below(i), at.Rect.W, room-3)
		}
	}
	c.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y-1, f.Top, drawn, b.Len(), pal, pal.Bg)
}

func (p *Page) panelInset(c page.Canvas, root domain.Ref, b view.Bound, pal render.Palette) page.Inset {
	if (!p.inherit.Has() && !p.relGraph.Has()) || root.IsZero() {
		return c.Inset
	}
	// Preserve any shell inset targeting a non-root child spot.
	if b.Len() > 0 {
		if below := b.Below(p.cursor.At(b.Len())); !below.IsZero() && below != root && c.Inset.Height(below, 80, 20) > 0 {
			return c.Inset
		}
	}
	orig := c.Inset
	live := c.Live && !p.rail.Focused()
	panelH := func(w, room int) int {
		avail := max(0, room-4) // always keep at least 4 rows for scrollable spots
		want := p.inherit.Height() + p.relGraph.Height(w)
		if avail < 2 || want == 0 {
			return 0
		}
		if p.inherit.Has() && !p.relGraph.Has() {
			return min(avail, p.inherit.Height())
		}
		if avail < 5 {
			if p.inherit.Has() {
				return min(avail, p.inherit.Height())
			}
			return 0
		}
		return min(avail, want)
	}
	return page.NewInset(root, func(w, room int) (int, int) {
		ph := panelH(w, room)
		onow, ofull := orig.Height(root, w, max(0, room-ph)), orig.FullHeight(root, w, max(0, room-ph))
		return ph + onow, ph + ofull
	}, func(r render.Rect) {
		y := r.Y
		if p.inherit.Has() && y < r.Y+r.H {
			y += p.inherit.Draw(c.Screen, render.Rect{X: r.X, Y: y, W: r.W, H: r.Y + r.H - y}, pal, live)
		}
		if p.relGraph.Has() && y+4 <= r.Y+r.H {
			y += p.relGraph.Draw(c.Screen, render.Rect{X: r.X, Y: y, W: r.W, H: r.Y + r.H - y}, pal, live)
		}
		if rem := r.Y + r.H - y; rem > 0 {
			orig.Draw(root, render.Rect{X: r.X, Y: y, W: r.W, H: rem})
		}
	})
}

func (p *Page) top(c page.Canvas, b view.Bound, contentW, avail, rootInset, at int) int {
	scroll := p.cursor
	if rowInset := c.Inset.Height(b.Below(at), contentW, avail-3); rootInset > 0 || rowInset > 0 {
		scroll.ScrollHeights(b.Len(), avail, func(row int, first bool) int {
			h := b.SpotHeight(row, first, contentW)
			if row == at {
				h += rowInset
			}
			return h
		})
	}
	return scroll.Top()
}

type kept struct {
	Ref             domain.Ref        `json:"ref"`
	Stack           []domain.Ref      `json:"stack,omitempty"`
	StackOverrides  []string          `json:"stackOverrides,omitempty"`
	PrevPage        string            `json:"prevPage,omitempty"`
	OriginView      string            `json:"originView,omitempty"`
	ViewOverride    string            `json:"viewOverride,omitempty"`
	OriginOverrides map[string]string `json:"originOverrides,omitempty"`
	NounShowViews   map[string]string `json:"nounShowViews,omitempty"`
	Search          string            `json:"search,omitempty"`
	Row             list.Kept         `json:"row"`
}

func spotID(b view.Bound) func(int) string {
	spots := b.Spots()
	return func(i int) string {
		file, _, _ := spots[i].File()
		return spots[i].Record().Ref().String() + "\n" + spots[i].Property() + "\n" + spots[i].Opens().String() + "\n" + file.Path
	}
}

func (p *Page) Keep(s page.Snapshot) any {
	if p.ref.IsZero() {
		return nil
	}
	p.refresh(s)
	return kept{
		Ref: p.ref, Stack: p.stack, StackOverrides: p.stackOverrides, PrevPage: p.prevPage, OriginView: p.originView,
		ViewOverride: p.viewOverride, OriginOverrides: p.originOverrides, NounShowViews: p.nounShowViews,
		Search: p.search.Text(), Row: p.cursor.Keep(p.bound.Len(), spotID(p.bound)),
	}
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) || k.Ref.Kind == "" || k.Ref.ID == "" {
		return
	}
	p.ref, p.prevPage, p.originView, p.viewOverride = k.Ref, k.PrevPage, k.OriginView, k.ViewOverride
	if len(k.Stack) == len(k.StackOverrides) {
		p.stack, p.stackOverrides = k.Stack, k.StackOverrides
	}
	p.originOverrides, p.nounShowViews = k.OriginOverrides, k.NounShowViews
	p.search.Return(k.Search)
	p.refresh(s)
	p.cursor.Return(k.Row, p.bound.Len(), spotID(p.bound))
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

func (p *Page) nounDefaultEnabled(s page.Snapshot) bool {
	return s.Flag(SettingNounDefaultShowView, true)
}

func (p *Page) schemasFor(s page.Snapshot, cache bool) ([]domain.NounSchema, map[string]domain.NounSchema) {
	ep := page.Version(s, "noun")
	if p.schemasLoaded && p.schemasEpoch == ep {
		return p.schemas, p.schemasByKind
	}
	all := s.Schemas()
	byKind := make(map[string]domain.NounSchema, len(all))
	for _, sc := range all {
		byKind[sc.Kind] = sc
	}
	if cache {
		p.schemas, p.schemasByKind, p.schemasEpoch, p.schemasLoaded = all, byKind, ep, true
	}
	return all, byKind
}

func (p *Page) compactProps(s page.Snapshot) bool {
	return s.Flag("ui.show_hide_empty_props", false)
}

func (p *Page) fresh(s page.Snapshot) bool {
	return p.loaded &&
		p.loadedRef == p.ref &&
		p.loadedEpoch == page.Version(s) &&
		p.loadedDepth == p.depth(s) &&
		p.loadedNounDefault == p.nounDefaultEnabled(s) &&
		p.loadedActionBadges == s.Flag(actionbar.SettingActionBadges, true) &&
		p.loadedRelGraph == s.Flag(relgraph.SettingShowRelGraph, true) &&
		p.loadedRelInherit == s.Flag(inherit.SettingShowRelInherit, true) &&
		p.loadedCompactProps == p.compactProps(s) &&
		p.loadedFilter == p.filter(s) &&
		p.loadedDirty == dirtyIn(s, p.ref).Stamp
}

// refresh binds again when the record, the store, the depth, or the noun-default setting
// has changed. An edited view or a newly chosen one is a store change too.
func (p *Page) refresh(s page.Snapshot) {
	if p.ref.Kind == "" || p.ref.ID == "" || p.fresh(s) {
		return
	}
	ep, d, nd, cp := page.Version(s), p.depth(s), p.nounDefaultEnabled(s), p.compactProps(s)
	relOn, inhOn := s.Flag(relgraph.SettingShowRelGraph, true), s.Flag(inherit.SettingShowRelInherit, true)
	schemas, byKind := p.schemasFor(s, true)
	files, same := len(filesOf(p.bound)), p.loaded && p.loadedRef == p.ref
	p.graph, p.bound, p.crumb, p.resolvedSource = p.bindWith(s, schemas, byKind)
	p.relGraph.Refresh(p.graph, byKind, s.Style, relOn)
	p.inherit.Refresh(p.graph, byKind[p.graph.Root.Kind], s.Label, inhOn)
	if cp {
		p.bound = p.bound.WithoutEmptyProperties()
	}
	p.bound, p.crumb, p.kept = p.filtered(p.bound, p.crumb, s)
	p.loadedFilter, p.loadedDirty = p.filter(s), dirtyIn(s, p.ref).Stamp
	if at := p.cursor.At(p.bound.Len()); same && at >= files && at > 0 {
		p.cursor.Select(at+len(filesOf(p.bound))-files, p.bound.Len()) // the files are above it
	}
	p.loadedRef, p.loadedEpoch, p.loadedDepth, p.loadedNounDefault, p.loadedActionBadges, p.loadedRelGraph, p.loadedRelInherit, p.loadedCompactProps, p.loaded = p.ref, ep, d, nd, s.Flag(actionbar.SettingActionBadges, true), relOn, inhOn, cp, true
}

// current is what refresh would keep, without keeping it.
func (p *Page) current(s page.Snapshot) (page.Graph, view.Bound, string) {
	g, b, crumb, _ := p.currentWithSource(s)
	return g, b, crumb
}

func (p *Page) currentWithSource(s page.Snapshot) (page.Graph, view.Bound, string, string) {
	if p.ref.Kind == "" || p.ref.ID == "" {
		return page.Graph{}, view.Bound{}, "", ""
	}
	if p.fresh(s) {
		return p.graph, p.bound, p.crumb, p.resolvedSource
	}
	schemas, byKind := p.schemasFor(s, false)
	g, b, crumb, source := p.bindWith(s, schemas, byKind)
	if p.compactProps(s) {
		b = b.WithoutEmptyProperties()
	}
	b, crumb, _ = p.filtered(b, crumb, s)
	return g, b, crumb, source
}

func (p *Page) resolveShowView(s page.Snapshot, kind string, byKind map[string]domain.NounSchema) (string, string) {
	sc := byKind[kind]
	nounShowView := ""
	if p.nounShowViews != nil {
		nounShowView = p.nounShowViews[kind]
	}
	origins := originCandidates(p.originView, p.prevPage)
	return ResolveView(kind, sc, nounShowView, origins, p.viewOverride, p.originOverrides, p.nounDefaultEnabled(s))
}

func (p *Page) bindWith(s page.Snapshot, schemas []domain.NounSchema, byKind map[string]domain.NounSchema) (page.Graph, view.Bound, string, string) {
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
		return g, view.Bound{}, crumb, ""
	}
	viewID, source := p.resolveShowView(s, g.Root.Kind, byKind)
	facts := domain.Facts{Page: "show", FocusedKind: g.Root.Kind, FocusedID: g.Root.ID, HasFocus: true}
	src := view.Known(wrapSchemas(s, schemas), g)
	return g, p.viewCache.For(page.Version(s, "view", "noun"), src, g.Root, "show", viewID, facts), crumb, source
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	g, b, _, viewSource := p.currentWithSource(s)
	at := p.cursor.At(b.Len())
	vt, vb := p.cursor.ViewRange(b.Len())
	f := page.Facts{
		Cursor: page.Cursor{
			At: at, Size: b.Len(), Chrome: 8, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true,
		},
		Insets:  true,
		View:    b.View(),
		Search:  p.search.Facts(),
		ModeFor: cmp.Or(p.ref.Kind, "*"),
		Extra: map[string]string{
			"refKind": p.ref.Kind,
			"refId":   p.ref.ID,
			"stack":   strconv.Itoa(len(p.stack)),
			"view":    b.View(),
		},
	}
	p.filterFacts(f.Extra, s)
	if viewSource != "" {
		f.Extra["viewSource"] = viewSource
	}
	if origins := originCandidates(p.originView, p.prevPage); len(origins) > 0 {
		f.Extra["originView"] = origins[0]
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
		spot := b.Spots()[at]
		f.Focused, f.HasFocused = spot.Record(), true
		f.Extra["property"] = spot.Property()
		if file, from, ok := spot.File(); ok {
			f.Extra["file"] = file.Path
			f.Places = []string{filelist.OnDisk(from, file)}
		}
	} else if g.Root.ID != "" {
		f.Focused, f.HasFocused = g.Root, true
	}
	p.containerFacts(&f, g.Root, b, s)
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.OpenRecord:
		return p.open(in, s)
	case page.Select:
		return p.selectRow(in.Index, s)
	case page.Column:
		return p.column(in.Step, s)
	case page.Click:
		switch in.Kind {
		case "nav":
			p.refresh(s)
			p.rail.Reset()
			p.toSection(in.Index)
			return p.head.Leave()
		case "row":
			p.rail.Enter()
			return p.selectRow(in.Index, s)
		case "action":
			return p.clickAction(in.Index, s)
		case "inherit_chip":
			p.refresh(s)
			p.rail.Enter()
			p.relGraph.Leave()
			return append(p.head.Leave(), p.inherit.Apply(in.Index, p.graph.Root.Ref())...)
		case "rel_node":
			p.refresh(s)
			p.rail.Enter()
			p.inherit.Leave()
			eff := p.head.Leave()
			if cur, ok := p.relGraph.FocusedNode(); ok && (in.Double || cur.Record().Ref().String() == in.ID) {
				if p.relGraph.SelectNode(in.Index) {
					if node, ok := p.relGraph.FocusedNode(); ok {
						return append(eff, p.open(page.OpenRecord{Ref: node.Record().Ref()}, s)...)
					}
				}
			}
			p.relGraph.SelectNode(in.Index)
			return eff
		case "rel_mode":
			p.refresh(s)
			mode := p.relGraph.ToggleMode()
			return []page.Effect{page.Status{Text: "Relationships view: " + mode}}
		case "rel_scope":
			p.refresh(s)
			p.relGraph.SetScope(in.ID)
			return nil
		case "rel_card":
			p.refresh(s)
			p.rail.Enter()
			p.inherit.Leave()
			p.relGraph.Enter()
			return p.head.Leave()
		case "crumb":
			if in.ID == "back" {
				return p.pop(s)
			}
		}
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
	case page.Search:
		p.find(in, s)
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
		p.head.Reset()
		p.inherit.Reset()
		p.relGraph.Reset()
		p.refresh(s)
		return nil
	}
	if in.Ref.Kind == "" || in.Ref.ID == "" {
		return nil
	}
	if in.From != "" {
		p.prevPage, p.stack, p.stackOverrides = in.From, nil, nil
		if !originMatchesFrom(p.originView, in.From) {
			p.originView, p.originOverrides, p.viewOverride = in.From, nil, ""
		}
	} else if p.ref.Kind != "" && p.ref != in.Ref {
		p.stack, p.stackOverrides, p.viewOverride = append(p.stack, p.ref), append(p.stackOverrides, p.viewOverride), ""
		if len(p.stack) > 32 {
			p.stack, p.stackOverrides = p.stack[len(p.stack)-32:], p.stackOverrides[len(p.stack)-32:]
		}
	}
	if p.ref != in.Ref {
		p.search.Do(page.Search{Op: "clear"})
	}
	p.ref, p.loaded = in.Ref, false
	p.head.Reset()
	p.inherit.Reset()
	p.relGraph.Reset()
	p.rail.Reset()
	p.cursor.Reset()
	p.refresh(s)
	lbl := cmp.Or(p.graph.Root.Title(), in.Ref.String())
	return []page.Effect{page.Status{Text: fmt.Sprintf("Show %s: %s (%d direct · %d 2-hop)", in.Ref.Kind, lbl, len(p.graph.Direct), len(p.graph.Indirect))}}
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	if effects, done := p.container(in, s); done {
		return effects
	}
	switch in.Name {
	case filelist.CopyPath, filelist.CopyPaths:
		p.refresh(s)
		return onFile(p.bound, p.cursor.At(p.bound.Len()), in.Name)
	case "back":
		return p.pop(s)
	case "activate":
		return p.activate(s)
	case "pick_view", "pick_origin_view":
		return p.pickView(s, in.Name == "pick_origin_view")
	case "use_view":
		p.viewOverride, p.loaded = "", false
		if p.nounShowViews != nil {
			p.nounShowViews[p.ref.Kind] = in.Arg
		}
		return []page.Effect{page.Run{Action: "view.use", Args: map[string]any{"kind": p.ref.Kind, "shape": "show", "view": in.Arg}}}
	case "use_origin_view":
		p.viewOverride, p.loaded = "", false
		shape := "show"
		if origins := originCandidates(p.originView, p.prevPage); len(origins) > 0 {
			shape = "show:" + origins[0]
		}
		return []page.Effect{page.Run{Action: "view.use", Args: map[string]any{"kind": p.ref.Kind, "shape": shape, "view": in.Arg}}}
	case "set_origin_view":
		p.originView, p.loaded = strings.TrimSpace(in.Arg), false
	case "set_view_override":
		p.viewOverride, p.loaded = strings.TrimSpace(in.Arg), false
	case "set_origin_overrides":
		p.originOverrides, p.loaded = parseOriginOverrides(in.Arg), false
	case "set_noun_show_view":
		if kind, vid, ok := strings.Cut(in.Arg, "="); ok {
			if kind = strings.TrimSpace(kind); kind != "" {
				if p.nounShowViews == nil {
					p.nounShowViews = map[string]string{}
				}
				p.nounShowViews[kind], p.loaded = strings.TrimSpace(vid), false
			}
		}
	}
	return nil
}

func (p *Page) pop(s page.Snapshot) []page.Effect {
	if len(p.stack) > 0 {
		n := len(p.stack) - 1
		p.ref, p.stack, p.viewOverride = p.stack[n], p.stack[:n], ""
		if len(p.stackOverrides) > 0 {
			m := len(p.stackOverrides) - 1
			p.viewOverride, p.stackOverrides = p.stackOverrides[m], p.stackOverrides[:m]
		}
		p.loaded = false
		p.head.Reset()
		p.inherit.Reset()
		p.relGraph.Reset()
		p.rail.Reset()
		p.search.Do(page.Search{Op: "clear"})
		p.cursor.Reset()
		p.refresh(s)
		return []page.Effect{page.Status{Text: "Back -> " + p.graph.Root.Title()}}
	}
	back := p.prevPage
	if back == "" || back == "show" {
		back = "focus"
	}
	p.viewOverride, p.originOverrides = "", nil
	return []page.Effect{page.Back{Page: back}, page.Status{Text: "Returned to " + back}}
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
	if to := sp.Home(); !to.IsZero() {
		return []page.Effect{page.Open{Ref: to}}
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
// there: choosing it is the way back to the plain record page. When forOrigin is true,
// the chosen view is written as a per-origin override (`views["show:<origin>"]`).
func (p *Page) pickView(s page.Snapshot, forOrigin bool) []page.Effect {
	if p.ref.Kind == "" {
		return nil
	}
	_, byKind := p.schemasFor(s, false)
	now, _ := p.resolveShowView(s, p.ref.Kind, byKind)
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
	title := "View for " + p.ref.Kind + " pages"
	arg := "use_view"
	if forOrigin {
		if origins := originCandidates(p.originView, p.prevPage); len(origins) > 0 {
			title = "View for " + p.ref.Kind + " from " + origins[0]
			arg = "use_origin_view"
		}
	}
	pick := page.Pick{Title: title, Hint: "Any view can draw any record · " + view.Generic + " is the plain page", Arg: arg}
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
	p.rail.Fit(in.W, p.bound.HasNav(), len(p.bound.Sections()))
	n := p.bound.Len()
	if n == 0 {
		return
	}
	_, stage := p.rail.Split(render.Rect{W: in.W, H: in.H})
	_, w := column(0, stage.W)
	headH := p.bound.HeadHeight(w, view.DotRows(s.Dots(p.graph.Root)))
	room := max(0, in.H-5-headH)
	panelH := 0
	if p.inherit.Has() || p.relGraph.Has() {
		availPanel := max(0, room-4)
		want := p.inherit.Height() + p.relGraph.Height(w)
		if availPanel >= 5 {
			panelH = min(availPanel, want)
		} else if p.inherit.Has() && availPanel >= 2 {
			panelH = min(availPanel, p.inherit.Height())
		}
	}
	avail := max(1, room-panelH)
	p.cursor.ScrollHeights(n, avail, func(row int, first bool) int {
		return p.bound.SpotHeight(row, first, w)
	})
}
