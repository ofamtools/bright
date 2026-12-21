package domain

import (
	"maps"
	"sort"
	"time"
)

// Ref uniquely identifies any record in the universal store.
type Ref struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// String returns a human-readable canonical reference label.
func (r Ref) String() string {
	if r.Kind == "" && r.ID == "" {
		return ""
	}
	return r.Kind + ":" + r.ID
}

// IsZero reports whether the reference is unset.
func (r Ref) IsZero() bool {
	return r.Kind == "" || r.ID == ""
}

// Record is an immutable snapshot of any entity stored in bright.
// Every record — whether task, pane, turn, pr, slack_message, video, link,
// noun, binding, mode, theme, setting, or user-created type — uses this exact shape.
type Record struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	Props     map[string]any `json:"props"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	Epoch     int64          `json:"epoch"`
}

// Ref returns the canonical Ref for this record.
func (r Record) Ref() Ref {
	return Ref{Kind: r.Kind, ID: r.ID}
}

// Clone returns a deep-enough immutable copy of the Record so callers cannot mutate shared maps.
func (r Record) Clone() Record {
	cp := r
	cp.Props = cloneMap(r.Props)
	return cp
}

// Prop returns any property on the record, including core metadata properties
// ("id", "kind", "createdAt", "updatedAt", "epoch") in one universal namespace.
func (r Record) Prop(name string) (any, bool) {
	switch name {
	case "id":
		return r.ID, true
	case "kind":
		return r.Kind, true
	case "createdAt":
		return r.CreatedAt.UTC().Format(time.RFC3339), true
	case "updatedAt":
		return r.UpdatedAt.UTC().Format(time.RFC3339), true
	case "epoch":
		return r.Epoch, true
	}
	if r.Props == nil {
		return nil, false
	}
	v, ok := r.Props[name]
	return v, ok
}

// StringProp returns a string representation of a property or "".
func (r Record) StringProp(name string) string {
	v, ok := r.Prop(name)
	if !ok || v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	default:
		return formatScalar(t)
	}
}

// BoolProp returns a boolean property value or false.
func (r Record) BoolProp(name string) bool {
	v, ok := r.Prop(name)
	if !ok || v == nil {
		return false
	}
	switch t := v.(type) {
	case bool:
		return t
	case string:
		return t == "true" || t == "1" || t == "yes"
	case float64:
		return t != 0
	case int:
		return t != 0
	default:
		return false
	}
}

// IntProp returns an int property value or 0.
func (r Record) IntProp(name string) int {
	v, ok := r.Prop(name)
	if !ok || v == nil {
		return 0
	}
	switch t := v.(type) {
	case int:
		return t
	case int64:
		return int(t)
	case float64:
		return int(t)
	default:
		return 0
	}
}

// Title returns the best human display label for any record.
func (r Record) Title() string {
	for _, key := range []string{"title", "name", "label", "prompt", "subject", "url", "command"} {
		if s := r.StringProp(key); s != "" {
			return s
		}
	}
	return r.ID
}

// AllProperties returns every property (core + declared/ad-hoc) sorted by key.
// Nothing is hidden or omitted.
func (r Record) AllProperties() []PropertyEntry {
	out := []PropertyEntry{
		{Name: "id", Value: r.ID},
		{Name: "kind", Value: r.Kind},
		{Name: "createdAt", Value: r.CreatedAt.UTC().Format(time.RFC3339)},
		{Name: "updatedAt", Value: r.UpdatedAt.UTC().Format(time.RFC3339)},
	}
	keys := make([]string, 0, len(r.Props))
	for k := range r.Props {
		if k == "id" || k == "kind" || k == "createdAt" || k == "updatedAt" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, PropertyEntry{Name: k, Value: r.Props[k]})
	}
	return out
}

// PropertyEntry is an immutable key/value pair for inspection and editing.
type PropertyEntry struct {
	Name  string `json:"name"`
	Value any    `json:"value"`
}

// Relation is a directed, typed edge between two records.
type Relation struct {
	From      Ref            `json:"from"`
	Edge      string         `json:"edge"`
	To        Ref            `json:"to"`
	Meta      map[string]any `json:"meta,omitempty"`
	CreatedAt time.Time      `json:"createdAt"`
}

// Event is an immutable audit & undo ledger entry.
type Event struct {
	Seq       int64          `json:"seq"`
	Timestamp time.Time      `json:"timestamp"`
	Kind      string         `json:"kind"`
	Ref       Ref            `json:"ref"`
	Payload   map[string]any `json:"payload,omitempty"`
}

func cloneMap(src map[string]any) map[string]any {
	if src == nil {
		return map[string]any{}
	}
	dst := make(map[string]any, len(src))
	maps.Copy(dst, src)
	return dst
}
