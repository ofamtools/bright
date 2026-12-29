package checklists

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

const untitledChecklistLabel = "Untitled checklist"

// DefaultStates returns the default ordered state list for a checklist.
func DefaultStates() []string { return []string{"open", "done"} }

// ChecklistTitle returns a human-readable title for a checklist, displaying
// "Untitled checklist" when unnamed (never a raw internal ID).
func ChecklistTitle(rec domain.Record) string {
	if t := strings.TrimSpace(rec.StringProp("title")); t != "" {
		return t
	}
	return untitledChecklistLabel
}

// IsChecklistUnnamed reports whether a checklist has no explicit name yet.
func IsChecklistUnnamed(rec domain.Record) bool {
	return strings.TrimSpace(rec.StringProp("title")) == ""
}

// ItemTitle returns the full human-readable text of a checklist item.
func ItemTitle(rec domain.Record) string {
	if b := strings.TrimSpace(rec.TaskBody()); b != "" {
		return b
	}
	if t := strings.TrimSpace(rec.StringProp("title")); t != "" {
		return t
	}
	return "Untitled item"
}

// ParseStates extracts the ordered custom states defined on a checklist record,
// falling back to ["open", "done"] when unset or empty.
func ParseStates(rec domain.Record) []string {
	raw, ok := rec.Props["states"]
	if !ok || raw == nil {
		return DefaultStates()
	}
	var candidates []string
	switch v := raw.(type) {
	case []string:
		candidates = v
	case []any:
		candidates = make([]string, 0, len(v))
		for _, elem := range v {
			if s := strings.TrimSpace(domain.FormatValue(elem)); s != "" {
				candidates = append(candidates, s)
			}
		}
	case string:
		candidates = splitStatesString(v)
	default:
		candidates = splitStatesString(domain.FormatValue(v))
	}
	out := normalizeStates(candidates)
	if len(out) == 0 {
		return DefaultStates()
	}
	return out
}

// ParseStatesInput parses a user-edited state list string (comma-, semicolon-,
// or arrow-separated) into deduplicated ordered state names.
func ParseStatesInput(raw string) []string {
	return normalizeStates(splitStatesString(raw))
}

// FormatStatesInput formats a checklist's states for inline editing without raw JSON.
func FormatStatesInput(states []string) string {
	if len(states) == 0 {
		states = DefaultStates()
	}
	return strings.Join(states, ", ")
}

func splitStatesString(raw string) []string {
	s := strings.NewReplacer("->", ",", "→", ",", ";", ",", "|", ",").Replace(raw)
	return strings.Split(s, ",")
}

func normalizeStates(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, part := range in {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, name)
	}
	return out
}

// EffectiveState resolves an item's current state against its parent checklist's states.
func EffectiveState(item domain.Record, states []string) string {
	if len(states) == 0 {
		states = DefaultStates()
	}
	if s := strings.TrimSpace(item.StringProp("state")); s != "" {
		return s
	}
	return states[0]
}

// StateIndex returns the 0-based index of state inside states (case-insensitive), or -1.
func StateIndex(state string, states []string) int {
	want := strings.ToLower(strings.TrimSpace(state))
	for i, st := range states {
		if strings.ToLower(strings.TrimSpace(st)) == want {
			return i
		}
	}
	return -1
}

// NextState steps from current by delta through states, wrapping cleanly.
func NextState(current string, states []string, delta int) string {
	if len(states) == 0 {
		states = DefaultStates()
	}
	n := len(states)
	idx := StateIndex(current, states)
	if idx < 0 {
		if delta < 0 {
			return states[n-1]
		}
		return states[0]
	}
	next := ((idx+delta)%n + n) % n
	return states[next]
}

// IsFinalState reports whether state is the terminal state of states.
func IsFinalState(state string, states []string) bool {
	if len(states) == 0 {
		states = DefaultStates()
	}
	idx := StateIndex(state, states)
	if len(states) == 1 {
		return idx == 0
	}
	return idx == len(states)-1
}

// HasCustomStates reports whether states differs from the default ["open", "done"].
func HasCustomStates(states []string) bool {
	if len(states) != 2 {
		return true
	}
	return !strings.EqualFold(states[0], "open") || !strings.EqualFold(states[1], "done")
}

// StateGlyph is the mark of a state, and StateColorName its semantic palette token (never
// "focus"). Both go by the position of the state in the ordered states of its checklist.
func StateGlyph(state string, states []string) string {
	glyph, _ := stateLook(state, states)
	return glyph
}

func StateColorName(state string, states []string) string {
	_, tone := stateLook(state, states)
	return tone
}

func stateLook(state string, states []string) (glyph, tone string) {
	idx := StateIndex(state, states)
	switch {
	case IsFinalState(state, states):
		return "☑", "emerald"
	case idx == 0:
		return "☐", "muted"
	case idx < 0:
		return "◇", "amber"
	}
	for _, word := range []string{"block", "wait", "hold", "fail", "reject", "cancel", "stuck", "error"} {
		if strings.Contains(strings.ToLower(state), word) {
			return "◈", "rose"
		}
	}
	slot := (idx - 1) % 4
	return []string{"◐", "◑", "◈", "◇"}[slot], []string{"cyan", "amber", "violet", "blue"}[slot]
}

// byOrder sorts by order, then creation time, then ID.
func byOrder(a, b domain.Record) int {
	return cmp.Or(cmp.Compare(a.IntProp("order"), b.IntProp("order")), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
}

// childrenOf groups items by the item that they are in, in the order of items.
func childrenOf(items []domain.Record) map[string][]domain.Record {
	children := make(map[string][]domain.Record, len(items))
	for _, it := range items {
		if pid := parentID(it); pid != "" && pid != it.ID {
			children[pid] = append(children[pid], it)
		}
	}
	return children
}

// orderItemTree orders a checklist's items in depth-first tree order by parentId and order.
func orderItemTree(items []domain.Record) []domain.Record {
	sorted := slices.SortedStableFunc(slices.Values(items), byOrder)
	children, byID := childrenOf(sorted), recordsByID(items)
	out, visited := make([]domain.Record, 0, len(items)), make(map[string]bool, len(items))
	var walk func(rec domain.Record)
	walk = func(rec domain.Record) {
		if visited[rec.ID] {
			return
		}
		visited[rec.ID] = true
		out = append(out, rec)
		for _, ch := range children[rec.ID] {
			walk(ch)
		}
	}
	for _, it := range sorted {
		if _, inside := byID[parentID(it)]; !inside || parentID(it) == "" || parentID(it) == it.ID {
			walk(it)
		}
	}
	for _, it := range items { // those that are in each other, so that nothing is ever lost
		walk(it)
	}
	return out
}

func recordsByID(items []domain.Record) map[string]domain.Record {
	out := make(map[string]domain.Record, len(items))
	for _, it := range items {
		out[it.ID] = it
	}
	return out
}

// itemDepth computes an item's 1-based visual nesting depth from its parent chain
// (falling back to its stored level property, clamped to [1, 8]).
func itemDepth(rec domain.Record, byID map[string]domain.Record) int {
	depth := 1
	seen := map[string]bool{rec.ID: true}
	pid := strings.TrimSpace(rec.StringProp("parentId"))
	for pid != "" && depth < 8 {
		if seen[pid] {
			break
		}
		parent, ok := byID[pid]
		if !ok {
			break
		}
		seen[pid] = true
		depth++
		pid = strings.TrimSpace(parent.StringProp("parentId"))
	}
	if depth == 1 && rec.IntProp("level") > 1 && strings.TrimSpace(rec.StringProp("parentId")) != "" {
		return min(8, rec.IntProp("level"))
	}
	return depth
}
