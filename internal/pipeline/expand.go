package pipeline

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"strconv"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
)

// Scope holds the typed variable roots available during unified step expansion:
//   - $args   — caller arguments passed to the composed verb or pipeline run
//   - $task   — bound task record or TaskManifest
//   - $last   — structured result (or string output) from the previous step
//   - $record — primary target record being acted upon
//   - $focus  — currently focused record or UI focus context
//   - Legacy  — optional {{key}} replacements for backward-compatible pipeline templates
//   - Values  — what the run was started with, as {{name}}
//   - Results — what its steps gave back, as {{stepId.field}}
type Scope struct {
	Args       map[string]any
	Task       any
	Last       any
	LastOutput string
	Record     any
	Focus      any
	Legacy     map[string]string
	Values     map[string]any
	Results    map[string]*StepGave
	careful    bool
}

var knownRoots = map[string]bool{
	"args":   true,
	"task":   true,
	"last":   true,
	"record": true,
	"focus":  true,
}

// ExpandArgs returns a new argument map with every value expanded against scope.
// Whole-value typed references (e.g. "$args.count", "$last.id", "$args.tags")
// preserve their exact Go types. Unresolved whole-value references to known roots
// are omitted so downstream param defaults can apply cleanly.
func ExpandArgs(args map[string]any, scope Scope) map[string]any {
	if len(args) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		if sv, ok := v.(string); ok {
			if root, path, exact := parseExactVarRef(sv); exact {
				if val, found := resolveRootPath(scope, root, path); found {
					out[k] = cloneExpanded(val)
				}
				continue
			}
		}
		out[k] = ExpandValue(v, scope)
	}
	return out
}

// ExpandValue recursively expands typed $-variables and legacy {{...}} templates
// within strings, maps, and slices while preserving non-string values intact.
func ExpandValue(v any, scope Scope) any {
	switch t := v.(type) {
	case nil:
		return nil
	case string:
		if root, path, exact := parseExactVarRef(t); exact {
			if val, ok := resolveRootPath(scope, root, path); ok {
				return cloneExpanded(val)
			}
			return nil
		}
		if val, ok := scope.whole(t); ok {
			return val
		}
		return scope.fillText(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, mv := range t {
			if sv, ok := mv.(string); ok {
				if root, path, exact := parseExactVarRef(sv); exact {
					if val, found := resolveRootPath(scope, root, path); found {
						out[k] = cloneExpanded(val)
					}
					continue
				}
			}
			out[k] = ExpandValue(mv, scope)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, elem := range t {
			out[i] = ExpandValue(elem, scope)
		}
		return out
	case []string:
		out := make([]string, len(t))
		for i, elem := range t {
			out[i] = scope.fillText(elem)
		}
		return out
	default:
		return v
	}
}

// ExpandString interpolates legacy {{key}} placeholders and typed $args/$task/$last/$record/$focus
// expressions (both $root.a.b and ${root.a.b}) into a string. Unknown shell variables such as
// $HOME or $BRIGHT_RUN_ID are preserved verbatim, and $$ escapes a literal '$'.
func ExpandString(s string, scope Scope) string {
	if s == "" {
		return ""
	}
	if len(scope.Legacy) > 0 && strings.Contains(s, "{{") {
		pairs := make([]string, 0, len(scope.Legacy)*2)
		for k, v := range scope.Legacy {
			pairs = append(pairs, "{{"+k+"}}", v)
		}
		s = strings.NewReplacer(pairs...).Replace(s)
	}
	if !strings.ContainsRune(s, '$') {
		return s
	}

	var b strings.Builder
	b.Grow(len(s))
	eachRef(s, func(lit string) { b.WriteString(lit) }, func(root string, path []string) {
		if val, found := resolveRootPath(scope, root, path); found {
			b.WriteString(formatExpandedString(val))
		}
	})
	return b.String()
}

// eachRef cuts s at its $root.path and ${root.path} expressions, and turns "$$" into "$".
func eachRef(s string, literal func(string), ref func(root string, path []string)) {
	for i := 0; i < len(s); {
		if s[i] != '$' {
			next := strings.IndexByte(s[i:], '$')
			if next < 0 {
				next = len(s) - i
			}
			literal(s[i : i+next])
			i += next
			continue
		}
		// Escaped literal "$$" -> "$"
		if i+1 < len(s) && s[i+1] == '$' {
			literal("$")
			i += 2
			continue
		}
		// Braced form: ${root} or ${root.a.b}
		if i+1 < len(s) && s[i+1] == '{' {
			if closeIdx := strings.IndexByte(s[i+2:], '}'); closeIdx >= 0 {
				if root, path, ok := splitVarExpr(s[i+2:i+2+closeIdx], true); ok {
					ref(root, path)
					i = i + 2 + closeIdx + 1
					continue
				}
			}
			literal("$")
			i++
			continue
		}
		// Unbraced form: $root or $root.a.b
		if root, path, consumed, ok := scanBareVarExpr(s[i+1:]); ok {
			ref(root, path)
			i += 1 + consumed
			continue
		}
		literal("$")
		i++
	}
}

// ExpandStep returns a copy of step with Command, Prompt, Expect, Action, PaneID, and Args
// expanded against scope. It fails when a step needs what is not there, and when a value would
// stand where a shell reads it as code.
func ExpandStep(step StepSpec, scope Scope) (StepSpec, error) {
	if err := scope.check(step); err != nil {
		return step, err
	}
	out := step
	var err error
	if out.Command, out.ValueEnv, err = scope.fillCommand(step.Command); err != nil {
		return step, err
	}
	out.Prompt = scope.fillText(step.Prompt)
	out.Expect = scope.fillText(step.Expect)
	out.PaneID = scope.fillText(step.PaneID)
	out.Action = ExpandString(step.Action, scope) // a value of the run does not choose what is done
	if len(step.Args) > 0 {
		out.Args = ExpandArgs(step.Args, scope)
	}
	return out, nil
}

// HasVarRef reports whether v (or any nested map/slice entry) contains a reference
// to $args, $task, $last, $record, $focus, or a legacy {{...}} template token.
func HasVarRef(v any) bool {
	switch t := v.(type) {
	case string:
		if strings.Contains(t, "{{") && strings.Contains(t, "}}") {
			return true
		}
		for i := 0; i < len(t); i++ {
			if t[i] != '$' {
				continue
			}
			if i+1 < len(t) && t[i+1] == '$' {
				i++
				continue
			}
			if i+1 < len(t) && t[i+1] == '{' {
				if closeIdx := strings.IndexByte(t[i+2:], '}'); closeIdx >= 0 {
					if _, _, ok := splitVarExpr(t[i+2:i+2+closeIdx], true); ok {
						return true
					}
				}
				continue
			}
			if _, _, _, ok := scanBareVarExpr(t[i+1:]); ok {
				return true
			}
		}
		return false
	case map[string]any:
		for _, mv := range t {
			if HasVarRef(mv) {
				return true
			}
		}
	case []any:
		for _, elem := range t {
			if HasVarRef(elem) {
				return true
			}
		}
	case []string:
		for _, elem := range t {
			if HasVarRef(elem) {
				return true
			}
		}
	}
	return false
}

func parseExactVarRef(s string) (root string, path []string, ok bool) {
	if len(s) < 2 || s[0] != '$' {
		return "", nil, false
	}
	if s[1] == '$' {
		return "", nil, false
	}
	if s[1] == '{' {
		if !strings.HasSuffix(s, "}") {
			return "", nil, false
		}
		inner := s[2 : len(s)-1]
		if strings.ContainsAny(inner, "{}") {
			return "", nil, false
		}
		return splitVarExpr(inner, true)
	}
	root, path, consumed, matched := scanBareVarExpr(s[1:])
	if !matched || 1+consumed != len(s) {
		return "", nil, false
	}
	return root, path, true
}

func splitVarExpr(expr string, allowHyphen bool) (string, []string, bool) {
	if expr == "" {
		return "", nil, false
	}
	parts := strings.Split(expr, ".")
	root := parts[0]
	if !knownRoots[root] {
		return "", nil, false
	}
	for _, seg := range parts[1:] {
		if !isValidSegment(seg, allowHyphen) {
			return "", nil, false
		}
	}
	return root, parts[1:], true
}

func scanBareVarExpr(rest string) (root string, path []string, consumed int, ok bool) {
	// Read identifier for root.
	end := 0
	for end < len(rest) && isIdentByte(rest[end]) {
		end++
	}
	if end == 0 {
		return "", nil, 0, false
	}
	root = rest[:end]
	if !knownRoots[root] {
		return "", nil, 0, false
	}
	pos := end
	for pos < len(rest) && rest[pos] == '.' {
		segStart := pos + 1
		segEnd := segStart
		for segEnd < len(rest) && isIdentByte(rest[segEnd]) {
			segEnd++
		}
		if segEnd == segStart {
			// Trailing dot is literal punctuation, not part of the variable path.
			break
		}
		path = append(path, rest[segStart:segEnd])
		pos = segEnd
	}
	return root, path, pos, true
}

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}

func isValidSegment(seg string, allowHyphen bool) bool {
	if seg == "" {
		return false
	}
	for _, r := range seg {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' {
			continue
		}
		if allowHyphen && r == '-' {
			continue
		}
		return false
	}
	return true
}

func resolveRootPath(scope Scope, root string, path []string) (any, bool) {
	var cur any
	switch root {
	case "args":
		if scope.Args == nil {
			return nil, false
		}
		cur = scope.Args
	case "task":
		if scope.Task == nil {
			return nil, false
		}
		cur = scope.Task
	case "record":
		if scope.Record == nil {
			return nil, false
		}
		cur = scope.Record
	case "focus":
		if scope.Focus == nil {
			return nil, false
		}
		cur = scope.Focus
	case "last":
		if len(path) == 0 {
			if scope.Last != nil {
				return scope.Last, true
			}
			if scope.LastOutput != "" {
				return scope.LastOutput, true
			}
			return nil, false
		}
		// Try direct traversal on structured Last first.
		if scope.Last != nil {
			if v, ok := traversePath(scope.Last, path); ok {
				return v, true
			}
		}
		// Convenience aliases on $last: $last.output, $last.message, $last.data.*
		switch path[0] {
		case "output", "message":
			if len(path) == 1 {
				if scope.LastOutput != "" {
					return scope.LastOutput, true
				}
				if scope.Last != nil {
					return formatExpandedString(scope.Last), true
				}
				return nil, false
			}
		case "data":
			if scope.Last != nil {
				if len(path) == 1 {
					return scope.Last, true
				}
				return traversePath(scope.Last, path[1:])
			}
		}
		return nil, false
	default:
		return nil, false
	}

	if len(path) == 0 {
		return cur, true
	}
	return traversePath(cur, path)
}

func traversePath(cur any, path []string) (any, bool) {
	for _, seg := range path {
		next, ok := lookupField(cur, seg)
		if !ok {
			return nil, false
		}
		cur = next
	}
	return cur, true
}

func lookupField(cur any, seg string) (any, bool) {
	if cur == nil {
		return nil, false
	}
	switch v := cur.(type) {
	case domain.Record:
		return lookupRecordField(v, seg)
	case *domain.Record:
		if v == nil {
			return nil, false
		}
		return lookupRecordField(*v, seg)
	case map[string]any:
		val, ok := v[seg]
		if props, isRecord := v["props"].(map[string]any); !ok && isRecord { // a record that was saved as JSON
			raw, err := json.Marshal(v)
			var rec domain.Record
			if err == nil && json.Unmarshal(raw, &rec) == nil {
				return lookupRecordField(rec, seg)
			}
			val, ok = props[seg]
		}
		return val, ok
	case map[string]string:
		val, ok := v[seg]
		return val, ok
	case string:
		trimmed := strings.TrimSpace(v)
		if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
			var decoded any
			if err := json.Unmarshal([]byte(trimmed), &decoded); err == nil {
				return lookupField(decoded, seg)
			}
		}
		return nil, false
	}

	rv := reflect.ValueOf(cur)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, false
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		idx, err := strconv.Atoi(seg)
		if err != nil || idx < 0 || idx >= rv.Len() {
			return nil, false
		}
		return rv.Index(idx).Interface(), true
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return nil, false
		}
		mv := rv.MapIndex(reflect.ValueOf(seg))
		if !mv.IsValid() {
			return nil, false
		}
		return mv.Interface(), true
	case reflect.Struct:
		return lookupStructField(rv, seg)
	}
	return nil, false
}

func lookupRecordField(rec domain.Record, seg string) (any, bool) {
	switch seg {
	case "props":
		if rec.Props == nil {
			return map[string]any{}, true
		}
		return rec.Props, true
	case "ref":
		return rec.Ref().String(), true
	case "title":
		if rec.Props != nil {
			if raw, ok := rec.Props["title"]; ok && raw != nil && fmt.Sprint(raw) != "" {
				return raw, true
			}
		}
		return rec.Title(), true
	}
	if v, ok := rec.Prop(seg); ok {
		return v, true
	}
	return nil, false
}

func lookupStructField(rv reflect.Value, seg string) (any, bool) {
	rt := rv.Type()
	// First pass: exact JSON tag name match, or direct struct field name match.
	var propsField reflect.Value
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get("json")
		tagName, _, _ := strings.Cut(tag, ",")
		if tagName == "props" || f.Name == "Props" {
			propsField = rv.Field(i)
		}
		if (tagName != "" && tagName != "-" && tagName == seg) || f.Name == seg || strings.EqualFold(f.Name, seg) {
			return rv.Field(i).Interface(), true
		}
	}
	// Fallback: check nested Props map (e.g. TaskManifest.Props or TaskSubtaskEntry.Props).
	if propsField.IsValid() && propsField.Kind() == reflect.Map && propsField.Type().Key().Kind() == reflect.String {
		if mv := propsField.MapIndex(reflect.ValueOf(seg)); mv.IsValid() {
			return mv.Interface(), true
		}
	}
	return nil, false
}

func formatExpandedString(val any) string {
	if val == nil {
		return ""
	}
	switch t := val.(type) {
	case string:
		return t
	case domain.Record:
		if b, err := json.Marshal(t); err == nil {
			return string(b)
		}
		return t.Ref().String()
	case domain.Ref:
		return t.String()
	case []string:
		return strings.Join(t, ", ")
	case map[string]any, []any:
		if b, err := json.Marshal(t); err == nil {
			return string(b)
		}
	}
	return domain.FormatValue(val)
}

func cloneExpanded(val any) any {
	switch t := val.(type) {
	case domain.Record:
		return t.Clone()
	case map[string]any:
		cp := make(map[string]any, len(t))
		for k, v := range t {
			cp[k] = cloneExpanded(v)
		}
		return cp
	case []any:
		cp := make([]any, len(t))
		for i, v := range t {
			cp[i] = cloneExpanded(v)
		}
		return cp
	case []string:
		cp := make([]string, len(t))
		copy(cp, t)
		return cp
	default:
		return val
	}
}

func cloneScopeArgs(src map[string]any) map[string]any {
	if len(src) == 0 {
		return map[string]any{}
	}
	cp := make(map[string]any, len(src))
	maps.Copy(cp, src)
	return cp
}
