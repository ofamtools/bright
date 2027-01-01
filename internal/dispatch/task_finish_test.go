package dispatch_test

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/ondone"
)

func TestTaskFinishNoActionSucceedsCleanly(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)

	tk, err := st.Create(ctx, "task", "tk-fin-plain", map[string]any{
		"title":  "Plain finish",
		"status": "in_progress",
		"onDone": "Leave a brief note for the owner.",
	})
	if err != nil {
		t.Fatal(err)
	}
	sub, err := st.Create(ctx, "task", "tk-fin-sub", map[string]any{
		"title":    "Child subtask",
		"parentId": tk.ID,
		"status":   "todo",
	})
	if err != nil {
		t.Fatal(err)
	}

	res, err := disp.Execute(ctx, "task.finish", map[string]any{"id": tk.ID})
	if err != nil {
		t.Fatalf("task.finish failed: %v", err)
	}
	gotTask, _ := st.Get(ctx, tk.Ref())
	gotSub, _ := st.Get(ctx, sub.Ref())
	if gotTask.StringProp("status") != "done" || gotSub.StringProp("status") != "done" {
		t.Fatalf("expected task and subtask done, got %q and %q", gotTask.StringProp("status"), gotSub.StringProp("status"))
	}
	payload, ok := res.Data.(map[string]any)
	if !ok {
		t.Fatalf("expected map Data, got %T", res.Data)
	}
	if payload["ranOnDone"] != false {
		t.Fatalf("expected ranOnDone=false, got %#v", payload)
	}
	if payload["guidance"] != "Leave a brief note for the owner." {
		t.Fatalf("expected guidance preserved in Data, got %#v", payload["guidance"])
	}
	if !strings.Contains(res.Message, "Leave a brief note for the owner.") {
		t.Fatalf("expected guidance in message, got %q", res.Message)
	}
}

func TestTaskFinishDryRunAndActionExecutionWithArgsMerge(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)

	proj, _ := st.Create(ctx, "project", "proj-fin", map[string]any{
		"title":        "Finish Proj",
		"onDoneAction": "record.set",
		"onDoneArgs": map[string]any{
			"kind":  "$kind",
			"id":    "$taskId",
			"key":   "summary",
			"value": "finished in $projectId: $title",
		},
	})
	tk, _ := st.Create(ctx, "task", "tk-fin-act", map[string]any{
		"title":     "Ship OnDone",
		"status":    "in_progress",
		"projectId": proj.ID,
	})

	// 1. Dry-run previews without mutating task status or running action.
	dryRes, err := disp.Execute(ctx, "task.finish", map[string]any{
		"id":     tk.ID,
		"dryRun": true,
	})
	if err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	dryData, _ := dryRes.Data.(map[string]any)
	if dryData["wouldRun"] != true || dryData["dryRun"] != true {
		t.Fatalf("unexpected dryRun payload: %#v", dryData)
	}
	expArgs, _ := dryData["expandedArgs"].(map[string]any)
	if expArgs["id"] != tk.ID || expArgs["value"] != "finished in proj-fin: Ship OnDone" {
		t.Fatalf("unexpected expandedArgs: %#v", expArgs)
	}
	stillOpen, _ := st.Get(ctx, tk.Ref())
	if stillOpen.StringProp("status") != "in_progress" {
		t.Fatalf("dryRun must not mutate task status, got %q", stillOpen.StringProp("status"))
	}

	// 2. Live execution completes task and runs action with caller args override.
	res, err := disp.Execute(ctx, "task.finish", map[string]any{
		"id":   tk.ID,
		"args": map[string]any{"value": "caller override"},
	})
	if err != nil {
		t.Fatalf("task.finish live failed: %v", err)
	}
	doneTask, _ := st.Get(ctx, tk.Ref())
	if doneTask.StringProp("status") != "done" || doneTask.StringProp("summary") != "caller override" {
		t.Fatalf("expected status=done and summary=caller override, got status=%q summary=%q",
			doneTask.StringProp("status"), doneTask.StringProp("summary"))
	}
	data, _ := res.Data.(map[string]any)
	if data["ranOnDone"] != true || data["onDoneAction"] != "record.set" || data["onDoneResult"] == nil {
		t.Fatalf("expected onDoneResult recorded, got %#v", data)
	}
}

func TestTaskFinishRunsComposedVerbAndHonorsGuidanceOptOut(t *testing.T) {
	ctx := context.Background()
	st, disp := newRuleTestEnv(t)

	// Turn off prompt guidance globally; task.finish must STILL run explicit onDoneAction!
	_, _ = st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: ondone.SettingGuidanceEnabled}, "value", false)

	_, err := st.Create(ctx, "verb", "verb-finish-tag", map[string]any{
		"title":   "Tag finished task",
		"enabled": true,
		"steps": []map[string]any{
			{
				"id":     "tag",
				"kind":   "action",
				"action": "tag.add",
				"args":   map[string]any{"kind": "task", "id": "$args.id", "tag": "shipped"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	tk, _ := st.Create(ctx, "task", "tk-fin-verb", map[string]any{
		"title":        "Ship via verb",
		"status":       "in_progress",
		"onDoneAction": "verb-finish-tag",
		"onDoneArgs":   map[string]any{"id": "$id"},
	})

	if _, err := disp.Execute(ctx, "task.finish", map[string]any{"id": tk.ID}); err != nil {
		t.Fatalf("task.finish with composed verb failed: %v", err)
	}
	got, _ := st.Get(ctx, tk.Ref())
	if got.StringProp("status") != "done" || !got.HasTag("shipped") {
		t.Fatalf("expected task done and tagged shipped, got status=%q tags=%v", got.StringProp("status"), got.Tags())
	}
}
