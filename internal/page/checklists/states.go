package checklists

import (
	"cmp"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"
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

// StateVisual computes the glyph, semantic color (never pal.Focus), and boundary flags
// for a state based on its position in the checklist's ordered custom states.
func StateVisual(state string, states []string, pal render.Palette) (glyph string, col vt.Color, isFinal bool, isFirst bool) {
	if len(states) == 0 {
		states = DefaultStates()
	}
	idx := StateIndex(state, states)
	if idx == 0 && len(states) > 1 {
		return "☐", pal.Muted, false, true
	}
	if (len(states) == 1 && idx == 0) || (len(states) > 1 && idx == len(states)-1) {
		return "☑", pal.Emerald, true, false
	}
	if idx < 0 {
		return "◇", pal.Amber, false, false
	}
	lower := strings.ToLower(strings.TrimSpace(state))
	for _, kw := range []string{"block", "wait", "hold", "fail", "reject", "cancel", "stuck", "error"} {
		if strings.Contains(lower, kw) {
			return "◈", pal.Rose, false, false
		}
	}
	glyphs := []string{"◐", "◑", "◈", "◇"}
	colors := []vt.Color{pal.Cyan, pal.Amber, pal.Violet, pal.Blue}
	slot := (idx - 1) % len(glyphs)
	return glyphs[slot], colors[slot], false, false
}

// StateColorName returns the semantic palette token name for pickers (never "focus").
func StateColorName(state string, states []string) string {
	if len(states) == 0 {
		states = DefaultStates()
	}
	idx := StateIndex(state, states)
	if idx == 0 && len(states) > 1 {
		return "muted"
	}
	if (len(states) == 1 && idx == 0) || (len(states) > 1 && idx == len(states)-1) {
		return "emerald"
	}
	if idx < 0 {
		return "amber"
	}
	lower := strings.ToLower(strings.TrimSpace(state))
	for _, kw := range []string{"block", "wait", "hold", "fail", "reject", "cancel", "stuck", "error"} {
		if strings.Contains(lower, kw) {
			return "rose"
		}
	}
	names := []string{"cyan", "amber", "violet", "blue"}
	return names[(idx-1)%len(names)]
}

// orderChecklists sorts checklists deterministically by order, then creation time, then ID.
func orderChecklists(lists []domain.Record) []domain.Record {
	out := slices.Clone(lists)
	slices.SortStableFunc(out, func(a, b domain.Record) int {
		if c := cmp.Compare(a.IntProp("order"), b.IntProp("order")); c != 0 {
			return c
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			if a.CreatedAt.Before(b.CreatedAt) {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// orderItemTree orders a checklist's items in depth-first tree order by parentId and order.
func orderItemTree(items []domain.Record) []domain.Record {
	if len(items) <= 1 {
		return slices.Clone(items)
	}
	byID := make(map[string]domain.Record, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	children := make(map[string][]domain.Record, len(items))
	var roots []domain.Record
	for _, it := range items {
		pid := strings.TrimSpace(it.StringProp("parentId"))
		if pid != "" && pid != it.ID {
			if _, exists := byID[pid]; exists {
				children[pid] = append(children[pid], it)
				continue
			}
		}
		roots = append(roots, it)
	}
	sortSiblings := func(list []domain.Record) {
		slices.SortStableFunc(list, func(a, b domain.Record) int {
			if c := cmp.Compare(a.IntProp("order"), b.IntProp("order")); c != 0 {
				return c
			}
			if !a.CreatedAt.Equal(b.CreatedAt) {
				if a.CreatedAt.Before(b.CreatedAt) {
					return -1
				}
				return 1
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}
	sortSiblings(roots)
	for pid := range children {
		sortSiblings(children[pid])
	}
	out := make([]domain.Record, 0, len(items))
	visited := make(map[string]bool, len(items))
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
	for _, r := range roots {
		walk(r)
	}
	// Append any cyclic orphans safely so nothing is ever lost.
	for _, it := range items {
		if !visited[it.ID] {
			walk(it)
		}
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
