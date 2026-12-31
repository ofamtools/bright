package signals

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestAutoUpdateSpawnedAgentTaskLifecycle(t *testing.T) {
	ctx := t.Context()
	st := openTestStore(t)
	ext := NewExtractor(st)
	prevWait, prevPoll := typedTurnWait, typedTurnPoll
	typedTurnWait, typedTurnPoll = 0, time.Millisecond
	t.Cleanup(func() { typedTurnWait, typedTurnPoll = prevWait, prevPoll })

	// 1. Working agent_task transitions to needs_you when turn ends with a question,
	//    transitions back to working on follow-up prompt, then transitions to done on completion.
	pane1, err := st.Create(ctx, "pane", "pane-at-1", map[string]any{"title": "Agent 1", "harness": "claude"})
	if err != nil {
		t.Fatal(err)
	}
	at1, err := st.Create(ctx, "agent_task", "agen-at-1", map[string]any{
		"title":       "Check repo readiness",
		"agentStatus": string(domain.AgentTaskWorking),
		"paneId":      pane1.ID,
		"unread":      false,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "turn", "turn-at-1", map[string]any{
		"paneId":       pane1.ID,
		"harness":      "claude",
		"prompt":       "Are you ready?",
		"promptSource": domain.FromHook,
		"status":       "working",
		"hookOpen":     true,
	}); err != nil {
		t.Fatal(err)
	}

	turnID, ok := ext.recordToolTurn(ctx, pane1, &HookEvent{
		Event:    "Stop",
		Harness:  "claude",
		State:    "done",
		Response: "Working. I'm here and ready; what would you like to do?",
		step:     stepAnswer,
		final:    true,
	})
	if !ok || turnID != "turn-at-1" {
		t.Fatalf("recordToolTurn question reply: id=%q ok=%v", turnID, ok)
	}

	got1, err := st.Get(ctx, at1.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if got1.StringProp("agentStatus") != string(domain.AgentTaskNeedsYou) {
		t.Fatalf("agentStatus = %q, want %q", got1.StringProp("agentStatus"), domain.AgentTaskNeedsYou)
	}
	if !got1.BoolProp("unread") {
		t.Fatalf("expected unread=true after turn end")
	}
	if got1.StringProp("lastTurnId") != "turn-at-1" {
		t.Fatalf("lastTurnId = %q, want turn-at-1", got1.StringProp("lastTurnId"))
	}
	updates := domain.ParseAgentTaskUpdates(got1)
	if len(updates) != 1 || updates[0].TurnID != "turn-at-1" || updates[0].Status != domain.AgentTaskNeedsYou {
		t.Fatalf("unexpected updates after question reply: %+v", updates)
	}

	// Duplicate hook for the exact same turnId & status/summary must not duplicate updates.
	ext.autoUpdateSpawnedAgentTasks(ctx, pane1, "done", "Working. I'm here and ready; what would you like to do?", "turn-at-1")
	got1Dup, _ := st.Get(ctx, at1.Ref())
	if dupUpdates := domain.ParseAgentTaskUpdates(got1Dup); len(dupUpdates) != 1 {
		t.Fatalf("expected 1 deduplicated update, got %d: %+v", len(dupUpdates), dupUpdates)
	}

	// Follow-up prompt transitions needs_you back to working.
	turn2ID, ok := ext.recordToolTurn(ctx, pane1, &HookEvent{
		Event:   "UserPromptSubmit",
		Harness: "claude",
		State:   "running",
		Prompt:  "Fix the failing lint check.",
		step:    stepPrompt,
	})
	if !ok || turn2ID == "" {
		t.Fatalf("recordToolTurn follow-up prompt failed: id=%q ok=%v", turn2ID, ok)
	}
	got1Working, _ := st.Get(ctx, at1.Ref())
	if got1Working.StringProp("agentStatus") != string(domain.AgentTaskWorking) {
		t.Fatalf("follow-up prompt agentStatus = %q, want %q", got1Working.StringProp("agentStatus"), domain.AgentTaskWorking)
	}
	if got1Working.StringProp("lastTurnId") != turn2ID {
		t.Fatalf("follow-up prompt lastTurnId = %q, want %q", got1Working.StringProp("lastTurnId"), turn2ID)
	}

	// Turn 2 ends with declarative completion -> done + second update appended.
	if _, ok := ext.recordToolTurn(ctx, pane1, &HookEvent{
		Event:    "Stop",
		Harness:  "claude",
		State:    "done",
		Response: "Fixed the lint check and verified the build passes.",
		step:     stepAnswer,
		final:    true,
	}); !ok {
		t.Fatalf("recordToolTurn turn 2 completion failed")
	}
	got1Done, _ := st.Get(ctx, at1.Ref())
	if got1Done.StringProp("agentStatus") != string(domain.AgentTaskDone) {
		t.Fatalf("completion agentStatus = %q, want %q", got1Done.StringProp("agentStatus"), domain.AgentTaskDone)
	}
	updatesDone := domain.ParseAgentTaskUpdates(got1Done)
	if len(updatesDone) != 2 || updatesDone[1].TurnID != turn2ID || updatesDone[1].Status != domain.AgentTaskDone {
		t.Fatalf("expected 2 chronological updates, got %+v", updatesDone)
	}

	// Already-finished task (done) must NOT be overwritten by later turns.
	ext.autoUpdateSpawnedAgentTasks(ctx, pane1, "failed", "Late error", "turn-at-late")
	got1StillDone, _ := st.Get(ctx, at1.Ref())
	if got1StillDone.StringProp("agentStatus") != string(domain.AgentTaskDone) || len(domain.ParseAgentTaskUpdates(got1StillDone)) != 2 {
		t.Fatalf("finished task was overwritten: status=%q updates=%+v", got1StillDone.StringProp("agentStatus"), domain.ParseAgentTaskUpdates(got1StillDone))
	}

	// 2. Relation-linked task, mid-turn needs_input -> needs_you, then same turn finishes -> done in place.
	pane2, _ := st.Create(ctx, "pane", "pane-at-2", map[string]any{"title": "Agent 2", "harness": "codex"})
	atRel, _ := st.Create(ctx, "agent_task", "agen-at-rel", map[string]any{
		"title":       "Run migration",
		"agentStatus": string(domain.AgentTaskWorking),
	})
	if _, err := st.Relate(ctx, pane2.Ref(), "works_on", atRel.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "turn", "turn-at-rel", map[string]any{
		"paneId":       pane2.ID,
		"harness":      "codex",
		"prompt":       "Run migration",
		"promptSource": domain.FromHook,
		"status":       "working",
		"hookOpen":     true,
	}); err != nil {
		t.Fatal(err)
	}
	// PermissionRequest has ev.step == "" and ev.State == "needs_input" with empty response.
	if _, ok := ext.recordToolTurn(ctx, pane2, &HookEvent{
		Event:   "PermissionRequest",
		Harness: "codex",
		State:   "needs_input",
	}); !ok {
		t.Fatalf("recordToolTurn needs_input failed")
	}
	gotRelMid, _ := st.Get(ctx, atRel.Ref())
	if gotRelMid.StringProp("agentStatus") != string(domain.AgentTaskNeedsYou) {
		t.Fatalf("needs_input agentStatus = %q, want %q", gotRelMid.StringProp("agentStatus"), domain.AgentTaskNeedsYou)
	}
	if midUpdates := domain.ParseAgentTaskUpdates(gotRelMid); len(midUpdates) != 1 || midUpdates[0].TurnID != "turn-at-rel" || midUpdates[0].Status != domain.AgentTaskNeedsYou {
		t.Fatalf("unexpected needs_input updates: %+v", midUpdates)
	}
	// Same turn finishes -> transitions needs_you -> done and replaces turn-at-rel update in place.
	if _, ok := ext.recordToolTurn(ctx, pane2, &HookEvent{
		Event:    "Stop",
		Harness:  "codex",
		State:    "done",
		Response: "Migration completed cleanly.",
		step:     stepAnswer,
		final:    true,
	}); !ok {
		t.Fatalf("recordToolTurn same-turn completion failed")
	}
	gotRelDone, _ := st.Get(ctx, atRel.Ref())
	if gotRelDone.StringProp("agentStatus") != string(domain.AgentTaskDone) {
		t.Fatalf("same-turn completion agentStatus = %q, want %q", gotRelDone.StringProp("agentStatus"), domain.AgentTaskDone)
	}
	if finalUpdates := domain.ParseAgentTaskUpdates(gotRelDone); len(finalUpdates) != 1 || finalUpdates[0].Status != domain.AgentTaskDone || finalUpdates[0].Summary != "Migration completed cleanly." {
		t.Fatalf("expected in-place update for same turnId, got %+v", finalUpdates)
	}

	// 3. Failure hook (empty response) transitions working -> failed; handed_in stays untouched.
	pane3, _ := st.Create(ctx, "pane", "pane-at-3", map[string]any{"title": "Agent 3", "harness": "claude"})
	atFail, _ := st.Create(ctx, "agent_task", "agen-at-fail", map[string]any{
		"title":       "Build release",
		"agentStatus": string(domain.AgentTaskWorking),
		"paneId":      pane3.ID,
	})
	atHandedIn, _ := st.Create(ctx, "agent_task", "agen-at-handed", map[string]any{
		"title":       "Already handed in",
		"agentStatus": string(domain.AgentTaskHandedIn),
		"paneId":      pane3.ID,
	})
	if _, err := st.Create(ctx, "turn", "turn-at-fail", map[string]any{
		"paneId":       pane3.ID,
		"harness":      "claude",
		"prompt":       "Build release",
		"promptSource": domain.FromHook,
		"status":       "working",
		"hookOpen":     true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ext.recordToolTurn(ctx, pane3, &HookEvent{
		Event:   "StopFailure",
		Harness: "claude",
		State:   "failed",
		step:    stepFailure,
	}); !ok {
		t.Fatalf("recordToolTurn StopFailure failed")
	}
	gotFail, _ := st.Get(ctx, atFail.Ref())
	if gotFail.StringProp("agentStatus") != string(domain.AgentTaskFailed) {
		t.Fatalf("StopFailure agentStatus = %q, want %q", gotFail.StringProp("agentStatus"), domain.AgentTaskFailed)
	}
	gotHanded, _ := st.Get(ctx, atHandedIn.Ref())
	if gotHanded.StringProp("agentStatus") != string(domain.AgentTaskHandedIn) {
		t.Fatalf("handed_in task must stay untouched, got %q", gotHanded.StringProp("agentStatus"))
	}

	// 4. Non-tool hook running state with progress summary must NOT prematurely mark done;
	//    non-tool exited hook with empty response transitions working -> done.
	pane4, _ := st.Create(ctx, "pane", "pane-at-4", map[string]any{"title": "Agent 4", "harness": "claude"})
	at4, _ := st.Create(ctx, "agent_task", "agen-at-4", map[string]any{
		"title":       "Deploy staging",
		"agentStatus": string(domain.AgentTaskWorking),
		"paneId":      pane4.ID,
	})
	ext.IngestHook(ctx, HookEvent{
		PaneID:  pane4.ID,
		State:   "running",
		Summary: "Running tests...",
	})
	got4Running, _ := st.Get(ctx, at4.Ref())
	if got4Running.StringProp("agentStatus") != string(domain.AgentTaskWorking) {
		t.Fatalf("running hook must not mark done, got %q", got4Running.StringProp("agentStatus"))
	}
	ext.IngestHook(ctx, HookEvent{
		PaneID: pane4.ID,
		State:  "exited",
	})
	got4Exited, _ := st.Get(ctx, at4.Ref())
	if got4Exited.StringProp("agentStatus") != string(domain.AgentTaskDone) {
		t.Fatalf("exited hook agentStatus = %q, want %q", got4Exited.StringProp("agentStatus"), domain.AgentTaskDone)
	}

	// 5. Respects opt-out setting signals.auto_update_spawned_agent_tasks = false.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.AutoUpdateSpawnedAgentTasksSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	pane5, _ := st.Create(ctx, "pane", "pane-at-5", map[string]any{"title": "Agent 5", "harness": "claude"})
	atOff, _ := st.Create(ctx, "agent_task", "agen-at-off", map[string]any{
		"title":       "Opt-out task",
		"agentStatus": string(domain.AgentTaskWorking),
		"paneId":      pane5.ID,
	})
	atOffNeeds, _ := st.Create(ctx, "agent_task", "agen-at-off-needs", map[string]any{
		"title":       "Opt-out resume task",
		"agentStatus": string(domain.AgentTaskNeedsYou),
		"paneId":      pane5.ID,
	})
	if _, err := st.Create(ctx, "turn", "turn-at-off", map[string]any{
		"paneId":       pane5.ID,
		"harness":      "claude",
		"prompt":       "Do work",
		"promptSource": domain.FromHook,
		"status":       "working",
		"hookOpen":     true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ext.recordToolTurn(ctx, pane5, &HookEvent{
		Event:    "Stop",
		Harness:  "claude",
		State:    "done",
		Response: "Finished all work.",
		step:     stepAnswer,
		final:    true,
	}); !ok {
		t.Fatalf("recordToolTurn opt-out completion failed")
	}
	if _, ok := ext.recordToolTurn(ctx, pane5, &HookEvent{
		Event:   "UserPromptSubmit",
		Harness: "claude",
		State:   "running",
		Prompt:  "Keep going",
		step:    stepPrompt,
	}); !ok {
		t.Fatalf("recordToolTurn opt-out prompt failed")
	}
	gotOff, _ := st.Get(ctx, atOff.Ref())
	if gotOff.StringProp("agentStatus") != string(domain.AgentTaskWorking) || len(domain.ParseAgentTaskUpdates(gotOff)) != 0 {
		t.Fatalf("opt-out failed on completion: status=%q updates=%+v", gotOff.StringProp("agentStatus"), domain.ParseAgentTaskUpdates(gotOff))
	}
	gotOffNeeds, _ := st.Get(ctx, atOffNeeds.Ref())
	if gotOffNeeds.StringProp("agentStatus") != string(domain.AgentTaskNeedsYou) {
		t.Fatalf("opt-out failed on resume: status=%q, want %q", gotOffNeeds.StringProp("agentStatus"), domain.AgentTaskNeedsYou)
	}
}

func TestAutoUpdateSpawnedAgentTaskResponseAsksOwner(t *testing.T) {
	tests := []struct {
		name string
		resp string
		want bool
	}{
		{"plain question", "Working. I'm here and ready; what would you like to do?", true},
		{"markdown bold question", "Done.\n\n**Would you like me to open a PR?**\n", true},
		{"quoted question", "Before I continue, \"should I update the schema?\"", true},
		{"declarative completion", "Fixed the bug and added regression tests.", false},
		{"url with query string", "Check https://example.com/search?q=test", false},
		{"question earlier then statement", "Why did it fail?\nBecause the cache key changed.", false},
		{"empty", "   ", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := responseAsksOwner(tc.resp); got != tc.want {
				t.Errorf("responseAsksOwner(%q) = %v, want %v", tc.resp, got, tc.want)
			}
		})
	}
}
