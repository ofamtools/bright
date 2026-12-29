// Package autofill computes active filter/scope/view/query presets for newly created records,
// marks which fields were pre-set, and builds concise flash notices.
package autofill

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/notice"
)

// Setting is the opt-out setting ID for filter-aware auto-fill on record creation.
const Setting = "ui.filter_autofill_create"

// Input collects all active visibility criteria from the UI shell and pages.
type Input struct {
	Enabled           bool
	Kind              string
	Schema            domain.NounSchema
	ExplicitPreset    map[string]any
	TodayDate         string
	ActiveProjectID   string
	ActiveTag         string
	Scope             domain.ScopeSpec
	HasScope          bool
	TasksViewID       string
	TasksCustomScope  domain.ScopeSpec
	HasTasksCustom    bool
	QueryConditions   []domain.QueryCondition
	ActiveChecklistID string
}

// Result holds the merged property values, which fields were auto-filled, and flash metadata.
type Result struct {
	Values      map[string]any
	AutoFields  map[string]bool
	Reasons     []string
	ProjectID   string
	BindScopeID string
}

// Notice returns the top form flash notice text and tone when any fields were pre-set.
func (r Result) Notice() (msg, tone string) {
	if len(r.Reasons) == 0 {
		return "", ""
	}
	return "Pre-set from active filter: " + strings.Join(r.Reasons, ", "), notice.ToneAmber
}

// StatusText returns a concise status bar flash for inline creation when criteria were stamped.
func (r Result) StatusText() string {
	msg, _ := r.Notice()
	return msg
}

// Compute derives the pre-set field map and flash notice for creating a record of in.Kind.
func Compute(in Input) Result {
	res := Result{
		Values:     maps.Clone(in.ExplicitPreset),
		AutoFields: map[string]bool{},
	}
	if res.Values == nil {
		res.Values = map[string]any{}
	}
	if !in.Enabled {
		return res
	}

	hasProp := func(name string) bool {
		if _, ok := in.Schema.PropertySpec(name); ok {
			return true
		}
		return false
	}
	addReason := func(lbl string) {
		if lbl != "" && !slices.Contains(res.Reasons, lbl) {
			res.Reasons = append(res.Reasons, lbl)
		}
	}
	setIfEmpty := func(name string, val any, reason string) bool {
		if strings.TrimSpace(domain.FormatValue(res.Values[name])) != "" {
			return false
		}
		if strings.TrimSpace(domain.FormatValue(val)) == "" {
			return false
		}
		res.Values[name] = val
		res.AutoFields[name] = true
		addReason(reason)
		return true
	}
	mergeTags := func(add []string, all bool, reason string) {
		if len(add) == 0 || (in.Kind != "task" && in.Kind != "checklist_item" && in.Kind != "checklist" && !hasProp("tags")) {
			return
		}
		cur := domain.Strings(res.Values["tags"])
		changed := false
		if all {
			for _, raw := range add {
				if tg := domain.NormalizeTagName(raw); tg != "" && !slices.Contains(cur, tg) {
					cur = append(cur, tg)
					changed = true
				}
			}
		} else {
			hasAny := false
			for _, raw := range add {
				if tg := domain.NormalizeTagName(raw); tg != "" && slices.Contains(cur, tg) {
					hasAny = true
					break
				}
			}
			if !hasAny {
				if tg := domain.NormalizeTagName(add[0]); tg != "" {
					cur = append(cur, tg)
					changed = true
				}
			}
		}
		if changed {
			res.Values["tags"] = cur
			res.AutoFields["tags"] = true
			addReason(reason)
		}
	}

	// 1. Active Today filter date (for tasks).
	if in.Kind == "task" && strings.TrimSpace(in.TodayDate) != "" {
		td := strings.TrimSpace(in.TodayDate)
		if setIfEmpty("todayDate", td, "today") {
			if len(domain.Strings(res.Values["todayHistory"])) == 0 {
				res.Values["todayHistory"] = []string{td}
			}
		}
	}

	// 2. Active Project filter.
	if in.Kind != "project" && strings.TrimSpace(in.ActiveProjectID) != "" {
		pid := strings.TrimSpace(in.ActiveProjectID)
		if strings.TrimSpace(domain.FormatValue(res.Values["projectId"])) == "" {
			res.ProjectID = pid
			if hasProp("projectId") || in.Kind == "task" || in.Kind == "checklist_item" || in.Kind == "checklist" {
				setIfEmpty("projectId", pid, "project")
			} else {
				addReason("project")
			}
		}
	}

	// 3. Active Tag filter.
	if tg := domain.NormalizeTagName(in.ActiveTag); tg != "" {
		mergeTags([]string{tg}, true, "tag (#"+tg+")")
	}

	// 4. Active Workspace Scope.
	if in.HasScope && !in.Scope.IsEmpty() {
		if len(in.Scope.ProjectIDs) > 0 && in.Kind != "project" {
			curProj := strings.TrimSpace(domain.FormatValue(res.Values["projectId"]))
			if !slices.Contains(in.Scope.ProjectIDs, curProj) {
				pid := in.Scope.ProjectIDs[0]
				res.ProjectID = pid
				if hasProp("projectId") || in.Kind == "task" || in.Kind == "checklist_item" || in.Kind == "checklist" {
					res.Values["projectId"] = pid
					res.AutoFields["projectId"] = true
				}
				addReason("scope project")
			}
		}
		if len(in.Scope.Tags) > 0 {
			mergeTags(in.Scope.Tags, strings.EqualFold(in.Scope.TagMatch, domain.ScopeTagMatchAll), "scope tags")
		}
		if len(in.Scope.TaskIDs) > 0 && len(in.Scope.ProjectIDs) == 0 && len(in.Scope.Tags) == 0 {
			if in.Kind == "task" {
				res.BindScopeID = in.Scope.ID
				addReason("scope")
			} else if hasProp("taskId") {
				setIfEmpty("taskId", in.Scope.TaskIDs[0], "scope task")
			}
		}
	}

	// 5. Active Tasks page view (active / done / custom tag view).
	if in.Kind == "task" {
		switch strings.ToLower(strings.TrimSpace(in.TasksViewID)) {
		case "active":
			curStatus := strings.TrimSpace(domain.FormatValue(res.Values["status"]))
			if curStatus == "" || curStatus == "todo" {
				res.Values["status"] = "in_progress"
				res.AutoFields["status"] = true
				addReason("status=in_progress")
			}
		case "done":
			curStatus := strings.TrimSpace(domain.FormatValue(res.Values["status"]))
			if curStatus == "" || curStatus == "todo" {
				res.Values["status"] = "done"
				res.AutoFields["status"] = true
				addReason("status=done")
			}
		}
		if in.HasTasksCustom {
			if len(in.TasksCustomScope.Tags) > 0 {
				mergeTags(in.TasksCustomScope.Tags, strings.EqualFold(in.TasksCustomScope.TagMatch, domain.ScopeTagMatchAll), "view tags")
			}
			if len(in.TasksCustomScope.ProjectIDs) > 0 && res.ProjectID == "" {
				pid := in.TasksCustomScope.ProjectIDs[0]
				if setIfEmpty("projectId", pid, "view project") {
					res.ProjectID = pid
				}
			}
		}
	}

	// 6. Active Checklist when creating a checklist_item.
	if in.Kind == "checklist_item" && strings.TrimSpace(in.ActiveChecklistID) != "" {
		setIfEmpty("checklistId", strings.TrimSpace(in.ActiveChecklistID), "checklist")
	}

	// 7. Active Data Explorer Query Builder equality / in conditions.
	for _, cond := range in.QueryConditions {
		field := strings.TrimSpace(cond.Field)
		if field == "" || field == "id" || field == "kind" || field == "createdAt" || field == "updatedAt" {
			continue
		}
		op := domain.NormalizeQueryOp(cond.Op)
		var raw string
		switch op {
		case domain.QueryOpEq:
			raw = strings.TrimSpace(cond.Value)
		case domain.QueryOpIn:
			if vals := cond.EffectiveValues(); len(vals) > 0 {
				raw = vals[0]
			}
		case domain.QueryOpContains:
			if ps, ok := in.Schema.PropertySpec(field); ok && (ps.Type == domain.PropTags || ps.Type == domain.PropMultiEnum) {
				raw = strings.TrimSpace(cond.Value)
			}
		}
		if raw == "" {
			continue
		}
		ps, _ := in.Schema.PropertySpec(field)
		switch ps.Type {
		case domain.PropTags:
			mergeTags([]string{raw}, true, "query "+field+"="+raw)
		case domain.PropMultiEnum:
			cur := domain.Strings(res.Values[field])
			if !slices.Contains(cur, raw) {
				res.Values[field] = append(cur, raw)
				res.AutoFields[field] = true
				addReason("query " + field + "=" + raw)
			}
		case domain.PropBool:
			if _, exists := res.Values[field]; !exists {
				res.Values[field] = domain.Truthy(raw)
				res.AutoFields[field] = true
				addReason("query " + field + "=" + raw)
			}
		case domain.PropInt:
			if n, err := strconv.Atoi(raw); err == nil {
				setIfEmpty(field, n, "query "+field+"="+raw)
			}
		default:
			if setIfEmpty(field, raw, "query "+field+"="+raw) && field == "projectId" && res.ProjectID == "" {
				res.ProjectID = raw
			}
		}
	}

	if res.ProjectID == "" {
		if pid := strings.TrimSpace(domain.FormatValue(res.Values["projectId"])); pid != "" {
			res.ProjectID = pid
		}
	}
	return res
}
