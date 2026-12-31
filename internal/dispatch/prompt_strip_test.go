package dispatch_test

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
)

const testVoiceInkNag = "Your trial has ended. Upgrade to VoiceInk Pro at tryvoiceink.com/buy"

func TestPromptStripSettingSeededAndWiredAcrossSendPaths(t *testing.T) {
	ctx := context.Background()
	f := newPromptFixture(t, false)

	// 1. Verify setting is seeded with expected default, category, and valueType.
	sRec, err := f.st.Get(ctx, domain.Ref{Kind: "setting", ID: domain.PromptStripPhrasesSetting})
	if err != nil {
		t.Fatalf("setting %s not seeded: %v", domain.PromptStripPhrasesSetting, err)
	}
	if sRec.StringProp("value") != testVoiceInkNag {
		t.Fatalf("default value = %q, want %q", sRec.StringProp("value"), testVoiceInkNag)
	}
	if sRec.StringProp("category") != "input" || sRec.StringProp("valueType") != "text" {
		t.Fatalf("unexpected metadata: category=%q valueType=%q", sRec.StringProp("category"), sRec.StringProp("valueType"))
	}

	// Register a live pane for send/reply/task tests.
	paneID := "pane-strip-1"
	_, _ = f.st.Upsert(ctx, "pane", paneID, map[string]any{"title": "Worker", "harness": "claude", "runStatus": "running"})
	f.mux.panes = append(f.mux.panes, mux.PaneInfo{ID: paneID, Title: "Worker", Harness: "claude", Status: "running", Alive: true})

	// 2. pane.send strips VoiceInk nag + leading whitespace in mux AND recorded turn.
	res, err := f.disp.Execute(ctx, "pane.send", map[string]any{
		"id":   paneID,
		"text": testVoiceInkNag + "\n\nFix the parser bug",
	})
	if err != nil {
		t.Fatalf("pane.send: %v", err)
	}
	if len(f.mux.sent) != 1 || f.mux.sent[0] != paneID+"|Fix the parser bug|true" {
		t.Fatalf("pane.send delivered %v, want [%s|Fix the parser bug|true]", f.mux.sent, paneID)
	}
	turnRec, ok := res.Done.(domain.Record)
	if !ok || turnRec.StringProp("prompt") != "Fix the parser bug" {
		t.Fatalf("pane.send turn prompt = %q, want %q", turnRec.StringProp("prompt"), "Fix the parser bug")
	}

	// 3. pane.spawn strips VoiceInk nag + leading whitespace in SpawnOptions.InitialPrompt.
	if _, err := f.disp.Execute(ctx, "pane.spawn", map[string]any{
		"harness": "claude",
		"prompt":  "  " + testVoiceInkNag + "   Inspect the logs",
	}); err != nil {
		t.Fatalf("pane.spawn: %v", err)
	}
	if len(f.mux.spawned) != 1 || f.mux.spawned[0].InitialPrompt != "Inspect the logs" {
		t.Fatalf("pane.spawn InitialPrompt = %q, want %q", f.mux.spawned[0].InitialPrompt, "Inspect the logs")
	}

	// 4. turn.reply strips VoiceInk nag before sending to pane.
	if _, err := f.disp.Execute(ctx, "turn.reply", map[string]any{
		"id":   turnRec.ID,
		"text": testVoiceInkNag + "\n\nFollow up question",
	}); err != nil {
		t.Fatalf("turn.reply: %v", err)
	}
	if got := f.mux.sent[len(f.mux.sent)-1]; got != paneID+"|Follow up question|true" {
		t.Fatalf("turn.reply delivered %q, want %q", got, paneID+"|Follow up question|true")
	}

	// 5. task.send_prompt strips VoiceInk nag before sending to pane.
	if _, err := f.disp.Execute(ctx, "task.send_prompt", map[string]any{
		"id":     "parent",
		"paneId": paneID,
		"text":   "\n" + testVoiceInkNag + "\n\nShip the fix",
	}); err != nil {
		t.Fatalf("task.send_prompt: %v", err)
	}
	if got := f.mux.sent[len(f.mux.sent)-1]; got != paneID+"|Ship the fix|true" {
		t.Fatalf("task.send_prompt delivered %q, want %q", got, paneID+"|Ship the fix|true")
	}

	// 6. Normal prompt with intentional leading indentation is untouched when no phrase matches.
	if _, err := f.disp.SendToPane(ctx, dispatch.PaneText{
		PaneID: paneID,
		Text:   "  keep indent\n  line 2",
	}); err != nil {
		t.Fatalf("SendToPane untouched: %v", err)
	}
	if got := f.mux.sent[len(f.mux.sent)-1]; got != paneID+"|  keep indent\n  line 2|true" {
		t.Fatalf("normal prompt was modified: %q", got)
	}

	// 7. Custom user-configured multiline phrases strip cleanly.
	if _, err := f.st.SetProperty(ctx, sRec.Ref(), "value", testVoiceInkNag+"\nDICTATION FOOTER"); err != nil {
		t.Fatalf("update setting: %v", err)
	}
	if _, err := f.disp.Execute(ctx, "pane.send", map[string]any{
		"id":   paneID,
		"text": "DICTATION FOOTER\n\nCustom stripped prompt\n" + testVoiceInkNag,
	}); err != nil {
		t.Fatalf("pane.send custom phrase: %v", err)
	}
	if got := f.mux.sent[len(f.mux.sent)-1]; got != paneID+"|Custom stripped prompt|true" {
		t.Fatalf("custom phrase send = %q, want %q", got, paneID+"|Custom stripped prompt|true")
	}

	// 8. Clearing prompt.strip_phrases disables stripping completely (opt-out by design).
	if _, err := f.st.SetProperty(ctx, sRec.Ref(), "value", ""); err != nil {
		t.Fatalf("clear setting: %v", err)
	}
	raw := testVoiceInkNag + "\n\nKeep literal text"
	if _, err := f.disp.Execute(ctx, "pane.send", map[string]any{
		"id":   paneID,
		"text": raw,
	}); err != nil {
		t.Fatalf("pane.send disabled: %v", err)
	}
	if got := f.mux.sent[len(f.mux.sent)-1]; got != paneID+"|"+raw+"|true" {
		t.Fatalf("disabled stripping still modified text: got %q", got)
	}
}
