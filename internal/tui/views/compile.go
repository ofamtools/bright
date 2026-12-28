package views

import (
	"cmp"
	"embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"bright/internal/tui/value"
)

// primitives are the words for the ten kinds, and for a Stack and a Grid that run the other way.
var primitives = map[string]struct {
	kind       NodeKind
	horizontal bool
}{
	"box": {kind: Box}, "stack": {kind: Stack}, "line": {Stack, true}, "wrap": {Wrap, true}, "grid": {Grid, true}, "rows": {kind: Grid},
	"scroll": {kind: Scroll}, "overlay": {kind: Overlay}, "text": {kind: Runs}, "input": {kind: Input}, "terminal": {kind: Terminal}, "canvas": {kind: Canvas},
}

// templateRecord is a template as data. "$name" in its parts stands for a parameter, and the part "slot"
// for the children that the view gives it.
type templateRecord struct {
	ID     string
	Params []value.Property
	Root   ViewPart
}

//go:embed templates/*.json
var templateFiles embed.FS

func builtin() map[string]templateRecord {
	out := map[string]templateRecord{}
	files, _ := templateFiles.ReadDir("templates")
	for _, f := range files {
		raw, err := templateFiles.ReadFile("templates/" + f.Name())
		var t templateRecord
		if err == nil {
			err = json.Unmarshal(raw, &t)
		}
		if err != nil {
			panic("the built-in template " + f.Name() + ": " + err.Error()) // a test compiles them all
		}
		out[t.ID] = t
	}
	return out
}

// arg is the number of an argument that Bind reads. Those of a Layout are read by the compiler.
type arg int

const (
	argTone arg = iota
	argBorder
	argWeight
	argFill
	argHit
	argHitID
	argTraits
	argMinW
	argMinH
	argOf
	argProp
	argText
	argCut
	argWrap
	argRepeat
	argCursor
	argPlaceholder
	argSecret
	argName
	argCount
)

var argNames = [argCount]string{
	"tone", "border", "weight", "fill", "hit", "hitID", "traits", "minW", "minH", "of", "prop", "text", "cut", "wrap", "repeat",
	"cursor", "placeholder", "secret", "name",
}

// part is a ViewPart that was checked and read.
type part struct {
	use, id, each string
	when          guard
	kind          NodeKind
	layout        Layout
	args          [argCount]choice
	children      []part
}

// walk shows a part and those below it, until do has seen enough.
func walk(p part, do func(part) bool) bool {
	return do(p) && !slices.ContainsFunc(p.children, func(c part) bool { return !walk(c, do) })
}

// fixed is an argument that does not depend on a guard.
func fixed(p part, name arg) string {
	if c := p.args[name]; len(c) == 1 {
		return c[0].v.String()
	}
	return ""
}

type compiler struct {
	reg      *registry
	view     string
	problems []Problem
}

func (c *compiler) fail(path, message string) {
	c.problems = append(c.problems, Problem{c.view, path, message})
}

func (r *registry) Compile(rec ViewRecord) (Template, []Problem) {
	c := compiler{reg: r, view: rec.ID}
	return c.compile(rec)
}

func (c *compiler) compile(rec ViewRecord) (Template, []Problem) {
	for _, s := range rec.Sources {
		if !c.reg.reads(s.From) {
			c.fail("sources/"+s.Name, "there is no source "+s.From)
		}
	}
	out := Template{id: rec.ID}
	if all := c.part(rec.Root, cmp.Or(rec.Root.ID, "root"), nil); len(all) == 1 {
		out.root = all[0]
	} else {
		out.root = part{use: "box", id: "root", kind: Box, children: all}
	}
	names := map[string]int{}
	number(&out.root, names)
	out.names = len(names)
	return out, c.problems
}

// part reads one part. It is none for a mistake, or for a slot that is left empty.
func (c *compiler) part(p ViewPart, path string, inside []string) []part {
	prim, ok := primitives[p.Use]
	if !ok {
		t, ok := c.reg.template(p.Use)
		if !ok || slices.Contains(inside, p.Use) {
			c.fail(path, "there is no primitive or template "+p.Use+" here")
			return nil
		}
		return c.part(t.fill(p), path, append(slices.Clone(inside), p.Use))
	}
	out := part{use: p.Use, id: path, each: p.Each, when: readGuard(p.When), kind: prim.kind}
	out.layout.Horizontal = prim.horizontal
	for _, a := range p.Args {
		if err := out.layout.set(a.Name, a.Value); err != nil {
			c.fail(path, a.Name+": "+err.Error())
		}
		if at := slices.Index(argNames[:], a.Name); at >= 0 {
			out.args[at] = readChoice(a.Value)
		}
	}
	for i, child := range p.Children {
		out.children = append(out.children, c.part(child, path+"/"+cmp.Or(child.ID, strconv.Itoa(i)), inside)...)
	}
	return []part{out}
}

// fill puts the arguments and the children of a caller into a template.
func (t templateRecord) fill(by ViewPart) ViewPart {
	args := slices.Clone(by.Args)
	for _, p := range t.Params {
		if value.Find(args, p.Name).Kind() == value.Absent {
			args = append(args, value.Field{Name: p.Name, Value: p.Default})
		}
	}
	out := t.Root.with(args, by.Children)
	if out.ID == "" {
		out.ID = by.ID
	}
	if by.Each != "" {
		out.Each = by.Each
	}
	out.When = strings.Trim(out.When+" && "+by.When, "& ")
	return out
}

func (p ViewPart) with(args []value.Field, children []ViewPart) ViewPart {
	word := func(text string) string {
		if name, ok := strings.CutPrefix(text, "$"); ok {
			return value.Find(args, name).String()
		}
		return text
	}
	p.ID, p.Each, p.When = word(p.ID), word(p.Each), word(p.When)
	var own value.Fields
	for _, a := range p.Args {
		if v := filled(a.Value, args); v.Kind() != value.Absent {
			own = append(own, value.Field{Name: a.Name, Value: v})
		}
	}
	p.Args = own
	var kids []ViewPart
	for _, c := range p.Children {
		if c.Use != "slot" {
			kids = append(kids, c.with(args, children))
			continue
		}
		for _, given := range children {
			if c.ID == "" || c.ID == given.ID {
				kids = append(kids, given)
			}
		}
	}
	p.Children = kids
	return p
}

func filled(v value.FieldValue, args []value.Field) value.FieldValue {
	if text, ok := v.Text(); ok && strings.HasPrefix(text, "$") {
		return value.Find(args, text[1:])
	}
	if list, ok := v.List(); ok {
		for i := range list {
			list[i] = filled(list[i], args)
		}
		return value.ListOf(list...)
	}
	return v
}

// set reads an argument that is about the layout, and leaves the others alone.
func (l *Layout) set(name string, v value.FieldValue) error {
	n, isInt := v.Int()
	list, isList := v.List()
	sizes := map[string]*int{"gap": &l.Gap, "span": &l.Span, "minW": &l.MinW, "maxW": &l.MaxW, "minH": &l.MinH, "maxH": &l.MaxH}
	switch at, ok := sizes[name]; {
	case ok && isInt:
		*at = int(n)
	case name == "pad" && isList && len(list) == 4:
		var side [4]int
		for i := range list {
			n, _ := list[i].Int()
			side[i] = int(n)
		}
		l.Padding = Insets{side[0], side[1], side[2], side[3]}
	case name == "pad":
		return fmt.Errorf("want [top, right, bottom, left]")
	case name == "tracks" && isList:
		return l.setTracks(list)
	}
	return nil
}

// setTracks reads tracks such as 16, "auto", "40%", "24<40%<38", "*" and "*8", which shares what is left but
// has at least 8 cells. "0/13@90" is none, and 13 in a Grid of at least 90.
func (l *Layout) setTracks(list []value.FieldValue) error {
	froms, all := []int{0}, make([]map[int]Track, len(list))
	for i, v := range list {
		all[i] = map[int]Track{}
		for _, word := range strings.Split(v.String(), "/") {
			word, at, _ := strings.Cut(word, "@")
			from, err := strconv.Atoi(cmp.Or(at, "0"))
			if err != nil {
				return err
			}
			if all[i][from], err = readTrack(word); err != nil {
				return err
			}
			if !slices.Contains(froms, from) {
				froms = append(froms, from)
			}
		}
	}
	slices.Sort(froms)
	for _, from := range froms {
		tracks := make([]Track, len(all))
		for i := range all {
			for _, f := range froms {
				if t, ok := all[i][f]; ok && f <= from {
					tracks[i] = t
				}
			}
		}
		if from == 0 {
			l.Tracks = tracks
		} else {
			l.Breaks = append(l.Breaks, Breakpoint{from, tracks})
		}
	}
	return nil
}

func readTrack(word string) (Track, error) {
	if word == "auto" {
		return Track{Kind: Content}, nil
	}
	if ends := strings.Split(word, "<"); len(ends) == 3 {
		t, err := readTrack(ends[1])
		least, wrong := strconv.Atoi(ends[0])
		most, bad := strconv.Atoi(ends[2])
		t.Min, t.Max = least, most
		return t, cmp.Or(err, wrong, bad)
	}
	t := Track{Kind: Fixed}
	digits := word
	if rest, ok := strings.CutPrefix(word, "*"); ok {
		t.Kind, t.Size, digits = Share, 1, cmp.Or(rest, "0")
	} else if rest, ok := strings.CutSuffix(word, "%"); ok {
		t.Kind, digits = Percent, rest
	}
	n, err := strconv.Atoi(digits)
	if t.Kind == Share {
		t.Min = n
	} else {
		t.Size = n
	}
	return t, err
}
