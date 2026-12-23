// Package show is the Show page: one record's properties, relations graph (1-hop and
// 2-hop) and change history, with breadcrumb drill-down.
package show

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

type itemKind int

const (
	itemProp itemKind = iota
	itemDirect
	itemIndirect
	itemChangeSet
)

type rowItem struct {
	section     string
	sectionKind string // noun kind for icon/color, or "" for meta sections
	kind        itemKind
	propName    string
	propValue   string
	jumpTarget  domain.Ref
	node        page.Neighbor
	changeSet   *domain.ChangeSet
}

// Page owns the shown record, breadcrumb stack, cursor, and cached relations graph.
type Page struct {
	ref      domain.Ref
	stack    []domain.Ref
	prevPage string
	cursor   list.List

	graph       page.Graph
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

func (p *Page) depth(s page.Snapshot) int {
	if s.Flag("ui.show_2hop", true) {
		return 2
	}
	return 1
}

func (p *Page) fresh(s page.Snapshot) bool {
	return p.loaded && p.loadedRef == p.ref && p.loadedEpoch == s.Epoch() && p.loadedDepth == p.depth(s)
}

func (p *Page) refresh(s page.Snapshot) {
	if p.ref.Kind == "" || p.ref.ID == "" {
		return
	}
	if p.fresh(s) {
		return
	}
	ep := s.Epoch()
	d := p.depth(s)
	p.graph = s.Graph(p.ref, d)
	p.loadedRef = p.ref
	p.loadedEpoch = ep
	p.loadedDepth = d
	p.loaded = true
}

func (p *Page) currentGraph(s page.Snapshot) page.Graph {
	if p.ref.Kind == "" || p.ref.ID == "" {
		return page.Graph{}
	}
	if p.fresh(s) {
		return p.graph
	}
	return s.Graph(p.ref, p.depth(s))
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	g := p.currentGraph(s)
	items := buildItems(g, s)
	at := p.cursor.At(len(items))
	f := page.Facts{
		Cursor: page.Cursor{At: at, Size: len(items), Chrome: 8, RowHeight: 1},
		Insets: true,
		Extra: map[string]string{
			"refKind": p.ref.Kind,
			"refId":   p.ref.ID,
			"stack":   strconv.Itoa(len(p.stack)),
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
	if rec, ok := focused(g, items, at); ok {
		f.Focused, f.HasFocused = rec, true
	}
	return f
}

func focused(g page.Graph, items []rowItem, at int) (domain.Record, bool) {
	if len(items) == 0 {
		if g.Root.ID != "" {
			return g.Root, true
		}
		return domain.Record{}, false
	}
	it := items[at]
	if it.kind == itemDirect || it.kind == itemIndirect {
		return it.node.Record, true
	}
	return g.Root, true
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.OpenRecord:
		return p.open(in, s)
	case page.Select:
		p.refresh(s)
		p.cursor.Select(in.Index, len(buildItems(p.graph, s)))
	case page.Show:
		p.refresh(s)
		items := buildItems(p.graph, s)
		for i, it := range items {
			if (it.kind == itemDirect || it.kind == itemIndirect) && it.node.Record.Ref() == in.Record.Ref() {
				p.cursor.Select(i, len(items))
				return nil
			}
		}
		if in.Record.Ref() == p.ref && len(items) > 0 {
			if rec, _ := focused(p.graph, items, p.cursor.At(len(items))); rec.Ref() != p.ref {
				p.cursor.Select(0, len(items))
			}
		}
	case page.Settle:
		p.settle(in, s)
	case page.Command:
		return p.command(in.Name, s)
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

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	switch name {
	case "back":
		return p.pop(s)
	case "activate":
		return p.activate(s)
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

func (p *Page) activate(s page.Snapshot) []page.Effect {
	p.refresh(s)
	items := buildItems(p.graph, s)
	if len(items) == 0 {
		return nil
	}
	it := items[p.cursor.At(len(items))]
	if it.kind == itemChangeSet && it.changeSet != nil {
		return []page.Effect{page.ShowChange{Change: *it.changeSet}}
	}
	if it.jumpTarget.Kind != "" && it.jumpTarget.ID != "" {
		return p.open(page.OpenRecord{Ref: it.jumpTarget}, s)
	}
	if p.graph.Root.ID != "" {
		return []page.Effect{page.Form{Record: p.graph.Root}}
	}
	return nil
}

func (p *Page) settle(in page.Settle, s page.Snapshot) {
	if in.W < minW || in.H < minH {
		return
	}
	p.refresh(s)
	items := buildItems(p.graph, s)
	if len(items) == 0 {
		return
	}
	avail := max(1, in.H-7-inlineDotRows(p.graph.Root, s))
	p.cursor.ScrollHeights(len(items), avail, func(row int, first bool) int {
		return rowHeight(items, row, first)
	})
}

func rowHeight(items []rowItem, row int, first bool) int {
	if first {
		return 3
	}
	if items[row].section != items[row-1].section {
		return 4
	}
	return 1
}

func buildItems(g page.Graph, s page.Snapshot) []rowItem {
	root := g.Root
	if root.Kind == "" || root.ID == "" {
		return nil
	}

	var items []rowItem

	// 1. PROPERTIES section (all properties visible — zero hidden fields)
	schemaByKind := map[string]domain.NounSchema{}
	for _, sc := range s.Schemas() {
		schemaByKind[sc.Kind] = sc
	}
	sc := schemaByKind[root.Kind]
	refTargets := map[string]string{
		"parentId":          root.Kind,
		"taskId":            "task",
		"paneId":            "pane",
		"activePaneId":      "pane",
		"pipelineId":        "pipeline",
		"defaultPipelineId": "pipeline",
		"runId":             "run",
		"turnId":            "turn",
		"harness":           "harness",
		"profileId":         "profile",
	}
	for _, ps := range sc.Properties {
		if ps.Type == domain.PropRef && ps.TargetKind != "" {
			refTargets[ps.Name] = ps.TargetKind
		}
	}

	seenProp := map[string]bool{}
	addProp := func(name string, raw any) {
		if seenProp[name] {
			return
		}
		seenProp[name] = true
		val := domain.FormatValue(raw)
		if val == "" {
			val = "—"
		}
		var jump domain.Ref
		if tk := refTargets[name]; tk != "" {
			if idStr, ok := raw.(string); ok && strings.TrimSpace(idStr) != "" {
				cand := domain.Ref{Kind: tk, ID: strings.TrimSpace(idStr)}
				if cand != root.Ref() {
					jump = cand
					val = "↗ " + s.Label(cand)
				}
			}
		}
		items = append(items, rowItem{
			section:    "PROPERTIES",
			kind:       itemProp,
			propName:   name,
			propValue:  val,
			jumpTarget: jump,
		})
	}

	for _, ps := range sc.Properties {
		if raw, ok := root.Props[ps.Name]; ok {
			addProp(ps.Name, raw)
		}
	}
	extraKeys := make([]string, 0, len(root.Props))
	for k := range root.Props {
		if !seenProp[k] {
			extraKeys = append(extraKeys, k)
		}
	}
	sort.Strings(extraKeys)
	for _, k := range extraKeys {
		addProp(k, root.Props[k])
	}
	addProp("id", root.ID)
	addProp("kind", root.Kind)

	// 2. Dynamic 1-Hop Relation Sections grouped by connected noun kind
	if len(g.Direct) > 0 {
		byKind := map[string][]page.Neighbor{}
		var kindOrder []string
		for _, node := range g.Direct {
			k := node.Record.Kind
			if _, ok := byKind[k]; !ok {
				kindOrder = append(kindOrder, k)
			}
			byKind[k] = append(byKind[k], node)
		}
		sort.Strings(kindOrder)
		for _, k := range kindOrder {
			nodes := byKind[k]
			secTitle := strings.ToUpper(k) + "S"
			if nsc, ok := schemaByKind[k]; ok && nsc.Plural != "" {
				secTitle = strings.ToUpper(nsc.Plural)
			}
			secHeader := fmt.Sprintf("%s (%d)", secTitle, len(nodes))
			for _, node := range nodes {
				items = append(items, rowItem{
					section:     secHeader,
					sectionKind: k,
					kind:        itemDirect,
					jumpTarget:  node.Record.Ref(),
					node:        node,
				})
			}
		}
	}

	// 3. Dynamic 2-Hop Deep Graph Section (opt-out via setting `ui.show_2hop`)
	if len(g.Indirect) > 0 {
		secHeader := fmt.Sprintf("CONNECTED VIA NEIGHBORS (%d)", len(g.Indirect))
		for _, node := range g.Indirect {
			items = append(items, rowItem{
				section:    secHeader,
				kind:       itemIndirect,
				jumpTarget: node.Record.Ref(),
				node:       node,
			})
		}
	}

	// 4. Per-Record Change History / Undo Sets Section
	if len(g.History) > 0 {
		secHeader := fmt.Sprintf("CHANGE HISTORY / UNDO SETS (%d)", len(g.History))
		for i := range g.History {
			cs := g.History[i]
			items = append(items, rowItem{
				section:   secHeader,
				kind:      itemChangeSet,
				changeSet: &cs,
			})
		}
	}

	return items
}
