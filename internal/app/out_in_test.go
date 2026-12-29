package app

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

// outInHub has a task of which one branch is out and one is not, with a lane for each.
func outInHub(t *testing.T) *hubUI {
	u := newHub(t, 132, 42)
	at := func(ago time.Duration) string { return time.Now().Add(-ago).Format(time.RFC3339) }
	u.add("repo", "hall", map[string]any{"title": "hall", "path": "/nowhere/hall"})
	u.add("queue", "basket", map[string]any{"title": "Basket", "repoId": "hall"})
	u.add("task", "wish", map[string]any{"title": "Lamps that dim", "status": "in_progress"})
	u.add("lane", "dim", map[string]any{"title": "The dimmer", "laneStatus": "merged", "taskId": "wish", "branch": "feat/dim"})
	u.add("lane", "bulb", map[string]any{"title": "A new bulb", "laneStatus": "review", "taskId": "wish", "branch": "feat/bulb"})
	u.add("lane", "plan", map[string]any{"title": "A plan", "laneStatus": "planned", "taskId": "wish", "branch": "feat/plan"})
	u.add("release", "rel-7", map[string]any{"title": "v0.7.0: Light", "version": "v0.7.0", "summary": "Light", "state": domain.ReleaseOut, "repoId": "hall", "madeBy": "queue", "tries": 2, "releasedAt": at(2 * time.Hour)})
	u.add("queue_entry", "e-dim", map[string]any{"title": "Dim the lamps", "queueId": "basket", "branch": "feat/dim", "state": domain.EntryDone, "laneId": "dim", "taskId": "wish"})
	u.add("queue_entry", "e-bulb", map[string]any{"title": "Use the new bulb", "queueId": "basket", "branch": "feat/bulb", "state": domain.EntryWaitsForYou, "reason": "Which socket should it have?", "laneId": "bulb", "taskId": "wish", "stateSince": at(3 * time.Hour)})
	u.add("release_part", "p-dim", map[string]any{"title": "Dim the lamps", "releaseId": "rel-7", "entryId": "e-dim", "branch": "feat/dim", "try": 2, "outcome": domain.PartWentOut, "laneId": "dim", "taskId": "wish"})
	u.add("release_part", "p-bulb", map[string]any{"title": "Use the new bulb", "releaseId": "rel-7", "entryId": "e-bulb", "branch": "feat/bulb", "try": 1, "outcome": domain.PartWentBack, "reason": "a test fails with it", "laneId": "bulb", "taskId": "wish"})
	return u
}

func (u *hubUI) record(kind, id string) string {
	u.t.Helper()
	u.a.refreshCacheIfNeeded()
	u.a.openRecordShow(domain.Ref{Kind: kind, ID: id})
	return u.screen()
}

func TestRecordsSayInWhichReleaseTheirWorkIs(t *testing.T) {
	u := outInHub(t)
	task := u.record("task", "wish")
	for _, want := range []string{"RELEASE", "? Not out yet", "waits for you: Which socket should it have?", "1 of 2 branches is out, in v0.7.0", "TRIED BEFORE (1)", "BRANCHES (2)", "in v0.7.0"} {
		if !strings.Contains(task, want) {
			t.Errorf("the task does not say %q:\n%s", want, task)
		}
	}
	if lane := u.record("lane", "dim"); !strings.Contains(lane, "✓ Out in v0.7.0") || !strings.Contains(lane, "the 2nd try") {
		t.Errorf("the lane:\n%s", lane)
	}
	if plan := u.record("lane", "plan"); strings.Contains(plan, "out yet") || strings.Contains(plan, "Out in") {
		t.Errorf("nothing was handed in for this lane:\n%s", plan)
	}

	u.set("setting", domain.ReleaseOnRecordsSetting, "value", false)
	if off := u.record("task", "wish"); strings.Contains(off, "out yet") || strings.Contains(off, "BRANCHES (2)") || strings.Contains(off, "waits for you") {
		t.Errorf("the setting is off:\n%s", off)
	}
}

// Enter on the answer goes to the page of the release, and ctrl+o back to the record.
func TestEnterGoesFromARecordToItsRelease(t *testing.T) {
	u := outInHub(t)
	u.record("lane", "dim")
	u.press("g", "g", "enter")
	if u.a.ui.page != pageRelease || u.a.shownRelease().ID != "rel-7" {
		t.Fatalf("enter went to %q %v:\n%s", u.a.ui.page, u.a.shownRelease(), u.screen())
	}
	u.press("ctrl+o")
	if got := u.screen(); u.a.ui.page != pageShow || !strings.Contains(got, "✓ Out in v0.7.0") {
		t.Errorf("ctrl+o went to %q:\n%s", u.a.ui.page, got)
	}
}
