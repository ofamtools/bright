package dispatch

import (
	"cmp"
	"context"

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
}

func (t Toggle) Ref() domain.Ref { return t.ref }
func (t Toggle) Prop() string    { return t.prop }

// Next is what the property is to be: what the caller said, or else not what rec has.
func (t Toggle) Next(rec domain.Record) bool {
	otherwise := !rec.BoolProp(t.prop)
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
	return Toggle{ref: ref, prop: spec.prop, arg: spec.explicit, given: args[spec.explicit], on: spec.on, off: spec.off}, !ref.IsZero()
}

// Toggled is true for a property that such an action switches.
func Toggled(prop string) bool {
	for _, spec := range boolPropSpecs {
		if spec.on != "" && spec.prop == prop {
			return true
		}
	}
	return false
}

// RulesHear is true when a rule of the owner does something before or after this change. Its action
// can be anything, also one for the window, so such a change is not one for the background.
func (d *Dispatcher) RulesHear(ctx context.Context, rec domain.Record, prop string, next bool) bool {
	if !d.rulesEnabled(ctx) {
		return false
	}
	tr := domain.PropertyTransition{
		Kind: rec.Kind, ID: rec.ID, Title: rec.Title(), Property: prop,
		FromValue: rec.StringProp(prop), ToValue: domain.FormatValue(next),
	}
	for _, phase := range []string{domain.RulePhaseBefore, domain.RulePhaseAfter} {
		if tr.Phase = phase; len(d.matchingRules(ctx, tr)) > 0 {
			return true
		}
	}
	return false
}
