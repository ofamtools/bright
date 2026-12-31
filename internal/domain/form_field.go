package domain

import (
	"cmp"
	"slices"
	"strings"
)

// FormFieldKind is the noun of what a property can hold and how it is written: a line of text,
// a file, a date. The type of a property is the ID of one of its records.
const FormFieldKind = "form_field"

// PropertyTypes are the types that Mabuchii draws and reads itself. A form field with another ID is
// based on one of them.
func PropertyTypes() []PropertyType {
	return []PropertyType{
		PropString, PropText, PropMarkdown, PropBool, PropInt, PropEnum, PropMultiEnum, PropRef, PropTags, PropJSON,
		PropDateTime, PropDate, PropColor, PropIcon, PropPath, PropFile, PropDir, PropURL, PropQuery, PropCommand,
	}
}

// IsText reports whether the value is words to read, short or long.
func (t PropertyType) IsText() bool {
	return t == PropString || t == PropQuery || t == PropCommand || t.IsLongText()
}

// IsLongText reports whether the value can have several paragraphs.
func (t PropertyType) IsLongText() bool { return t == PropText || t == PropMarkdown }

// ResolveFields puts what the form fields say into the properties that use them. What a property
// says itself stays. find gives the record of a form field.
func ResolveFields(schema NounSchema, find func(Ref) (Record, bool)) NounSchema {
	own := false
	for i, spec := range schema.Properties {
		resolved := resolveField(spec, find)
		if resolved.Type == spec.Type {
			continue
		}
		if !own {
			schema.Properties, own = slices.Clone(schema.Properties), true
		}
		schema.Properties[i] = resolved
	}
	return schema
}

func resolveField(spec PropertySpec, find func(Ref) (Record, bool)) PropertySpec {
	const deepest = 8 // fields can be based on each other in a circle
	for range deepest {
		if spec.Type == "" || slices.Contains(PropertyTypes(), spec.Type) {
			return spec
		}
		field, ok := find(Ref{Kind: FormFieldKind, ID: string(spec.Type)})
		if !ok {
			return spec
		}
		spec.TargetKind = cmp.Or(spec.TargetKind, strings.TrimSpace(field.StringProp("targetKind")))
		spec.Description = cmp.Or(spec.Description, field.StringProp("description"))
		spec.Unit = cmp.Or(spec.Unit, field.StringProp("unit"))
		if len(spec.Options) == 0 {
			spec.Options = Strings(field.Props["options"])
		}
		if len(spec.Suggestions) == 0 {
			spec.Suggestions = Strings(field.Props["suggestions"])
		}
		spec.Type = PropertyType(cmp.Or(strings.TrimSpace(field.StringProp("base")), string(PropString)))
		if mode := PropertyType(field.StringProp("mode")); spec.Type == PropPath && (mode == PropFile || mode == PropDir) {
			spec.Type = mode
		}
	}
	spec.Type = PropString
	return spec
}
