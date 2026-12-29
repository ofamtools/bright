package dispatch_test

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

func TestDictationSaveMirrorsIntoSavedPromptsAndRespectsOptOut(t *testing.T) {
	ctx := context.Background()
	f := newPromptFixture(t, false)

	// Default audio.save_dictations_as_prompts=true mirrors saved dictations as prompt records.
	res, err := f.disp.Execute(ctx, "dictation.save", map[string]any{
		"transcript": "Review the new redispatch logic carefully",
		"route":      domain.DictationRouteBank,
	})
	if err != nil {
		t.Fatalf("dictation.save: %v", err)
	}
	dictRec, ok := res.Data.(domain.Record)
	if !ok {
		t.Fatalf("expected dictation record, got %T", res.Data)
	}
	promptID := dictRec.StringProp("promptId")
	if promptID == "" {
		t.Fatalf("expected dictation.save to mirror a prompt record and set promptId, got %+v", dictRec.Props)
	}
	promptRec, err := f.st.Get(ctx, domain.Ref{Kind: "prompt", ID: promptID})
	if err != nil {
		t.Fatalf("get mirrored prompt: %v", err)
	}
	if promptRec.StringProp("source") != "dictation" || promptRec.StringProp("dictationId") != dictRec.ID || !promptRec.HasTag("dictation") {
		t.Fatalf("unexpected mirrored prompt props: %+v", promptRec.Props)
	}
	if promptRec.StringProp("body") != "Review the new redispatch logic carefully" {
		t.Fatalf("mirrored prompt body = %q", promptRec.StringProp("body"))
	}
	if rels, err := f.st.Related(ctx, promptRec.Ref(), "from_dictation"); err != nil || len(rels) != 1 || rels[0].To != dictRec.Ref() {
		t.Fatalf("expected from_dictation relation, got %+v (%v)", rels, err)
	}

	// Opt-out setting disables mirroring into prompt records.
	if _, err := f.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.DictationSaveAsPromptSetting}, "value", false); err != nil {
		t.Fatalf("disable mirror setting: %v", err)
	}
	res2, err := f.disp.Execute(ctx, "dictation.save", map[string]any{
		"transcript": "Keep this one in dictation bank only",
		"route":      domain.DictationRouteBank,
	})
	if err != nil {
		t.Fatalf("dictation.save opt-out: %v", err)
	}
	dict2 := res2.Data.(domain.Record)
	if dict2.StringProp("promptId") != "" {
		t.Fatalf("opt-out should not create mirrored prompt, got promptId=%q", dict2.StringProp("promptId"))
	}
}

func TestPromptSendDeliversPromptOrDictationToPaneOrRegister(t *testing.T) {
	ctx := context.Background()
	f := newPromptFixture(t, false)
	f.create("pane", "pane-target", map[string]any{"title": "Target Worker", "harness": "claude"})
	f.mux.panes = append(f.mux.panes, mux.PaneInfo{ID: "pane-target", Title: "Target Worker", Harness: "claude", Status: "idle", Alive: true})

	f.create("prompt", "p-review", map[string]any{"title": "Quick Review", "body": "Audit the diff"})
	f.create(domain.DictationKind, "d-voice", map[string]any{"title": "Voice Note", "transcript": "Check edge cases"})

	// Send saved prompt to explicit pane.
	if _, err := f.disp.Execute(ctx, "prompt.send", map[string]any{"id": "p-review", "paneId": "pane-target"}); err != nil {
		t.Fatalf("prompt.send prompt->pane: %v", err)
	}
	// Send saved dictation directly by dictationId to explicit pane.
	if _, err := f.disp.Execute(ctx, "prompt.send", map[string]any{"dictationId": "d-voice", "paneId": "pane-target"}); err != nil {
		t.Fatalf("prompt.send dictation->pane: %v", err)
	}
	if len(f.mux.sent) != 2 {
		t.Fatalf("expected 2 pane deliveries, got %+v", f.mux.sent)
	}
	if !strings.Contains(f.mux.sent[0], "pane-target|Audit the diff|true") {
		t.Fatalf("unexpected first send: %q", f.mux.sent[0])
	}
	if !strings.Contains(f.mux.sent[1], "pane-target|Check edge cases|true") {
		t.Fatalf("unexpected second send: %q", f.mux.sent[1])
	}

	// Send to register without needing a pane.
	res, err := f.disp.Execute(ctx, "prompt.send", map[string]any{"id": "p-review", "target": "register"})
	if err != nil {
		t.Fatalf("prompt.send register: %v", err)
	}
	if !strings.Contains(res.Message, "Quick Review") {
		t.Fatalf("unexpected register message: %q", res.Message)
	}
	if got, ok := f.disp.Registers().Get(domain.RegUnnamed); !ok || got.Text != "Audit the diff" {
		t.Fatalf("unnamed register = %+v (ok=%v)", got, ok)
	}
}

func TestTaskRedispatchNotifyAndSpawnCoordinateActiveAgents(t *testing.T) {
	ctx := context.Background()
	f := newPromptFixture(t, false)
	// Disable message gating so SendToPane delivers immediately to recordingMux.
	_, _ = f.st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.MessageQueueSetting}, "value", domain.QueueOff)

	// 1. Fresh dispatch spawns the first agent pane.
	firstRes, err := f.disp.Execute(ctx, "task.dispatch_agent", map[string]any{"id": "parent"})
	if err != nil {
		t.Fatalf("initial task.dispatch_agent: %v", err)
	}
	firstPane, ok := firstRes.Data.(domain.Record)
	if !ok || firstPane.ID == "" {
		t.Fatalf("expected spawned pane record, got %T %+v", firstRes.Data, firstRes.Data)
	}
	if len(f.mux.spawned) != 1 {
		t.Fatalf("expected 1 spawned pane, got %d", len(f.mux.spawned))
	}

	// Add a brand-new subtask after the first dispatch.
	f.create("task", "child-new", map[string]any{"title": "Handle edge case", "status": "todo", "level": 2, "parentId": "parent"})

	// 2. Re-dispatch with redispatchMode=notify sends message to existing pane without spawning.
	notifyRes, err := f.disp.Execute(ctx, "task.dispatch_agent", map[string]any{
		"id":             "parent",
		"redispatchMode": "notify",
	})
	if err != nil {
		t.Fatalf("redispatch notify: %v", err)
	}
	if len(f.mux.spawned) != 1 {
		t.Fatalf("notify mode must not spawn a second pane, spawned=%d", len(f.mux.spawned))
	}
	if len(f.mux.sent) != 1 || !strings.HasPrefix(f.mux.sent[0], firstPane.ID+"|") || !strings.Contains(f.mux.sent[0], "child-new") {
		t.Fatalf("expected notify message to %s naming child-new, got %+v", firstPane.ID, f.mux.sent)
	}
	if notifyRes.Meta["redispatchMode"] != "notify" || notifyRes.Meta["existingPaneId"] != firstPane.ID {
		t.Fatalf("unexpected notify meta: %+v", notifyRes.Meta)
	}

	// 3. Re-dispatch with redispatchMode=spawn spawns a new peer pane and introduces both active agents.
	spawnRes, err := f.disp.Execute(ctx, "task.dispatch_agent", map[string]any{
		"id":             "parent",
		"redispatchMode": "spawn",
	})
	if err != nil {
		t.Fatalf("redispatch spawn: %v", err)
	}
	secondPane, ok := spawnRes.Data.(domain.Record)
	if !ok || secondPane.ID == "" || secondPane.ID == firstPane.ID {
		t.Fatalf("expected new peer pane record, got %+v", spawnRes.Data)
	}
	if len(f.mux.spawned) != 2 {
		t.Fatalf("expected 2 total spawned panes, got %d", len(f.mux.spawned))
	}
	newPrompt := f.mux.spawned[1].InitialPrompt
	if !strings.Contains(newPrompt, firstPane.ID) || !strings.Contains(newPrompt, "child-new") || !strings.Contains(strings.ToLower(newPrompt), "orchestrate") {
		t.Fatalf("new peer prompt should assign orchestration of new tasks and name peer %s:\n%s", firstPane.ID, newPrompt)
	}
	if len(f.mux.sent) != 2 || !strings.HasPrefix(f.mux.sent[1], firstPane.ID+"|") || !strings.Contains(f.mux.sent[1], secondPane.ID) {
		t.Fatalf("expected heads-up message to %s naming new peer %s, got %+v", firstPane.ID, secondPane.ID, f.mux.sent)
	}
	if rels, err := f.st.Related(ctx, secondPane.Ref(), "coordinates_with"); err != nil || len(rels) != 1 || rels[0].To != firstPane.Ref() {
		t.Fatalf("expected coordinates_with relation between peer panes, got %+v (%v)", rels, err)
	}
}

func TestActiveTaskPaneIgnoresPlainShellPanes(t *testing.T) {
	ctx := context.Background()
	f := newPromptFixture(t, false)
	f.create("pane", "pane-sh", map[string]any{"title": "Shell", "harness": "shell", "taskId": "parent"})
	f.mux.panes = append(f.mux.panes, mux.PaneInfo{ID: "pane-sh", Title: "Shell", Harness: "shell", TaskID: "parent", Status: "running", Alive: true})

	if pane, ok := f.disp.ActiveTaskPane(ctx, "parent"); ok {
		t.Fatalf("expected shell pane to be ignored as active agent pane, got %+v", pane)
	}
}
