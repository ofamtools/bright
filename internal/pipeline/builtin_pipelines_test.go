package pipeline

import (
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// Use the actual seeded records and the same linked steps the page and runner load.
// In headless mode each agent's output file contains the prompt it would receive.
func TestBuiltInPipelineHandoffs(t *testing.T) {
	r := newRig(t)
	task := r.add("task", "fixture", map[string]any{"title": "Check the search box", "cwd": t.TempDir()})
	pipes, err := r.st.List(r.ctx, domain.Query{Kind: "pipeline"})
	if err != nil {
		t.Fatal(err)
	}
	for _, pipe := range pipes {
		if issues := ValidateSteps(LoadSteps(r.ctx, r.st, pipe)); len(issues) > 0 {
			t.Errorf("%s: %v", pipe.ID, issues)
		}
	}

	// Each entry names the deliverables requested at one stage.
	for id, outputs := range map[string][]string{
		"pipe-bug-fix":      {"repro.md", "cause.md", "fix.md fix.patch", "tests.md", "verdict.md"},
		"pipe-pr-review":    {"scope.md", "findings.md", "feedback.md"},
		"pipe-feature-spec": {"research.md", "spec.md", "review.md"},
		"pipe-hygiene":      {"inventory.md", "violations.md", "remediation.md"},
		"pipe-arena":        {"reviewer-a.md reviewer-b.md", "synthesis.md"},
		"pipe-docs":         {"changes.md", "edits.md docs.patch", "verification.md"},
	} {
		pipe, err := r.st.Get(r.ctx, domain.Ref{Kind: "pipeline", ID: id})
		if err != nil {
			t.Fatal(err)
		}
		if pipe.StringProp("title") == "" || pipe.StringProp("description") == "" || pipe.StringProp("status") != "ready" ||
			!pipe.HasTag("pipeline") || len(pipe.Tags()) < 2 {
			t.Errorf("%s lacks ready status, discovery text or tags: %v", id, pipe.Props)
		}
		steps := LoadSteps(r.ctx, r.st, pipe)
		for _, step := range steps {
			if step.Kind != "agent" || step.Prompt == "" {
				t.Fatalf("%s: expected an agent prompt at %s", id, step.ID)
			}
		}
		run := r.run(id, task.ID)
		m := r.manifest(run)
		if run.StringProp("status") != "passed" || m.PipelineID != id || m.Task == nil || m.Task.ID != task.ID ||
			len(m.Steps) != len(outputs) || len(steps) != len(outputs) {
			t.Fatalf("%s: unexpected run %v", id, run.Props)
		}
		for i, step := range m.Steps {
			if step.StepID != steps[i].ID || step.Status != "passed" {
				t.Errorf("%s stage %d: got %s (%s), want %s passed", id, i+1, step.StepID, step.Status, steps[i].ID)
			}
			body, _, _ := strings.Cut(r.prompt(m, i), handoffHeader)
			if HasVarRef(body) || !strings.Contains(body, m.ManifestPath) || (i == 0 && !strings.Contains(body, task.Title())) {
				t.Errorf("%s: incomplete expansion: %s", step.StepID, body)
			}
			for _, file := range strings.Fields(outputs[i]) {
				if !strings.Contains(body, filepath.Join(m.ArtifactsDir, file)) {
					t.Errorf("%s: missing expanded path to %s", step.StepID, file)
				}
			}
			block := r.handoff(m, i)
			for _, prior := range m.Steps[:i] {
				if !strings.Contains(block, prior.OutputPath) {
					t.Errorf("%s lost the handoff from %s", step.StepID, prior.StepID)
				}
			}
		}
	}
}
