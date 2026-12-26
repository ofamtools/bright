package pipeline

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"bright/internal/domain"
	"bright/internal/store"
)

func pipelineLegacyVars(m RunManifest, pipeTitle, lastOutput, manifestPath, prevOutputPath string) map[string]string {
	t := m.Task
	if t == nil {
		t = &TaskManifest{}
	}
	return map[string]string{
		"lastOutput":      lastOutput,
		"taskId":          m.TaskID,
		"taskTitle":       m.TaskTitle,
		"projectId":       m.ProjectID,
		"projectTitle":    m.ProjectTitle,
		"pipelineTitle":   pipeTitle,
		"artifactsDir":    m.ArtifactsDir,
		"manifestPath":    manifestPath,
		"prevOutputPath":  prevOutputPath,
		"artifactPaths":   strings.Join(m.AllArtifacts, "\n"),
		"worktreePath":    m.WorktreePath,
		"branch":          m.Branch,
		"taskStatus":      t.Status,
		"taskPriority":    t.Priority,
		"taskNotes":       t.Notes,
		"taskCwd":         domain.ResolveCwd(t.Cwd),
		"taskTags":        strings.Join(t.Tags, ", "),
		"taskParentId":    t.ParentID,
		"taskParentTitle": t.ParentTitle,
	}
}

// LoadStepRecords resolves the ordered step records attached to pipeRec via many-to-many
// `has_step` relations (ordered by edge `meta.order`), falling back to legacy `pipelineId`
// links only if no `has_step` relations exist yet.
func LoadStepRecords(ctx context.Context, st *store.Store, pipeRec domain.Record) ([]domain.Record, error) {
	if st == nil {
		return nil, nil
	}
	rels, err := st.Related(ctx, pipeRec.Ref(), "has_step")
	if err == nil {
		type orderedStep struct {
			rec   domain.Record
			order int
		}
		var attached []orderedStep
		seen := map[string]bool{}
		for _, rel := range rels {
			if rel.From != pipeRec.Ref() || rel.To.Kind != "step" || seen[rel.To.ID] {
				continue
			}
			rec, gerr := st.Get(ctx, rel.To)
			if gerr != nil {
				continue
			}
			seen[rel.To.ID] = true
			ord := RelationOrder(rel.Meta, rec.IntProp("order"))
			attached = append(attached, orderedStep{rec: rec, order: ord})
		}
		if len(attached) > 0 {
			sort.SliceStable(attached, func(i, j int) bool {
				if attached[i].order != attached[j].order {
					return attached[i].order < attached[j].order
				}
				return attached[i].rec.ID < attached[j].rec.ID
			})
			out := make([]domain.Record, len(attached))
			for i, item := range attached {
				out[i] = item.rec
			}
			return out, nil
		}
	}

	// Legacy 1:N fallback for records/tests that set step.pipelineId directly.
	recs, err := st.List(ctx, domain.Query{
		Kind:    "step",
		Filters: map[string]string{"pipelineId": pipeRec.ID},
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(recs, func(i, j int) bool {
		oi, oj := recs[i].IntProp("order"), recs[j].IntProp("order")
		if oi != oj {
			return oi < oj
		}
		return recs[i].ID < recs[j].ID
	})
	return recs, nil
}

// RelationOrder resolves step order from a pipeline edge.
func RelationOrder(meta map[string]any, fallback int) int {
	if meta != nil {
		switch v := meta["order"].(type) {
		case int:
			if v > 0 {
				return v
			}
		case int64:
			if v > 0 {
				return int(v)
			}
		case float64:
			if v > 0 {
				return int(v)
			}
		}
	}
	return fallback
}

// LoadSteps prefers first-class `kind="step"` records belonging to pipeRec (sorted by `order`),
// falling back to the embedded `steps` JSON array when no standalone step records exist.
func LoadSteps(ctx context.Context, st *store.Store, pipeRec domain.Record) []StepSpec {
	if st != nil {
		recs, err := LoadStepRecords(ctx, st, pipeRec)
		if err == nil && len(recs) > 0 {
			return StepSpecs(recs)
		}
	}
	return ParseSteps(pipeRec)
}

// StepSpecs converts ordered step records to executable specs.
func StepSpecs(recs []domain.Record) []StepSpec {
	out := make([]StepSpec, 0, len(recs))
	for _, rec := range recs {
		name := rec.StringProp("name")
		if name == "" {
			name = rec.Title()
		}
		kind := rec.StringProp("stepKind")
		if kind == "" {
			kind = "agent"
		}
		var stepArgs map[string]any
		if rawArgs, ok := rec.Props["args"]; ok && rawArgs != nil {
			if b, err := json.Marshal(rawArgs); err == nil {
				_ = json.Unmarshal(b, &stepArgs)
			}
		}
		out = append(out, StepSpec{
			ID:      rec.ID,
			Name:    name,
			Kind:    kind,
			Command: rec.StringProp("command"),
			Expect:  rec.StringProp("expect"),
			Harness: rec.StringProp("harness"),
			Prompt:  rec.StringProp("prompt"),
			Action:  rec.StringProp("action"),
			Args:    stepArgs,

			StepFields: domain.ReadStepFields(rec),
		})
	}
	return out
}

// ParseSteps decodes a pipeline record's `steps` property into typed StepSpecs.
func ParseSteps(rec domain.Record) []StepSpec {
	raw, ok := rec.Props["steps"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []StepSpec
	_ = json.Unmarshal(b, &out)
	return out
}

// ParseStepLogs decodes a run record's `stepLogs` property into StepResults.
func ParseStepLogs(rec domain.Record) []StepResult {
	raw, ok := rec.Props["stepLogs"]
	if !ok || raw == nil {
		return nil
	}
	b, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []StepResult
	_ = json.Unmarshal(b, &out)
	return out
}
