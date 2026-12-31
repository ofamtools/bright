package domain

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// PropertyType describes the UI/validation hint for a property: the ID of a form field.
// It never restricts composition — any property can still be inspected or edited anywhere.
type PropertyType string

const (
	PropString          PropertyType = "string"
	PropText            PropertyType = "text"
	PropBool            PropertyType = "bool"
	PropInt             PropertyType = "int"
	PropEnum            PropertyType = "enum"
	PropMultiEnum       PropertyType = "multi_enum"
	PropRef             PropertyType = "ref"
	PropTags            PropertyType = "tags"
	PropJSON            PropertyType = "json"
	PropDateTime        PropertyType = "datetime"
	PropColor, PropIcon PropertyType = "color", "icon"
	PropPath            PropertyType = "path" // a file or a folder
	PropFile            PropertyType = "file"
	PropDir             PropertyType = "dir"
	PropURL             PropertyType = "url"
	PropMarkdown        PropertyType = "markdown"
	PropDate            PropertyType = "date"    // a day without a time
	PropQuery           PropertyType = "query"   // a filter, as in a search field
	PropCommand         PropertyType = "command" // a line for the shell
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
	// History is what the history keeps of this property: every change, with HistoryLatest
	// nothing, so that only the value of now is there, or with HistoryFinished every change at
	// first and later only the values that lasted.
	History string `json:"history,omitempty"`

	// ListOf makes a string hold several things of one sort, separated by commas: "noun",
	// "page" or any other word. A JSON list can say it too, and with ListOfFolders its entries
	// are places on the disk. ValueOf is what a free value is, such as "model". Suggestions
	// are known values where others are possible too. Unit, Min and Max describe a number.
	// None of them refuses a value.
	ListOf      string   `json:"listOf,omitempty"`
	ValueOf     string   `json:"valueOf,omitempty"`
	Suggestions []string `json:"suggestions,omitempty"`
	Unit        string   `json:"unit,omitempty"`
	Min         *int     `json:"min,omitempty"`
	Max         *int     `json:"max,omitempty"`

	// InlineTags says if `#tags` in the text count. Without it they do in long texts and in the
	// label of a record, and not in what a program wrote, such as output.
	InlineTags *bool `json:"inlineTags,omitempty"`

	// FieldVisibility says when a form shows the property at first: when all pairs of one entry
	// are the values of the record. Without entries always. Forms can bring all of them back.
	FieldVisibility []map[string]any `json:"fieldVisibility,omitempty"`
}

// HistoryLatest is for properties that say how something is now, such as whether a pane is at work.
const HistoryLatest = "latest"

// HistoryFinished is for texts that are saved again and again while they are written.
const HistoryFinished = "finished"

// NounSchema defines a first-class noun stored as a "noun" record in the database.
// Adding or editing a noun requires zero database migrations.
type NounSchema struct {
	LabelProp   string         `json:"labelProp,omitempty"`
	CopyProp    string         `json:"copyProp,omitempty"`
	Kind        string         `json:"kind"`
	Plural      string         `json:"plural"`
	Icon        string         `json:"icon"`
	Color       string         `json:"color"`
	Description string         `json:"description"`
	MinorMode   string         `json:"minorMode,omitempty"`
	Also        []string       `json:"also,omitempty"`
	ParentProp  string         `json:"parentProp,omitempty"`
	Columns     []string       `json:"columns,omitempty"`
	Properties  []PropertySpec `json:"properties"`
	// OpensOn names the page for opening records of this noun.
	OpensOn string `json:"opensOn,omitempty"`
	// ShowView names the default Show view record for this noun (e.g. "task.show").
	ShowView string `json:"showView,omitempty"`
	// Views names the view record that draws this noun in each shape, such as "show" or "show:<origin>".
	Views map[string]string `json:"views,omitempty"`
	// ShowInDotBar says whether records of this noun are dots: always, live or never. See DotBar.
	ShowInDotBar string `json:"showInDotBar,omitempty"`
}

// Query specifies filter/sort options for listing records.
type Query struct {
	Kind            string            `json:"kind,omitempty"`
	Search          string            `json:"search,omitempty"`
	Mode            FilterModeSpec    `json:"mode,omitzero"` // how Search matches, fuzzy without one
	Tag             string            `json:"tag,omitempty"`
	Filters         map[string]string `json:"filters,omitempty"`
	Conditions      []QueryCondition  `json:"conditions,omitempty"`
	Match           string            `json:"match,omitempty"` // "and" (default) or "or"
	SortBy          string            `json:"sortBy,omitempty"`
	Desc            bool              `json:"desc,omitempty"`
	Sorts           []QuerySort       `json:"sorts,omitempty"`
	Limit           int               `json:"limit,omitempty"`
	IncludeArchived bool              `json:"includeArchived,omitempty"`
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

func (rec Record) NounSchema() NounSchema {
	ns := NounSchema{
		LabelProp:   rec.StringProp("labelProp"),
		CopyProp:    strings.TrimSpace(rec.StringProp("copyProp")),
		Kind:        rec.ID,
		Plural:      rec.StringProp("plural"),
		Icon:        rec.StringProp("icon"),
		Color:       rec.StringProp("color"),
		Description: rec.StringProp("description"),
		MinorMode:   rec.StringProp("minorMode"),
		ParentProp:  rec.StringProp("parentProp"),
	}
	if ns.Plural == "" {
		ns.Plural = ns.Kind + "s"
	}
	if ns.Icon == "" {
		ns.Icon = "◆"
	}
	if also, ok := rec.Props["also"]; ok {
		for _, k := range Strings(also) {
			k = strings.TrimSpace(k)
			if k != "" && k != ns.Kind && !slices.Contains(ns.Also, k) {
				ns.Also = append(ns.Also, k)
			}
		}
	}
	if cols, ok := rec.Props["columns"]; ok {
		b, _ := json.Marshal(cols)
		_ = json.Unmarshal(b, &ns.Columns)
	}
	if props, ok := rec.Props["properties"]; ok {
		b, _ := json.Marshal(props)
		_ = json.Unmarshal(b, &ns.Properties)
	}
	if views, ok := rec.Props["views"]; ok {
		b, _ := json.Marshal(views)
		_ = json.Unmarshal(b, &ns.Views)
	}
	ns.OpensOn = strings.TrimSpace(rec.StringProp(OpensOnProp))
	ns.ShowInDotBar = strings.TrimSpace(rec.StringProp(ShowInDotBarProp))
	ns.ShowView = strings.TrimSpace(rec.StringProp("showView"))
	if ns.Views != nil && strings.TrimSpace(ns.Views["show"]) != "" {
		if ns.ShowView == "" {
			ns.ShowView = strings.TrimSpace(ns.Views["show"])
		}
	} else if ns.ShowView != "" {
		if ns.Views == nil {
			ns.Views = map[string]string{}
		}
		ns.Views["show"] = ns.ShowView
	}
	ns.LabelProp = ns.EffectiveLabelProp()
	return ns
}

func (n NounSchema) EffectiveLabelProp() string {
	if name := strings.TrimSpace(n.LabelProp); name != "" {
		return name
	}
	for _, p := range n.Properties {
		switch p.Name {
		case "title", "name", "label":
			return p.Name
		}
	}
	return "title"
}

func (n NounSchema) PropertySpec(name string) (PropertySpec, bool) {
	for _, p := range n.Properties {
		if p.Name == name {
			return p, true
		}
	}
	return PropertySpec{}, false
}

// LatestOnly reports whether the history keeps nothing of a property.
func (n NounSchema) LatestOnly(name string) bool {
	p, _ := n.PropertySpec(name)
	return p.History == HistoryLatest
}

// Finished names the properties of which only the finished values stay in the history.
func (n NounSchema) Finished() []string {
	var out []string
	for _, p := range n.Properties {
		if p.History == HistoryFinished {
			out = append(out, p.Name)
		}
	}
	return out
}

func (n NounSchema) HasLabelProp() bool {
	p, ok := n.PropertySpec(n.EffectiveLabelProp())
	return ok && p.Type.IsText()
}

// MatchesFilters checks equality constraints, JSON query conditions, archive visibility, and optional tag filter without interpreting search text.
func (q Query) MatchesFilters(rec Record) bool {
	if !q.IncludeArchived && q.Filters["archived"] == "" && !ConditionsMentionField(q.Conditions, "archived") && rec.BoolProp("archived") {
		return false
	}
	if q.Tag != "" && !rec.HasTag(q.Tag) {
		return false
	}
	for k, want := range q.Filters {
		if want == "" {
			continue
		}
		got := strings.ToLower(rec.StringProp(k))
		if got != strings.ToLower(want) {
			return false
		}
	}
	return q.MatchesConditions(rec)
}

// LabelSchemaDefaults preserves raw property objects, including custom metadata
// outside PropertySpec, when extending a legacy persisted noun.
func (n NounSchema) LabelSchemaDefaults(rec Record) map[string]any {
	patch := map[string]any{"labelProp": n.LabelProp, "updatedAt": rec.UpdatedAt.UTC().Format(time.RFC3339Nano)}
	if _, exists := rec.Props["title"]; !exists {
		patch["title"] = rec.DerivedLabel()
	}
	if _, declared := n.PropertySpec(n.LabelProp); !declared {
		if props, ok := rec.Props["properties"].([]any); ok || rec.Props["properties"] == nil {
			patch["properties"] = append(slices.Clone(props), PropertySpec{Name: n.LabelProp, Type: PropString})
		}
	}
	if !slices.Contains(n.Columns, n.LabelProp) {
		if cols, ok := rec.Props["columns"].([]any); ok || rec.Props["columns"] == nil {
			patch["columns"] = append([]any{n.LabelProp}, cols...)
		}
	}
	return patch
}
