package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// makesVersions gives the run of the lab the steps by which Mabuchii knows that it makes a release.
func (l *releaseLab) makesVersions() {
	l.Helper()
	steps := []any{map[string]any{"id": "iron", "name": "Iron", "kind": "record", "action": "branch.push", "args": map[string]any{"tag": "v1.0.0"}}}
	if _, err := l.st.Patch(l.Context(), domain.Ref{Kind: "run", ID: "dry"}, map[string]any{"steps": steps}); err != nil {
		l.Fatal(err)
	}
}

func (l *releaseLab) record() (rel domain.Record, outcomes map[string]string) {
	l.Helper()
	rels, _ := l.st.List(l.Context(), domain.Query{Kind: "release"})
	if len(rels) != 1 {
		l.Fatalf("%d releases, want 1", len(rels))
	}
	parts, _ := l.st.List(l.Context(), domain.Query{Kind: "release_part"})
	outcomes = map[string]string{}
	for _, p := range parts {
		outcomes[p.StringProp("branch")] = p.StringProp("outcome")
	}
	return rels[0], outcomes
}

// TestTheActionsOfARunWriteItsRelease goes the way of a run with the actions that every saved pipeline
// has, and nothing else.
func TestTheActionsOfARunWriteItsRelease(t *testing.T) {
	l := newReleaseLab(t)
	l.makesVersions()
	if _, err := l.d.Execute(t.Context(), "queue.take", map[string]any{"id": "basket", "runId": "dry"}); err != nil {
		t.Fatal(err)
	}
	l.do("queue.give_back", map[string]any{"id": l.ids["b"], "reason": "Not this one", "runId": "dry"})
	set, _ := l.do("branch.merge_set", map[string]any{"path": l.repo, "branches": []string{l.heads[0], l.heads[2]}, "into": l.into, "runId": "dry"})
	l.do("branch.next_tag", map[string]any{"path": l.repo, "prefix": "v", "part": "patch", "runId": "dry"})
	if rel, _ := l.record(); rel.StringProp("version") != "v0.0.1" || rel.StringProp("base") != set["base"] {
		t.Fatalf("%v", rel.Props)
	}

	// The remote refuses it: then the release is not out.
	hook := filepath.Join(l.bare, "hooks", "update")
	l.put(hook, "#!/bin/sh\nexit 1\n")
	if err := os.Chmod(hook, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := l.d.Execute(t.Context(), "branch.push", l.push(set["commit"])); err == nil {
		t.Fatal("the push went through")
	}
	if rel, _ := l.record(); rel.StringProp("state") != domain.ReleaseAtWork {
		t.Fatalf("nothing was pushed, and it says %s", rel.StringProp("state"))
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	l.do("branch.push", l.push(set["commit"]))
	l.do("queue.done", map[string]any{"branches": set["merged"], "runId": "dry"})
	rel, got := l.record()
	if rel.StringProp("state") != domain.ReleaseOut || rel.StringProp("commit") != set["commit"] || rel.StringProp("version") != "v1.0.0" {
		t.Fatalf("%v", rel.Props)
	}
	if got["a"] != domain.PartWentOut || got["b"] != domain.PartWentBack || got["c"] != domain.PartWentOut {
		t.Fatalf("%v", got)
	}
}

// TestAReleaseGoesOutWithoutItsRecord: that the record cannot be written stops nothing.
func TestAReleaseGoesOutWithoutItsRecord(t *testing.T) {
	l := newReleaseLab(t)
	l.makesVersions()
	l.st.GuardWrites("release", func(context.Context, domain.Record, domain.Record) error { return errors.New("no room") })
	set, _ := l.do("branch.merge_set", map[string]any{"path": l.repo, "branches": l.heads, "into": l.into, "runId": "dry"})
	l.do("branch.push", l.push(set["commit"]))
	l.do("queue.done", map[string]any{"branches": set["merged"], "runId": "dry"})
	if l.git(l.bare, "rev-parse", "v1.0.0^{commit}") != set["commit"] || l.states() != "done done done" {
		t.Fatalf("it is not out: %s", l.states())
	}
}

// TestAReleaseByHand is about the actions for what no pipeline does.
func TestAReleaseByHand(t *testing.T) {
	l := newReleaseLab(t)
	l.make("task", "wish", map[string]any{"title": "A wish"})
	do := func(action string, args map[string]any) Result {
		t.Helper()
		res, err := l.d.Execute(t.Context(), action, args)
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		return res
	}
	rel := do("release.open", map[string]any{"queueId": "basket", "version": "v2.0.0", "summary": "Big"}).Done.(domain.Record)
	l.refused("release.open", map[string]any{"queueId": "basket"}, "is not out yet")
	part := do("release.add_part", map[string]any{"id": rel.ID, "entryId": l.ids["a"], "taskId": "wish"}).Done.(domain.Record)
	if part.StringProp("branch") != "a" || part.IntProp("try") != 1 {
		t.Errorf("%v", part.Props)
	}
	do("release.set_outcome", map[string]any{"id": part.ID, "outcome": "left_out", "reason": "Later"})
	if got := do("record.find_release", map[string]any{"kind": "task", "id": "wish"}); got.Message != "Last in v2.0.0: Big" {
		t.Error(got.Message)
	}
	if got := do("record.why_not_out", map[string]any{"kind": "task", "id": "wish"}); got.Message != "Not out yet: a release is at work with it" {
		t.Error(got.Message)
	}
	do("release.give_up", map[string]any{"id": rel.ID, "reason": "No need"})
	do("release.drop_part", map[string]any{"id": part.ID})
	if now, outcomes := l.record(); now.StringProp("state") != domain.ReleaseGivenUp || len(outcomes) != 0 {
		t.Errorf("%v %v", now.Props, outcomes)
	}
	l.refused("release.start", map[string]any{"id": rel.ID}, "no queue is going to make")
}
