package release

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestCompleteAgentTasksOnRelease(t *testing.T) {
	l := newLab(t)
	ctx := t.Context()

	// Create tasks, lanes, panes, and queue entries wired into a release.
	l.make("task", "task-branch", map[string]any{"title": "Umbrella task"})
	l.make("lane", "lane-1", map[string]any{"title": "Lane 1", "branch": "feat/lane-match"})
	l.make("pane", "pane-2", map[string]any{"title": "Pane 2"})

	l.make("run", "run-rel", map[string]any{"title": "Release run", "pipelineId": "wash", "status": "running"})
	l.make("queue_entry", "entry-1", map[string]any{
		"title": "Lane work", "queueId": "basket", "branch": "feat/lane-match",
		"readyCommit": "abcdef1234567890", "state": domain.EntryDone, "runId": "run-rel", "laneId": "lane-1",
	})
	l.make("queue_entry", "entry-2", map[string]any{
		"title": "Pane work", "queueId": "basket", "branch": "feat/pane-match",
		"readyCommit": "abcdef1234567890", "state": domain.EntryDone, "runId": "run-rel", "paneId": "pane-2",
	})
	l.make("queue_entry", "entry-3", map[string]any{
		"title": "Task+branch work", "queueId": "basket", "branch": "feat/task-match",
		"readyCommit": "abcdef1234567890", "state": domain.EntryDone, "runId": "run-rel", "taskId": "task-branch",
	})

	// Agent tasks that MUST advance:
	l.make("agent_task", "at-lane", map[string]any{
		"title": "By laneId", "agentStatus": "handed_in", "laneId": "lane-1",
	})
	l.make("agent_task", "at-pane", map[string]any{
		"title": "By paneId", "agentStatus": "in_review", "paneId": "pane-2",
	})
	l.make("agent_task", "at-task-branch", map[string]any{
		"title": "By task+branch", "agentStatus": "handed_in", "taskId": "task-branch", "request": "Ship feat/task-match",
	})

	// Agent tasks that MUST NOT advance:
	l.make("agent_task", "at-working", map[string]any{
		"title": "Still working", "agentStatus": "working", "laneId": "lane-1",
	})
	l.make("agent_task", "at-wrong-branch", map[string]any{
		"title": "Other branch", "agentStatus": "handed_in", "taskId": "task-branch", "request": "Different work",
	})

	l.b.Took(ctx, "basket", "run-rel", []string{"entry-1", "entry-2", "entry-3"})
	commit := l.tag("v0.3.999", "Release test")
	shortSHA := commit[:7]
	l.b.Pushed(ctx, "run-rel", "shop", "v0.3.999", commit, "v0.3.999: Release test")

	wantSummary := "Released in v0.3.999 (" + shortSHA + ")"
	for _, id := range []string{"at-lane", "at-pane", "at-task-branch"} {
		rec, err := l.st.Get(ctx, domain.Ref{Kind: "agent_task", ID: id})
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if rec.StringProp("agentStatus") != string(domain.AgentTaskDone) {
			t.Errorf("%s agentStatus = %q, want done", id, rec.StringProp("agentStatus"))
		}
		updates := domain.ParseAgentTaskUpdates(rec)
		if len(updates) == 0 || updates[len(updates)-1].Summary != wantSummary || updates[len(updates)-1].Status != domain.AgentTaskDone {
			t.Errorf("%s updates = %+v, want last summary %q", id, updates, wantSummary)
		}
		if rels, err := l.st.Related(ctx, rec.Ref(), "released_in"); err != nil || len(rels) != 1 {
			t.Errorf("%s released_in rels = %+v err=%v", id, rels, err)
		}
	}

	if rec, _ := l.st.Get(ctx, domain.Ref{Kind: "agent_task", ID: "at-working"}); rec.StringProp("agentStatus") != "working" {
		t.Errorf("at-working status changed to %q, want working", rec.StringProp("agentStatus"))
	}
	if rec, _ := l.st.Get(ctx, domain.Ref{Kind: "agent_task", ID: "at-wrong-branch"}); rec.StringProp("agentStatus") != "handed_in" {
		t.Errorf("at-wrong-branch status changed to %q, want handed_in", rec.StringProp("agentStatus"))
	}
}

func TestCompleteAgentTasksOnReleaseOptOut(t *testing.T) {
	l := newLab(t)
	ctx := t.Context()

	_, err := l.st.Patch(ctx, domain.Ref{Kind: "setting", ID: domain.AgentTasksAutoDoneOnReleaseSetting}, map[string]any{"value": false})
	if err != nil {
		t.Fatal(err)
	}
	l.make("lane", "lane-opt", map[string]any{"title": "Lane Opt"})
	l.make("agent_task", "at-opt", map[string]any{"title": "Opt out task", "agentStatus": "handed_in", "laneId": "lane-opt"})
	part := domain.Record{
		Kind:  "release_part",
		ID:    "part-opt",
		Props: map[string]any{"laneId": "lane-opt", "branch": "feat/opt", "commit": "1234567890"},
	}
	rel := domain.Record{
		Kind:  "release",
		ID:    "rel-opt",
		Props: map[string]any{"tag": "v0.3.1000", "commit": "1234567890"},
	}
	if err := CompleteAgentTasksForRelease(ctx, l.st, rel, []domain.Record{part}, time.Now()); err != nil {
		t.Fatalf("CompleteAgentTasksForRelease: %v", err)
	}
	rec, _ := l.st.Get(ctx, domain.Ref{Kind: "agent_task", ID: "at-opt"})
	if rec.StringProp("agentStatus") != "handed_in" {
		t.Errorf("opt-out failed: agentStatus = %q, want handed_in", rec.StringProp("agentStatus"))
	}
	if len(domain.ParseAgentTaskUpdates(rec)) != 0 || strings.Contains(rec.StringProp("updates"), "Released") {
		t.Errorf("opt-out should not append updates, got %+v", rec.Props["updates"])
	}
}
