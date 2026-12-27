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

func (g guard) holds(find func(name string) value.FieldValue) bool {
	for _, t := range g {
		if fits(t, find(t.name)) == t.not {
			return false
		}
	}
	return true
}

func fits(t term, v value.FieldValue) bool {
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
	when guard
	v    value.FieldValue
}

func readChoice(v value.FieldValue) choice {
	fields, ok := v.Fields()
	if !ok {
		return choice{{v: v}}
	}
	out := make(choice, len(fields))
	for i, f := range fields {
		out[i] = option{readGuard(f.Name), f.Value}
	}
	return out
}

func (c choice) pick(find func(name string) value.FieldValue) value.FieldValue {
	for _, o := range c {
		if o.when.holds(find) {
			return o.v
		}
	}
	return value.FieldValue{}
}
