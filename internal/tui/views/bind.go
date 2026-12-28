package views

import (
	"cmp"
	"slices"
	"strings"

	"bright/internal/tui/presenter"
	"bright/internal/tui/value"
)

// binder makes one tree.
type binder struct {
	reg     *registry
	memory  *memory
	in      BindInput
	windows map[string]window
	names   int
}

type window struct {
	at    value.ScrollWindow
	items []presenter.ItemPresenter
}

// scope is what a part sees: the row that it is repeated for, or else the record of the page.
type scope struct {
	item  presenter.ItemPresenter
	facts value.Facts
	key   string
	known []answer // to what guards asked, by the number of the name
}

type answer struct {
	known bool
	is    value.FieldValue
}

func (r *registry) Bind(t Template, in BindInput) ViewNode {
	b := binder{reg: r, memory: &r.memory, in: in, windows: map[string]window{}, names: t.names}
	b.bind(&t.root, &scope{item: in.Item, known: r.memory.blank(t.names)})
	if nodes := r.memory.children(0); len(nodes) != 1 {
		return ViewNode{ID: value.NodeID(t.root.id), Kind: Box, Children: nodes}
	} else {
		return nodes[0]
	}
}

// splitID takes the place in the view and the key of the row apart.
func splitID(id value.NodeID) (path, key string) {
	path, key, _ = strings.Cut(string(id), "#")
	return path, key
}

func (b *binder) row(s *scope, item presenter.ItemPresenter) scope {
	ref := item.Ref()
	key := ref.ID
	if ref.Kind != "" {
		key = ref.Kind + ":" + key
	}
	if s.key != "" {
		key = s.key + "#" + key
	}
	return scope{item: item, facts: item.Facts(), key: key, known: b.memory.blank(b.names)}
}

func (b *binder) window(name string) window {
	if w, ok := b.windows[name]; ok {
		return w
	}
	var w window
	if c, ok := b.in.Collections[name]; ok {
		w.at, w.items = c.Window(b.in.Heights[name])
	}
	b.windows[name] = w
	return w
}

// each is what a part is repeated for: "rows" the rows in view, "focused:rows" the one with the cursor,
// "rows.pins" those that are pinned above them, "rows.parts" the sides or tabs, and "edit.fields" the fields
// of a form.
func (b *binder) each(from string) []presenter.ItemPresenter {
	if name, ok := strings.CutPrefix(from, "focused:"); ok {
		if c, ok := b.in.Collections[name]; ok {
			if item, ok := c.Focused(); ok {
				return []presenter.ItemPresenter{item}
			}
		}
		return nil
	}
	if name, ok := strings.CutSuffix(from, ".pins"); ok {
		if c, ok := b.in.Collections[name].(presenter.PinnedPresenter); ok {
			_, items := c.Pinned(b.in.Heights[name])
			return items
		}
		return nil
	}
	if name, ok := strings.CutSuffix(from, ".parts"); ok {
		return partItems(b.in.Collections[name])
	}
	if name, ok := strings.CutSuffix(from, ".fields"); ok {
		return fieldItems(b.in.Forms[name])
	}
	return b.window(from).items
}

func plain(id string, fields ...value.Field) presenter.ItemPresenter {
	return presenter.NewItem(value.Record{Ref: value.Ref{ID: id}, Fields: fields}, value.NounDef{}, nil, nil)
}

func partItems(c presenter.CollectionPresenter) []presenter.ItemPresenter {
	group, ok := c.(presenter.CompositePresenter)
	if !ok {
		return nil
	}
	var out []presenter.ItemPresenter
	for _, p := range group.Parts() {
		out = append(out, plain(p.Name, value.Field{Name: "title", Value: value.Toned(p.Title, cmp.Or(p.Tone, "text"))},
			value.Field{Name: "count", Value: value.IntOf(p.Count)}, value.Field{Name: "active", Value: value.BoolOf(p.Active)}))
	}
	return out
}

func fieldItems(f presenter.FormPresenter) []presenter.ItemPresenter {
	if f == nil {
		return nil
	}
	var out []presenter.ItemPresenter
	for _, x := range f.Fields() {
		out = append(out, plain(x.View.Spec.Name, value.Field{Name: "label", Value: value.TextOf(cmp.Or(x.View.Spec.Title, x.View.Spec.Name))},
			value.Field{Name: "value", Value: value.Toned(x.View.Display, cmp.Or(x.View.Tone, "text"))},
			value.Field{Name: "control", Value: value.TextOf(x.View.Control)}, value.Field{Name: "problem", Value: value.TextOf(x.Problem)},
			value.Field{Name: "focused", Value: value.BoolOf(x.Focused)}, value.Field{Name: "touched", Value: value.BoolOf(x.Touched)}))
	}
	return out
}

// bind adds the nodes of a part to those before it: none, one, or one for each row.
func (b *binder) bind(p *part, s *scope) {
	if p.each == "" {
		if p.when.holds(b, s) {
			b.node(p, s)
		}
		return
	}
	for _, item := range b.each(p.each) {
		if row := b.row(s, item); p.when.holds(b, &row) {
			b.node(p, &row)
		}
	}
}

func (b *binder) known(s *scope, t *term) *value.FieldValue {
	a := &s.known[t.at]
	if !a.known {
		a.known, a.is = true, b.look(s, t.name)
	}
	return &a.is
}

func (b *binder) look(s *scope, name string) value.FieldValue {
	v, _ := b.find(s, name)
	return v
}

// find looks a name up: in the row, then in the page, then "rows.empty" in a collection. "width" and
// "height" are those of the page. The other answer is there when a presenter has one.
func (b *binder) find(s *scope, name string) (value.FieldValue, presenter.PropertyView) {
	if v := value.Find(s.facts, name); v.Kind() != value.Absent {
		return v, presenter.PropertyView{}
	}
	if s.item != nil {
		if v, ok := s.item.Prop(name); ok {
			return v.Value, v
		}
	}
	if b.in.Item != nil {
		if v, ok := b.in.Item.Prop(name); ok {
			return v.Value, v
		}
	}
	var v value.FieldValue
	switch from, fact, dotted := strings.Cut(name, "."); {
	case name == "width":
		v = value.IntOf(b.in.State.Viewport.W)
	case name == "height":
		v = value.IntOf(b.in.State.Viewport.H)
	case dotted && b.in.Collections[from] != nil:
		if fact == "end" { // the last row is in sight
			v = value.BoolOf(b.window(from).at.After == 0)
		} else {
			v = value.Find(b.in.Collections[from].Facts(), fact)
		}
	case dotted && b.in.Forms[from] != nil:
		v = value.Find(b.in.Forms[from].Facts(), fact)
	}
	return v, presenter.PropertyView{}
}

// shown is a value as people read it, with its tone.
func (b *binder) shown(s *scope, name string) (v value.FieldValue, text, tone string) {
	v, view := b.find(s, name)
	if view.Value.Kind() == value.Absent {
		return v, v.String(), ""
	}
	return v, view.Display, view.Tone
}

func (b *binder) arg(p *part, s *scope, name arg) value.FieldValue {
	if p.args[name] == nil {
		return value.FieldValue{}
	}
	return p.args[name].pick(b, s).v
}

func (b *binder) word(p *part, s *scope, name arg) string { return b.arg(p, s, name).String() }

// size is a length that a property gives, or else the one that the view has.
func (b *binder) size(p *part, s *scope, name arg, fixed int) int {
	prop, ok := b.arg(p, s, name).Text()
	if !ok {
		return fixed
	}
	n, _ := b.look(s, prop).Int()
	return int(n)
}

func (b *binder) node(p *part, s *scope) {
	n := ViewNode{ID: value.NodeID(p.id), Key: s.key, Kind: p.kind, Layout: p.layout}
	n.Style = value.Style{Tone: b.word(p, s, argTone), Border: b.word(p, s, argBorder), Weight: b.word(p, s, argWeight), Fill: b.word(p, s, argFill)}
	n.Layout.MinW, n.Layout.MinH = b.size(p, s, argMinW, n.Layout.MinW), b.size(p, s, argMinH, n.Layout.MinH)
	if s.item != nil {
		n.Scope.Ref = s.item.Ref()
	}
	if hit := b.word(p, s, argHit); hit != "" {
		n.Scope.Trait = value.TraitID(hit)
		if id := b.word(p, s, argHitID); id != "" {
			n.Scope.Ref = value.Ref{Kind: hit, ID: cmp.Or(b.look(s, id).String(), id)}
		}
	}
	n.Traits = p.args[argTraits].pick(b, s).traits
	switch p.kind {
	case Runs:
		n.Content = b.runs(p, s, n.Style)
	case Scroll:
		n.Content = Window{b.window(b.word(p, s, argOf)).at}
	case Input:
		_, text, _ := b.shown(s, b.word(p, s, argProp))
		at, _ := b.look(s, cmp.Or(b.word(p, s, argCursor), "cursor")).Int()
		n.Content = InputModel{Text: text, Cursor: int(at), Placeholder: b.word(p, s, argPlaceholder), Secret: b.arg(p, s, argSecret).Holds()}
	case Canvas:
		n.Content = b.canvas(b.word(p, s, argName), b.word(p, s, argOf))
	case Terminal:
		n.Content = TerminalCells{}
	}
	first := b.memory.waiting()
	for i := range p.children {
		b.bind(&p.children[i], s)
	}
	n.Children = b.memory.children(first)
	b.memory.push(n)
}

func (b *binder) canvas(name, of string) CanvasOps {
	draw, ok := b.reg.canvas(name)
	if !ok {
		return CanvasOps{Name: name}
	}
	out := draw(b.in.Collections[of], value.Size{W: b.in.State.Viewport.W, H: b.in.Heights[of]})
	out.Name = name
	return out
}

// runs is the text of a leaf: words of the view, or a property. A list of toned texts is a run for
// each, which may be bold or cut on its own.
func (b *binder) runs(p *part, s *scope, style value.Style) *TextRuns {
	run := TextRun{
		Style: value.Style{Tone: cmp.Or(style.Tone, "text"), Weight: style.Weight},
		Cut:   b.arg(p, s, argCut).Holds(), Wrap: b.arg(p, s, argWrap).Holds(), Repeat: b.arg(p, s, argRepeat).Holds(),
	}
	prop, ok := b.arg(p, s, argProp).Text()
	if !ok {
		run.Text = b.word(p, s, argText)
		return b.memory.text(run)
	}
	v, text, tone := b.shown(s, prop)
	list, ok := v.List()
	if !ok || !slices.ContainsFunc(list, func(x value.FieldValue) bool { return x.Kind() == value.Object }) {
		run.Text, run.Style.Tone = text, cmp.Or(style.Tone, tone, "text")
		return b.memory.text(run)
	}
	out := make([]TextRun, len(list))
	for i, x := range list {
		out[i] = run
		out[i].Text, tone = x.AsToned()
		out[i].Style.Tone = cmp.Or(style.Tone, tone, "text")
		fields, _ := x.Fields()
		out[i].Style.Weight = cmp.Or(value.Find(fields, "weight").String(), style.Weight)
		out[i].Cut = run.Cut || value.Find(fields, "cut").Holds()
	}
	return b.memory.text(out...)
}
