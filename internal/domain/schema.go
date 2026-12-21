package domain

import (
	"fmt"
	"strconv"
)

// PropertyType describes the UI/validation hint for a property.
// It never restricts composition — any property can still be inspected or edited anywhere.
type PropertyType string

const (
	PropString    PropertyType = "string"
	PropText      PropertyType = "text"
	PropBool      PropertyType = "bool"
	PropInt       PropertyType = "int"
	PropEnum      PropertyType = "enum"
	PropMultiEnum PropertyType = "multi_enum"
	PropRef       PropertyType = "ref"
	PropTags      PropertyType = "tags"
	PropJSON      PropertyType = "json"
	PropDateTime  PropertyType = "datetime"
	PropColor     PropertyType = "color"
	PropPath      PropertyType = "path"
	PropURL       PropertyType = "url"
)

// PropertySpec defines metadata for a property on a noun schema.
type PropertySpec struct {
	Name        string       `json:"name"`
	Label       string       `json:"label,omitempty"`
	Type        PropertyType `json:"type"`
	Options     []string     `json:"options,omitempty"`
	TargetKind  string       `json:"targetKind,omitempty"`
	Default     any          `json:"default,omitempty"`
	Description string       `json:"description,omitempty"`
}

// NounSchema defines a first-class noun stored as a "noun" record in the database.
// Adding or editing a noun requires zero database migrations.
type NounSchema struct {
	Kind        string         `json:"kind"`
	Plural      string         `json:"plural"`
	Icon        string         `json:"icon"`
	Color       string         `json:"color"`
	Description string         `json:"description"`
	MinorMode   string         `json:"minorMode,omitempty"`
	ParentProp  string         `json:"parentProp,omitempty"`
	Columns     []string       `json:"columns,omitempty"`
	Properties  []PropertySpec `json:"properties"`
}

// Query specifies filter/sort options for listing records.
type Query struct {
	Kind    string            `json:"kind,omitempty"`
	Search  string            `json:"search,omitempty"`
	Filters map[string]string `json:"filters,omitempty"`
	SortBy  string            `json:"sortBy,omitempty"`
	Desc    bool              `json:"desc,omitempty"`
	Limit   int               `json:"limit,omitempty"`
}

func formatScalar(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		return strconv.FormatBool(t)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		if t == float64(int64(t)) {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'f', -1, 64)
	default:
		return fmt.Sprint(t)
	}
}

// FormatValue returns a concise string representation of any property value.
func FormatValue(v any) string {
	if v == nil {
		return ""
	}
	return formatScalar(v)
}
