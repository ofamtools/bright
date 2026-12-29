package page

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// ActiveScope returns the active workspace ScopeSpec when ui.scope_enabled is true and
// setting:scope.active names a live scope record. Uses only existing Snapshot methods.
func ActiveScope(s Snapshot) (domain.ScopeSpec, bool) {
	if s == nil || !s.Flag("ui.scope_enabled", true) {
		return domain.ScopeSpec{}, false
	}
	activeID := settingValue(s, "scope.active")
	if activeID == "" {
		return domain.ScopeSpec{}, false
	}
	if rec, ok := s.Record(domain.Ref{Kind: "scope", ID: activeID}); ok && !rec.BoolProp("archived") {
		sc := domain.ParseScope(rec)
		sc.Active = true
		return sc, true
	}
	for _, rec := range s.Latest("scope", 200) {
		if rec.ID == activeID && !rec.BoolProp("archived") {
			sc := domain.ParseScope(rec)
			sc.Active = true
			return sc, true
		}
	}
	return domain.ScopeSpec{}, false
}

// DefaultProjectID is the project that a new record gets when none is chosen: the one project of
// the active scope, else setting `project.active`. A scope with no or many projects names none.
func DefaultProjectID(s Snapshot) string {
	if sc, ok := ActiveScope(s); ok && len(sc.ProjectIDs) == 1 {
		return sc.ProjectIDs[0]
	}
	return settingValue(s, "project.active")
}

func settingValue(s Snapshot, id string) string {
	for st := range s.Records("setting") {
		if st.ID == id {
			return strings.TrimSpace(st.StringProp("value"))
		}
	}
	return ""
}

// ScopeMatches reports whether rec belongs to the active workspace scope (or returns true
// when no scope is active or scopes are opted out).
func ScopeMatches(s Snapshot, rec domain.Record) bool {
	sc, ok := ActiveScope(s)
	if !ok || sc.IsEmpty() {
		return true
	}
	var projIDs []string
	for _, p := range s.Projects(rec.Ref()) {
		if p.ID != "" {
			projIDs = append(projIDs, p.ID)
		}
	}
	taskIDs := s.LinkedTasks(rec.Ref())
	keepUnassigned := s.Flag("ui.project_filter_keep_unassigned", true)
	return domain.ScopeMatchesWithUnassigned(sc, rec, projIDs, taskIDs, keepUnassigned)
}
