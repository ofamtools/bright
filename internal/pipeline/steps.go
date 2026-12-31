package pipeline

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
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

// StepSource is where the steps of one pipeline are looked up: in the store, or in what a page has
// read of it already.
type StepSource struct {
	Links      []domain.Relation                          // of the pipeline, in any order
	Step       func(ref domain.Ref) (domain.Record, bool) // not when it is gone
	Named      func() []domain.Record                     // the steps that name the pipeline in pipelineId
	EverLinked func() bool                                // had it a has_step link at any time?
}

// StepsOf answers which steps a pipeline has. The run and the page both ask it. The steps that are
// linked to it count. The older ways, steps with a pipelineId and the text in its field steps,
// count only for a pipeline that never had a linked one: from others the owner took the steps out.
func StepsOf(pipe domain.Record, from StepSource) []StepSpec {
	if recs, only := stepRecordsOf(pipe, from); only || len(recs) > 0 {
		return StepSpecs(recs)
	}
	return ParseSteps(pipe)
}

// stepRecordsOf are the records in it, in their order. only means that nothing else counts.
func stepRecordsOf(pipe domain.Record, from StepSource) (recs []domain.Record, only bool) {
	order := map[string]int{}
	for _, rel := range from.Links {
		if rel.From != pipe.Ref() || rel.Edge != "has_step" || rel.To.Kind != "step" {
			continue
		}
		if _, seen := order[rel.To.ID]; seen {
			continue
		}
		if rec, ok := from.Step(rel.To); ok {
			recs = append(recs, rec)
			order[rec.ID] = RelationOrder(rel.Meta, rec.IntProp("order"))
		}
	}
	if only = len(recs) > 0 || from.EverLinked(); !only {
		recs = from.Named()
		for _, rec := range recs {
			order[rec.ID] = rec.IntProp("order")
		}
	}
	slices.SortStableFunc(recs, func(a, b domain.Record) int {
		return cmp.Or(cmp.Compare(order[a.ID], order[b.ID]), cmp.Compare(a.ID, b.ID))
	})
	return recs, only
}

func stepsInStore(ctx context.Context, st *store.Store, pipe domain.Record) (StepSource, error) {
	links, err := st.Related(ctx, pipe.Ref(), "has_step")
	return StepSource{
		Links: links,
		Step: func(ref domain.Ref) (domain.Record, bool) {
			rec, err := st.Get(ctx, ref)
			return rec, err == nil
		},
		Named: func() []domain.Record {
			recs, _ := st.List(ctx, domain.Query{Kind: "step", Filters: map[string]string{"pipelineId": pipe.ID}})
			return recs
		},
		EverLinked: func() bool {
			ever, _ := st.EverLinked(ctx, pipe.Ref(), "has_step")
			return ever
		},
	}, err
}

// LoadStepRecords are the records of the steps of a pipeline, or of a verb, in their order.
func LoadStepRecords(ctx context.Context, st *store.Store, pipeRec domain.Record) ([]domain.Record, error) {
	if st == nil {
		return nil, nil
	}
	from, err := stepsInStore(ctx, st, pipeRec)
	if err != nil {
		return nil, err
	}
	return StepRecordsOf(pipeRec, from), nil
}

// StepRecordsOf is LoadStepRecords for who has read of them already.
func StepRecordsOf(pipe domain.Record, from StepSource) []domain.Record {
	recs, _ := stepRecordsOf(pipe, from)
	return recs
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

// LoadSteps are the steps that a pipeline has now.
func LoadSteps(ctx context.Context, st *store.Store, pipeRec domain.Record) []StepSpec {
	if st == nil {
		return ParseSteps(pipeRec)
	}
	from, err := stepsInStore(ctx, st, pipeRec)
	if err != nil {
		return ParseSteps(pipeRec)
	}
	return StepsOf(pipeRec, from)
}

// StepSpecs converts ordered step records to executable specs, with every field that a step has.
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

			LoopBackTo:         strings.TrimSpace(rec.StringProp("loopBackTo")),
			MaxRetries:         rec.IntProp("maxRetries"),
			AutoFreshRetries:   rec.IntProp("autoFreshRetries"),
			SilentAutoRetrySec: rec.IntProp("silentAutoRetrySec"),
			RequireCleanTree:   rec.BoolProp("requireCleanTree"),
			CommitAfterStep:    rec.BoolProp("commitAfterStep"),
			LockedFiles:        parseStringList(rec.Props["lockedFiles"]),
			ContractSHA:        strings.TrimSpace(rec.StringProp("contractSHA")),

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
