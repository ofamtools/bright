// Package checklisttree is the single source of truth for checklist state parsing,
// tree ordering, done-at-bottom grouping, spacer handling, gutter styling, and progress
// calculation shared by the Checklists page and the Dashboard Checklists box.
package checklisttree

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// UntitledLabel is the human-readable title shown for a checklist without an explicit name.
const UntitledLabel = "Untitled checklist"

// Node is one item placed inside its checklist tree. Kept as a pure methodless value DTO.
type Node struct {
	Rec    domain.Record
	Under  int // 1-based parent index in the slice; 0 for roots
	Root   int // 1-based root index in the slice
	Chain  int
	Depth  int // 0..7
	Nested int // total descendant count
	State  string
	Final  bool
	Blank  bool
	Over   bool // this node and all descendants are final and non-blank
}

// DefaultStates returns the default ordered state list for a checklist.
func DefaultStates() []string { return []string{"open", "done"} }

// ChecklistTitle returns a human-readable title for a checklist, displaying
// UntitledLabel when unnamed (never a raw internal ID).
func ChecklistTitle(rec domain.Record) string {
	if t := strings.TrimSpace(rec.StringProp("title")); t != "" {
		return t
	}
	return UntitledLabel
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
	parsed := domain.ParseListStates(raw)
	out := normalizeStates(domain.ListStateNames(parsed))
	if len(out) == 0 {
		return DefaultStates()
	}
	return out
}

// ParseStatesFor extracts the ordered states for a checklist record, falling back to
// the 5 standard task states for the default Tasks checklist when states are unset.
func ParseStatesFor(rec domain.Record) []string {
	if raw, ok := rec.Props["states"]; !ok || raw == nil {
		if rec.ID == domain.DefaultTasksChecklistID {
			return domain.ListStateNames(domain.DefaultTaskStates())
		}
		return DefaultStates()
	}
	return ParseStates(rec)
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

// EffectiveState resolves a checklist item's current state against its parent checklist's states.
func EffectiveState(item domain.Record, states []string) string {
	if len(states) == 0 {
		states = DefaultStates()
	}
	if s := strings.TrimSpace(item.StringProp("state")); s != "" {
		return s
	}
	return states[0]
}

// EffectiveRecordState resolves either a checklist_item's state or a task's status against states.
func EffectiveRecordState(rec domain.Record, states []string) string {
	if len(states) == 0 {
		states = DefaultStates()
	}
	if rec.Kind == "task" {
		if s := strings.TrimSpace(rec.StringProp("status")); s != "" {
			return s
		}
		return states[0]
	}
	return EffectiveState(rec, states)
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

// IsRecordFinal reports whether rec's state is terminal for its checklist.
func IsRecordFinal(rec domain.Record, state string, states []string) bool {
	if rec.Kind == "task" {
		switch strings.ToLower(strings.TrimSpace(state)) {
		case "done", "cancelled", "canceled":
			return true
		}
	}
	return IsFinalState(state, states)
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

// StateColorName returns the semantic color token (never "focus") for state within states.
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

// GutterBar returns the vertical gutter accent glyph and semantic color token for a checklist row.
func GutterBar(state string, states []string, final bool) (bar, tone string) {
	tone = StateColorName(state, states)
	first := !final && StateIndex(state, states) == 0
	switch {
	case final:
		return "▏", "muted"
	case tone == "rose":
		return "┃", "rose"
	case first:
		return "▏", "slate"
	default:
		return "▎", tone
	}
}

// StatePill returns the "[state]" suffix pill when a checklist item should display its state name.
func StatePill(state string, states []string, final, keepSpacers, blank bool) string {
	if keepSpacers && blank {
		return ""
	}
	if HasCustomStates(states) || (!final && !strings.EqualFold(state, "open")) {
		return "[" + state + "]"
	}
	return ""
}

// DoneDividerLabel formats the completed-trees section heading (e.g. "Done (3)").
func DoneDividerLabel(states []string, doneTrees int) string {
	if len(states) == 0 {
		states = DefaultStates()
	}
	final := states[len(states)-1]
	r := []rune(final)
	if len(r) == 0 {
		return fmt.Sprintf("Done (%d)", doneTrees)
	}
	return fmt.Sprintf("%s (%d)", strings.ToUpper(string(r[:1]))+string(r[1:]), doneTrees)
}

// ParentID returns the trimmed parentId property of a checklist item or task.
func ParentID(rec domain.Record) string { return strings.TrimSpace(rec.StringProp("parentId")) }

// IsBlank reports whether a checklist item is an empty spacer row.
func IsBlank(rec domain.Record) bool {
	return strings.TrimSpace(rec.StringProp("title")) == "" && strings.TrimSpace(rec.StringProp("body")) == ""
}

// ByOrder sorts items by order, then creation time, then ID.
func ByOrder(a, b domain.Record) int {
	return cmp.Or(cmp.Compare(a.IntProp("order"), b.IntProp("order")), a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.ID, b.ID))
}

// ChildrenOf groups items by their parentId, preserving slice order.
func ChildrenOf(items []domain.Record) map[string][]domain.Record {
	children := make(map[string][]domain.Record, len(items))
	for _, it := range items {
		if pid := ParentID(it); pid != "" && pid != it.ID {
			children[pid] = append(children[pid], it)
		}
	}
	return children
}

// RecordsByID indexes items by ID.
func RecordsByID(items []domain.Record) map[string]domain.Record {
	out := make(map[string]domain.Record, len(items))
	for _, it := range items {
		out[it.ID] = it
	}
	return out
}

// OrderItemTree orders a checklist's items in depth-first tree order by parentId and ByOrder.
func OrderItemTree(items []domain.Record) []domain.Record {
	sorted := slices.SortedStableFunc(slices.Values(items), ByOrder)
	children, byID := ChildrenOf(sorted), RecordsByID(items)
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
		if _, inside := byID[ParentID(it)]; !inside || ParentID(it) == "" || ParentID(it) == it.ID {
			walk(it)
		}
	}
	for _, it := range items { // cycle fallback so no item is ever lost
		walk(it)
	}
	return out
}

// ItemDepth computes an item's 1-based visual nesting depth from its parent chain
// (falling back to its stored level property, clamped to [1, 8]).
func ItemDepth(rec domain.Record, byID map[string]domain.Record) int {
	depth := 1
	seen := map[string]bool{rec.ID: true}
	pid := ParentID(rec)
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
		pid = ParentID(parent)
	}
	if depth == 1 && rec.IntProp("level") > 1 && ParentID(rec) != "" {
		return min(8, rec.IntProp("level"))
	}
	return depth
}

// BuildTree computes tree hierarchy, descendant counts, and optional done-at-bottom ordering
// over a depth-first ordered slice of checklist items/tasks.
func BuildTree(ordered []domain.Record, states []string, doneBottom bool) (nodes []Node, doneFrom int, doneTrees int) {
	if len(states) == 0 {
		states = DefaultStates()
	}
	nodes = make([]Node, len(ordered))
	at := make(map[string]int, len(ordered))
	for i, rec := range ordered {
		st := EffectiveRecordState(rec, states)
		blank := IsBlank(rec)
		final := IsRecordFinal(rec, st, states)
		n := Node{Rec: rec, Root: i + 1, State: st, Blank: blank, Final: final, Over: final && !blank}
		if pid := ParentID(rec); pid != "" {
			if up, ok := at[pid]; ok {
				n.Under, n.Root, n.Chain = up+1, nodes[up].Root, nodes[up].Chain+1
				n.Depth = min(7, n.Chain)
			} else {
				n.Depth = max(0, min(7, rec.IntProp("level")-1))
			}
		}
		nodes[i], at[rec.ID] = n, i
	}
	for _, n := range slices.Backward(nodes) {
		if n.Under > 0 {
			up := &nodes[n.Under-1]
			cur := nodes[at[n.Rec.ID]]
			up.Nested += cur.Nested + 1
			up.Over = up.Over && cur.Over
		}
	}
	if !doneBottom {
		return nodes, 0, 0
	}
	var order, done []int
	for i, n := range nodes {
		if !nodes[n.Root-1].Over {
			order = append(order, i)
			continue
		}
		done = append(done, i)
		if n.Root == i+1 {
			doneTrees++
		}
	}
	if len(order) > 0 && len(done) > 0 {
		doneFrom = len(order)
	}
	moved, out := make([]int, len(nodes)+1), make([]Node, len(nodes))
	for to, from := range append(order, done...) {
		moved[from+1], out[to] = to+1, nodes[from]
	}
	for i := range out {
		out[i].Under, out[i].Root = moved[out[i].Under], moved[out[i].Root]
	}
	return out, doneFrom, doneTrees
}

// Progress counts done and total items in items, excluding blank spacers when keepSpacers is true.
func Progress(items []domain.Record, states []string, keepSpacers bool) (done, total int) {
	if len(states) == 0 {
		states = DefaultStates()
	}
	for _, it := range items {
		if keepSpacers && IsBlank(it) {
			continue
		}
		total++
		if IsRecordFinal(it, EffectiveRecordState(it, states), states) {
			done++
		}
	}
	return done, total
}
