package dispatch

import (
	"cmp"

	"ofam.dev/mabuchii/internal/domain"
)

// Toggle is an action that only switches one property of one record on or off. A window can show
// the outcome before the action has run, as it is known from the record alone.
type Toggle struct {
	ref     domain.Ref
	prop    string
	arg     string // the argument that says on or off outright
	given   any    // what the caller gave for it
	on, off string
	sets    bool // without a word from the caller it is usual, whatever the record has
	usual   bool
}

func (t Toggle) Ref() domain.Ref { return t.ref }
func (t Toggle) Prop() string    { return t.prop }

// Next is what the property is to be: what the caller said, or else not what rec has.
func (t Toggle) Next(rec domain.Record) bool {
	otherwise := !rec.BoolProp(t.prop)
	if t.sets { // it does not turn over, it says one of the two
		otherwise = t.usual
	}
	if t.given == nil || t.given == "" {
		return otherwise
	}
	return boolArg(map[string]any{t.arg: t.given}, t.arg, otherwise)
}

// Args are the arguments that ask for that value, and not for the other one.
func (t Toggle) Args(args map[string]any, next bool) map[string]any {
	out := make(map[string]any, len(args)+1)
	for name, value := range args {
		out[name] = value
	}
	out[t.arg] = next
	return out
}

// Did is the word for what was done, such as "Starred".
func (t Toggle) Did(next bool) string {
	if next {
		return t.on
	}
	return t.off
}

// ToggleOf is false for every action that does more, or that no window shows beforehand.
func ToggleOf(actionID string, args map[string]any) (Toggle, bool) {
	spec, ok := boolPropSpecs[actionID]
	if !ok || spec.on == "" {
		return Toggle{}, false
	}
	ref := domain.Ref{Kind: cmp.Or(spec.kind, strArg(args, "kind")), ID: strArg(args, cmp.Or(spec.idArg, "id"))}
	return Toggle{ref: ref, prop: spec.prop, arg: spec.explicit, given: args[spec.explicit], on: spec.on, off: spec.off, sets: spec.fixedSet, usual: spec.defaultVal}, !ref.IsZero()
}
