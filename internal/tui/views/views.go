// Package views turns view records and presenters into trees of nodes. A view chooses, places and styles; it
// has no loops, variables or arithmetic, and no record can be reached from it.
package views

import (
	"fmt"
	"maps"
	"slices"

	"bright/internal/tui/presenter"
	"bright/internal/tui/value"
)

type Views interface {
	Compile(rec ViewRecord) (Template, []Problem)
	Bind(t Template, in BindInput) ViewNode // no I/O; same input, same tree
	RegisterSource(spec SourceSpec, fn SourceFunc) error
	RegisterCanvas(name string, fn CanvasFunc) error
	Sources() []SourceSpec
	Templates() []TemplateInfo
	Explain(t Template, node value.NodeID) Explanation // where a node comes from
}

// ViewRecord is a view as data.
type ViewRecord struct {
	ID      string
	Shape   string // page, card, form, overlay or line
	Sources []SourceUse
	Root    ViewPart
}

// ViewPart is one part of a view. Use is a primitive or a template, Each repeats the part for the rows of a
// collection, and When leaves it out unless a guard holds.
type ViewPart struct {
	Use, ID, Each, When string
	Args                value.Fields
	Children            []ViewPart
}

type SourceUse struct {
	Name, From string
	Args       value.Fields
}

// SourceSpec describes one computed answer. Reads are the kinds of records that make it old.
type SourceSpec struct {
	Name           string
	Params, Fields []value.Property
	Reads          []string
}

type SourceInput struct {
	Args  []value.Field
	State value.StateSnapshot
}

// SourceFunc runs in the host, before Bind. Records stop there.
type SourceFunc func(SourceInput) value.Loaded[presenter.Dataset]

// BindInput holds presenters only.
type BindInput struct {
	Scope       value.ScopeRef
	State       value.StateSnapshot
	Item        presenter.ItemPresenter // the record of the page or card; nil when there is none
	Collections map[string]presenter.CollectionPresenter
	Forms       map[string]presenter.FormPresenter
	Heights     map[string]int // lines of each region in the last frame
}

// TemplateInfo describes a template that a part may Use.
type TemplateInfo struct {
	ID     string
	Origin value.Origin
	Params []value.Property
	Uses   []string
}

// Explanation says which part of which view made a node, and from which collection.
type Explanation struct {
	View, Part, Source string
	Bindings           []value.Binding
}

// Problem is a mistake in a view record. The view works without the part that has it.
type Problem struct{ View, Path, Message string }

func (p Problem) String() string { return p.View + " " + p.Path + ": " + p.Message }

// Template is a view that is ready to be bound.
type Template struct {
	id    string
	root  part
	names int // that its guards ask for
}

type registry struct {
	templates map[string]templateRecord
	sources   map[string]SourceSpec
	reader    map[string]SourceFunc
	canvases  map[string]CanvasFunc
	memory    memory
}

// Reuse says that nobody looks at the trees of v any more, so that the next one is made in their memory.
func Reuse(v Views) {
	if r, ok := v.(*registry); ok {
		r.free()
	}
}

func (r *registry) free() { r.memory.free() }

// New knows the built-in templates, and no source or canvas.
func New() Views {
	return &registry{templates: builtin(), sources: map[string]SourceSpec{}, reader: map[string]SourceFunc{}, canvases: map[string]CanvasFunc{}}
}

func (r *registry) RegisterSource(spec SourceSpec, fn SourceFunc) error {
	if _, taken := r.sources[spec.Name]; taken || spec.Name == "" || fn == nil {
		return fmt.Errorf("the source %q has no name, has no function, or is there already", spec.Name)
	}
	r.sources[spec.Name], r.reader[spec.Name] = spec, fn
	return nil
}

func (r *registry) RegisterCanvas(name string, fn CanvasFunc) error {
	if _, taken := r.canvases[name]; taken || name == "" || fn == nil {
		return fmt.Errorf("the canvas %q has no name, has no function, or is there already", name)
	}
	r.canvases[name] = fn
	return nil
}

func (r *registry) reads(source string) bool { _, ok := r.sources[source]; return ok }

func (r *registry) template(name string) (templateRecord, bool) {
	t, ok := r.templates[name]
	return t, ok
}

func (r *registry) canvas(name string) (CanvasFunc, bool) {
	fn, ok := r.canvases[name]
	return fn, ok
}

func (r *registry) Sources() []SourceSpec {
	out := make([]SourceSpec, 0, len(r.sources))
	for _, name := range slices.Sorted(maps.Keys(r.sources)) {
		out = append(out, r.sources[name])
	}
	return out
}

func (r *registry) Templates() []TemplateInfo {
	out := make([]TemplateInfo, 0, len(r.templates))
	for _, name := range slices.Sorted(maps.Keys(r.templates)) {
		t := r.templates[name]
		out = append(out, TemplateInfo{ID: t.ID, Origin: "builtin", Params: slices.Clone(t.Params), Uses: t.Root.uses(nil)})
	}
	return out
}

// uses lists what a part and its children are made of, each once.
func (p ViewPart) uses(in []string) []string {
	if p.Use != "slot" && !slices.Contains(in, p.Use) {
		in = append(in, p.Use)
	}
	for _, c := range p.Children {
		in = c.uses(in)
	}
	return in
}

// Explain finds the part of a node by its ID.
func (r *registry) Explain(t Template, node value.NodeID) Explanation {
	path, _ := splitID(node)
	out := Explanation{View: t.id}
	walk(t.root, func(p part) bool {
		if p.id != path {
			return true
		}
		out.Part, out.Source = p.use+" "+p.id, p.each
		if out.Source == "" {
			out.Source = fixed(p, argOf)
		}
		return false
	})
	return out
}
