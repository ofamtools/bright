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
	"bright/internal/page/filelist"
	"bright/internal/page/list"
	"bright/internal/page/navstage"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/view"
)

// Page owns the shown record, breadcrumb stack and cursor, and what it last bound: the
// record's graph, its view filled in, and the breadcrumb line.
type Page struct {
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
	dotBar          bool          // the dots in the head have the focus
	rail            navstage.Rail // the list of sections, with a view of the template nav
	kept            []int         // where the spots that pass the filter are among all of them

	graph             page.Graph
	bound             view.Bound
	crumb             string
	resolvedSource    string
	viewCache         view.Cache
	schemas           []domain.NounSchema
	schemasByKind     map[string]domain.NounSchema
	schemasEpoch      int64
	schemasLoaded     bool
	loadedRef         domain.Ref
	loadedEpoch       int64
	loadedDepth       int
	loadedNounDefault bool
	loadedFilter      string
	loadedDirty       int64
	navView           bool
	loaded            bool
}

// Spec registers the Show page and its local keys.
func Spec() page.Spec {
	keys := []page.Key{
		{Name: "enter", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "activate"}},
	}
	for _, name := range []string{"k", "up"} {
		keys = append(keys,
			page.Key{Name: name, Mode: "normal", When: "atDotEdge && !counting", Intent: page.Command{Name: "reach_dots"}},
			page.Key{Name: name, Mode: "normal", When: "inDotBar", EndsCount: true, Intent: page.Command{Name: "stay_in_dots"}})
	}
	for _, name := range []string{"j", "down"} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: "inDotBar", EndsCount: true, Intent: page.Command{Name: "leave_dots"}})
	}
	for _, name := range []string{"backspace", "ctrl+o", "alt+o", "ctrl+shift+o"} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", EndsCount: true, Intent: page.Command{Name: "back"}})
	}
	return page.Spec{New: func() page.Page { return &Page{search: searchbox.New()} }, Keys: keys}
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

func (p *Page) syncSchemas(s page.Snapshot) {
	ep := s.Epoch()
	if p.schemasLoaded && p.schemasEpoch == ep {
		return
	}
	list := s.Schemas()
	byKind := make(map[string]domain.NounSchema, len(list))
	for _, sc := range list {
		byKind[sc.Kind] = sc
	}
	p.schemas = list
	p.schemasByKind = byKind
	p.schemasEpoch = ep
	p.schemasLoaded = true
}

func (p *Page) schemasSnapshot(s page.Snapshot) ([]domain.NounSchema, map[string]domain.NounSchema) {
	if p.schemasLoaded && p.schemasEpoch == s.Epoch() {
		return p.schemas, p.schemasByKind
	}
	list := s.Schemas()
	byKind := make(map[string]domain.NounSchema, len(list))
	for _, sc := range list {
		byKind[sc.Kind] = sc
	}
	return list, byKind
}

func (p *Page) fresh(s page.Snapshot) bool {
	return p.loaded &&
		p.loadedRef == p.ref &&
		p.loadedEpoch == s.Epoch() &&
		p.loadedDepth == p.depth(s) &&
		p.loadedNounDefault == p.nounDefaultEnabled(s) &&
		p.loadedFilter == p.filter(s) &&
		p.loadedDirty == dirtyIn(s, p.ref).Stamp
}

// refresh binds again when the record, the store, the depth, or the noun-default setting
// has changed. An edited view or a newly chosen one is a store change too.
func (p *Page) refresh(s page.Snapshot) {
	if p.ref.Kind == "" || p.ref.ID == "" || p.fresh(s) {
		return
	}
	ep, d, nd := s.Epoch(), p.depth(s), p.nounDefaultEnabled(s)
	p.syncSchemas(s)
	files, same := len(filesOf(p.bound)), p.loaded && p.loadedRef == p.ref
	p.graph, p.bound, p.crumb, p.resolvedSource = p.bindWith(s, p.schemas, p.schemasByKind)
	p.bound, p.crumb, p.kept = p.filtered(p.bound, p.crumb, s)
	p.navView = p.bound.Template() == domain.TemplateNav
	p.loadedFilter, p.loadedDirty = p.filter(s), dirtyIn(s, p.ref).Stamp
	if at := p.cursor.At(p.bound.Len()); same && at >= files && at > 0 {
		p.cursor.Select(at+len(filesOf(p.bound))-files, p.bound.Len()) // the files are above it
	}
	p.loadedRef, p.loadedEpoch, p.loadedDepth, p.loadedNounDefault, p.loaded = p.ref, ep, d, nd, true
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
	schemas, byKind := p.schemasSnapshot(s)
	g, b, crumb, source := p.bindWith(s, schemas, byKind)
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
	return g, p.viewCache.For(s.Epoch(), src, g.Root, "show", viewID, facts), crumb, source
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
			return p.leaveDots()
		case "row":
			p.rail.Enter()
			return p.selectRow(in.Index, s)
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
		p.dotBar = false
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
		p.stackOverrides = nil
		if !originMatchesFrom(p.originView, in.From) {
			p.originView = in.From
			p.originOverrides = nil
			p.viewOverride = ""
		}
	} else if p.ref.Kind != "" && p.ref != in.Ref {
		p.stack = append(p.stack, p.ref)
		p.stackOverrides = append(p.stackOverrides, p.viewOverride)
		if len(p.stack) > 32 {
			p.stack = p.stack[len(p.stack)-32:]
			p.stackOverrides = p.stackOverrides[len(p.stackOverrides)-32:]
		}
		p.viewOverride = ""
	}
	if p.ref != in.Ref {
		p.search.Do(page.Search{Op: "clear"})
	}
	p.ref = in.Ref
	p.dotBar = false
	p.rail.Reset()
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
	case "pick_view":
		return p.pickView(s, false)
	case "pick_origin_view":
		return p.pickView(s, true)
	case "use_view":
		p.viewOverride = ""
		if p.nounShowViews != nil {
			p.nounShowViews[p.ref.Kind] = in.Arg
		}
		p.loaded = false
		return []page.Effect{page.Run{Action: "view.use", Args: map[string]any{"kind": p.ref.Kind, "shape": "show", "view": in.Arg}}}
	case "use_origin_view":
		p.viewOverride = ""
		p.loaded = false
		shape := "show"
		if origins := originCandidates(p.originView, p.prevPage); len(origins) > 0 {
			shape = "show:" + origins[0]
		}
		return []page.Effect{page.Run{Action: "view.use", Args: map[string]any{"kind": p.ref.Kind, "shape": shape, "view": in.Arg}}}
	case "set_origin_view":
		p.originView = strings.TrimSpace(in.Arg)
		p.loaded = false
	case "set_view_override":
		p.viewOverride = strings.TrimSpace(in.Arg)
		p.loaded = false
	case "set_origin_overrides":
		p.originOverrides = parseOriginOverrides(in.Arg)
		p.loaded = false
	case "set_noun_show_view":
		if kind, vid, ok := strings.Cut(in.Arg, "="); ok {
			kind = strings.TrimSpace(kind)
			if kind != "" {
				if p.nounShowViews == nil {
					p.nounShowViews = map[string]string{}
				}
				p.nounShowViews[kind] = strings.TrimSpace(vid)
				p.loaded = false
			}
		}
	}
	return nil
}

func (p *Page) pop(s page.Snapshot) []page.Effect {
	if len(p.stack) > 0 {
		prev := p.stack[len(p.stack)-1]
		p.stack = p.stack[:len(p.stack)-1]
		if len(p.stackOverrides) > 0 {
			p.viewOverride = p.stackOverrides[len(p.stackOverrides)-1]
			p.stackOverrides = p.stackOverrides[:len(p.stackOverrides)-1]
		} else {
			p.viewOverride = ""
		}
		p.ref = prev
		p.dotBar = false
		p.rail.Reset()
		p.search.Do(page.Search{Op: "clear"})
		p.cursor.Reset()
		p.loaded = false
		p.refresh(s)
		return []page.Effect{page.Status{Text: "Back -> " + p.graph.Root.Title()}}
	}
	back := p.prevPage
	if back == "" || back == "show" {
		back = "focus"
	}
	p.viewOverride = ""
	p.originOverrides = nil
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
	_, byKind := p.schemasSnapshot(s)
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
	p.rail.Fit(in.W, p.navView, len(p.bound.Sections()))
	n := p.bound.Len()
	if n == 0 {
		return
	}
	_, stage := p.rail.Split(render.Rect{W: in.W, H: in.H})
	_, w := column(0, stage.W)
	avail := max(1, in.H-5-p.bound.HeadHeight(w, view.DotRows(s.Dots(p.graph.Root))))
	p.cursor.ScrollHeights(n, avail, func(row int, first bool) int {
		return p.bound.SpotHeight(row, first, w)
	})
}
