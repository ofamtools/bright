package domain

import (
	"encoding/json"
	"strings"
)

// DefaultTasksChecklistID is the ID of the built-in default Tasks checklist record.
// Tasks without an explicit checklistId resolve to this list.
const DefaultTasksChecklistID = "list-tasks"

// ListState describes one ordered status/state in a task or checklist list.
// Kept as a pure methodless value DTO so it stays JSON-friendly and safe across packages.
type ListState struct {
	Name     string `json:"name"`
	Icon     string `json:"icon,omitempty"`
	Color    string `json:"color,omitempty"`
	Terminal bool   `json:"terminal,omitempty"`
}

// DefaultTaskStates returns the 5 standard Mabuchii task states in canonical order.
func DefaultTaskStates() []ListState {
	return []ListState{
		{Name: "todo", Icon: "○", Color: "violet", Terminal: false},
		{Name: "in_progress", Icon: "●", Color: "blue", Terminal: false},
		{Name: "review", Icon: "◉", Color: "cyan", Terminal: false},
		{Name: "blocked", Icon: "✗", Color: "rose", Terminal: false},
		{Name: "done", Icon: "✓", Color: "emerald", Terminal: true},
	}
}

// TaskChecklistID returns the task's explicit checklistId or DefaultTasksChecklistID when unset.
func TaskChecklistID(rec Record) string {
	if id := strings.TrimSpace(rec.StringProp("checklistId")); id != "" {
		return id
	}
	return DefaultTasksChecklistID
}

// ChecklistStates extracts the ordered states from a checklist record, falling back
// to DefaultTaskStates when missing or empty.
func ChecklistStates(rec Record, ok bool) []ListState {
	if !ok || rec.Props == nil {
		return DefaultTaskStates()
	}
	raw, exists := rec.Props["states"]
	if !exists || raw == nil {
		return DefaultTaskStates()
	}
	return ParseListStates(raw)
}

// ParseListStates decodes a checklist's states property from either plain string slices
// (e.g. ["open", "done"]), delimited strings ("open -> done"), JSON arrays, or rich
// object slices ([{"name":"blocked","icon":"⊘","color":"rose","terminal":false}]).
// Missing icons, colors, and terminal flags are inferred sensibly; empty input falls
// back to DefaultTaskStates.
func ParseListStates(raw any) []ListState {
	if raw == nil {
		return DefaultTaskStates()
	}
	parsed := decodeRawListStates(raw)
	if len(parsed) == 0 {
		return DefaultTaskStates()
	}
	out := make([]ListState, 0, len(parsed))
	hasTerminal := false
	for i, item := range parsed {
		st := fillListStateDefaults(item, i)
		if st.Terminal {
			hasTerminal = true
		}
		out = append(out, st)
	}
	if !hasTerminal && len(parsed) > 1 {
		last := len(parsed) - 1
		if !parsed[last].explicitTerminal {
			item := parsed[last]
			item.state.Terminal = true
			item.explicitTerminal = true
			out[last] = fillListStateDefaults(item, last)
		}
	}
	return out
}

// FindListState looks up a state by name (case-insensitive, trimmed) in states.
func FindListState(states []ListState, name string) (ListState, bool) {
	if len(states) == 0 {
		states = DefaultTaskStates()
	}
	want := strings.ToLower(strings.TrimSpace(name))
	if want == "" {
		return ListState{}, false
	}
	for _, st := range states {
		if strings.ToLower(strings.TrimSpace(st.Name)) == want {
			return st, true
		}
	}
	return ListState{}, false
}

// NextListState returns the next state after current in states, wrapping to states[0].
// If current is not present in states, it returns states[0].
func NextListState(states []ListState, current string) ListState {
	if len(states) == 0 {
		states = DefaultTaskStates()
	}
	want := strings.ToLower(strings.TrimSpace(current))
	for i, st := range states {
		if strings.ToLower(strings.TrimSpace(st.Name)) == want {
			return states[(i+1)%len(states)]
		}
	}
	return states[0]
}

// IsTerminalState reports whether name is marked as a terminal state in states.
func IsTerminalState(states []ListState, name string) bool {
	if len(states) == 0 {
		states = DefaultTaskStates()
	}
	st, ok := FindListState(states, name)
	return ok && st.Terminal
}

// IsDefaultTaskStates reports whether states matches the 5 standard task state names.
func IsDefaultTaskStates(states []ListState) bool {
	defs := DefaultTaskStates()
	if len(states) != len(defs) {
		return false
	}
	for i := range defs {
		if !strings.EqualFold(strings.TrimSpace(states[i].Name), defs[i].Name) {
			return false
		}
	}
	return true
}

// ListStateNames returns the ordered state names from states.
func ListStateNames(states []ListState) []string {
	if len(states) == 0 {
		states = DefaultTaskStates()
	}
	out := make([]string, len(states))
	for i, st := range states {
		out[i] = st.Name
	}
	return out
}

type rawListState struct {
	state            ListState
	explicitTerminal bool
}

func decodeRawListStates(raw any) []rawListState {
	seen := map[string]bool{}
	var out []rawListState
	appendState := func(item rawListState) {
		name := strings.TrimSpace(item.state.Name)
		if name == "" {
			return
		}
		key := strings.ToLower(name)
		if seen[key] {
			return
		}
		seen[key] = true
		item.state.Name = name
		item.state.Icon = strings.TrimSpace(item.state.Icon)
		item.state.Color = strings.TrimSpace(item.state.Color)
		out = append(out, item)
	}

	switch v := raw.(type) {
	case []ListState:
		for _, st := range v {
			appendState(rawListState{state: st, explicitTerminal: st.Terminal})
		}
	case []string:
		for _, s := range v {
			appendState(rawListState{state: ListState{Name: s}})
		}
	case []any:
		for _, elem := range v {
			appendState(decodeSingleListState(elem))
		}
	case []byte:
		return decodeStringListStates(string(v))
	case string:
		return decodeStringListStates(v)
	default:
		return decodeStringListStates(FormatValue(v))
	}
	return out
}

func decodeStringListStates(raw string) []rawListState {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []any
		if err := json.Unmarshal([]byte(trimmed), &arr); err == nil {
			return decodeRawListStates(arr)
		}
	}
	replaced := strings.NewReplacer("->", ",", "→", ",", ";", ",", "|", ",").Replace(trimmed)
	parts := strings.Split(replaced, ",")
	return decodeRawListStates(parts)
}

func decodeSingleListState(elem any) rawListState {
	switch e := elem.(type) {
	case nil:
		return rawListState{}
	case string:
		return rawListState{state: ListState{Name: e}}
	case ListState:
		return rawListState{state: e, explicitTerminal: e.Terminal}
	case map[string]any:
		name := strings.TrimSpace(FormatValue(e["name"]))
		icon := strings.TrimSpace(FormatValue(e["icon"]))
		color := strings.TrimSpace(FormatValue(e["color"]))
		termVal, explicit := e["terminal"]
		terminal := false
		if explicit {
			switch b := termVal.(type) {
			case bool:
				terminal = b
			case string:
				terminal = strings.EqualFold(strings.TrimSpace(b), "true")
			}
		}
		return rawListState{
			state:            ListState{Name: name, Icon: icon, Color: color, Terminal: terminal},
			explicitTerminal: explicit,
		}
	default:
		return rawListState{state: ListState{Name: FormatValue(e)}}
	}
}

func fillListStateDefaults(item rawListState, idx int) ListState {
	st := item.state
	lower := strings.ToLower(st.Name)
	if !item.explicitTerminal {
		st.Terminal = isInferredTerminalName(lower)
	}
	// Never allow focus tokens as semantic state colors.
	if strings.EqualFold(st.Color, "focus") || strings.EqualFold(st.Color, "focusbg") {
		st.Color = ""
	}
	if st.Icon != "" && st.Color != "" {
		return st
	}
	icon, color := inferListStateLook(lower, st.Terminal, idx)
	if st.Icon == "" {
		st.Icon = icon
	}
	if st.Color == "" {
		st.Color = color
	}
	return st
}

func isInferredTerminalName(lower string) bool {
	switch lower {
	case "done", "completed", "closed", "cancelled", "canceled":
		return true
	default:
		return false
	}
}

func inferListStateLook(lower string, terminal bool, idx int) (icon, color string) {
	switch lower {
	case "todo":
		return "○", "violet"
	case "in_progress":
		return "●", "blue"
	case "review":
		return "◉", "cyan"
	case "blocked":
		return "✗", "rose"
	case "done", "completed":
		return "✓", "emerald"
	case "cancelled", "canceled":
		return "⊘", "zinc"
	case "closed":
		return "⊘", "zinc"
	case "open":
		if idx == 0 {
			return "☐", "muted"
		}
	}
	if lower != "open" {
		if spec, ok := LookupStatusIndicator(lower); ok {
			return spec.Glyph, spec.ColorToken
		}
	}
	if terminal {
		if strings.Contains(lower, "cancel") {
			return "⊘", "zinc"
		}
		return "✓", "emerald"
	}
	if idx == 0 {
		return "☐", "muted"
	}
	for _, word := range []string{"block", "wait", "hold", "fail", "reject", "stuck", "error"} {
		if strings.Contains(lower, word) {
			return "⊘", "rose"
		}
	}
	slot := (idx - 1) % 4
	return []string{"◐", "◑", "◈", "◇"}[slot], []string{"cyan", "amber", "violet", "blue"}[slot]
}
