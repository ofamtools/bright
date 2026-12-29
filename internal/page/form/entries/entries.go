// Package entries reads a list or a group of values as rows to choose from, one for each entry.
package entries

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/form/ruleform"
	"ofam.dev/mabuchii/internal/page/picker"
)

// Read copies the value of a field, so that an edit that is given up changes nothing. A list is
// nil for a group, which has its values under names.
func Read(field form.Field) (group map[string]any, list []any, rows []picker.Item) {
	group = map[string]any{}
	if field.Type == domain.PropMultiEnum || field.Type == domain.PropTags {
		list = []any{}
	}
	switch v := field.Value.(type) {
	case []any:
		list = append([]any{}, v...)
	case []string:
		list = []any{}
		for _, s := range v {
			list = append(list, s)
		}
	case map[string]any:
		maps.Copy(group, v)
	}
	for _, key := range slices.Sorted(maps.Keys(group)) {
		rows = append(rows, picker.Item{ID: key, Label: key, Detail: form.Summary(group[key])})
	}
	for i, v := range list {
		rows = append(rows, picker.Item{ID: strconv.Itoa(i), Label: label(v)})
	}
	return group, list, rows
}

// label is the name of an entry that has one, or else what is in it.
func label(v any) string {
	m, _ := v.(map[string]any)
	return cmp.Or(domain.FormatValue(m["name"]), form.Summary(v))
}

// WithRules adds the row for when a property is shown, if the group is a property of a noun.
func WithRules(field form.Field, group map[string]any, props []domain.PropertySpec, rows []picker.Item) []picker.Item {
	if field.Of == "" || domain.FormatValue(group["name"]) == "" {
		return rows
	}
	rows = slices.DeleteFunc(slices.Clone(rows), func(it picker.Item) bool { return it.ID == ruleform.Prop })
	return append(rows, picker.Item{ID: ruleform.Prop, Label: "Shown when…", Detail: cmp.Or(ruleform.Words(props, group[ruleform.Prop]), "always")})
}

// Scalar reads a typed value: a switch, a number or a text.
func Scalar(s string) any {
	if s == "true" || s == "false" {
		return s == "true"
	}
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil && strings.ContainsAny(s, ".eE") {
		return n
	}
	return s
}
