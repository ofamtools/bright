package autofill

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
)

// MergeScopeTags merges scope tags into cur honoring scope TagMatch ("all" vs "any").
func MergeScopeTags(cur []string, spec domain.ScopeSpec) ([]string, bool) {
	if len(spec.Tags) == 0 {
		return cur, false
	}
	out := append([]string(nil), cur...)
	changed := false
	if strings.EqualFold(spec.TagMatch, domain.ScopeTagMatchAll) {
		for _, tg := range spec.Tags {
			if !slices.Contains(out, tg) {
				out = append(out, tg)
				changed = true
			}
		}
		return out, changed
	}
	for _, tg := range spec.Tags {
		if slices.Contains(out, tg) {
			return out, false
		}
	}
	return append(out, spec.Tags[0]), true
}

// ApplyScopeProps populates projectId/tags on props before creation when an active workspace scope requires them.
func ApplyScopeProps(spec domain.ScopeSpec, props map[string]any) (extraProjects []string, bindTaskScopeID string) {
	if len(spec.ProjectIDs) > 0 {
		if curProj := strings.TrimSpace(domain.FormatValue(props["projectId"])); !slices.Contains(spec.ProjectIDs, curProj) {
			props["projectId"] = spec.ProjectIDs[0]
			extraProjects = append(extraProjects, spec.ProjectIDs[0])
		}
	}
	if tags, changed := MergeScopeTags(domain.Strings(props["tags"]), spec); changed {
		props["tags"] = tags
	}
	if len(spec.TaskIDs) > 0 && len(spec.ProjectIDs) == 0 && len(spec.Tags) == 0 {
		bindTaskScopeID = spec.ID
	}
	return extraProjects, bindTaskScopeID
}

// ScopePatch builds the patch, project ID to relate, and whether to bind rec into spec.
func ScopePatch(spec domain.ScopeSpec, rec domain.Record) (patch map[string]any, relateProj string, bindScope bool) {
	patch = map[string]any{}
	if len(spec.ProjectIDs) > 0 {
		if curProj := strings.TrimSpace(rec.StringProp("projectId")); !slices.Contains(spec.ProjectIDs, curProj) {
			patch["projectId"] = spec.ProjectIDs[0]
			relateProj = spec.ProjectIDs[0]
		}
	}
	if tags, changed := MergeScopeTags(rec.Tags(), spec); changed {
		patch["tags"] = tags
	}
	bindScope = len(spec.TaskIDs) > 0 && len(spec.ProjectIDs) == 0 && len(spec.Tags) == 0
	return patch, relateProj, bindScope
}

// BuildCreateFields constructs the form fields for creating a record of schema sc with af presets marked.
func BuildCreateFields(sc domain.NounSchema, lead string, af Result) (label string, fields []form.Field) {
	label = cmp.Or(lead, sc.EffectiveLabelProp())
	fields = []form.Field{{Name: label, Label: label, Type: domain.PropString}}
	for _, p := range sc.Properties {
		defVal := p.Default
		if pv, has := af.Values[p.Name]; has {
			defVal = pv
		}
		if p.Name == "harness" && p.TargetKind == "harness" && domain.FormatValue(defVal) == "claude" {
			defVal = nil
		}
		f := form.FieldOf(p, defVal)
		f.Preset = af.AutoFields[p.Name]
		if p.Name == label {
			fields[0] = f
		} else {
			fields = append(fields, f)
		}
	}
	return label, fields
}

// ApplyProjectChoice puts what the submitted create form says about the project into the arguments of
// record.create. A form without a projectId field gets the project of the filter. When the owner
// cleared a pre-set project, the record is created in none, and it reports true.
func (r Result) ApplyProjectChoice(sc domain.NounSchema, values, args map[string]any) (withoutProject bool) {
	if strings.TrimSpace(domain.FormatValue(values["projectId"])) != "" {
		return false
	}
	if _, shown := sc.PropertySpec("projectId"); !shown {
		if r.ProjectID != "" {
			args["projectId"] = r.ProjectID
		}
		return false
	}
	if strings.TrimSpace(domain.FormatValue(r.Values["projectId"])) == "" {
		return false
	}
	args["withoutProject"] = true
	return true
}

// ProjectAssignAsk configures the single-select (task/checklist_item) or multi-select project picker.
func ProjectAssignAsk(rec domain.Record, title string, single bool, items []picker.Item, assignedIDs []string, noticeMsg, noticeTone string) form.DropdownAsk {
	sel := map[string]bool{}
	for _, id := range assignedIDs {
		sel[id] = true
	}
	startIdx := 0
	if single {
		clearItem := picker.Item{
			ID:     "",
			Label:  "(none)",
			Badge:  "clear",
			Detail: "Remove main project from this " + rec.Kind,
			Color:  "muted",
		}
		items = append([]picker.Item{clearItem}, items...)
		if len(assignedIDs) > 0 {
			if idx := slices.IndexFunc(items, func(it picker.Item) bool { return it.ID == assignedIDs[0] }); idx >= 0 {
				startIdx = idx
			}
		}
	}
	return form.DropdownAsk{
		FieldIdx:     -1,
		Title:        title,
		MultiSelect:  !single,
		AllowCreate:  true,
		CreatePrefix: "@",
		CreateBadge:  "project",
		CreateColor:  "cyan",
		Items:        items,
		Selected:     sel,
		StartIdx:     startIdx,
		Notice:       noticeMsg,
		NoticeTone:   noticeTone,
	}
}

// ParseSingleProjectChoice turns a single-select dropdown value into the project.assign projects slice.
func ParseSingleProjectChoice(chosen string) []string {
	chosen = strings.TrimSpace(chosen)
	if chosen == "" {
		return nil
	}
	if name, ok := strings.CutPrefix(chosen, "__create__:"); ok {
		name = strings.TrimSpace(name)
		if name == "" {
			return nil
		}
		return []string{name}
	}
	return []string{chosen}
}
