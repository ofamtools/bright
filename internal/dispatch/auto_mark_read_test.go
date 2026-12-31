package dispatch

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestQuestionDecisionTurnAndCommentAutoMarkRead(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatalf("seed: %v", err)
	}
	ownerMode := false
	desk := &fakeDesk{}
	d := New(st, catalog.NewDefault(), desk, nil)
	d.SetOwner(func() bool { return ownerMode })

	// 1. question.answer / decision.answer / question.answer_batch / question.dismiss / decision.dismiss / question.dismiss_ended clear unread.
	qAns, _ := st.Create(ctx, "question", "q-ans", map[string]any{"title": "Q1", "status": "open", "unread": true})
	dAns, _ := st.Create(ctx, "decision", "d-ans", map[string]any{"title": "D1", "status": "open", "unread": true})
	qBatch, _ := st.Create(ctx, "question", "q-batch", map[string]any{"title": "Q2", "status": "open", "unread": true})
	qDis, _ := st.Create(ctx, "question", "q-dis", map[string]any{"title": "Q3", "status": "open", "unread": true})
	dDis, _ := st.Create(ctx, "decision", "d-dis", map[string]any{"title": "D2", "status": "open", "unread": true})
	_, _ = st.Create(ctx, "pane", "p-dead", map[string]any{"title": "Dead", "runStatus": "exited"})
	qEnd, _ := st.Create(ctx, "question", "q-end", map[string]any{"title": "Q4", "status": "open", "paneId": "p-dead", "unread": true})

	if _, err := d.Execute(ctx, "question.answer", map[string]any{"id": qAns.ID, "answer": "yes"}); err != nil {
		t.Fatalf("question.answer: %v", err)
	}
	if _, err := d.Execute(ctx, "decision.answer", map[string]any{"id": dAns.ID, "answer": "Option A"}); err != nil {
		t.Fatalf("decision.answer: %v", err)
	}
	if _, err := d.Execute(ctx, "question.answer_batch", map[string]any{"answers": map[string]string{qBatch.ID: "Done"}}); err != nil {
		t.Fatalf("question.answer_batch: %v", err)
	}
	if _, err := d.Execute(ctx, "question.dismiss", map[string]any{"id": qDis.ID}); err != nil {
		t.Fatalf("question.dismiss: %v", err)
	}
	if _, err := d.Execute(ctx, "decision.dismiss", map[string]any{"id": dDis.ID}); err != nil {
		t.Fatalf("decision.dismiss: %v", err)
	}
	if _, err := d.Execute(ctx, "question.dismiss_ended", nil); err != nil {
		t.Fatalf("question.dismiss_ended: %v", err)
	}
	for _, ref := range []domain.Ref{qAns.Ref(), dAns.Ref(), qBatch.Ref(), qDis.Ref(), dDis.Ref(), qEnd.Ref()} {
		rec, err := st.Get(ctx, ref)
		if err != nil {
			t.Fatalf("get %s: %v", ref, err)
		}
		if rec.BoolProp("unread") {
			t.Errorf("%s stayed unread=true after answer/dismiss", ref)
		}
	}

	// 2. turn.reply marks the replied-to orig turn unread=false.
	orig, _ := st.Create(ctx, "turn", "tr-orig", map[string]any{
		"prompt": "Initial", "response": "Reply", "status": "done", "harness": "claude", "unread": true,
	})
	if _, err := d.Execute(ctx, "turn.reply", map[string]any{"id": orig.ID, "text": "Thanks, next step"}); err != nil {
		t.Fatalf("turn.reply: %v", err)
	}
	if got, _ := st.Get(ctx, orig.Ref()); got.BoolProp("unread") {
		t.Error("turn.reply must mark replied-to orig turn unread=false")
	}

	// 3. comment.add defaults unread to true for agents and false for owner, respecting explicit unread.
	tk, _ := st.Create(ctx, "task", "t-cmt", map[string]any{"title": "Comment target", "status": "todo"})

	ownerMode = false
	resAgent, err := d.Execute(ctx, "comment.add", map[string]any{"taskId": tk.ID, "body": "From agent"})
	if err != nil {
		t.Fatalf("agent comment.add: %v", err)
	}
	if !resAgent.Data.(domain.Record).BoolProp("unread") {
		t.Error("agent comment should default to unread=true")
	}

	ownerMode = true
	resOwner, err := d.Execute(ctx, "comment.add", map[string]any{"taskId": tk.ID, "body": "From owner"})
	if err != nil {
		t.Fatalf("owner comment.add: %v", err)
	}
	if resOwner.Data.(domain.Record).BoolProp("unread") {
		t.Error("owner comment should default to unread=false")
	}

	resExplicit, err := d.Execute(ctx, "comment.add", map[string]any{"taskId": tk.ID, "body": "Flagged note", "unread": true})
	if err != nil {
		t.Fatalf("owner explicit unread comment.add: %v", err)
	}
	if !resExplicit.Data.(domain.Record).BoolProp("unread") {
		t.Error("explicit unread=true must override owner default")
	}

	// 4. pane.send by owner clears prior finished unread turns on that pane; agent pane.send does not.
	_, _ = st.Create(ctx, "pane", "p1", map[string]any{"title": "Worker", "harness": "claude", "runStatus": "idle", "unread": true})
	priorTurn, _ := st.Create(ctx, "turn", "tr-prior", map[string]any{
		"paneId": "p1", "harness": "claude", "status": "done", "unread": true, "prompt": "Earlier", "response": "Finished",
	})
	ownerMode = false
	if _, err := d.Execute(ctx, "pane.send", map[string]any{"id": "p1", "text": "agent nudge"}); err != nil {
		t.Fatalf("agent pane.send: %v", err)
	}
	if got, _ := st.Get(ctx, priorTurn.Ref()); !got.BoolProp("unread") {
		t.Error("agent pane.send must not clear prior finished unread turn")
	}

	ownerMode = true
	if _, err := d.Execute(ctx, "pane.send", map[string]any{"id": "p1", "text": "owner follow up"}); err != nil {
		t.Fatalf("owner pane.send: %v", err)
	}
	if got, _ := st.Get(ctx, priorTurn.Ref()); got.BoolProp("unread") {
		t.Error("owner pane.send must mark prior finished unread turn read")
	}
	if got, _ := st.Get(ctx, domain.Ref{Kind: "pane", ID: "p1"}); got.BoolProp("unread") {
		t.Error("owner pane.send must clear pane unread flag")
	}
}
