package dispatch_test

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

// A decision is asked, answered with picks and notes under its old name, and opened again.
func TestDecisionFromAskToAnswer(t *testing.T) {
	d := newPromptFixture(t, false).disp
	run := func(action string, args map[string]any) domain.Record {
		t.Helper()
		res, err := d.Execute(t.Context(), action, args)
		if err != nil {
			t.Fatalf("%s: %v", action, err)
		}
		if res.ActionID != action {
			t.Errorf("%s says it was %s", action, res.ActionID)
		}
		return res.Data.(domain.Record)
	}
	rec := run("decision.ask", map[string]any{"title": "Which ones?", "choices": []any{"A", "B", "C"}, "recommended": "B", "several": true})
	if rec.Kind != "decision" || !rec.BoolProp("several") || !domain.NeedsAnswer(rec) {
		t.Fatalf("asked %v", rec)
	}
	if line := run("decision.ask", map[string]any{"title": "And here?", "choices": []any{"A,B"}}); len(domain.Strings(line.Props["choices"])) != 2 {
		t.Errorf("the command line gave %v", line.Props["choices"])
	}
	rec = run("question.answer", map[string]any{"id": rec.ID, "picked": []any{"A", "B"}, "notes": "B first"})
	if rec.StringProp("answer") != "A, B" || rec.StringProp("notes") != "B first" || domain.NeedsAnswer(rec) {
		t.Errorf("answered %v", rec.Props)
	}
	if rec = run("decision.reopen", map[string]any{"id": rec.ID}); !domain.NeedsAnswer(rec) {
		t.Errorf("opened again %v", rec.Props)
	}
	if rec = run("decision.answer", map[string]any{"id": rec.ID, "notes": "None of them"}); rec.StringProp("answer") != "None of them" || rec.StringProp("notes") != "" || len(domain.Strings(rec.Props["picked"])) != 0 {
		t.Errorf("notes alone are the answer, got %v", rec.Props)
	}
}

func TestDecisionAnswerClearsStaleAgentTaskNeedsYou(t *testing.T) {
	f := newPromptFixture(t, false)
	ctx := t.Context()
	f.create("pane", "pane-1", map[string]any{"title": "Asking pane"})
	if _, err := f.st.Create(ctx, "agent_task", "at-1", map[string]any{
		"title": "Waiting on choice", "paneId": "pane-1", "agentStatus": string(domain.AgentTaskNeedsYou),
	}); err != nil {
		t.Fatal(err)
	}
	askRes, err := f.disp.Execute(ctx, "decision.ask", map[string]any{
		"title": "Pick one", "choices": []any{"A", "B"}, "paneId": "pane-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	dec := askRes.Data.(domain.Record)
	if _, err := f.disp.Execute(ctx, "decision.answer", map[string]any{"id": dec.ID, "answer": "A"}); err != nil {
		t.Fatal(err)
	}
	got, err := f.st.Get(ctx, domain.Ref{Kind: "agent_task", ID: "at-1"})
	if err != nil {
		t.Fatal(err)
	}
	if domain.AgentTaskStatusOf(got) != domain.AgentTaskWorking {
		t.Fatalf("expected agent_task status to resume working after decision answer, got %q", got.StringProp("agentStatus"))
	}
}
