package domain

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
)

// DefaultScopeIcon and DefaultScopeColor define visual defaults when a scope
// record does not specify an icon or semantic color token.
const (
	DefaultScopeIcon  = "◎"
	DefaultScopeColor = "violet"
	ScopeTagMatchAny  = "any"
	ScopeTagMatchAll  = "all"
)

// ScopeSpec is the pure value object extracted from a first-class `scope` record.
// Every property is inspectable and editable in Data/Show/Forms with zero hidden fields.
type ScopeSpec struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description,omitempty"`
	Icon        string   `json:"icon"`
	Color       string   `json:"color"`
	ProjectIDs  []string `json:"projectIds,omitempty"`
	TaskIDs     []string `json:"taskIds,omitempty"`
	PaneIDs     []string `json:"paneIds,omitempty"`
	SidePaneIDs []string `json:"sidePaneIds,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	TagMatch    string   `json:"tagMatch,omitempty"`
	Layout      string   `json:"layout,omitempty"`
	FilterQuery string   `json:"filterQuery,omitempty"`
	DefaultPage string   `json:"defaultPage,omitempty"`
	Active      bool     `json:"active"`
	Pinned      bool     `json:"pinned"`
}

// NormalizeScopeTagMatch normalizes tagMatch into "any" (OR, default) or "all" (AND).
func NormalizeScopeTagMatch(raw string) string {
	if strings.EqualFold(strings.TrimSpace(raw), ScopeTagMatchAll) {
		return ScopeTagMatchAll
	}
	return ScopeTagMatchAny
}

// ParseScope extracts a normalized pure ScopeSpec from any `scope` Record.
func ParseScope(rec Record) ScopeSpec {
	title := strings.TrimSpace(rec.StringProp("title"))
	if title == "" {
		title = rec.Title()
	}
	return ScopeSpec{
		ID:          strings.TrimSpace(rec.ID),
		Title:       title,
		Description: strings.TrimSpace(rec.StringProp("description")),
		Icon:        cmp.Or(strings.TrimSpace(rec.StringProp("icon")), DefaultScopeIcon),
		Color:       cmp.Or(strings.TrimSpace(rec.StringProp("color")), DefaultScopeColor),
		ProjectIDs:  parseScopeIDList(rec.Props["projectIds"]),
		TaskIDs:     parseScopeIDList(rec.Props["taskIds"]),
		PaneIDs:     parseScopeIDList(rec.Props["paneIds"]),
		SidePaneIDs: parseScopeIDList(rec.Props["sidePaneIds"]),
		Tags:        rec.Tags(),
		TagMatch:    NormalizeScopeTagMatch(rec.StringProp("tagMatch")),
		Layout:      strings.TrimSpace(rec.StringProp("layout")),
		FilterQuery: strings.TrimSpace(rec.StringProp("filterQuery")),
		DefaultPage: strings.TrimSpace(rec.StringProp("defaultPage")),
		Active:      rec.BoolProp("active"),
		Pinned:      rec.BoolProp("pinned"),
	}
}

// ScopeIsTagView reports whether a scope defines one or more tags and therefore
// acts as a custom tag-based view on Tasks and other record surfaces.
func ScopeIsTagView(s ScopeSpec) bool {
	return len(s.Tags) > 0
}

// DefaultTagViewTitle formats a concise human-readable title for a multi-tag view.
func DefaultTagViewTitle(tags []string) string {
	if len(tags) == 0 {
		return "Tag View"
	}
	shown := tags
	extra := 0
	if len(shown) > 3 {
		extra = len(shown) - 3
		shown = shown[:3]
	}
	parts := make([]string, 0, len(shown))
	for _, tg := range shown {
		if norm := NormalizeTagName(tg); norm != "" {
			parts = append(parts, "#"+norm)
		}
	}
	if len(parts) == 0 {
		return "Tag View"
	}
	title := strings.Join(parts, " + ")
	if extra > 0 {
		title += fmt.Sprintf(" +%d", extra)
	}
	return title
}

// IsEmpty reports whether the scope has no ID or imposes no membership or query constraints.
func (s ScopeSpec) IsEmpty() bool {
	return strings.TrimSpace(s.ID) == "" || (s.BoundCount() == 0 && strings.TrimSpace(s.FilterQuery) == "")
}

// BoundCount returns the total number of bound projects, tasks, panes, side panes, and tags.
func (s ScopeSpec) BoundCount() int {
	return len(s.ProjectIDs) + len(s.TaskIDs) + len(s.PaneIDs) + len(s.SidePaneIDs) + len(s.Tags)
}

// AllPaneIDs returns the deduplicated union of primary PaneIDs and SidePaneIDs.
func (s ScopeSpec) AllPaneIDs() []string {
	if len(s.PaneIDs) == 0 && len(s.SidePaneIDs) == 0 {
		return nil
	}
	out := make([]string, 0, len(s.PaneIDs)+len(s.SidePaneIDs))
	seen := make(map[string]bool, len(s.PaneIDs)+len(s.SidePaneIDs))
	for _, id := range s.PaneIDs {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, id := range s.SidePaneIDs {
		if id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// ContainsRef reports whether ref is directly bound in this scope's ID lists.
func (s ScopeSpec) ContainsRef(ref Ref) bool {
	switch ref.Kind {
	case "project":
		return slices.Contains(s.ProjectIDs, ref.ID)
	case "task":
		return slices.Contains(s.TaskIDs, ref.ID)
	case "pane":
		return slices.Contains(s.PaneIDs, ref.ID) || slices.Contains(s.SidePaneIDs, ref.ID)
	default:
		return false
	}
}

// Summary returns a concise, scannable description of the scope's bindings and filters.
func (s ScopeSpec) Summary() string {
	var parts []string
	if n := len(s.ProjectIDs); n > 0 {
		parts = append(parts, fmt.Sprintf("%d proj", n))
	}
	if n := len(s.TaskIDs); n > 0 {
		parts = append(parts, fmt.Sprintf("%d task", n))
	}
	if n := len(s.PaneIDs) + len(s.SidePaneIDs); n > 0 {
		parts = append(parts, fmt.Sprintf("%d pane", n))
	}
	if len(s.Tags) > 0 {
		for _, tag := range s.Tags {
			parts = append(parts, "#"+tag)
		}
		if len(s.Tags) > 1 && strings.EqualFold(strings.TrimSpace(s.TagMatch), ScopeTagMatchAll) {
			parts = append(parts, "match:all")
		}
	}
	if q := strings.TrimSpace(s.FilterQuery); q != "" {
		parts = append(parts, "/"+q)
	}
	if s.DefaultPage != "" {
		parts = append(parts, s.DefaultPage)
	}
	if len(parts) == 0 {
		return "all records"
	}
	return strings.Join(parts, " · ")
}

// ScopeMatchesRecord is the single universal membership predicate shared by Feed,
// Agents, Tasks, and Data. An empty or inactive scope matches every record.
// When active with bindings, a record matches if it satisfies any bound project,
// task, pane, side-pane, or tag (and, if FilterQuery is set, also matches the query).
func ScopeMatchesRecord(scope ScopeSpec, rec Record, linkedProjects []string, linkedTasks []string) bool {
	if strings.TrimSpace(scope.ID) == "" || !scope.Active {
		return true
	}
	if rec.Kind == "scope" && rec.ID == scope.ID {
		return true
	}
	hasMembership := scope.BoundCount() > 0
	query := strings.TrimSpace(scope.FilterQuery)
	if !hasMembership && query == "" {
		return true
	}
	if query != "" && !scopeMatchesFilterQuery(rec, query) {
		return false
	}
	if !hasMembership {
		return true
	}

	// 1. Project membership (direct project record, projectId prop, or linkedProjects edges).
	if len(scope.ProjectIDs) > 0 {
		if rec.Kind == "project" && slices.Contains(scope.ProjectIDs, rec.ID) {
			return true
		}
		if pid := strings.TrimSpace(rec.StringProp("projectId")); pid != "" && slices.Contains(scope.ProjectIDs, pid) {
			return true
		}
		for _, lp := range linkedProjects {
			if lp = strings.TrimSpace(lp); lp != "" && slices.Contains(scope.ProjectIDs, lp) {
				return true
			}
		}
	}

	// 2. Task membership (direct task, child subtask, taskId prop, or linkedTasks edges).
	if len(scope.TaskIDs) > 0 {
		if rec.Kind == "task" && slices.Contains(scope.TaskIDs, rec.ID) {
			return true
		}
		if rec.Kind == "task" {
			if parentID := strings.TrimSpace(rec.StringProp("parentId")); parentID != "" && slices.Contains(scope.TaskIDs, parentID) {
				return true
			}
		}
		if tid := strings.TrimSpace(rec.StringProp("taskId")); tid != "" && slices.Contains(scope.TaskIDs, tid) {
			return true
		}
		for _, lt := range linkedTasks {
			if lt = strings.TrimSpace(lt); lt != "" && slices.Contains(scope.TaskIDs, lt) {
				return true
			}
		}
	}

	// 3. Pane & side-pane membership (direct pane, child side-pane, or paneId/activePaneId prop).
	if allPanes := scope.AllPaneIDs(); len(allPanes) > 0 {
		if rec.Kind == "pane" && slices.Contains(allPanes, rec.ID) {
			return true
		}
		if rec.Kind == "pane" {
			if parentID := strings.TrimSpace(rec.StringProp("parentId")); parentID != "" && slices.Contains(allPanes, parentID) {
				return true
			}
		}
		if paneID := strings.TrimSpace(rec.StringProp("paneId")); paneID != "" && slices.Contains(allPanes, paneID) {
			return true
		}
		if activePaneID := strings.TrimSpace(rec.StringProp("activePaneId")); activePaneID != "" && slices.Contains(allPanes, activePaneID) {
			return true
		}
	}

	// 4. Tag membership (tag record itself or matching tags attached to rec under TagMatch).
	if len(scope.Tags) > 0 && ScopeMatchesTags(scope, rec) {
		return true
	}

	return false
}

// ScopeIsProjectOnly reports whether scope filters strictly by project(s) with no task, pane, or tag bindings.
func ScopeIsProjectOnly(scope ScopeSpec) bool {
	return len(scope.ProjectIDs) > 0 && len(scope.TaskIDs) == 0 && len(scope.AllPaneIDs()) == 0 && len(scope.Tags) == 0
}

// RecordHasNoProject reports whether rec is a non-project record with no direct or linked project.
func RecordHasNoProject(rec Record, linkedProjects []string) bool {
	if rec.Kind == "project" {
		return false
	}
	if strings.TrimSpace(rec.StringProp("projectId")) != "" {
		return false
	}
	for _, lp := range linkedProjects {
		if strings.TrimSpace(lp) != "" {
			return false
		}
	}
	return true
}

// ScopeMatchesWithUnassigned evaluates ScopeMatchesRecord and, when keepUnassigned is true and
// scope is a project-only filter, keeps non-project records that have no project assigned visible.
func ScopeMatchesWithUnassigned(scope ScopeSpec, rec Record, linkedProjects []string, linkedTasks []string, keepUnassigned bool) bool {
	if ScopeMatchesRecord(scope, rec, linkedProjects, linkedTasks) {
		return true
	}
	if !keepUnassigned || strings.TrimSpace(scope.ID) == "" || !scope.Active || !ScopeIsProjectOnly(scope) {
		return false
	}
	if q := strings.TrimSpace(scope.FilterQuery); q != "" && !scopeMatchesFilterQuery(rec, q) {
		return false
	}
	return RecordHasNoProject(rec, linkedProjects)
}

// ScopeMatchesTags reports whether rec satisfies scope.Tags under scope.TagMatch:
// "any" (default) matches if rec carries ANY tag in scope.Tags;
// "all" matches only if rec carries EVERY tag in scope.Tags.
func ScopeMatchesTags(scope ScopeSpec, rec Record) bool {
	if len(scope.Tags) == 0 {
		return false
	}
	allMode := strings.EqualFold(strings.TrimSpace(scope.TagMatch), ScopeTagMatchAll)
	if rec.Kind == "tag" {
		name := rec.StringProp("name")
		if allMode {
			if len(scope.Tags) != 1 {
				return false
			}
			want := scope.Tags[0]
			return strings.EqualFold(want, rec.ID) || (name != "" && strings.EqualFold(want, name))
		}
		for _, want := range scope.Tags {
			if strings.EqualFold(want, rec.ID) || (name != "" && strings.EqualFold(want, name)) {
				return true
			}
		}
		return false
	}
	if allMode {
		for _, want := range scope.Tags {
			if !rec.HasTag(want) {
				return false
			}
		}
		return true
	}
	for _, want := range scope.Tags {
		if rec.HasTag(want) {
			return true
		}
	}
	return false
}

func scopeMatchesFilterQuery(rec Record, query string) bool {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return true
	}
	hay := rec.SearchText("")
	for _, tok := range tokens {
		if !strings.Contains(hay, tok) {
			return false
		}
	}
	return true
}

func parseScopeIDList(raw any) []string {
	if raw == nil {
		return nil
	}
	var items []string
	switch t := raw.(type) {
	case []string:
		items = t
	case []any:
		items = make([]string, 0, len(t))
		for _, v := range t {
			if s := strings.TrimSpace(FormatValue(v)); s != "" {
				items = append(items, s)
			}
		}
	case string:
		if strings.TrimSpace(t) == "" {
			return nil
		}
		items = strings.Split(t, ",")
	default:
		return nil
	}
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		id := strings.TrimSpace(item)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
