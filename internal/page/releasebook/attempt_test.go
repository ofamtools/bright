package releasebook

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// retried is a release whose run tested twice, and whose record has both tries already.
func retried(found string) (*shelf, Release, *Book) {
	s := newShelf()
	at := func(min int) time.Time { return noon.Add(time.Duration(min) * time.Minute) }
	ran := func(name, id string, spans ...page.StepAttempt) page.StepResult {
		last := spans[len(spans)-1]
		return page.StepResult{ID: id, Name: name, Status: "passed", Attempts: len(spans), History: spans, Started: last.StartedAt, DurationMs: last.Took().Milliseconds()}
	}
	span := func(from, to int, status string) page.StepAttempt {
		return page.StepAttempt{StartedAt: at(from), EndedAt: at(to), Status: status}
	}
	s.add("run", "twice", 0, map[string]any{"status": "passed", "steps": []any{
		map[string]any{"id": "m", "action": "branch.merge_set"},
		map[string]any{"id": "ask"},
		map[string]any{"id": "words"},
		map[string]any{"id": "t", "answers": map[string]any{"failed": map[string]any{"go": "on", "to": "f"}}},
		map[string]any{"id": "b"},
		map[string]any{"id": "f", "action": "branch.find_breaking"},
	}})
	find := ran("Which branch it was", "f", span(8, 10, "passed"))
	find.Output = found
	s.steps["twice"] = []page.StepResult{
		ran("Merge them", "m", span(0, 1, "passed")),
		ran("Written already?", "ask", span(1, 2, "failed")), // it only asks, and the next step follows
		ran("Write", "words", span(2, 4, "passed")),
		ran("The full test", "t", span(4, 8, "failed"), span(10, 13, "passed")),
		ran("Build it", "b", span(13, 20, "passed")),
		find,
	}
	s.release("v4", domain.ReleaseOut, 0, map[string]any{"tries": 2, "runId": "twice"})
	s.part("good", "v4", domain.PartWentOut, 2, map[string]any{"runId": "twice"})
	b := Read(s)
	r, _ := b.Release("v4")
	return s, r, b
}

func TestTriesThatAreWrittenAreNotCountedAgain(t *testing.T) {
	s, r, b := retried("")
	if r.Tries() != 2 || len(r.OfTry(2)) != 1 || len(b.Attempts(s, r)) != 2 {
		t.Errorf("%d tries, %d parts in the 2nd, %d rows", r.Tries(), len(r.OfTry(2)), len(b.Attempts(s, r)))
	}
}

func TestEachTryHasTheTimeOfWhatRanInIt(t *testing.T) {
	s, r, b := retried("")
	tries := b.Attempts(s, r)
	if len(tries) != 2 {
		t.Fatalf("%d tries, want 2", len(tries))
	}
	for i, want := range []struct {
		began time.Time
		took  time.Duration
		why   string
	}{{noon, 10 * time.Minute, "The full test failed"}, {noon.Add(10 * time.Minute), 10 * time.Minute, ""}} {
		if got := tries[i]; !got.Began().Equal(want.began) || got.Took() != want.took || got.Why() != want.why {
			t.Errorf("try %d: began %s, took %s, why %q", i+1, got.Began(), got.Took(), got.Why())
		}
	}
	s, r, b = retried(`{"breaking": [], "onTop": "news"}`)
	if got := b.Attempts(s, r)[0].Why(); got != "the test failed over the news" {
		t.Errorf("what was found out comes first, got %q", got)
	}
}
