package dispatch_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestQuestionBatchAskAndSubmitMapWithDelivery(t *testing.T) {
	f := newPromptFixture(t, false)
	ctx := context.Background()

	f.pane("pane-wait-1", "Waiting Worker", "parent", true, time.Second)
	f.create("lane", "lane-qb", map[string]any{"title": "Batch Lane", "taskId": "parent", "paneId": "pane-wait-1"})
	t.Setenv("MABUCHII_PANE_ID", "pane-wait-1")

	askRes, err := f.disp.Execute(ctx, "question.ask_batch", map[string]any{
		"title":  "Launch Checklist",
		"taskId": "parent",
		"laneId": "lane-qb",
		"questions": []any{
			map[string]any{
				"title":    "Rollout stage?",
				"prompt":   "Pick initial deployment ring.",
				"choices":  []any{"canary", "prod"},
				"default":  "canary",
				"required": true,
				"kind":     "choice",
			},
			map[string]any{
				"title":  "Release note summary",
				"prompt": "Short note for changelog.",
				"kind":   "text",
			},
		},
	})
	if err != nil {
		t.Fatalf("question.ask_batch: %v", err)
	}

	askData, ok := askRes.Data.(map[string]any)
	if !ok {
		t.Fatalf("ask_batch data type = %T, want map[string]any", askRes.Data)
	}
	batchID, _ := askData["batchId"].(string)
	if !strings.HasPrefix(batchID, domain.QuestionBatchIDPrefix) {
		t.Fatalf("batchId = %q, want %q prefix", batchID, domain.QuestionBatchIDPrefix)
	}
	if askData["count"] != 2 || askData["title"] != "Launch Checklist" {
		t.Fatalf("unexpected ask_batch summary: %+v", askData)
	}
	qs, ok := askData["questions"].([]domain.Record)
	if !ok || len(qs) != 2 {
		t.Fatalf("expected 2 created question records, got %T %v", askData["questions"], askData["questions"])
	}
	for i, q := range qs {
		if q.StringProp("batchId") != batchID || q.StringProp("batchTitle") != "Launch Checklist" {
			t.Fatalf("q[%d] missing batch props: %+v", i, q.Props)
		}
		if q.IntProp("batchIndex") != i+1 || q.IntProp("batchTotal") != 2 {
			t.Fatalf("q[%d] index/total = %d/%d, want %d/2", i, q.IntProp("batchIndex"), q.IntProp("batchTotal"), i+1)
		}
		if q.StringProp("status") != "open" || q.StringProp("questionKind") != "for_me" || q.StringProp("direction") != "from_agent" || !q.BoolProp("unread") {
			t.Fatalf("q[%d] unexpected open/unread defaults: %+v", i, q.Props)
		}
		if q.StringProp("paneId") != "pane-wait-1" || q.StringProp("taskId") != "parent" || q.StringProp("laneId") != "lane-qb" {
			t.Fatalf("q[%d] wiring mismatch: pane=%q task=%q lane=%q", i, q.StringProp("paneId"), q.StringProp("taskId"), q.StringProp("laneId"))
		}
	}

	// Submit via map[questionId -> answer] and confirm single-shot delivery + turn + timestamps.
	subRes, err := f.disp.Execute(ctx, "question.submit_batch", map[string]any{
		"batchId": batchID,
		"answers": map[string]any{
			qs[0].ID: "canary",
			qs[1].ID: "Shipped batch questionnaires",
		},
	})
	if err != nil {
		t.Fatalf("question.submit_batch: %v", err)
	}

	bundle, ok := subRes.Data.(domain.QuestionBatchBundle)
	if !ok {
		t.Fatalf("submit_batch data type = %T, want domain.QuestionBatchBundle", subRes.Data)
	}
	if !bundle.Delivered || bundle.DeliveredAt == "" || bundle.SubmittedAt == "" || bundle.TurnID == "" {
		t.Fatalf("expected delivered bundle with timestamps & turnId, got %+v", bundle)
	}
	if bundle.Answered != 2 || bundle.Count != 2 || len(bundle.Answers) != 2 {
		t.Fatalf("unexpected bundle counts: %+v", bundle)
	}
	wantMD := "[Questionnaire Answered: Launch Checklist (" + batchID + ")]\n1. Rollout stage?: canary\n2. Release note summary: Shipped batch questionnaires"
	if bundle.Markdown != wantMD {
		t.Fatalf("bundle.Markdown:\ngot:\n%s\nwant:\n%s", bundle.Markdown, wantMD)
	}
	if len(f.mux.sent) != 1 {
		t.Fatalf("expected exactly 1 single-shot SendLine delivery, got %d: %v", len(f.mux.sent), f.mux.sent)
	}
	if f.mux.sent[0] != "pane-wait-1|"+wantMD+"|true" {
		t.Fatalf("unexpected SendLine payload: %q", f.mux.sent[0])
	}

	// Verify both question records updated to answered, unread=false, with timestamps.
	for _, q := range qs {
		fresh, err := f.st.Get(ctx, q.Ref())
		if err != nil {
			t.Fatal(err)
		}
		if fresh.StringProp("status") != "answered" || fresh.BoolProp("unread") {
			t.Fatalf("question %s not marked answered/read: %+v", q.ID, fresh.Props)
		}
		if fresh.StringProp("batchSubmittedAt") == "" || fresh.StringProp("deliveredAt") == "" {
			t.Fatalf("question %s missing submitted/delivered timestamps: %+v", q.ID, fresh.Props)
		}
	}

	// Verify recorded turn.
	tr, err := f.st.Get(ctx, domain.Ref{Kind: "turn", ID: bundle.TurnID})
	if err != nil {
		t.Fatalf("expected recorded turn %s: %v", bundle.TurnID, err)
	}
	if tr.StringProp("prompt") != wantMD || tr.StringProp("paneId") != "pane-wait-1" || tr.StringProp("batchId") != batchID {
		t.Fatalf("unexpected recorded turn: %+v", tr.Props)
	}
}

func TestQuestionBatchSubmitArrayAndDeliverFalse(t *testing.T) {
	f := newPromptFixture(t, false)
	ctx := context.Background()
	f.pane("pane-wait-2", "Worker", "parent", true, time.Second)

	askRes, err := f.disp.Execute(ctx, "question.ask_batch", map[string]any{
		"batchId": "qbatch-custom-1",
		"title":   "Config Choices",
		"paneId":  "pane-wait-2",
		"questions": []any{
			map[string]any{"title": "Theme?", "default": "dark"},
			map[string]any{"title": "Notify?", "kind": "confirm"},
		},
	})
	if err != nil {
		t.Fatalf("ask_batch: %v", err)
	}
	qs := askRes.Data.(map[string]any)["questions"].([]domain.Record)

	subRes, err := f.disp.Execute(ctx, "question.submit_batch", map[string]any{
		"batchId": "qbatch-custom-1",
		"deliver": false,
		"answers": []any{
			map[string]any{"id": qs[0].ID, "answer": "neon"},
			map[string]any{"id": qs[1].ID, "answer": "yes"},
		},
	})
	if err != nil {
		t.Fatalf("submit_batch: %v", err)
	}
	bundle := subRes.Data.(domain.QuestionBatchBundle)
	if bundle.Delivered || len(f.mux.sent) != 0 {
		t.Fatalf("deliver=false must not send to pane, delivered=%v sent=%v", bundle.Delivered, f.mux.sent)
	}
	if bundle.Answered != 2 || !strings.Contains(bundle.Markdown, "1. Theme?: neon") {
		t.Fatalf("unexpected bundle: %+v", bundle)
	}
}

func TestQuestionBatchSubmitRequiredValidationAndDeadPane(t *testing.T) {
	f := newPromptFixture(t, false)
	ctx := context.Background()
	f.pane("pane-dead", "Dead Worker", "parent", false, time.Minute)

	askRes, err := f.disp.Execute(ctx, "question.ask_batch", map[string]any{
		"batchId": "qbatch-req",
		"title":   "Required Test",
		"paneId":  "pane-dead",
		"questions": []any{
			map[string]any{"title": "Must answer", "required": true},
			map[string]any{"title": "Optional note", "required": false},
		},
	})
	if err != nil {
		t.Fatalf("ask_batch: %v", err)
	}
	qs := askRes.Data.(map[string]any)["questions"].([]domain.Record)

	// Omitting the required question must fail without mutating the optional one.
	if _, err := f.disp.Execute(ctx, "question.submit_batch", map[string]any{
		"batchId": "qbatch-req",
		"answers": map[string]any{qs[1].ID: "just optional"},
	}); err == nil {
		t.Fatal("expected error when required question is unanswered")
	}
	if st := prop(t, f.st, "question", qs[1].ID, "status"); st != "open" {
		t.Fatalf("failed validation must not mutate optional question, status=%q", st)
	}

	// Answering required question succeeds even when pane is dead (Delivered=false, bundle returned).
	res, err := f.disp.Execute(ctx, "question.submit_batch", map[string]any{
		"batchId": "qbatch-req",
		"answers": map[string]any{qs[0].ID: "approved"},
	})
	if err != nil {
		t.Fatalf("submit_batch with required answer: %v", err)
	}
	bundle := res.Data.(domain.QuestionBatchBundle)
	if bundle.Delivered || len(f.mux.sent) != 0 || bundle.Answered != 1 {
		t.Fatalf("dead pane should save cleanly without sending: %+v sent=%v", bundle, f.mux.sent)
	}
}

func TestQuestionBatchSeededSettingsSchemaAndSandboxAction(t *testing.T) {
	f := newPromptFixture(t, true)
	ctx := context.Background()

	// Verify seeded sys_stats settings.
	sysStats, err := f.st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.sys_stats"})
	if err != nil || !sysStats.BoolProp("value") {
		t.Fatalf("ui.sys_stats missing or not true: rec=%+v err=%v", sysStats, err)
	}
	warnPct, err := f.st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.sys_stats_warn_pct"})
	if err != nil || warnPct.IntProp("value") != 80 {
		t.Fatalf("ui.sys_stats_warn_pct = %+v err=%v, want 80", warnPct, err)
	}
	errPct, err := f.st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.sys_stats_error_pct"})
	if err != nil || errPct.IntProp("value") != 92 {
		t.Fatalf("ui.sys_stats_error_pct = %+v err=%v, want 92", errPct, err)
	}

	// Verify noun:question schema exposes batch properties.
	qNoun, err := f.st.Get(ctx, domain.Ref{Kind: "noun", ID: "question"})
	if err != nil {
		t.Fatalf("noun:question missing: %v", err)
	}
	sc := qNoun.NounSchema()
	for _, propName := range []string{"batchId", "batchTitle", "batchIndex", "batchTotal"} {
		if _, ok := sc.PropertySpec(propName); !ok {
			t.Errorf("noun:question schema missing property %q", propName)
		}
	}

	// Verify ui.sandbox.open executes cleanly in headless dispatch.
	sbRes, err := f.disp.Execute(ctx, "ui.sandbox.open", nil)
	if err != nil {
		t.Fatalf("ui.sandbox.open: %v", err)
	}
	if sbRes.UIEffect != "ui.sandbox.open" {
		t.Fatalf("ui.sandbox.open UIEffect = %q, want ui.sandbox.open", sbRes.UIEffect)
	}
}

// Direction alone is enough to save a question as the owner's, alone and in a group.
func TestDirectionAloneMakesAnOwnerQuestion(t *testing.T) {
	d := newPromptFixture(t, false).disp
	kinds := func(args map[string]any) string {
		res, err := d.Execute(t.Context(), "question.ask", args)
		if err != nil {
			t.Fatal(err)
		}
		recs, ok := res.Data.(map[string]any)["questions"].([]domain.Record)
		if !ok {
			t.Fatalf("no records in %#v", res.Data)
		}
		var out []string
		for _, r := range recs {
			out = append(out, r.StringProp("questionKind")+"/"+r.StringProp("direction"))
		}
		return strings.Join(out, " ")
	}
	items := []any{map[string]any{"title": "How?"}, map[string]any{"title": "Which?", "direction": "from_agent"}}
	if got := kinds(map[string]any{"direction": "from_user", "questions": items}); got != "my_question/from_user for_me/from_agent" {
		t.Errorf("a group from the owner was saved as %s", got)
	}
	for direction, want := range map[string]string{"from_user": "my_question", "from_agent": "for_me", "": "for_me"} {
		res, err := d.Execute(t.Context(), "question.ask", map[string]any{"title": "How?", "direction": direction})
		if err != nil {
			t.Fatal(err)
		}
		noun := map[string]string{"my_question": "question", "for_me": "decision"}[want]
		if rec := res.Data.(domain.Record); rec.StringProp("questionKind") != want || rec.Kind != noun {
			t.Errorf("direction %q was saved as %s %q, want %s %q", direction, rec.Kind, rec.StringProp("questionKind"), noun, want)
		}
	}
}
