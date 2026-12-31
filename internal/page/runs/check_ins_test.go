package runs

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

type asked struct{ *store }

func (a asked) CheckIns(string) []domain.Record { return a.recs["check_in"] }

func TestAStepShowsHowItGoes(t *testing.T) {
	d := newStore()
	d.busy = []string{"wash"}
	d.run("wash", "running", time.Minute, "", page.StepResult{ID: "build", Name: "Build", Kind: "agent", Status: "running", Started: now.Add(-34 * time.Minute), DurationMs: (34 * time.Minute).Milliseconds()})
	ago := func(m int) string { return now.Add(-time.Duration(m) * time.Minute).UTC().Format(time.RFC3339) }
	add := func(id, state string, props map[string]any) {
		props["state"], props["stepId"], props["startedAt"] = state, "build", ago(34)
		d.add("check_in", id, 0, props)
	}
	add("a", "asked", map[string]any{"text": "Done?", "askedAt": ago(24)})
	add("b", "answered", map[string]any{"text": "So long?", "askedAt": ago(4), "answeredAt": ago(3), "doing": "folding", "holdup": "a sock", "left": "two shirts"})
	add("d", "dropped", map[string]any{"text": "So long?", "dueAt": ago(14), "notAsked": true, "note": "A later question took its place"})
	add("e", "asked", map[string]any{"text": "Stuck?", "askedAt": ago(8), "askedAtWork": true})
	add("c", "planned", map[string]any{"text": "So long?", "dueAt": ago(-6)})
	p := Spec().New().(*Page)
	s := asked{d}
	p.Do(page.Settle{W: 140, H: 40}, s)
	r, ok := p.data.runByID("wash")
	if want := "Build: Claude is at work, after 31 minutes: folding · held up by: a sock · still to do: two shirts"; !ok || r.sentence() != want {
		t.Errorf("%q, want %q", r.sentence(), want)
	}
	p.Do(page.Command{Name: "activate"}, s)
	out := screenOf(p, s)
	last := -1
	for _, want := range []string{"HOW IT GOES  running for 34 minutes", "Mabuchii asks at 15:06: So long?", "31 minutes", "folding", "30 minutes", "26 minutes", "Mabuchii asked. It is busy, has not read it yet: Stuck?", "Not asked", "It worked without a break", "10 minutes", "Mabuchii asked: Done?"} {
		at := strings.Index(out, want)
		if at <= last {
			t.Errorf("%q is not there, or not in its place:\n%s", want, out)
		}
		last = at
	}

	// Nobody asks for a run that was left behind.
	d.busy = []string{}
	d.recs["run"][0].UpdatedAt = now.Add(-time.Hour)
	p.Do(page.Settle{W: 140, H: 40}, s)
	if out := screenOf(p, s); !strings.Contains(out, "no sign of life") || strings.Contains(out, "Mabuchii asks at") || !strings.Contains(out, "folding") {
		t.Errorf("a run left behind:\n%s", out)
	}

	d.busy, d.recs["run"][0].UpdatedAt = []string{"wash"}, now

	d.add("decision", "why", 0, map[string]any{"status": "open"})
	d.recs["check_in"][1].Props["stuck"], d.recs["check_in"][1].Props["decisionId"] = true, "why"
	p = Spec().New().(*Page)
	p.Do(page.Settle{W: 140, H: 40}, s)
	p.Do(page.Command{Name: "activate"}, s)
	if out := screenOf(p, s); !strings.Contains(out, "needs a look at step 1 of 1") || !strings.Contains(out, "it needs: a sock") {
		t.Errorf("a stuck step does not say so:\n%s", out)
	}

	// What was said stays when the step fails.
	d.recs["run"][0].Props["status"] = "failed"
	d.results["wash"][0].Status = "failed"
	p.Do(page.Settle{W: 140, H: 40}, s)
	if out := screenOf(p, s); !strings.Contains(out, "HOW IT GOES") || !strings.Contains(out, "folding") {
		t.Errorf("the failed step does not show it:\n%s", out)
	}
}
