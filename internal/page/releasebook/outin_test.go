package releasebook

import (
	"fmt"
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

var noon = time.Date(2026, 12, 26, 12, 0, 0, 0, time.Local)

type shelf struct {
	recs  map[string][]domain.Record
	steps map[string][]page.StepResult
}

func (s *shelf) Records(kind string) iter.Seq[domain.Record] { return slices.Values(s.recs[kind]) }
func (s *shelf) Run(run domain.Record) page.RunInfo          { return page.RunInfo{Results: s.steps[run.ID]} }
func (s *shelf) TrackedTasks(lane domain.Ref) []string {
	return map[string][]string{"linked": {"tracked"}}[lane.ID]
}

func (s *shelf) add(kind, id string, ago time.Duration, props map[string]any) {
	s.recs[kind] = append(s.recs[kind], domain.Record{Kind: kind, ID: id, Props: props, CreatedAt: noon.Add(-ago), UpdatedAt: noon.Add(-ago)})
}

func (s *shelf) release(version, state string, ago time.Duration, more map[string]any) {
	props := map[string]any{"version": version, "state": state, "repoId": "repo", "madeBy": "queue", "summary": "About " + version}
	if state == domain.ReleaseOut {
		props["releasedAt"] = noon.Add(-ago).Format(time.RFC3339)
	}
	for k, v := range more {
		props[k] = v
	}
	s.add("release", version, ago, props)
}

// entry hands a branch in for a task, or for a lane.
func (s *shelf) entry(id, state, link, to string, more map[string]any) {
	props := map[string]any{"title": "Work on " + id, "queueId": "q", "branch": id, "state": state, link: to, "stateSince": noon.Add(-3 * time.Hour).Format(time.RFC3339)}
	for k, v := range more {
		props[k] = v
	}
	s.add("queue_entry", id, 5*time.Hour, props)
}

func (s *shelf) part(entry, version, outcome string, try int, more map[string]any) {
	props := map[string]any{"title": entry, "branch": entry, "entryId": entry, "releaseId": version, "outcome": outcome, "try": try}
	for k, v := range more {
		props[k] = v
	}
	s.add("release_part", fmt.Sprint(entry, version, try), 0, props)
}

func newShelf() *shelf {
	s := &shelf{recs: map[string][]domain.Record{}, steps: map[string][]page.StepResult{}}
	s.add("queue", "q", 0, map[string]any{"repoId": "repo"})
	s.release("v3", domain.ReleaseAtWork, 10*time.Minute, map[string]any{"runId": "at-work", "tries": 1})
	s.release("v2", domain.ReleaseOut, 6*time.Hour, map[string]any{"tries": 2})
	s.release("v1", domain.ReleaseOut, 30*time.Hour, nil)
	s.add("run", "at-work", 10*time.Minute, map[string]any{"status": "running"})
	s.steps["at-work"] = []page.StepResult{{ID: "t", Name: "The full test", Status: "running", DurationMs: 180_000}}
	return s
}

// said is all of it: a title or a row on each line.
func (s *shelf) said(kind, id string) string {
	var out strings.Builder
	for _, part := range PlacesOf(s).OutIn(s, domain.Ref{Kind: kind, ID: id}, noon).Parts {
		fmt.Fprintln(&out, part.Title)
		for _, r := range part.Rows {
			fmt.Fprintln(&out, strings.TrimSpace(strings.Join([]string{r.Sign, r.Name, "|", r.Says, "|", r.When, "|", r.Open.String()}, " ")))
		}
	}
	return out.String()
}

func (s *shelf) wants(t *testing.T, kind, id string, lines ...string) {
	t.Helper()
	got := s.said(kind, id)
	for _, line := range lines {
		if !strings.Contains(got, line) {
			t.Errorf("%s %s does not say %q:\n%s", kind, id, line, got)
		}
	}
}

func TestWorkThatIsOutNamesItsRelease(t *testing.T) {
	s := newShelf()
	s.entry("late", domain.EntryDone, "taskId", "wish", nil)
	s.part("late", "v2", domain.PartStopped, 1, nil)
	s.part("late", "v2", domain.PartWentOut, 2, nil)
	s.wants(t, "task", "wish", "✓ Out in v2 | About v2 | today 06:00 | release:v2", "With | the 2nd try")
	s.wants(t, "queue_entry", "late", "✓ Out in v2")
	if got := s.said("task", "wish"); strings.Contains(got, "BRANCHES") || strings.Contains(got, "TRIED") {
		t.Errorf("one branch that is out says more than that:\n%s", got)
	}

	s.entry("early", domain.EntryDone, "taskId", "wish", nil)
	s.part("early", "v1", domain.PartWentOut, 1, nil)
	s.wants(t, "task", "wish", "✓ Out in v2", "Before that | v1 |", "BRANCHES (2)")
	if got := PlacesOf(s).Short(domain.Ref{Kind: "task", ID: "wish"}); got != "out in v2 +1" {
		t.Errorf("a row says %q", got)
	}
}

func TestWorkThatIsNotOutSaysWhy(t *testing.T) {
	waited := map[string]any{"readyAt": noon.Add(-time.Minute).Format(time.RFC3339)}
	for _, tc := range []struct {
		state, outcome, want string
		more                 map[string]any
	}{
		{domain.EntryTaken, domain.PartTaken, "◷ Not out yet | in v3 · The full test: 3 minutes | for 3h | release:v3", nil},
		{domain.EntryReady, "", "◷ Not out yet | ready, goes with the version after v3 | for 3h", waited},
		{domain.EntryReady, "", "Why not now | v3 began before it was ready |", waited},
		{domain.EntryGettingReady, "", "is made ready · The review", map[string]any{"readyRunId": "review"}},
		{domain.EntryWaitsForYou, "", "? Not out yet | waits for you: which colour? |", map[string]any{"reason": "which colour?"}},
		{domain.EntryGivenBack, domain.PartWentBack, "went back from v2: a test fails with it", map[string]any{"reason": "a test fails with it"}},
		{domain.EntryGivenBack, domain.PartWentBack, "TRIED BEFORE (1)\n✗ v2 | 1st try: a test fails with it", map[string]any{"reason": "a test fails with it"}},
		{domain.EntryClosed, "", "✗ Not out | it was given up", nil},
	} {
		s := newShelf()
		s.add("run", "review", 0, map[string]any{"status": "running"})
		s.steps["review"] = []page.StepResult{{ID: "r", Name: "The review", Status: "running"}}
		s.entry("work", tc.state, "taskId", "wish", tc.more)
		switch tc.outcome {
		case domain.PartTaken:
			s.part("work", "v3", tc.outcome, 1, nil)
		case domain.PartWentBack:
			s.part("work", "v2", tc.outcome, 1, map[string]any{"reason": "a test fails with it"})
		}
		s.wants(t, "task", "wish", tc.want)
	}
}

// A lane counts for the lanes above it and for its task. A task with several branches is out when all are.
func TestLanesCountForTheirTask(t *testing.T) {
	s := newShelf()
	s.add("lane", "root", 0, map[string]any{"taskId": "wish"})
	s.add("lane", "below", 0, map[string]any{"parentId": "root"})
	s.add("lane", "linked", 0, nil)
	s.entry("one", domain.EntryDone, "laneId", "below", nil)
	s.part("one", "v2", domain.PartWentOut, 1, nil)
	s.wants(t, "lane", "root", "✓ Out in v2")
	s.wants(t, "task", "wish", "✓ Out in v2")

	s.entry("two", domain.EntryWaitsForYou, "laneId", "root", nil)
	s.wants(t, "task", "wish", "? Not out yet", "So far | 1 of 2 branches is out, in v2")
	s.wants(t, "lane", "below", "✓ Out in v2")

	s.entry("three", domain.EntryReady, "laneId", "linked", nil)
	s.wants(t, "task", "tracked", "Not out yet")
	if got := s.said("task", "other"); got != "" {
		t.Errorf("a task without a branch says\n%s", got)
	}
}

// An agent hands in for another: the entry has its own lane, and the lane of the work has the worktree.
func TestTheLaneOfTheWorktreeCounts(t *testing.T) {
	s := newShelf()
	s.add("worktree", "tree", 0, map[string]any{"path": "/tree", "branch": "work"})
	s.add("worktree", "reused", 0, map[string]any{"path": "/reused", "branch": "newer"})
	s.add("lane", "hands-in", 0, nil)
	s.add("lane", "above", 0, map[string]any{"taskId": "wish"})
	s.add("lane", "works", 0, map[string]any{"parentId": "above", "worktreeId": "tree"})
	s.add("lane", "helps", 0, map[string]any{"worktreeId": "tree"})
	s.add("lane", "later", 0, map[string]any{"worktreeId": "reused"})
	s.entry("work", domain.EntryDone, "laneId", "hands-in", map[string]any{"path": "/tree"})
	s.part("work", "v2", domain.PartWentOut, 1, nil)
	s.entry("old", domain.EntryDone, "laneId", "hands-in", map[string]any{"path": "/reused"})
	s.part("old", "v1", domain.PartWentOut, 1, map[string]any{"worktreeId": "reused"})
	for _, lane := range []string{"hands-in", "works", "helps", "above"} {
		s.wants(t, "lane", lane, "✓ Out in v2")
	}
	s.wants(t, "task", "wish", "✓ Out in v2")
	if got := s.said("lane", "later"); got != "" {
		t.Errorf("the folder has another branch now, and its lane says\n%s", got)
	}
}

// A branch that was handed in again speaks through its last entry, and keeps the tries of the one before.
// After it went out, more work on it is another one.
func TestWorkHandedInAgain(t *testing.T) {
	s := newShelf()
	s.entry("first", domain.EntryGivenBack, "taskId", "wish", nil)
	s.part("first", "v2", domain.PartWentBack, 1, map[string]any{"reason": "it clashes"})
	s.entry("again", domain.EntryReady, "taskId", "wish", map[string]any{"replacesId": "first"})
	s.wants(t, "task", "wish", "ready, goes with", "✗ v2 | 1st try: it clashes")
	if got := s.said("task", "wish"); strings.Contains(got, "BRANCHES") {
		t.Errorf("handed in twice counts as two:\n%s", got)
	}

	s.entry("done", domain.EntryDone, "taskId", "both", nil)
	s.part("done", "v1", domain.PartWentOut, 1, nil)
	s.entry("more", domain.EntryReady, "taskId", "both", map[string]any{"replacesId": "done"})
	s.wants(t, "task", "both", "So far | 1 of 2 branches is out, in v1")
}

// An old release has parts and no entries.
func TestPartsWithoutAnEntry(t *testing.T) {
	s := newShelf()
	s.add("release_part", "old", 0, map[string]any{"title": "feat/old", "branch": "feat/old", "releaseId": "v1", "outcome": domain.PartWentOut, "worktreeId": "tree"})
	s.wants(t, "worktree", "tree", "✓ Out in v1")
}

func BenchmarkPlaces(b *testing.B) {
	s := newShelf()
	for i := range 900 {
		id := fmt.Sprint("e", i)
		s.add("lane", "l"+id, 0, map[string]any{"taskId": "t" + id})
		s.entry(id, domain.EntryDone, "laneId", "l"+id, nil)
		s.part(id, fmt.Sprint("r", i%150), domain.PartWentOut, 1, nil)
		s.add("run", "u"+id, 0, map[string]any{"status": "passed"})
	}
	for i := range 150 {
		s.release(fmt.Sprint("r", i), domain.ReleaseOut, time.Duration(i)*time.Hour, nil)
	}
	b.Run("read", func(b *testing.B) {
		for b.Loop() {
			PlacesOf(s)
		}
	})
	p := PlacesOf(s)
	b.Run("row", func(b *testing.B) {
		for b.Loop() {
			p.Short(domain.Ref{Kind: "task", ID: "te7"})
		}
	})
}
