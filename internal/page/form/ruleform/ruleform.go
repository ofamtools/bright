// Package ruleform edits the rules that say when a form shows a field: groups of conditions, of
// which one has to fit. The lists and forms it needs are those that every other edit uses.
package ruleform

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/form/fieldrule"
	"ofam.dev/mabuchii/internal/page/picker"
)

const (
	// Type is the form field of a property that holds such rules.
	Type domain.PropertyType = "field_visibility"
	// Prop is the name under which the properties of a noun have them.
	Prop = "fieldVisibility"
)

// What a chosen row of Items asks for.
const (
	Edit   = "edit"   // change a condition
	Add    = "add"    // choose a property for a new condition
	Remove = "remove" // choose a condition to take out
)

const (
	is    = "is"
	isNot = "is not"
)

// Editor holds the rules of one property while they are edited.
type Editor struct {
	title string
	props []domain.PropertySpec // the noun's, to choose from
	rules []map[string]any
}

// New starts with the stored value, which is not changed itself.
func New(title string, props []domain.PropertySpec, value any) *Editor {
	e := &Editor{title: title, props: props}
	switch v := value.(type) {
	case []any:
		for _, one := range v {
			if rule, ok := one.(map[string]any); ok {
				e.rules = append(e.rules, maps.Clone(rule))
			}
		}
	case []map[string]any:
		for _, rule := range v {
			e.rules = append(e.rules, maps.Clone(rule))
		}
	}
	return e
}

func (e *Editor) Title() string { return e.title }

// Value is what is stored.
func (e *Editor) Value() []any {
	out := make([]any, len(e.rules))
	for i, rule := range e.rules {
		out[i] = maps.Clone(rule)
	}
	return out
}

// Items are the rows of the editor: every condition, and what can be done with them.
func (e *Editor) Items() []picker.Item {
	var out []picker.Item
	for i := range e.rules {
		out = append(out, e.conditions(i)...)
		out = append(out, picker.Item{ID: rowID(Add, i, ""), Label: "  + and…", Detail: "one more condition that has to fit too", Badge: "add"})
	}
	more := picker.Item{ID: rowID(Add, len(e.rules), ""), Label: "+ or…", Detail: "another way to be shown", Badge: "add"}
	if len(e.rules) == 0 {
		more.Label, more.Detail = "+ Add a condition…", "without one the field is always shown"
		return []picker.Item{more}
	}
	return append(out, more, picker.Item{ID: rowID(Remove, 0, ""), Label: "✕ Remove a condition…", Badge: "remove"})
}

// Conditions are all conditions, without the other rows.
func (e *Editor) Conditions() []picker.Item {
	var out []picker.Item
	for i := range e.rules {
		out = append(out, e.conditions(i)...)
	}
	return out
}

func (e *Editor) conditions(group int) []picker.Item {
	var out []picker.Item
	for _, name := range slices.Sorted(maps.Keys(e.rules[group])) {
		badge := "and"
		if len(out) == 0 {
			badge = map[bool]string{true: "when", false: "or"}[group == 0]
		}
		out = append(out, picker.Item{ID: rowID(Edit, group, name), Label: e.words(name, e.rules[group][name]), Badge: badge})
	}
	return out
}

func (e *Editor) words(name string, want any) string {
	how := is
	if other, ok := fieldrule.Negated(want); ok {
		how, want = isNot, other
	}
	spec := e.spec(name)
	return fmt.Sprintf("%s %s %s", cmp.Or(spec.Label, name), how, cmp.Or(domain.FormatValue(want), "empty"))
}

func rowID(what string, group int, name string) string {
	return what + ":" + strconv.Itoa(group) + ":" + name
}

// Row says what a chosen row asks for, and for which group and property.
func Row(id string) (what string, group int, name string) {
	what, rest, _ := strings.Cut(id, ":")
	number, name, _ := strings.Cut(rest, ":")
	group, _ = strconv.Atoi(number)
	return what, group, name
}

// Properties are the properties of the noun to choose from.
func (e *Editor) Properties() []picker.Item {
	var out []picker.Item
	for _, spec := range e.props {
		out = append(out, picker.Item{ID: spec.Name, Label: cmp.Or(spec.Label, spec.Name), Badge: string(spec.Type), Detail: spec.Description})
	}
	return out
}

func (e *Editor) spec(name string) domain.PropertySpec {
	sc := domain.NounSchema{Properties: e.props}
	if spec, ok := sc.PropertySpec(name); ok {
		return spec
	}
	return domain.PropertySpec{Name: name, Type: domain.PropString}
}

// Fields are the two inputs of a condition: how to compare, and the value, which is chosen from
// what the property can be.
func (e *Editor) Fields(group int, name string) []form.Field {
	spec, how := e.spec(name), is
	var value any
	if group < len(e.rules) {
		value = e.rules[group][name]
	}
	if other, ok := fieldrule.Negated(value); ok {
		value, how = other, isNot
	}
	val := form.Field{Name: "value", Label: cmp.Or(spec.Label, name), Type: domain.PropString, Value: value}
	switch {
	case spec.Type == domain.PropBool:
		val.Type, val.Value = spec.Type, value == nil || domain.Truthy(value)
	case len(spec.Options) > 0:
		val.Type, val.Options = domain.PropEnum, spec.Options
		if value == nil {
			val.Value = spec.Options[0]
		}
	case spec.Type == domain.PropRef && spec.TargetKind != "", spec.Type == domain.PropInt:
		val.Type, val.TargetKind = spec.Type, spec.TargetKind
	}
	return []form.Field{{Name: "how", Label: "Compare", Type: domain.PropEnum, Options: []string{is, isNot}, Value: how}, val}
}

// Set puts what the two inputs say into a group. The group after the last one is a new one.
func (e *Editor) Set(group int, name string, values map[string]any) {
	want := values["value"]
	if want == nil {
		want = ""
	}
	if values["how"] == isNot {
		want = map[string]any{fieldrule.Not: want}
	}
	if group >= len(e.rules) {
		group, e.rules = len(e.rules), append(e.rules, map[string]any{})
	}
	e.rules[group][name] = want
}

// Drop takes a condition out, and its group with the last one.
func (e *Editor) Drop(group int, name string) {
	if group >= len(e.rules) {
		return
	}
	if delete(e.rules[group], name); len(e.rules[group]) == 0 {
		e.rules = slices.Delete(e.rules, group, group+1)
	}
}

// Words says the rules in one line, or "" without any.
func Words(props []domain.PropertySpec, value any) string {
	var out strings.Builder
	for i, it := range New("", props, value).Conditions() {
		if i > 0 {
			out.WriteString(" " + it.Badge + " ")
		}
		out.WriteString(it.Label)
	}
	return out.String()
}
