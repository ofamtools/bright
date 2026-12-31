package signals

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestHookTurnInitiatedByPreservationAndInference(t *testing.T) {
	ctx := t.Context()
	st := openTestStore(t)
	ext := NewExtractor(st)
	prevWait, prevPoll := typedTurnWait, typedTurnPoll
	typedTurnWait, typedTurnPoll = 0, time.Millisecond
	t.Cleanup(func() { typedTurnWait, typedTurnPoll = prevWait, prevPoll })

	// 1. Existing pending turn's initiatedBy is preserved when hook matches it.
	ownerPane, err := st.Create(ctx, "pane", "pane-owner", map[string]any{"title": "Interactive", "harness": "claude"})
	if err != nil {
		t.Fatal(err)
	}
	pending, err := st.Create(ctx, "turn", "", map[string]any{
		"paneId":      ownerPane.ID,
		"harness":     "claude",
		"prompt":      "Refactor auth flow",
		"status":      "working",
		"initiatedBy": domain.TurnInitiatedByAgent,
	})
	if err != nil {
		t.Fatal(err)
	}
	evMatched := &HookEvent{Event: "UserPromptSubmit", Harness: "claude", Prompt: "Refactor auth flow", step: stepPrompt}
	turnID, ok := ext.recordToolPrompt(ctx, ownerPane, evMatched, false, false)
	if !ok || turnID != pending.ID {
		t.Fatalf("expected match on pending turn %s, got id=%q ok=%v", pending.ID, turnID, ok)
	}
	updated, _ := st.Get(ctx, pending.Ref())
	if got := updated.StringProp("initiatedBy"); got != domain.TurnInitiatedByAgent {
		t.Errorf("existing initiatedBy overwritten: got %q, want %q", got, domain.TurnInitiatedByAgent)
	}

	// 2. Brand-new hook turns infer initiatedBy from pane metadata.
	cases := []struct {
		name      string
		paneID    string
		paneProps map[string]any
		want      string
	}{
		{
			name:      "interactive pane -> owner",
			paneID:    "pane-interactive",
			paneProps: map[string]any{"title": "Claude session", "harness": "claude"},
			want:      domain.TurnInitiatedByOwner,
		},
		{
			name:      "pipeline run pane -> pipeline",
			paneID:    "pane-pipeline",
			paneProps: map[string]any{"title": "Review branch", "harness": "claude", "runId": "run-123"},
			want:      domain.TurnInitiatedByPipeline,
		},
		{
			name:      "automated repair child pane -> pipeline",
			paneID:    "pane-repair",
			paneProps: map[string]any{"title": "Repair v0.3.420", "harness": "claude", "parentId": "pane-root"},
			want:      domain.TurnInitiatedByPipeline,
		},
		{
			name:      "subagent child pane -> agent",
			paneID:    "pane-child",
			paneProps: map[string]any{"title": "Subagent helper", "harness": "claude", "parentId": "pane-root"},
			want:      domain.TurnInitiatedByAgent,
		},
	}
	for _, tc := range cases {
		pane, err := st.Create(ctx, "pane", tc.paneID, tc.paneProps)
		if err != nil {
			t.Fatalf("%s create pane: %v", tc.name, err)
		}
		ev := &HookEvent{Event: "UserPromptSubmit", Harness: "claude", Prompt: "Prompt for " + tc.paneID, step: stepPrompt}
		newID, ok := ext.recordToolPrompt(ctx, pane, ev, false, false)
		if !ok || newID == "" {
			t.Fatalf("%s recordToolPrompt failed: id=%q ok=%v", tc.name, newID, ok)
		}
		tr, err := st.Get(ctx, domain.Ref{Kind: "turn", ID: newID})
		if err != nil {
			t.Fatalf("%s get turn: %v", tc.name, err)
		}
		if got := tr.StringProp("initiatedBy"); got != tc.want {
			t.Errorf("%s: initiatedBy = %q, want %q", tc.name, got, tc.want)
		}
	}
}
