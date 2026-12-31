package signals

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestAutoAnswerSpawnedQuestionPopulatesAnswerAndRespectsOptOut(t *testing.T) {
	ctx := t.Context()
	st := openTestStore(t)
	ext := NewExtractor(st)
	prevWait, prevPoll := typedTurnWait, typedTurnPoll
	typedTurnWait, typedTurnPoll = 0, time.Millisecond
	t.Cleanup(func() { typedTurnWait, typedTurnPoll = prevWait, prevPoll })

	// 1. Open my_question linked by paneId auto-populates when the pane finishes a turn with a real response.
	pane1, err := st.Create(ctx, "pane", "pane-ask-1", map[string]any{"title": "Ask CI", "harness": "claude"})
	if err != nil {
		t.Fatal(err)
	}
	q1, err := st.Create(ctx, "question", "ques-ask-1", map[string]any{
		"title":        "Why is CI slow?",
		"questionKind": "my_question",
		"direction":    "from_user",
		"status":       "open",
		"size":         "medium",
		"paneId":       pane1.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// An agent-to-owner decision/question (`for_me`) on the same pane must NOT be auto-answered.
	qForMe, err := st.Create(ctx, "question", "ques-forme-1", map[string]any{
		"title":        "Should I proceed?",
		"questionKind": "for_me",
		"direction":    "from_agent",
		"status":       "open",
		"paneId":       pane1.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "turn", "turn-ask-1", map[string]any{
		"paneId":       pane1.ID,
		"harness":      "claude",
		"prompt":       "Why is CI slow?",
		"promptSource": domain.FromHook,
		"status":       "working",
		"hookOpen":     true,
	}); err != nil {
		t.Fatal(err)
	}

	ansEv := &HookEvent{
		Event:    "Stop",
		Harness:  "claude",
		State:    "done",
		Response: "CI builds Go from a cold cache because the module cache key changes every commit.",
		step:     stepAnswer,
		final:    true,
	}
	turnID, ok := ext.recordToolTurn(ctx, pane1, ansEv)
	if !ok || turnID == "" {
		t.Fatalf("recordToolTurn answer failed: id=%q ok=%v", turnID, ok)
	}

	gotQ1, err := st.Get(ctx, q1.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if gotQ1.StringProp("status") != "answered" {
		t.Errorf("q1 status = %q, want answered", gotQ1.StringProp("status"))
	}
	if gotQ1.StringProp("answer") != ansEv.Response {
		t.Errorf("q1 answer = %q, want %q", gotQ1.StringProp("answer"), ansEv.Response)
	}
	if !gotQ1.BoolProp("unread") {
		t.Errorf("q1 unread = false, want true")
	}
	if gotQ1.StringProp("turnId") != turnID {
		t.Errorf("q1 turnId = %q, want %q", gotQ1.StringProp("turnId"), turnID)
	}

	gotForMe, err := st.Get(ctx, qForMe.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if gotForMe.StringProp("status") != "open" || gotForMe.StringProp("answer") != "" {
		t.Errorf("for_me question should stay untouched, got status=%q answer=%q", gotForMe.StringProp("status"), gotForMe.StringProp("answer"))
	}

	// 2. Open my_question linked ONLY via relation (no paneId prop) also auto-populates.
	pane2, err := st.Create(ctx, "pane", "pane-ask-rel", map[string]any{"title": "Ask Rel", "harness": "codex"})
	if err != nil {
		t.Fatal(err)
	}
	qRel, err := st.Create(ctx, "question", "ques-ask-rel", map[string]any{
		"title":        "How does relation lookup work?",
		"questionKind": "my_question",
		"direction":    "from_user",
		"status":       "open",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Relate(ctx, pane2.Ref(), "works_on", qRel.Ref(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "turn", "turn-ask-rel", map[string]any{
		"paneId":       pane2.ID,
		"harness":      "codex",
		"prompt":       "How does relation lookup work?",
		"promptSource": domain.FromHook,
		"status":       "working",
		"hookOpen":     true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ext.recordToolTurn(ctx, pane2, &HookEvent{
		Event:    "agent-turn-complete",
		Harness:  "codex",
		State:    "done",
		Response: "It queries both paneId filter and pane relations.",
		step:     stepAnswer,
		final:    true,
	}); !ok {
		t.Fatalf("recordToolTurn relation case failed")
	}
	gotQRel, err := st.Get(ctx, qRel.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if gotQRel.StringProp("status") != "answered" || gotQRel.StringProp("answer") != "It queries both paneId filter and pane relations." {
		t.Errorf("relation-linked question not auto-answered: status=%q answer=%q", gotQRel.StringProp("status"), gotQRel.StringProp("answer"))
	}

	// 3. Respects opt-out setting signals.auto_answer_spawned_questions = false.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.AutoAnswerSpawnedQuestionsSetting}, "value", false); err != nil {
		t.Fatal(err)
	}
	pane3, err := st.Create(ctx, "pane", "pane-ask-off", map[string]any{"title": "Ask Off", "harness": "claude"})
	if err != nil {
		t.Fatal(err)
	}
	qOff, err := st.Create(ctx, "question", "ques-ask-off", map[string]any{
		"title":        "Stay open when opted out?",
		"questionKind": "my_question",
		"direction":    "from_user",
		"status":       "open",
		"paneId":       pane3.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(ctx, "turn", "turn-ask-off", map[string]any{
		"paneId":       pane3.ID,
		"harness":      "claude",
		"prompt":       "Stay open?",
		"promptSource": domain.FromHook,
		"status":       "working",
		"hookOpen":     true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ext.recordToolTurn(ctx, pane3, &HookEvent{
		Event:    "Stop",
		Harness:  "claude",
		State:    "done",
		Response: "Should not be written when opted out.",
		step:     stepAnswer,
		final:    true,
	}); !ok {
		t.Fatalf("recordToolTurn opt-out case failed")
	}
	gotQOff, err := st.Get(ctx, qOff.Ref())
	if err != nil {
		t.Fatal(err)
	}
	if gotQOff.StringProp("status") != "open" || gotQOff.StringProp("answer") != "" {
		t.Errorf("opt-out failed: expected open/empty, got status=%q answer=%q", gotQOff.StringProp("status"), gotQOff.StringProp("answer"))
	}
}
