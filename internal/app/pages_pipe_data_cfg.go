package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/pipeline"
)

func runTaskLabel(run domain.Record, tasks []domain.Record) (string, string) {
	id := run.StringProp("taskId")
	if id == "" {
		return "", ""
	}
	for _, task := range tasks {
		if task.ID == id {
			return task.Title(), strings.TrimSpace(task.StringProp("status") + " " + task.StringProp("priority"))
		}
	}
	return cmp.Or(run.StringProp("taskTitle"), id), ""
}

func formatSelectedRunHeader(run domain.Record, tasks []domain.Record) string {
	title, state := runTaskLabel(run, tasks)
	task := "no task"
	if title != "" {
		task = "◆ " + title
		if state != "" {
			task += " [" + state + "]"
		}
	}
	label := fmt.Sprintf("Selected Run %s · %s · %s · %s", run.Title(), task, run.StringProp("status"), run.StringProp("summary"))
	if run.StringProp("manifestPath") != "" {
		label += " · manifest"
	}
	return label
}

// cachedPipelineSteps uses the same attachment order and legacy fallbacks as LoadSteps.
func cachedPipelineSteps(pipe domain.Record, relations []domain.Relation, byRef map[domain.Ref]domain.Record, steps []domain.Record) []pipeline.StepSpec {
	var records []domain.Record
	order := make(map[string]int)
	for _, rel := range relations {
		if rel.From != pipe.Ref() || rel.Edge != "has_step" || rel.To.Kind != "step" {
			continue
		}
		if _, seen := order[rel.To.ID]; seen {
			continue
		}
		if rec, ok := byRef[rel.To]; ok {
			records = append(records, rec)
			order[rec.ID] = pipeline.RelationOrder(rel.Meta, rec.IntProp("order"))
		}
	}
	if len(records) == 0 {
		for _, rec := range steps {
			if rec.StringProp("pipelineId") == pipe.ID {
				records = append(records, rec)
				order[rec.ID] = rec.IntProp("order")
			}
		}
	}
	if len(records) == 0 {
		return pipeline.ParseSteps(pipe)
	}
	slices.SortFunc(records, func(a, b domain.Record) int {
		return cmp.Or(cmp.Compare(order[a.ID], order[b.ID]), cmp.Compare(a.ID, b.ID))
	})
	return pipeline.StepSpecs(records)
}

// pipelineSteps is what a pipeline runs, as the page shows it.
func (a *App) pipelineSteps(pipe domain.Record) []page.Step {
	c := &a.ui.cache
	specs := cachedPipelineSteps(pipe, c.dotRels, c.dotRecords, c.steps)
	out := make([]page.Step, len(specs))
	for i, spec := range specs {
		rec := c.dotRecords[domain.Ref{Kind: "step", ID: spec.ID}]
		out[i] = page.Step{
			Name: spec.Name, Kind: spec.Kind, Harness: spec.Harness, Starred: rec.BoolProp("starred"),
			Detail: cmp.Or(spec.Prompt, spec.Command, spec.Expect, spec.Action),
		}
	}
	return out
}

func (a *App) runInfo(run domain.Record) page.RunInfo {
	tasks := a.ui.cache.tasks
	task, _ := runTaskLabel(run, tasks)
	info := page.RunInfo{Task: task, Header: formatSelectedRunHeader(run, tasks)}
	for _, l := range pipeline.ParseStepLogs(run) {
		info.Results = append(info.Results, page.StepResult{Status: l.Status, Output: l.Output, DurationMs: l.DurationMs})
	}
	return info
}

func (a *App) stepRecords(pipe domain.Record) []domain.Record {
	recs, err := pipeline.LoadStepRecords(context.Background(), a.store, pipe)
	if err != nil {
		return nil
	}
	return recs
}

// pipelineChoice is the ID of the "pipeline" or "run" selected on the Pipelines page.
func (a *App) pipelineChoice(name string) string {
	f, _ := a.factsOf(pagePipelines)
	return f.Extra[name]
}

func (a *App) selectedPipeline() (domain.Record, bool) {
	id := a.pipelineChoice("pipeline")
	for pipe := range a.cachedRecords("pipeline") {
		if pipe.ID == id {
			return pipe, true
		}
	}
	return domain.Record{}, false
}

// copyPipelineCursor exists only for pipelines_manifest_contract_test.go, which is locked
// and reads these two fields. Nothing else may read them.
func (a *App) copyPipelineCursor() {
	f, _ := a.factsOf(pagePipelines)
	a.ui.pipeIdx = slices.IndexFunc(a.ui.cache.pipelines, func(p domain.Record) bool { return p.ID == f.Extra["pipeline"] })
	if f.Extra["focus"] == "runs" {
		a.ui.pipeRunIdx = f.Cursor.At
	}
}
