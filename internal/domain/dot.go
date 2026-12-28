package domain

import (
	"cmp"
	"iter"
	"slices"
	"strings"
	"unicode"
)

var skipAutoPaneKinds = map[string]bool{
	"pane": true, "lane": true, "task": true, "turn": true, "message": true, "check_in": true,
	"schedule": true, "project": true, "repo": true, "worktree": true, "step": true, "release_part": true, "queue_entry": true,
	"step_signal": true, "draft": true, "run": true, "pipeline": true, "queue": true, "release": true, "connector": true, "topic": true, "pomodoro": true,
}

// AutoPaneRecord reports whether a newly created record of kind should automatically
// inherit the calling pane's paneId when created by an agent/MCP/CLI call in a Bright pane.
func AutoPaneRecord(kind string, schema NounSchema) bool {
	return kind != "" && !skipAutoPaneKinds[kind] && schema.DotBar() != DotBarNever
}

// standardRefTargets maps universal cross-noun reference property names to their target noun kind
// so even schemaless or user-defined records automatically join the connected graph.
var standardRefTargets = map[string]string{
	"projectId":          "project",
	"themeId":            "theme",
	"taskId":             "task",
	"laneId":             "lane",
	"paneId":             "pane",
	"activePaneId":       "pane",
	"orchestratorPaneId": "pane",
	"parentPaneId":       "pane",
	"fromPaneId":         "pane",
	"pipelineId":         "pipeline",
	"defaultPipelineId":  "pipeline",
	"runId":              "run",
	"turnId":             "turn",
	"replyToTurnId":      "turn",
	"harness":            "harness",
	"profileId":          "profile",
	"documentId":         "document",
	"pageId":             "page",
	"linkId":             "link",
	"contextId":          "context",
	"prId":               "pr",
	"questionId":         "question",
	"decisionId":         "decision",
	"scheduleId":         "schedule",
	"pomodoroId":         "pomodoro",
	"repoId":             "repo",
	"worktreeId":         "worktree",
	"checklistId":        "checklist",
	"topicId":            "topic",
	"queueId":            "queue",
	"queueEntryId":       "queue_entry",
	"serviceId":          "service",
	"summaryReportId":    "summary_report",
	"promptId":           "prompt",
	"commandId":          "command",
	"dirId":              "dir",
	"fileId":             "file",
	"answerId":           "answer",
	"answerTo":           "message",
}

// HubRank sorts high-value artifacts and asks first, core work records next,
// and fine-grained or shared metadata nouns last.
func HubRank(kind string) int {
	switch kind {
	case "page", "document", "pr", "link", "context", "decision", "question", "summary_report", "service", "slack_message", "video", "checklist":
		return 0
	case "task", "lane", "pane", "run", "pipeline", "queue", "queue_entry", "worktree", "repo", "project", "topic", "prompt", "schedule", "command", "pomodoro", "turn", "step":
		return 1
	case "file", "code_file", "dir", "snippet", "checklist_item", "check_in", "message", "answer", "change", "attachment", "image", "clipboard",
		"tag", "harness", "profile", "mode", "binding", "theme", "setting", "view", "noun", "rule", "scope", "verb", "filter_mode", "seed", "data_version", "provider_usage", "trusted_folder", "form_field", "cli_action", "extension", "integration", "connector", "system_source":
		return 2
	default:
		return 1
	}
}

// PropertyRefs provides the same schema-first reference resolution to the
// stored graph and the ordered property portion of a dot strip.
func PropertyRefs(schema NounSchema, owner Record, prop string) iter.Seq[Ref] {
	return func(yield func(Ref) bool) {
		kind := standardRefTargets[prop]
		if prop == "parentId" || prop == schema.ParentProp {
			kind = owner.Kind
		}
		for _, ps := range schema.Properties {
			if ps.Name == prop && ps.Type == PropRef && ps.TargetKind != "" {
				kind = ps.TargetKind
			}
		}
		kind = strings.TrimSpace(kind)
		if kind == "" {
			return
		}
		seen := map[string]bool{}
		emit := func(id string) bool {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				return true
			}
			seen[id] = true
			return yield(Ref{Kind: kind, ID: id})
		}
		switch v := owner.Props[prop].(type) {
		case string:
			emit(v)
		case []string:
			for _, id := range v {
				if !emit(id) {
					return
				}
			}
		case []any:
			for _, item := range v {
				if id, ok := item.(string); ok && !emit(id) {
					return
				}
			}
		}
	}
}

type DotStyle string

const (
	DotStyleBlocks DotStyle = "blocks"
	DotStyleLabels DotStyle = "labels"
	DotStyleOff    DotStyle = "off"
)

func ParseDotStyle(raw string) DotStyle {
	switch style := DotStyle(strings.ToLower(strings.TrimSpace(raw))); style {
	case DotStyleLabels, DotStyleOff:
		return style
	default:
		return DotStyleBlocks
	}
}

func NextDotStyle(cur DotStyle) DotStyle {
	switch cur {
	case DotStyleBlocks:
		return DotStyleLabels
	case DotStyleLabels:
		return DotStyleOff
	default:
		return DotStyleBlocks
	}
}

type DotSpec struct {
	Ref    Ref    `json:"ref"`
	Kind   string `json:"kind"`
	Glyph  string `json:"glyph"`
	Color  string `json:"color"`
	Status string `json:"status,omitempty"`
	Label  string `json:"label"`
	Edge   string `json:"edge,omitempty"`
}

func DefaultDotProps() []string {
	return []string{"paneId", "taskId", "runId", "pipelineId", "worktreeId", "repoId", "prId", "documentId", "questionId", "parentId"}
}

func ParseDotProps(raw string) []string {
	names := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	if len(names) == 0 {
		return DefaultDotProps()
	}
	return names
}

// BuildDotSpecs projects property links first, then remaining direct neighbors ordered
// from fewest to most of each type (least qty first) while keeping metadata hubs last.
func BuildDotSpecs(owner Record, propNames []string, rels []Relation, lookup func(Ref) (Record, bool), schemaOf func(string) (NounSchema, bool)) []DotSpec {
	dots := []DotSpec{}
	seen := map[Ref]bool{owner.Ref(): true}
	add := func(ref Ref, edge string) {
		if seen[ref] {
			return
		}
		seen[ref] = true
		rec, ok := lookup(ref)
		if !ok || rec.BoolProp("archived") {
			return
		}
		schema, _ := schemaOf(rec.Kind)
		label := rec.Title()
		if label == "" || label == rec.ID {
			label = rec.DerivedLabel()
		}
		dots = append(dots, DotSpec{
			Ref: rec.Ref(), Kind: rec.Kind, Glyph: cmp.Or(rec.StringProp("icon"), schema.Icon, "◆"), Color: cmp.Or(rec.StringProp("color"), schema.Color, "cyan"),
			Status: cmp.Or(rec.StringProp("status"), rec.StringProp("runStatus"), rec.StringProp("state")),
			Label:  label, Edge: edge,
		})
	}
	schema, _ := schemaOf(owner.Kind)
	for _, name := range propNames {
		for target := range PropertyRefs(schema, owner, name) {
			add(target, name)
		}
	}
	n := len(dots)
	for _, rel := range rels {
		switch owner.Ref() {
		case rel.From:
			add(rel.To, rel.Edge)
		case rel.To:
			add(rel.From, rel.Edge)
		}
	}
	SortDots(dots, n, true)
	return dots
}

// SortDots sorts the dots after the first pinned ones by kind, with metadata hubs last. With
// fewestFirst the kinds that have fewer dots come first.
func SortDots(dots []DotSpec, pinned int, fewestFirst bool) {
	counts := map[string]int{}
	for i := 0; fewestFirst && i < len(dots); i++ {
		counts[dots[i].Kind]++
	}
	slices.SortFunc(dots[pinned:], func(a, b DotSpec) int {
		return cmp.Or(
			cmp.Compare(HubRank(a.Kind)/2, HubRank(b.Kind)/2),
			cmp.Compare(counts[a.Kind], counts[b.Kind]),
			cmp.Compare(HubRank(a.Kind), HubRank(b.Kind)),
			cmp.Compare(a.Kind, b.Kind),
			cmp.Compare(strings.ToLower(a.Label), strings.ToLower(b.Label)),
			cmp.Compare(a.Ref.ID, b.Ref.ID),
		)
	})
}
