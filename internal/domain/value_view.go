package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// valueMeta is what a setting says about its own value, under the names of its properties.
type valueMeta struct {
	ValueType   PropertyType `json:"valueType"`
	TargetKind  string       `json:"targetKind"`
	Options     []string     `json:"options"`
	ListOf      string       `json:"listOf"`
	ValueOf     string       `json:"valueOf"`
	Suggestions []string     `json:"suggestions"`
	Unit        string       `json:"unit"`
	Min         *int         `json:"min"`
	Max         *int         `json:"max"`
}

// ValueSpecProps are the properties with which a setting describes its value.
func ValueSpecProps() []string {
	return []string{"valueType", "options", "targetKind", "listOf", "valueOf", "suggestions", "unit", "min", "max"}
}

// ValueSpec is how the property base of rec is edited and shown. The value of a setting is
// described by the setting itself; every other property only by its noun.
func ValueSpec(rec Record, base PropertySpec) PropertySpec {
	if rec.Kind != "setting" || base.Name != "value" {
		return base
	}
	props := map[string]any{}
	for _, name := range ValueSpecProps() {
		if v, ok := rec.Props[name]; ok {
			props[name] = v
		}
	}
	for _, name := range []string{"options", "suggestions"} { // also written as "a,b"
		if _, ok := props[name]; ok {
			props[name] = Strings(props[name])
		}
	}
	var meta valueMeta
	raw, err := json.Marshal(props)
	if err != nil || json.Unmarshal(raw, &meta) != nil {
		meta = valueMeta{ValueType: PropertyType(rec.StringProp("valueType")), TargetKind: rec.StringProp("targetKind"), Options: Strings(rec.Props["options"])}
	}
	if vt := strings.ToLower(strings.TrimSpace(string(meta.ValueType))); vt != "" {
		base.Type = PropertyType(vt)
	}
	if tk := strings.TrimSpace(meta.TargetKind); tk != "" {
		base.TargetKind = tk
	}
	if len(meta.Options) > 0 {
		base.Options = meta.Options
	}
	base.ListOf, base.ValueOf, base.Suggestions = meta.ListOf, meta.ValueOf, meta.Suggestions
	base.Unit, base.Min, base.Max = meta.Unit, meta.Min, meta.Max
	if base.Type == "" && len(base.Options) == 0 && base.ListOf == "" && base.TargetKind == "" {
		if _, isBool := rec.Props["value"].(bool); isBool {
			base.Type = PropBool
		}
	}
	return base
}

// ValueKind is how a value is chosen.
type ValueKind string

const (
	ValueChoice  ValueKind = "choice"  // one of Choices
	ValueSeveral ValueKind = "several" // several of Word, which are in Picked
	ValueRecord  ValueKind = "record"  // a record of the noun Word
	ValueKnown   ValueKind = "known"   // one of Choices or a text of one's own
	ValueFree    ValueKind = "free"    // whatever Word says
)

// ValueView is a property and its value, ready to show in one way everywhere: what it is set
// to, what else it can be, or a word for what goes in when that is not a small set.
type ValueView struct {
	Kind         ValueKind
	Now, Default string
	HasDefault   bool
	Choices      []string
	Picked       []string
	Word         string
}

// ValueControl is the canonical interactive control for editing a property value.
type ValueControl string

const (
	ControlToggle ValueControl = "toggle" // inline boolean on/off switch
	ControlChoice ValueControl = "choice" // pick one of ValueView.Choices
	ControlForm   ValueControl = "form"   // universal record/property form
)

// SettingValueView resolves a setting record's PropertySpec and ValueView through one shared path.
func SettingValueView(rec Record, def any) (PropertySpec, ValueView) {
	spec := ValueSpec(rec, PropertySpec{Name: "value"})
	return spec, ViewValue(spec, rec.Props["value"], def)
}

// ResolveControl returns the interactive control for a property spec and its resolved view.
func ResolveControl(spec PropertySpec, view ValueView) ValueControl {
	switch {
	case spec.Type == PropBool:
		return ControlToggle
	case view.Kind == ValueChoice && len(view.Choices) > 0:
		return ControlChoice
	default:
		return ControlForm
	}
}

// Badge formats a compact display label and semantic color token for a ValueView.
func (v ValueView) Badge(spec PropertySpec) (label, color string) {
	if spec.Type == PropBool {
		if v.Now == "on" {
			return "ON", "emerald"
		}
		return "OFF", "muted"
	}
	val := strings.TrimSpace(v.Now)
	if val == "" {
		val = "(unset)"
	}
	runes := []rune(val)
	if len(runes) > 14 {
		val = string(runes[:13]) + "…"
	}
	return val, "cyan"
}

// Changed is true when the value is not the one that Mabuchii comes with.
func (v ValueView) Changed() bool { return v.HasDefault && v.Now != v.Default }

// At is the present value among the choices, or -1.
func (v ValueView) At() int { return slices.Index(v.Choices, v.Now) }

// ViewValue describes a value by its spec. Pass nil for def when no default is known.
func ViewValue(spec PropertySpec, now, def any) ValueView {
	v := ValueView{Now: valueText(spec, now), HasDefault: def != nil}
	if def != nil {
		v.Default = valueText(spec, def)
	}
	switch {
	case spec.Type == PropBool:
		v.Kind, v.Choices = ValueChoice, []string{"on", "off"}
	case spec.ListOf != "":
		v.Kind, v.Word, v.Picked, v.Choices = ValueSeveral, spec.ListOf, Strings(now), spec.Suggestions
	case spec.Type == PropMultiEnum || spec.Type == PropTags:
		v.Kind, v.Word, v.Picked, v.Choices = ValueSeveral, strings.ReplaceAll(string(spec.Type), "multi_enum", "choice"), Strings(now), spec.Options
	case len(spec.Options) > 0:
		v.Kind, v.Choices = ValueChoice, spec.Options
	case spec.Type == PropRef || spec.TargetKind != "":
		v.Kind, v.Word = ValueRecord, spec.TargetKind
	case len(spec.Suggestions) > 0:
		v.Kind, v.Word, v.Choices = ValueKnown, spec.ValueOf, spec.Suggestions
	default:
		v.Kind, v.Word = ValueFree, freeWord(spec)
	}
	return v
}

// MergeList is a list with exactly the picked things: those that were in it keep their order,
// new ones come after them.
func MergeList(old, picked []string) []string {
	out := slices.DeleteFunc(slices.Clone(old), func(s string) bool { return !slices.Contains(picked, s) })
	for _, s := range picked {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func valueText(spec PropertySpec, value any) string {
	if spec.Type != PropBool {
		return strings.TrimSpace(FormatValue(value))
	}
	if on, ok := value.(bool); ok && on || strings.EqualFold(FormatValue(value), "true") {
		return "on"
	}
	return "off"
}

// freeWord says what goes into a value that is no choice.
func freeWord(spec PropertySpec) string {
	if spec.ValueOf != "" {
		return spec.ValueOf
	}
	switch spec.Type {
	case PropInt:
		word := "number"
		switch {
		case spec.Min != nil && spec.Max != nil:
			word += fmt.Sprintf(" %d–%d", *spec.Min, *spec.Max)
		case spec.Min != nil && *spec.Min != 0:
			word += fmt.Sprintf(" from %d", *spec.Min)
		}
		if spec.Unit != "" {
			word += ", " + spec.Unit
		}
		return word
	case PropPath, PropFile:
		return "file"
	case PropDir:
		return "folder"
	case PropDateTime, PropDate:
		return "date"
	case PropString, PropText, PropMarkdown, "":
		return "text"
	}
	return string(spec.Type)
}
