package domain

import (
	"maps"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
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

// IsCoreProperty is true for the properties that every record has, whatever its noun.
func IsCoreProperty(name string) bool {
	return name == "id" || name == "kind" || name == "createdAt" || name == "updatedAt"
}

// Record is an immutable snapshot of any entity stored in mabuchii.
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

// IntProp returns an int property value or 0. Numeric strings (such as values
// saved via CLI `record set`) are parsed just like BoolProp parses string bools.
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
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0
		}
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
		return 0
	default:
		return 0
	}
}

// TaskTitleMaxLen is the maximum rune length of a compact single-line task
// title before full text is stored in `body` and `title` is ellipsized.
const TaskTitleMaxLen = 72

// IsLongTaskTitle reports whether s exceeds the compact single-line task title
// budget or spans multiple lines, so its full text should live in `body`.
func IsLongTaskTitle(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return false
	}
	return strings.Contains(trimmed, "\n") || len([]rune(trimmed)) > TaskTitleMaxLen
}

// CompactTaskTitle produces a clean single-line ellipsized title for long or
// multi-line task text while keeping short single-line titles untouched.
func CompactTaskTitle(s string) string {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return ""
	}
	line, rest, hasNL := strings.Cut(trimmed, "\n")
	line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
	hasMore := hasNL && strings.TrimSpace(rest) != ""
	runes := []rune(line)
	if len(runes) <= TaskTitleMaxLen {
		if hasMore {
			return line + "…"
		}
		return line
	}
	cut := TaskTitleMaxLen
	minBreak := (TaskTitleMaxLen * 2) / 3
	for i := cut; i >= minBreak; i-- {
		if unicode.IsSpace(runes[i-1]) {
			cut = i - 1
			break
		}
	}
	return strings.TrimRightFunc(string(runes[:cut]), unicode.IsSpace) + "…"
}

// TaskBody returns the full untruncated text for a task (`body` if present,
// falling back to `title`).
func (r Record) TaskBody() string {
	if s, ok := r.Props["body"].(string); ok && strings.TrimSpace(s) != "" {
		return s
	}
	if s, ok := r.Props["title"].(string); ok && strings.TrimSpace(s) != "" {
		return s
	}
	return ""
}

func firstLine(s string, limit int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	chars := []rune(strings.TrimSpace(line))
	if len(chars) > limit {
		return string(chars[:limit]) + "…"
	}
	return string(chars)
}

// Title returns the best single-line display label for any record.
func (r Record) Title() string {
	for _, key := range []string{"title", "name", "label", "plural", "taskTitle", "prompt", "subject", "summary", "url", "command"} {
		if s, ok := r.Props[key].(string); ok && strings.TrimSpace(s) != "" {
			return firstLine(s, 96)
		}
	}
	return r.ID
}

func (r Record) Label(labelProp string) string {
	if text, ok := r.Props[labelProp].(string); ok && strings.TrimSpace(text) != "" {
		return text
	}
	return r.Title()
}

// DerivedLabel supplies an initial value only when the property is absent.
func (r Record) DerivedLabel() string {
	humanize := func(s string) string {
		chars := []rune(strings.ReplaceAll(s, "_", " "))
		if len(chars) > 0 {
			chars[0] = unicode.ToUpper(chars[0])
		}
		return string(chars)
	}
	if text := r.Title(); text != "" && text != r.ID {
		return firstLine(text, 72)
	}
	if action := r.StringProp("action"); action != "" {
		if key := r.StringProp("key"); key != "" {
			return action + " (" + key + ")"
		}
		return action
	}
	if r.Kind == "noun" {
		return humanize(r.ID)
	}
	return humanize(r.Kind) + " " + r.ID
}

// SearchText indexes scalar values in deterministic property order.
func (r Record) SearchText(labelProp string) string {
	parts := []string{r.Label(labelProp), r.Title()}
	for _, p := range r.AllProperties() {
		if _, ok := r.Props[p.Name]; !ok {
			continue
		}
		switch p.Value.(type) {
		case string, bool, int, int64, float64:
			parts = append(parts, FormatValue(p.Value))
		}
	}
	return strings.ToLower(strings.Join(append(parts, r.Kind, r.ID), " "))
}

// NormalizeTagName normalizes a tag name by trimming whitespace and any leading '#'.
func NormalizeTagName(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimLeft(s, "#")
	return strings.TrimSpace(s)
}

// Tags returns all unique normalized tag names attached to this record (sorted).
func (r Record) Tags() []string {
	if r.Props == nil {
		return nil
	}
	raw, ok := r.Props["tags"]
	if !ok || raw == nil {
		return nil
	}
	var rawList []string
	switch t := raw.(type) {
	case []string:
		rawList = t
	case []any:
		for _, v := range t {
			if s := NormalizeTagName(FormatValue(v)); s != "" {
				rawList = append(rawList, s)
			}
		}
	case string:
		for _, part := range strings.Split(t, ",") {
			if s := NormalizeTagName(part); s != "" {
				rawList = append(rawList, s)
			}
		}
	}
	seen := map[string]bool{}
	var out []string
	for _, item := range rawList {
		norm := NormalizeTagName(item)
		if norm == "" {
			continue
		}
		key := strings.ToLower(norm)
		if !seen[key] {
			seen[key] = true
			out = append(out, norm)
		}
	}
	sort.Strings(out)
	return out
}

// HasTag reports whether the record carries the given tag name (case-insensitive, leading '#' optional).
func (r Record) HasTag(tag string) bool {
	want := strings.ToLower(NormalizeTagName(tag))
	if want == "" {
		return true
	}
	for _, t := range r.Tags() {
		if strings.ToLower(t) == want {
			return true
		}
	}
	return false
}

// AutoTagsForKind returns the default noun-derived tags for a newly created record.
// Domain records receive their noun kind; pane-related records also receive `#ai`.
// Internal/configuration records receive no auto-tags.
func AutoTagsForKind(kind string) []string {
	k := strings.ToLower(strings.TrimSpace(kind))
	switch k {
	case "", "noun", "binding", "mode", "theme", "setting", "harness", "profile", "tag", "draft", "step_signal", "view", "scope":
		return nil
	case "pane", "turn", "prompt":
		out := []string{"ai", k}
		sort.Strings(out)
		return out
	default:
		return []string{k}
	}
}

// MergeAutoTags merges kind auto-tags with any explicit initial tags (deduplicated and sorted).
func MergeAutoTags(kind string, explicit []string) []string {
	auto := AutoTagsForKind(kind)
	if len(auto) == 0 && len(explicit) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, list := range [][]string{auto, explicit} {
		for _, raw := range list {
			norm := NormalizeTagName(raw)
			if norm == "" {
				continue
			}
			key := strings.ToLower(norm)
			if !seen[key] {
				seen[key] = true
				out = append(out, norm)
			}
		}
	}
	sort.Strings(out)
	return out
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

// Strings reads a list property: a list, or one comma-separated string.
func Strings(raw any) []string {
	switch t := raw.(type) {
	case []string:
		return append([]string(nil), t...)
	case []any:
		out := make([]string, 0, len(t))
		for _, item := range t {
			s := strings.TrimSpace(FormatValue(item))
			if s != "" {
				out = append(out, s)
			}
		}
		return out
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		parts := strings.Split(t, ",")
		out := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	return nil
}

// Truthy reads a loosely typed switch, such as "on" or 1.
func Truthy(v any) bool {
	switch t := v.(type) {
	case bool:
		return t
	case string:
		l := strings.ToLower(strings.TrimSpace(t))
		return l == "true" || l == "1" || l == "yes" || l == "on"
	case int:
		return t != 0
	case int64:
		return t != 0
	case float64:
		return t != 0
	}
	return false
}
