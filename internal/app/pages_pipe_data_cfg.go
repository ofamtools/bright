package app

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/pipeline"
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

// pipeStepCache is which steps the pipelines have, until something is saved. The page asks at each
// frame, and the answer for a pipeline without steps is in the history.
type pipeStepCache struct {
	epoch int64
	of    map[string][]pipeline.StepSpec // by the ID of the pipeline
}

// steps gives the steps of a pipeline, and reads them only when something was saved since.
func (k *pipeStepCache) steps(epoch int64, pipeID string, read func() []pipeline.StepSpec) []pipeline.StepSpec {
	if k.of == nil || k.epoch != epoch {
		k.epoch, k.of = epoch, map[string][]pipeline.StepSpec{}
	}
	specs, ok := k.of[pipeID]
	if !ok {
		specs = read()
		k.of[pipeID] = specs
	}
	return specs
}

// stepsOf asks what a run asks too, with what the page has read already.
func (c *dataCache) stepsOf(pipe domain.Record) []pipeline.StepSpec {
	return c.pipeSteps.steps(c.epoch, pipe.ID, func() []pipeline.StepSpec { return c.readSteps(pipe) })
}

func (u *uiState) stepsOf(pipe domain.Record) []pipeline.StepSpec {
	return u.cache.stepsOf(pipe)
}

func (c *dataCache) readSteps(pipe domain.Record) []pipeline.StepSpec {
	return pipeline.StepsOf(pipe, pipeline.StepSource{
		Links: c.dotRels,
		Step: func(ref domain.Ref) (domain.Record, bool) {
			if rec, ok := c.dotRecords[ref]; ok {
				return rec, true
			}
			rec, err := c.stored.Get(context.Background(), ref) // an archived one, which runs too
			return rec, err == nil
		},
		Named: func() (named []domain.Record) {
			for _, rec := range c.list("step") {
				if rec.StringProp("pipelineId") == pipe.ID {
					named = append(named, rec)
				}
			}
			return named
		},
		EverLinked: func() bool {
			ever, _ := c.stored.EverLinked(context.Background(), pipe.Ref(), "has_step")
			return ever
		},
	})
}

// pipelineSteps is what a pipeline runs, as the page shows it.
func (l *library) pipelineSteps(pipe domain.Record) []page.Step {
	specs := l.ui.stepsOf(pipe)
	out := make([]page.Step, len(specs))
	for i, spec := range specs {
		rec, _ := l.ui.loaded(domain.Ref{Kind: "step", ID: spec.ID})
		out[i] = page.Step{
			ID: spec.ID, Name: spec.Name, Kind: spec.Kind, Harness: spec.Harness, Starred: rec.BoolProp("starred"),
			Detail: cmp.Or(spec.Prompt, spec.Command, spec.Expect, spec.Action),
			Prompt: spec.Prompt, Command: spec.Command, Expect: spec.Expect, Action: spec.Action, Args: spec.Args,
		}
	}
	return out
}

func (a *App) runInfo(run domain.Record) page.RunInfo {
	tasks := a.ui.cachedTasks()
	task, _ := runTaskLabel(run, tasks)
	info := page.RunInfo{Task: task, Header: formatSelectedRunHeader(run, tasks)}
	info.Results, info.Ticking = dispatch.StepResults(a.runs.steps(run), time.Now())
	return info
}

func (l *library) stepRecords(pipe domain.Record) []domain.Record {
	w, ctx := l.shown(), context.Background()
	if w == nil {
		return nil
	}
	return pipeline.StepRecordsOf(pipe, pipeline.StepSource{
		Links: w.Links(pipe.Ref()),
		Step: func(ref domain.Ref) (domain.Record, bool) {
			rec, err := w.Get(ctx, ref)
			return rec, err == nil
		},
		Named: func() []domain.Record {
			recs, _ := w.Query(ctx, domain.Query{Kind: "step", Filters: map[string]string{"pipelineId": pipe.ID}})
			return recs
		},
		EverLinked: func() bool {
			ever, _ := w.EverLinked(ctx, pipe.Ref(), "has_step")
			return ever
		},
	})
}

// pipelineChoice is the ID of the "pipeline" or "run" selected on the Pipelines page.
func (a *App) pipelineChoice(name string) string {
	f, _ := a.factsOf(pagePipelines)
	return f.Extra[name]
}

func (a *App) selectedPipeline() (domain.Record, bool) {
	id := a.pipelineChoice("pipeline")
	for pipe := range a.lib.cachedRecords("pipeline") {
		if pipe.ID == id {
			return pipe, true
		}
	}
	return domain.Record{}, false
}
