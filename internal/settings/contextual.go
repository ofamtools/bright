// Package settings provides data-driven contextual setting scoping shared by the TUI and actions.
package settings

import (
	"cmp"
	"slices"
	"sort"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
)

// Contextual pairs a setting record with its resolved scope badge and sort rank.
type Contextual struct {
	Record   domain.Record
	Scope    string
	Priority int
}

var pagePrefixes = map[string][]string{
	"tasks":          {"ui.tasks_", "task.", "tasks."},
	"feed":           {"ui.feed_", "feed.", "ui.reply_", "ui.expand_modal_"},
	"data":           {"ui.data_", "data."},
	"questions":      {"ui.questions_", "questions.", "question.", "ui.decisions_"},
	"agents":         {"ui.agents_", "ui.pane_", "agent.", "mux."},
	"pipelines":      {"ui.pipelines_", "pipeline.", "pipelines."},
	"lanes":          {"ui.lanes_", "lane.", "lanes."},
	"focus":          {"ui.focus_", "focus.", "summary."},
	"show":           {"ui.show_", "show."},
	"config":         {"ui.config_", "config.", "input."},
	"today":          {"ui.today_", "today."},
	"checklists":     {"ui.checklists_", "checklist.", "checklists."},
	"schedules":      {"ui.schedule_", "schedule.", "schedules."},
	"coordination":   {"ui.coordination_"},
	"editor":         {"editor."},
	"whatsnew":       {"ui.whatsnew_", "whatsnew."},
	"branches":       {"ui.branches_", "branches."},
	"flat_branches":  {"ui.flat_branches_"},
	"release_timing": {"ui.release_timing_"},
	"prs":            {"ui.prs_", "prs.", "gh."},
	"noise":          {"ui.noise_", "noise.", "prs.", "gh."},
	"usage":          {"ui.usage_", "usage."},
	"dashboard":      {"ui.dashboard_"},
	"sandbox":        {"ui.sandbox_"},
}

var pageCategories = map[string][]string{
	"tasks":     {"tasks"},
	"feed":      {"feed"},
	"agents":    {"agents"},
	"pipelines": {"pipelines"},
	"git":       {"git"},
	"branches":  {"git"},
	"prs":       {"git"},
	"config":    {"input"},
}

var pageExtras = map[string][]string{
	"data":      {"ui.show_archived", "ui.table_auto_expand_col"},
	"questions": {"ui.artifacts_by_kind"},
	"focus":     {"ui.dot_style", "ui.dot_layout", "ui.dot_order", "ui.dot_props", "ui.dot_max", "ui.scrolloff"},
	"branches":  {"ui.scrolloff", "ui.timeline_fold"},
	"undo_tree": {"ui.scrolloff", "ui.timeline_fold"},
	"dashboard": {"ui.dot_style", "ui.dot_layout", "ui.dot_order", "ui.dot_props", "ui.dot_max", "ui.scrolloff"},
	"show":      {"ui.form_layout", "ui.dot_style", "ui.dot_layout", "ui.dot_order", "ui.dot_props", "ui.dot_max", "ui.project_theme", "ui.artifacts_by_kind", "ui.show_archived", domain.ReleaseOnRecordsSetting},
	"config":    {"ui.theme", "ui.enum_widget", "ui.form_layout", "ui.modal_filter_mode", "ui.unified_filter_modes", "ui.search_style", "ui.filter_highlight", "ui.contextual_settings", "ui.table_auto_expand_col"},
}

// CategoryID returns the ID of the group that a setting category belongs to.
func CategoryID(cat string) string {
	if i := domain.SettingCategoryOrder(cat); i < len(domain.SettingCategories) {
		return domain.SettingCategories[i].ID
	}
	return strings.ToLower(strings.TrimSpace(cat))
}

// DeclaredPages returns normalized page IDs explicitly declared on a setting's `pages` prop.
func DeclaredPages(rec domain.Record) []string {
	raw, ok := rec.Props["pages"]
	if !ok || raw == nil {
		return nil
	}
	var out []string
	for _, p := range domain.Strings(raw) {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func hasPrefix(id string, prefixes []string) bool {
	lower := strings.ToLower(id)
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(lower, p) })
}

func explicitScopeMatches(rec domain.Record, pageName, focusedKind string) bool {
	for _, p := range DeclaredPages(rec) {
		if p == pageName || (focusedKind != "" && p == focusedKind) {
			return true
		}
	}
	for _, prop := range []string{"page", "scope"} {
		for _, tok := range strings.FieldsFunc(strings.ToLower(rec.StringProp(prop)), func(r rune) bool {
			return r == ',' || r == ' ' || r == '|'
		}) {
			if tok != "" && (tok == pageName || (focusedKind != "" && tok == focusedKind)) {
				return true
			}
		}
	}
	return (pageName != "" && rec.HasTag(pageName)) || (focusedKind != "" && rec.HasTag(focusedKind))
}

func matchesPageRule(rec domain.Record, pageName string) bool {
	if len(DeclaredPages(rec)) > 0 {
		return false
	}
	if hasPrefix(rec.ID, pagePrefixes[pageName]) || slices.Contains(pageExtras[pageName], rec.ID) {
		return true
	}
	cat := strings.ToLower(strings.TrimSpace(rec.StringProp("category")))
	return cat != "" && slices.Contains(pageCategories[pageName], cat)
}

func matchesFocusedKindRule(rec domain.Record, focusedKind string) bool {
	if focusedKind == "" || len(DeclaredPages(rec)) > 0 {
		return false
	}
	return focusedKind == "project" && (strings.HasPrefix(rec.ID, "project.") || rec.ID == "ui.project_theme")
}

func isOtherPageSpecific(rec domain.Record, currentPage string) bool {
	if declared := DeclaredPages(rec); len(declared) > 0 {
		return !slices.Contains(declared, currentPage)
	}
	for pg, prefixes := range pagePrefixes {
		if pg != currentPage && hasPrefix(rec.ID, prefixes) {
			return true
		}
	}
	return false
}

// ForPage filters and ranks setting records for a visible page, prioritizing explicit
// `pages` metadata before falling back to prefix/category rules and global `ui.*` settings.
func ForPage(all []domain.Record, pageName, focusedKind string, showAll bool) ([]Contextual, int) {
	pg, fk := strings.ToLower(strings.TrimSpace(pageName)), strings.ToLower(strings.TrimSpace(focusedKind))
	out := make([]Contextual, 0, len(all))
	for _, rec := range all {
		switch {
		case fk != "" && fk != pg && explicitScopeMatches(rec, "", fk) && !explicitScopeMatches(rec, pg, ""):
			out = append(out, Contextual{Record: rec, Scope: fk, Priority: 0})
		case pg != "" && explicitScopeMatches(rec, pg, ""):
			out = append(out, Contextual{Record: rec, Scope: pg, Priority: 0})
		case fk != "" && fk != pg && matchesFocusedKindRule(rec, fk) && !matchesPageRule(rec, pg):
			out = append(out, Contextual{Record: rec, Scope: fk, Priority: 1})
		case pg != "" && matchesPageRule(rec, pg):
			out = append(out, Contextual{Record: rec, Scope: pg, Priority: 1})
		case strings.HasPrefix(strings.ToLower(rec.ID), "ui.") && !isOtherPageSpecific(rec, pg):
			out = append(out, Contextual{Record: rec, Scope: "global", Priority: 2})
		case showAll:
			out = append(out, Contextual{Record: rec, Scope: cmp.Or(strings.TrimSpace(rec.StringProp("category")), "other"), Priority: 3})
		}
	}
	ringOf := func(cs Contextual) int {
		switch {
		case fk != "" && fk != pg && cs.Scope == fk && cs.Priority <= 1:
			return 0
		case pg != "" && cs.Scope == pg && cs.Priority <= 1:
			return 1
		case cs.Scope == "global" && cs.Priority == 2:
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if ri, rj := ringOf(out[i]), ringOf(out[j]); ri != rj {
			return ri < rj
		}
		if out[i].Priority != out[j].Priority {
			return out[i].Priority < out[j].Priority
		}
		return out[i].Record.ID < out[j].Record.ID
	})
	return out, len(all)
}
