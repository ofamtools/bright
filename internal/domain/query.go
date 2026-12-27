package domain

import (
	"cmp"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Query operators supported over both core columns and SQLite JSON properties.
const (
	QueryOpEq       = "="
	QueryOpNeq      = "!="
	QueryOpContains = "contains"
	QueryOpGt       = ">"
	QueryOpLt       = "<"
	QueryOpExists   = "exists"
	QueryOpEmpty    = "empty"
	QueryOpIn       = "in"

	QueryMatchAll = "and"
	QueryMatchAny = "or"
)

// QueryOpSpec describes an operator for UI pickers, validation, and help.
type QueryOpSpec struct {
	Op         string
	Label      string
	Detail     string
	NeedsValue bool
}

// QueryOps returns every supported query operator in canonical display order.
func QueryOps() []QueryOpSpec {
	return []QueryOpSpec{
		{Op: QueryOpEq, Label: "= equals", Detail: "Property equals value", NeedsValue: true},
		{Op: QueryOpNeq, Label: "!= not equals", Detail: "Property does not equal value", NeedsValue: true},
		{Op: QueryOpContains, Label: "contains", Detail: "Text or list contains value", NeedsValue: true},
		{Op: QueryOpGt, Label: "> greater than", Detail: "Numeric or lexical greater than", NeedsValue: true},
		{Op: QueryOpLt, Label: "< less than", Detail: "Numeric or lexical less than", NeedsValue: true},
		{Op: QueryOpExists, Label: "exists", Detail: "Property is present and non-empty", NeedsValue: false},
		{Op: QueryOpEmpty, Label: "empty", Detail: "Property is missing or empty", NeedsValue: false},
		{Op: QueryOpIn, Label: "in list", Detail: "Matches any comma-separated value", NeedsValue: true},
	}
}

// NormalizeQueryOp canonicalizes operator aliases into one of the QueryOp* constants.
func NormalizeQueryOp(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "=", "==", "eq", "equals", "is":
		return QueryOpEq
	case "!=", "<>", "neq", "ne", "not", "not_equals":
		return QueryOpNeq
	case "contains", "~", "like", "has", "includes":
		return QueryOpContains
	case ">", "gt":
		return QueryOpGt
	case "<", "lt":
		return QueryOpLt
	case "exists", "set", "nonempty", "not_empty", "present":
		return QueryOpExists
	case "empty", "missing", "null", "unset", "blank":
		return QueryOpEmpty
	case "in", "one_of", "any_of":
		return QueryOpIn
	default:
		return ""
	}
}

// QueryOpNeedsValue reports whether op expects a comparison value.
func QueryOpNeedsValue(op string) bool {
	norm := NormalizeQueryOp(op)
	return norm != QueryOpExists && norm != QueryOpEmpty
}

// NormalizeQueryMatch canonicalizes the condition combinator ("and" or "or").
func NormalizeQueryMatch(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "or", "any":
		return QueryMatchAny
	default:
		return QueryMatchAll
	}
}

// QueryCondition filters a record on a single core column or JSON property.
type QueryCondition struct {
	Field  string   `json:"field"`
	Op     string   `json:"op"`
	Value  string   `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
}

// QuerySort orders query results by one core column or JSON property.
type QuerySort struct {
	Field string `json:"field"`
	Desc  bool   `json:"desc,omitempty"`
}

// EffectiveValues returns the normalized value list for an "in" condition.
func (c QueryCondition) EffectiveValues() []string {
	var out []string
	if len(c.Values) > 0 {
		for _, v := range c.Values {
			if s := strings.TrimSpace(v); s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	for _, part := range strings.Split(c.Value, ",") {
		if s := strings.TrimSpace(part); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Normalized returns a clean copy of the condition with canonical operator.
func (c QueryCondition) Normalized() (QueryCondition, bool) {
	field := strings.TrimSpace(c.Field)
	op := NormalizeQueryOp(c.Op)
	if field == "" || op == "" {
		return QueryCondition{}, false
	}
	out := QueryCondition{
		Field:  field,
		Op:     op,
		Value:  strings.TrimSpace(c.Value),
		Values: c.Values,
	}
	if op == QueryOpIn {
		out.Values = out.EffectiveValues()
		if len(out.Values) == 0 {
			return QueryCondition{}, false
		}
		if out.Value == "" {
			out.Value = strings.Join(out.Values, ", ")
		}
	}
	return out, true
}

// FormatQueryCondition renders one condition as a clean human-readable chip.
func FormatQueryCondition(c QueryCondition) string {
	norm, ok := c.Normalized()
	if !ok {
		return ""
	}
	switch norm.Op {
	case QueryOpExists:
		return norm.Field + " exists"
	case QueryOpEmpty:
		return norm.Field + " empty"
	case QueryOpIn:
		return fmt.Sprintf("%s in (%s)", norm.Field, strings.Join(norm.EffectiveValues(), ", "))
	default:
		return fmt.Sprintf("%s %s %s", norm.Field, norm.Op, norm.Value)
	}
}

// FormatQuerySummary renders a readable one-line summary of a Query (no raw JSON).
func FormatQuerySummary(q Query) string {
	var parts []string
	if q.Kind != "" {
		parts = append(parts, q.Kind)
	}
	if len(q.Conditions) > 0 {
		joiner := " AND "
		if NormalizeQueryMatch(q.Match) == QueryMatchAny {
			joiner = " OR "
		}
		chips := make([]string, 0, len(q.Conditions))
		for _, c := range q.Conditions {
			if s := FormatQueryCondition(c); s != "" {
				chips = append(chips, s)
			}
		}
		if len(chips) > 0 {
			parts = append(parts, strings.Join(chips, joiner))
		}
	}
	sorts := q.EffectiveSorts()
	if len(sorts) > 0 {
		dir := "asc"
		if sorts[0].Desc {
			dir = "desc"
		}
		parts = append(parts, fmt.Sprintf("sort:%s %s", sorts[0].Field, dir))
	}
	if q.Search != "" {
		parts = append(parts, fmt.Sprintf("search:%q", q.Search))
	}
	if q.Limit > 0 {
		parts = append(parts, fmt.Sprintf("limit:%d", q.Limit))
	}
	if len(parts) == 0 {
		return "all records"
	}
	return strings.Join(parts, " · ")
}

// EffectiveSorts returns Sorts if set, otherwise falls back to SortBy/Desc.
func (q Query) EffectiveSorts() []QuerySort {
	if len(q.Sorts) > 0 {
		out := make([]QuerySort, 0, len(q.Sorts))
		for _, s := range q.Sorts {
			if f := strings.TrimSpace(s.Field); f != "" {
				out = append(out, QuerySort{Field: f, Desc: s.Desc})
			}
		}
		return out
	}
	if f := strings.TrimSpace(q.SortBy); f != "" {
		return []QuerySort{{Field: f, Desc: q.Desc}}
	}
	return nil
}

// MatchesConditions evaluates q.Conditions against rec using q.Match ("and"/"or").
func (q Query) MatchesConditions(rec Record) bool {
	if len(q.Conditions) == 0 {
		return true
	}
	matchAny := NormalizeQueryMatch(q.Match) == QueryMatchAny
	matchedAny := false
	hasValid := false
	for _, raw := range q.Conditions {
		cond, ok := raw.Normalized()
		if !ok {
			continue
		}
		hasValid = true
		hit := MatchQueryCondition(rec, cond)
		if matchAny {
			if hit {
				matchedAny = true
			}
		} else if !hit {
			return false
		}
	}
	if !hasValid {
		return true
	}
	if matchAny {
		return matchedAny
	}
	return true
}

// recordFieldValue reads a core column or JSON property (supporting dotted sub-paths).
func recordFieldValue(rec Record, field string) (any, bool) {
	switch field {
	case "id":
		return rec.ID, rec.ID != ""
	case "kind":
		return rec.Kind, rec.Kind != ""
	case "createdAt":
		if rec.CreatedAt.IsZero() {
			return "", false
		}
		return rec.CreatedAt.UTC().Format(time.RFC3339), true
	case "updatedAt":
		if rec.UpdatedAt.IsZero() {
			return "", false
		}
		return rec.UpdatedAt.UTC().Format(time.RFC3339), true
	}
	if rec.Props == nil {
		return nil, false
	}
	if v, ok := rec.Props[field]; ok {
		return v, true
	}
	if strings.Contains(field, ".") {
		parts := strings.Split(field, ".")
		var cur any = rec.Props
		for _, part := range parts {
			m, ok := cur.(map[string]any)
			if !ok {
				return nil, false
			}
			cur, ok = m[part]
			if !ok {
				return nil, false
			}
		}
		return cur, true
	}
	return nil, false
}

func isEmptyQueryValue(v any, exists bool) bool {
	if !exists || v == nil {
		return true
	}
	switch t := v.(type) {
	case string:
		return strings.TrimSpace(t) == ""
	case []any:
		return len(t) == 0
	case []string:
		return len(t) == 0
	case map[string]any:
		return len(t) == 0
	default:
		return strings.TrimSpace(FormatValue(v)) == ""
	}
}

// QueryNumber reads raw as a finite number. "NaN" and "Inf" are text in a query.
func QueryNumber(raw string) (float64, bool) {
	n, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	return n, err == nil && !math.IsNaN(n) && !math.IsInf(n, 0)
}

func queryValuesEqual(raw any, want string) bool {
	if raw == nil {
		return want == ""
	}
	if b, ok := raw.(bool); ok {
		w := strings.ToLower(strings.TrimSpace(want))
		switch w {
		case "true", "1", "yes", "on":
			return b
		case "false", "0", "no", "off":
			return !b
		}
	}
	got := strings.TrimSpace(FormatValue(raw))
	if strings.EqualFold(got, strings.TrimSpace(want)) {
		return true
	}
	if fa, okA := QueryNumber(got); okA {
		if fb, okB := QueryNumber(want); okB {
			return fa == fb
		}
	}
	return false
}

func queryValueContains(raw any, needle string) bool {
	if raw == nil {
		return false
	}
	needle = strings.ToLower(strings.TrimSpace(needle))
	if needle == "" {
		return true
	}
	switch t := raw.(type) {
	case []string:
		for _, item := range t {
			if strings.Contains(strings.ToLower(item), needle) {
				return true
			}
		}
		return false
	case []any:
		for _, item := range t {
			if strings.Contains(strings.ToLower(FormatValue(item)), needle) {
				return true
			}
		}
		return false
	default:
		return strings.Contains(strings.ToLower(FormatValue(raw)), needle)
	}
}

// CompareQueryValues compares two property values numerically when both parse as numbers,
// otherwise case-insensitively as strings, placing empty values last.
func CompareQueryValues(a, b any) int {
	sa := strings.TrimSpace(FormatValue(a))
	sb := strings.TrimSpace(FormatValue(b))
	if sa == "" && sb == "" {
		return 0
	}
	if sa == "" {
		return 1
	}
	if sb == "" {
		return -1
	}
	if fa, okA := QueryNumber(sa); okA {
		if fb, okB := QueryNumber(sb); okB {
			return cmp.Compare(fa, fb)
		}
	}
	return cmp.Compare(strings.ToLower(sa), strings.ToLower(sb))
}

// MatchQueryCondition evaluates one normalized condition against rec.
func MatchQueryCondition(rec Record, cond QueryCondition) bool {
	raw, exists := recordFieldValue(rec, cond.Field)
	empty := isEmptyQueryValue(raw, exists)
	switch cond.Op {
	case QueryOpExists:
		return !empty
	case QueryOpEmpty:
		return empty
	case QueryOpEq:
		if empty && cond.Value == "" {
			return true
		}
		if empty {
			return false
		}
		return queryValuesEqual(raw, cond.Value)
	case QueryOpNeq:
		if empty {
			return cond.Value != ""
		}
		return !queryValuesEqual(raw, cond.Value)
	case QueryOpContains:
		if empty {
			return false
		}
		return queryValueContains(raw, cond.Value)
	case QueryOpGt:
		if empty {
			return false
		}
		return CompareQueryValues(raw, cond.Value) > 0
	case QueryOpLt:
		if empty {
			return false
		}
		return CompareQueryValues(raw, cond.Value) < 0
	case QueryOpIn:
		if empty {
			return false
		}
		for _, candidate := range cond.EffectiveValues() {
			if queryValuesEqual(raw, candidate) {
				return true
			}
		}
		return false
	default:
		return true
	}
}

// ParseQueryConditions decodes conditions from []QueryCondition, []any, or JSON string.
func ParseQueryConditions(raw any) ([]QueryCondition, error) {
	if raw == nil {
		return nil, nil
	}
	switch v := raw.(type) {
	case []QueryCondition:
		out := make([]QueryCondition, 0, len(v))
		for _, c := range v {
			if norm, ok := c.Normalized(); ok {
				out = append(out, norm)
			}
		}
		return out, nil
	case string:
		s := strings.TrimSpace(v)
		if s == "" {
			return nil, nil
		}
		var list []QueryCondition
		if err := json.Unmarshal([]byte(s), &list); err != nil {
			var single QueryCondition
			if err2 := json.Unmarshal([]byte(s), &single); err2 == nil && single.Field != "" {
				list = []QueryCondition{single}
			} else {
				return nil, fmt.Errorf("invalid conditions JSON: %w", err)
			}
		}
		return ParseQueryConditions(list)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		var list []QueryCondition
		if err := json.Unmarshal(b, &list); err != nil {
			return nil, err
		}
		return ParseQueryConditions(list)
	}
}

// QueryFromRecord reconstructs a Query from a saved `query` record.
func QueryFromRecord(rec Record) Query {
	q := Query{
		Kind:            strings.TrimSpace(rec.StringProp("targetKind")),
		Search:          strings.TrimSpace(rec.StringProp("search")),
		Tag:             strings.TrimSpace(rec.StringProp("tag")),
		Match:           NormalizeQueryMatch(rec.StringProp("match")),
		SortBy:          strings.TrimSpace(rec.StringProp("sortBy")),
		Desc:            strings.EqualFold(strings.TrimSpace(rec.StringProp("sortDir")), "desc"),
		Limit:           rec.IntProp("limit"),
		IncludeArchived: rec.BoolProp("includeArchived"),
	}
	if conds, err := ParseQueryConditions(rec.Props["conditions"]); err == nil && len(conds) > 0 {
		q.Conditions = conds
	}
	return q
}

// QueryRecordProps converts a Query into storable props for a `query` record.
func QueryRecordProps(title, description string, q Query) map[string]any {
	conds := make([]map[string]any, 0, len(q.Conditions))
	for _, raw := range q.Conditions {
		c, ok := raw.Normalized()
		if !ok {
			continue
		}
		item := map[string]any{
			"field": c.Field,
			"op":    c.Op,
		}
		if c.Value != "" {
			item["value"] = c.Value
		}
		if len(c.Values) > 0 {
			item["values"] = c.Values
		}
		conds = append(conds, item)
	}
	sortBy := q.SortBy
	sortDir := "asc"
	if sorts := q.EffectiveSorts(); len(sorts) > 0 {
		sortBy = sorts[0].Field
		if sorts[0].Desc {
			sortDir = "desc"
		}
	} else if q.Desc {
		sortDir = "desc"
	}
	if title == "" {
		title = FormatQuerySummary(q)
	}
	props := map[string]any{
		"title":           title,
		"targetKind":      q.Kind,
		"match":           NormalizeQueryMatch(q.Match),
		"conditions":      conds,
		"sortBy":          sortBy,
		"sortDir":         sortDir,
		"search":          q.Search,
		"tag":             q.Tag,
		"includeArchived": q.IncludeArchived,
		"description":     description,
	}
	if q.Limit > 0 {
		props["limit"] = q.Limit
	}
	return props
}

// QueryConditionSummary formats a list of conditions cleanly without raw JSON.
func QueryConditionSummary(raw any) string {
	conds, err := ParseQueryConditions(raw)
	if err != nil || len(conds) == 0 {
		return ""
	}
	parts := make([]string, 0, len(conds))
	for _, c := range conds {
		if s := FormatQueryCondition(c); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, "; ")
}

// CompareRecordsByQuerySorts orders records by q.EffectiveSorts().
func CompareRecordsByQuerySorts(a, b Record, sorts []QuerySort) int {
	for _, s := range sorts {
		va, _ := recordFieldValue(a, s.Field)
		vb, _ := recordFieldValue(b, s.Field)
		c := CompareQueryValues(va, vb)
		if c != 0 {
			if s.Desc {
				return -c
			}
			return c
		}
	}
	return 0
}

// ConditionsMentionField reports whether any condition references field.
func ConditionsMentionField(conds []QueryCondition, field string) bool {
	return slices.ContainsFunc(conds, func(c QueryCondition) bool {
		return strings.EqualFold(strings.TrimSpace(c.Field), field)
	})
}
