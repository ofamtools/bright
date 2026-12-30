package tasks

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const (
	gutterStyleStandard = "standard"
	gutterStyleCheckbox = "checkbox"
	gutterStyleMinimal  = "minimal"
)

// taskChecklistConfig holds resolved per-list states and display knobs for one task's
// owning checklist record. Kept methodless so strict encapsulation treats it as pure data.
type taskChecklistConfig struct {
	id           string
	states       []domain.ListState
	customStates bool
	showPriority bool
	showHub      bool
	showPaneDock bool
	doneAtBottom bool
	gutterStyle  string
}

func defaultTaskChecklistConfig() taskChecklistConfig {
	return taskChecklistConfig{
		id:           domain.DefaultTasksChecklistID,
		states:       domain.DefaultTaskStates(),
		showPriority: true,
		showHub:      true,
		showPaneDock: true,
		doneAtBottom: true,
		gutterStyle:  gutterStyleStandard,
	}
}

func checklistBoolProp(cl domain.Record, key string, fallback bool) bool {
	if cl.Props == nil {
		return fallback
	}
	if _, exists := cl.Props[key]; !exists {
		return fallback
	}
	return cl.BoolProp(key)
}

func normalizeGutterStyle(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case gutterStyleCheckbox:
		return gutterStyleCheckbox
	case gutterStyleMinimal:
		return gutterStyleMinimal
	default:
		return gutterStyleStandard
	}
}

// checklistConfigFor resolves the owning checklist's states and display knobs for t,
// falling back to exact default Tasks behavior when checklistId is unset or not found.
func checklistConfigFor(t domain.Record, s page.Snapshot) taskChecklistConfig {
	cfg := defaultTaskChecklistConfig()
	listID := domain.TaskChecklistID(t)
	cfg.id = listID
	if s == nil {
		return cfg
	}
	cl, ok := s.Record(domain.Ref{Kind: "checklist", ID: listID})
	if !ok {
		return cfg
	}
	cfg.states = domain.ChecklistStates(cl, true)
	cfg.customStates = !domain.IsDefaultTaskStates(cfg.states)
	cfg.showPriority = checklistBoolProp(cl, "showPriority", true)
	cfg.showHub = checklistBoolProp(cl, "showHub", true)
	cfg.showPaneDock = checklistBoolProp(cl, "showPaneDock", true)
	cfg.doneAtBottom = checklistBoolProp(cl, "doneAtBottom", true)
	cfg.gutterStyle = normalizeGutterStyle(cl.StringProp("gutterStyle"))
	return cfg
}

// isTaskTerminal reports whether t's status is a terminal state in its owning checklist.
func isTaskTerminal(t domain.Record, s page.Snapshot) bool {
	cfg := checklistConfigFor(t, s)
	return domain.IsTerminalState(cfg.states, t.StringProp("status"))
}

// listStateIndex returns the matched ListState and its 0-based index in states, or -1.
func listStateIndex(states []domain.ListState, status string) (domain.ListState, int) {
	if len(states) == 0 {
		states = domain.DefaultTaskStates()
	}
	want := strings.ToLower(strings.TrimSpace(status))
	for i, st := range states {
		if strings.ToLower(strings.TrimSpace(st.Name)) == want {
			return st, i
		}
	}
	return domain.ListState{}, -1
}
