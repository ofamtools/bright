package page

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// StepRecord resolves the stored `step` domain.Record for a pipeline run step (or builds an
// inspectable `step` record from StepResult / Step plan when the step is inline and not stored
// separately). Live execution metadata from the run is overlaid on a clone so Inspector and
// contextual actions see both the step definition and its current execution state.
func StepRecord(s Snapshot, run domain.Record, res StepResult, plan Step) (domain.Record, bool) {
	id := strings.TrimSpace(cmp.Or(res.ID, plan.ID))
	name := strings.TrimSpace(cmp.Or(res.Name, plan.Name, id))
	if id == "" && name == "" {
		return domain.Record{}, false
	}
	var rec domain.Record
	if s != nil && id != "" {
		if stored, ok := s.Record(domain.Ref{Kind: "step", ID: id}); ok {
			rec = stored.Clone()
		}
	}
	if rec.Ref().IsZero() {
		stepID := id
		if stepID == "" {
			stepID = fmt.Sprintf("%s:%s", cmp.Or(run.ID, "step"), strings.ToLower(strings.ReplaceAll(name, " ", "-")))
		}
		rec = domain.Record{
			Kind:  "step",
			ID:    stepID,
			Props: map[string]any{},
		}
	}
	if rec.Props == nil {
		rec.Props = map[string]any{}
	}
	if strings.TrimSpace(rec.StringProp("name")) == "" && name != "" {
		rec.Props["name"] = name
	}
	if strings.TrimSpace(rec.StringProp("title")) == "" && name != "" {
		rec.Props["title"] = name
	}
	if kind := strings.TrimSpace(cmp.Or(res.Kind, plan.Kind)); kind != "" && strings.TrimSpace(rec.StringProp("stepKind")) == "" {
		rec.Props["stepKind"] = kind
	}
	if plan.Harness != "" && strings.TrimSpace(rec.StringProp("harness")) == "" {
		rec.Props["harness"] = plan.Harness
	}
	if plan.Command != "" && strings.TrimSpace(rec.StringProp("command")) == "" {
		rec.Props["command"] = plan.Command
	}
	if plan.Prompt != "" && strings.TrimSpace(rec.StringProp("prompt")) == "" {
		rec.Props["prompt"] = plan.Prompt
	}
	if plan.Expect != "" && strings.TrimSpace(rec.StringProp("expect")) == "" {
		rec.Props["expect"] = plan.Expect
	}
	if plan.Action != "" && strings.TrimSpace(rec.StringProp("action")) == "" {
		rec.Props["action"] = plan.Action
	}
	if run.ID != "" {
		rec.Props["runId"] = run.ID
		if pid := strings.TrimSpace(run.StringProp("pipelineId")); pid != "" && strings.TrimSpace(rec.StringProp("pipelineId")) == "" {
			rec.Props["pipelineId"] = pid
		}
	} else if pid := strings.TrimSpace(run.StringProp("pipelineId")); pid != "" && strings.TrimSpace(rec.StringProp("pipelineId")) == "" {
		rec.Props["pipelineId"] = pid
	}
	if res.Status != "" {
		rec.Props["status"] = res.Status
	}
	if res.Pane != "" {
		rec.Props["paneId"] = res.Pane
	}
	if res.DurationMs > 0 {
		rec.Props["durationMs"] = res.DurationMs
	}
	if res.Attempts > 0 {
		rec.Props["attempts"] = res.Attempts
	}
	if !res.Started.IsZero() {
		rec.Props["startedAt"] = res.Started.UTC().Format(time.RFC3339)
	}
	return rec, true
}
