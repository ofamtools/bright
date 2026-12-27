package domain

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// The parts of a tag that can be filled in: the tag itself, what it fills in on the records it is
// put on, and what the record that it makes gets.
const (
	TagItself = "itself"
	TagFills  = "fills_in"
	TagMade   = "makes_with"
)

// TagParts are the names of all parts.
func TagParts() []string { return []string{TagItself, TagFills, TagMade} }

// TagPartSchema has the fields of one part of a tag. They come from the noun: that of tags, the
// one that the tag works on or makes, or for TagEveryNoun what two nouns or more share.
func TagPartSchema(schemas []NounSchema, part, noun string) (NounSchema, bool) {
	if part == TagItself {
		noun = "tag"
	}
	if part == TagFills && noun == TagEveryNoun {
		return sharedSchema(schemas), true
	}
	i := slices.IndexFunc(schemas, func(sc NounSchema) bool { return sc.Kind == noun })
	if i < 0 {
		return NounSchema{Kind: noun}, false
	}
	return schemas[i], true
}

// sharedSchema has the properties of two nouns or more, sorted alphabetically by display
// name. Where nouns differ in type, target, or choices, the field becomes free text with
// combined suggestions; where nouns differ in label/description, canonical names are used.
func sharedSchema(schemas []NounSchema) NounSchema {
	count, specs := map[string]int{}, map[string]PropertySpec{}
	for _, sc := range schemas {
		for _, spec := range sc.Properties {
			count[spec.Name]++
			spec.Default = nil
			had, seen := specs[spec.Name]
			if seen {
				if had.Type != spec.Type || had.TargetKind != spec.TargetKind || !slices.Equal(had.Options, spec.Options) {
					known := MergeList(slices.Concat(had.Options, had.Suggestions), slices.Concat(had.Options, had.Suggestions, spec.Options))
					label := ""
					if had.Label == spec.Label {
						label = had.Label
					}
					spec = PropertySpec{Name: spec.Name, Label: label, Type: PropString, Suggestions: known}
				} else {
					if had.Label != spec.Label {
						spec.Label = ""
					}
					if had.Description != spec.Description {
						spec.Description = ""
					}
				}
			}
			specs[spec.Name] = spec
		}
	}
	out := NounSchema{Kind: TagEveryNoun, Plural: "Every noun"}
	for _, name := range slices.Sorted(maps.Keys(specs)) {
		if count[name] > 1 {
			out.Properties = append(out.Properties, specs[name])
		}
	}
	slices.SortStableFunc(out.Properties, func(a, b PropertySpec) int {
		la := strings.ToLower(cmp.Or(a.Label, HumanName(a.Name)))
		lb := strings.ToLower(cmp.Or(b.Label, HumanName(b.Name)))
		return cmp.Or(strings.Compare(la, lb), strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	return out
}

// TagPart is what is filled in for one part of a tag.
func (r Record) TagPart(part, noun string) map[string]any {
	switch part {
	case TagFills:
		return maps.Clone(asObject(asObject(r.Props[TagFillsIn])[noun]))
	case TagMade:
		return maps.Clone(asObject(r.Props[TagMakesWith]))
	}
	return maps.Clone(r.Props)
}

// TagPartPatch is the change of a tag record that sets values in one part. A nil value goes away.
func (r Record) TagPartPatch(part, noun string, values map[string]any) map[string]any {
	if part == TagItself {
		return maps.Clone(values)
	}
	next := r.TagPart(part, noun)
	if next == nil {
		next = map[string]any{}
	}
	for key, value := range values {
		if value == nil {
			delete(next, key)
		} else {
			next[key] = value
		}
	}
	if part == TagMade {
		return map[string]any{TagMakesWith: orNothing(next)}
	}
	all := maps.Clone(asObject(r.Props[TagFillsIn]))
	if all == nil {
		all = map[string]any{}
	}
	if all[noun] = next; len(next) == 0 {
		delete(all, noun)
	}
	return map[string]any{TagFillsIn: orNothing(all)}
}

func orNothing(obj map[string]any) any {
	if len(obj) == 0 {
		return nil
	}
	return obj
}

// ReadValue turns typed text into the value that a property holds. What does not fit stays text.
func (p PropertySpec) ReadValue(text string) any {
	switch p.Type {
	case PropBool:
		return Truthy(text)
	case PropInt:
		if n, err := strconv.Atoi(strings.TrimSpace(text)); err == nil {
			return n
		}
	case PropJSON, PropMultiEnum:
		var v any
		if json.Unmarshal([]byte(text), &v) == nil {
			return v
		}
		if p.Type == PropMultiEnum {
			return Strings(text)
		}
	}
	return text
}
