// Package view draws records from layouts that are data. A view record says which value
// goes in which spot; Bind fills the spots in from a Source, and the Bound it returns draws
// them without reading anything again. See docs/spec-view-record.md.
package view

import (
	"fmt"
	"iter"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Generic is the built-in view that draws a record of any noun.
const Generic = "record.show"

// Source is what Bind reads. A page.Snapshot is one.
type Source interface {
	Records(kind string) iter.Seq[domain.Record]
	Record(ref domain.Ref) (domain.Record, bool)
	Find(kind, search string) []domain.Record
	Schemas() []domain.NounSchema
	Style(kind string) (icon, color string)
	Label(ref domain.Ref) string
	Projects(ref domain.Ref) []domain.Record
	Graph(ref domain.Ref, depth int) page.Graph
	Flag(setting string, fallback bool) bool
}

// Link is one record linked to the owner in dot order, with its pre-built DotSpec and
// whether it is a pane currently alive in the multiplexer.
type Link struct {
	Spec   domain.DotSpec
	Record domain.Record
	Live   bool
}

// LinkSource is an optional Source capability that supplies a record's links in dot order.
type LinkSource interface {
	Links(rec domain.Record) []Link
}

// LaneSource is an optional Source capability that supplies pre-indexed lane groups in
// fixed LaneForest order so binding many records never rescans every lane.
type LaneSource interface {
	LaneGroups(rec domain.Record) []domain.LaneGroup
}

// View is a parsed view record.
type View struct {
	id       string
	template string
	root     node
}

// Parse reads a view record. An error names the node that is wrong.
func Parse(rec domain.Record) (View, error) {
	root, err := parseLayout(rec.Props["layout"])
	if err != nil {
		return View{}, fmt.Errorf("view %s: %w", rec.ID, err)
	}
	return View{id: rec.ID, template: rec.Template(), root: root}, nil
}

// ID is the ID of the view's record.
func (v View) ID() string { return v.id }

func (v View) rootNode() node           { return v.root }
func (v View) listsDots(b *binder) bool { return v.root.listsDots(b) }

// Bind fills the view in for one record. It fails when a view it uses is missing or broken.
func (v View) Bind(rec domain.Record, src Source, facts domain.Facts) (Bound, error) {
	return v.bind(newBinder(src, facts, rec, false))
}

func (v View) bind(b *binder) (Bound, error) {
	b.enter(v.id, "")
	out := build{cur: -1, loose: -1}
	v.root.emit(b, b.whole(), &out)
	if err := b.failure(); err != nil {
		return Bound{}, err
	}
	return Bound{view: v.id, template: v.template, root: b.whole().rec, head: out.head, rows: out.rows, sections: out.sections, dots: out.dots, hasDots: out.hasDots, actions: b.boundActions()}, nil
}

// Fallback is the generic view for one shape: `record.<shape>` when that view exists, or
// Generic (`record.show`) otherwise.
func Fallback(src Source, shape string) string {
	if shape != "" && shape != "show" {
		candidate := "record." + shape
		if _, ok := lookup(src, candidate, false); ok {
			return candidate
		}
	}
	return Generic
}

// Choose names the view for a record of one noun in one shape: the place's own choice, then
// the noun's, then the fallback for that shape.
func Choose(src Source, kind, shape, use string) string {
	if use != "" {
		return use
	}
	for _, sc := range src.Schemas() {
		if sc.Kind == kind && sc.Views[shape] != "" {
			return sc.Views[shape]
		}
	}
	return Fallback(src, shape)
}

// For chooses the view of a record and binds it. A view that is missing or broken never
// leaves the place blank: the shape's fallback view is drawn instead, under a line that
// says what is wrong.
func For(src Source, rec domain.Record, shape, use string, facts domain.Facts) Bound {
	id := Choose(src, rec.Kind, shape, use)
	bound, err := bindStored(src, id, rec, shape, facts)
	if err == nil {
		return bound
	}
	fb := Fallback(src, shape)
	if bound, again := bindStored(src, fb, rec, shape, facts); again == nil && id != fb {
		return bound.explain(err.Error())
	}
	fallbackRec := builtin(fb)
	if fallbackRec.ID == "" {
		fallbackRec = builtin(Generic)
	}
	v, _ := Parse(fallbackRec)
	bound, _ = v.bind(newBinder(src, facts, rec, true))
	return bound.explain(err.Error())
}

func bindStored(src Source, id string, rec domain.Record, shape string, facts domain.Facts) (Bound, error) {
	stored, ok := lookup(src, id, false)
	if !ok {
		return Bound{}, fmt.Errorf("there is no view %q", id)
	}
	v, err := Parse(stored)
	if err != nil {
		return Bound{}, err
	}
	b := newBinder(src, facts, rec, false)
	bound, err := v.bind(b)
	if err != nil {
		return Bound{}, err
	}
	if shape == "dots" && !bound.listsDots() && !v.listsDots(b) {
		return Bound{}, fmt.Errorf("view %s: a dots view must list links with each", id)
	}
	return bound, nil
}

// lookup finds a view record: the stored one, which its owner may have edited, or the
// built-in when the store has none.
func lookup(src Source, id string, builtinOnly bool) (domain.Record, bool) {
	if !builtinOnly {
		for rec := range src.Records("view") {
			if rec.ID == id {
				return rec, true
			}
		}
	}
	rec := builtin(id)
	return rec, rec.ID != ""
}

func builtin(id string) domain.Record {
	for _, v := range catalog.BuiltinViews() {
		if v.ID == id {
			return domain.Record{Kind: "view", ID: id, Props: v.Props()}
		}
	}
	return domain.Record{}
}

// Known is src for a caller that already has one record's graph, so Bind does not ask for
// it again.
func Known(src Source, g page.Graph) Source { return withGraph{src: src, graph: g} }

type withGraph struct {
	src   Source
	graph page.Graph
}

func (k withGraph) Graph(ref domain.Ref, depth int) page.Graph {
	if ref == k.graph.Root.Ref() {
		return k.graph
	}
	return k.src.Graph(ref, depth)
}
func (k withGraph) Records(kind string) iter.Seq[domain.Record] { return k.src.Records(kind) }
func (k withGraph) Record(ref domain.Ref) (domain.Record, bool) { return k.src.Record(ref) }
func (k withGraph) Find(kind, search string) []domain.Record    { return k.src.Find(kind, search) }
func (k withGraph) Schemas() []domain.NounSchema                { return k.src.Schemas() }
func (k withGraph) Style(kind string) (string, string)          { return k.src.Style(kind) }
func (k withGraph) Label(ref domain.Ref) string                 { return k.src.Label(ref) }
func (k withGraph) Projects(ref domain.Ref) []domain.Record     { return k.src.Projects(ref) }
func (k withGraph) Flag(setting string, fallback bool) bool     { return k.src.Flag(setting, fallback) }
func (k withGraph) unwrap() Source                              { return k.src }

func underlying(src Source) Source {
	for {
		wg, ok := src.(withGraph)
		if !ok {
			return src
		}
		src = wg.unwrap()
	}
}
