package views

import (
	"strconv"
	"strings"

	"bright/internal/tui/value"
)

// guard is a condition such as "focused && !folded && is==part && width>=90": all of its terms have to hold.
type guard []term

type term struct {
	name, op, want string
	not            bool
	at             int // the number of the name among those of the view
}

// number gives each name that a guard below p asks for a number, so that a row looks it up only once.
func number(p *part, names map[string]int) {
	ask := func(g guard) {
		for i := range g {
			if _, ok := names[g[i].name]; !ok {
				names[g[i].name] = len(names)
			}
			g[i].at = names[g[i].name]
		}
	}
	ask(p.when)
	for _, c := range p.args {
		for i := range c {
			ask(c[i].when)
		}
	}
	for i := range p.children {
		number(&p.children[i], names)
	}
}

func readGuard(text string) guard {
	var out guard
	for _, word := range strings.Split(text, "&&") {
		word = strings.TrimSpace(word)
		if word == "" {
			continue
		}
		t := term{}
		word, t.not = strings.CutPrefix(word, "!")
		t.name = word
		for _, op := range []string{"!=", "==", ">=", "<"} {
			if name, want, ok := strings.Cut(word, op); ok {
				t.name, t.op, t.want = strings.TrimSpace(name), op, strings.TrimSpace(want)
				break
			}
		}
		out = append(out, t)
	}
	return out
}

func (g guard) holds(b *binder, s *scope) bool {
	for i := range g {
		if t := &g[i]; fits(t, b.known(s, t)) == t.not {
			return false
		}
	}
	return true
}

func fits(t *term, v *value.FieldValue) bool {
	switch t.op {
	case "==":
		return v.String() == t.want
	case "!=":
		return v.String() != t.want
	case ">=", "<":
		n, _ := strconv.Atoi(t.want)
		have, _ := v.Int()
		return (have >= int64(n)) == (t.op == ">=")
	}
	return v.Holds()
}

// choice is an argument that depends on a guard, such as {"focused": "surface", "": "bg"}: the first that
// holds counts. A plain argument is a choice of one.
type choice []option

type option struct {
	when   guard
	v      value.FieldValue
	traits []value.TraitID // when it is a list
}

func readOption(when string, v value.FieldValue) option {
	out := option{when: readGuard(when), v: v}
	list, _ := v.List()
	for _, t := range list {
		out.traits = append(out.traits, value.TraitID(t.String()))
	}
	return out
}

func readChoice(v value.FieldValue) choice {
	fields, ok := v.Fields()
	if !ok {
		return choice{readOption("", v)}
	}
	out := make(choice, len(fields))
	for i, f := range fields {
		out[i] = readOption(f.Name, f.Value)
	}
	return out
}

// none is what a choice gives when nothing holds.
var none option

func (c choice) pick(b *binder, s *scope) *option {
	for i := range c {
		if c[i].when.holds(b, s) {
			return &c[i]
		}
	}
	return &none
}
