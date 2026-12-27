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
	in      BindInput
	windows map[string]window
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
}

func (r *registry) Bind(t Template, in BindInput) ViewNode {
	b := binder{reg: r, in: in, windows: map[string]window{}}
	nodes := b.bind(nil, &t.root, scope{item: in.Item})
	if len(nodes) == 1 {
		return nodes[0]
	}
	return ViewNode{ID: value.NodeID(t.root.id), Kind: Box, Children: nodes}
}

// splitID takes the place in the view and the key of the row apart.
func splitID(id value.NodeID) (path, key string) {
	path, key, _ = strings.Cut(string(id), "#")
	return path, key
}

func rowScope(s scope, item presenter.ItemPresenter) scope {
	ref := item.Ref()
	return scope{item: item, facts: item.Facts(), key: strings.Trim(s.key+"#"+strings.Trim(ref.Kind+":"+ref.ID, ":"), "#")}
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
// "rows.parts" the sides or tabs, and "edit.fields" the fields of a form.
func (b *binder) each(from string) []presenter.ItemPresenter {
	if name, ok := strings.CutPrefix(from, "focused:"); ok {
		if c, ok := b.in.Collections[name]; ok {
			if item, ok := c.Focused(); ok {
				return []presenter.ItemPresenter{item}
			}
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
func (b *binder) bind(to []ViewNode, p *part, s scope) []ViewNode {
	if p.each == "" {
		if p.when.holds(b.finder(s)) {
			to = append(to, b.node(p, s))
		}
		return to
	}
	items := b.each(p.each)
	to = slices.Grow(to, len(items))
	for _, item := range items {
		if row := rowScope(s, item); p.when.holds(b.finder(row)) {
			to = append(to, b.node(p, row))
		}
	}
	return to
}

func (b *binder) finder(s scope) func(string) value.FieldValue {
	return func(name string) value.FieldValue { return b.find(s, name).Value }
}

// find looks a name up: in the row, then in the page, then "rows.empty" in a collection. "width" and
// "height" are those of the page.
func (b *binder) find(s scope, name string) presenter.PropertyView {
	if v := value.Find(s.facts, name); v.Kind() != value.Absent {
		return presenter.PropertyView{Value: v, Display: v.String()}
	}
	for _, item := range []presenter.ItemPresenter{s.item, b.in.Item} {
		if item != nil {
			if v, ok := item.Prop(name); ok {
				return v
			}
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
	return presenter.PropertyView{Value: v, Display: v.String()}
}

func (b *binder) node(p *part, s scope) ViewNode {
	find := b.finder(s)
	arg := func(name string) value.FieldValue { return p.args[name].pick(find) }
	word := func(name string) string { return arg(name).String() }
	n := ViewNode{ID: value.NodeID(p.id), Kind: p.kind, Layout: p.layout}
	if s.key != "" {
		n.ID += value.NodeID("#" + s.key)
	}
	n.Style = value.Style{Tone: word("tone"), Border: word("border"), Weight: word("weight"), Fill: word("fill")}
	if prop, ok := arg("minW").Text(); ok {
		w, _ := find(prop).Int()
		n.Layout.MinW = int(w)
	}
	if s.item != nil {
		n.Scope.Ref = s.item.Ref()
	}
	if hit := word("hit"); hit != "" {
		n.Scope.Trait = value.TraitID(hit)
		if id := word("hitID"); id != "" {
			n.Scope.Ref = value.Ref{Kind: hit, ID: cmp.Or(find(id).String(), id)}
		}
	}
	if traits, ok := arg("traits").List(); ok {
		for _, t := range traits {
			n.Traits = append(n.Traits, value.TraitID(t.String()))
		}
	}
	switch p.kind {
	case Runs:
		n.Content = b.runs(p, s, n.Style, arg)
	case Scroll:
		n.Content = Window{b.window(word("of")).at}
	case Input:
		text := b.find(s, word("prop"))
		at, _ := find(cmp.Or(word("cursor"), "cursor")).Int()
		n.Content = InputModel{Text: text.Display, Cursor: int(at), Placeholder: word("placeholder"), Secret: arg("secret").Holds()}
	case Canvas:
		n.Content = b.canvas(word("name"), word("of"))
	case Terminal:
		n.Content = TerminalCells{}
	}
	if len(p.children) > 0 {
		n.Children = make([]ViewNode, 0, len(p.children))
	}
	for i := range p.children {
		n.Children = b.bind(n.Children, &p.children[i], s)
	}
	return n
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
func (b *binder) runs(p *part, s scope, style value.Style, arg func(string) value.FieldValue) TextRuns {
	run := func(text, tone string) TextRun {
		st := value.Style{Tone: cmp.Or(style.Tone, tone, "text"), Weight: style.Weight}
		return TextRun{Text: text, Style: st, Cut: arg("cut").Holds(), Wrap: arg("wrap").Holds(), Repeat: arg("repeat").Holds()}
	}
	prop, ok := arg("prop").Text()
	if !ok {
		return TextRuns{[]TextRun{run(arg("text").String(), "")}}
	}
	v := b.find(s, prop)
	list, ok := v.Value.List()
	if !ok || !slices.ContainsFunc(list, func(x value.FieldValue) bool { return x.Kind() == value.Object }) {
		return TextRuns{[]TextRun{run(v.Display, v.Tone)}}
	}
	out := make([]TextRun, len(list))
	for i, x := range list {
		out[i] = run(x.AsToned())
		fields, _ := x.Fields()
		if value.Find(fields, "bold").Holds() {
			out[i].Style.Weight = "bold"
		}
		out[i].Cut = out[i].Cut || value.Find(fields, "cut").Holds()
	}
	return TextRuns{out}
}
