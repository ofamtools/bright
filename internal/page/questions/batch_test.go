package questions

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
)

func batchSampleData() data {
	now := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC)
	return data{
		questions: []domain.Record{
			{
				Kind: "question", ID: "qb-2", CreatedAt: now, UpdatedAt: now,
				Props: map[string]any{
					"title":        "Rollout notes?",
					"prompt":       "Optional release changelog notes.",
					"status":       "open",
					"questionKind": "for_me",
					"direction":    "from_agent",
					"batchId":      "qbatch-deploy",
					"batchTitle":   "Deploy Questionnaire",
					"batchIndex":   2,
					"batchTotal":   3,
					"default":      "No breaking changes",
					"taskId":       "task-1",
					"paneId":       "pane-1",
				},
			},
			{
				Kind: "question", ID: "qb-1", CreatedAt: now, UpdatedAt: now,
				Props: map[string]any{
					"title":        "Target ring?",
					"prompt":       "Choose target environment.",
					"choices":      []any{"canary", "prod"},
					"default":      "canary",
					"required":     true,
					"status":       "open",
					"questionKind": "for_me",
					"direction":    "from_agent",
					"batchId":      "qbatch-deploy",
					"batchTitle":   "Deploy Questionnaire",
					"batchIndex":   1,
					"batchTotal":   3,
					"taskId":       "task-1",
					"paneId":       "pane-1",
				},
			},
			{
				Kind: "question", ID: "qb-3", CreatedAt: now, UpdatedAt: now,
				Props: map[string]any{
					"title":        "Auto-rollback on error?",
					"fieldKind":    "confirm",
					"default":      "true",
					"status":       "open",
					"questionKind": "for_me",
					"direction":    "from_agent",
					"batchId":      "qbatch-deploy",
					"batchTitle":   "Deploy Questionnaire",
					"batchIndex":   3,
					"batchTotal":   3,
					"taskId":       "task-1",
					"paneId":       "pane-1",
				},
			},
		},
	}
}

func TestBatchQuestionsGroupAndRenderBadges(t *testing.T) {
	s := batchSampleData()
	groups := groupQuestions("open", s)
	if len(groups) != 1 {
		t.Fatalf("expected 1 batch group, got %d", len(groups))
	}
	grp := groups[0]
	if grp.batchID != "qbatch-deploy" || grp.title != "Deploy Questionnaire" {
		t.Fatalf("unexpected group metadata: %+v", grp)
	}
	gotIDs := []string{grp.questions[0].ID, grp.questions[1].ID, grp.questions[2].ID}
	if !slices.Equal(gotIDs, []string{"qb-1", "qb-2", "qb-3"}) {
		t.Fatalf("batch order = %v, want [qb-1 qb-2 qb-3]", gotIDs)
	}

	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 36}, s)
	frame, _ := draw(p, s, 120, 36)
	for _, want := range []string{
		"Deploy Questionnaire",
		"Batch 0/3",
		"[Batch 1/3]",
		"[Batch 2/3]",
		"B batch form",
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("batch questions frame missing %q:\n%s", want, frame)
		}
	}
}

func TestBatchOpenFormKeyAndSubmitBatchAction(t *testing.T) {
	s := batchSampleData()
	p := Spec().New()

	f := p.Facts(s)
	if f.Extra["batched"] != "true" || f.Extra["batchId"] != "qbatch-deploy" {
		t.Fatalf("expected batched facts, got %v", f.Extra)
	}

	// Draft an answer for Q1, then press B (open_batch) to open the structured batch form.
	command(p, s, "choose", 1) // canary
	effects := command(p, s, "open_batch", 0)
	var askEff page.Ask
	foundAsk := false
	for _, eff := range effects {
		if a, ok := eff.(page.Ask); ok {
			askEff = a
			foundAsk = true
		}
	}
	if !foundAsk {
		t.Fatalf("open_batch did not emit page.Ask effect: %+v", effects)
	}
	if askEff.Action != "question.submit_batch" || askEff.Args["batchId"] != "qbatch-deploy" {
		t.Fatalf("unexpected page.Ask payload: %+v", askEff)
	}
	prefill, ok := askEff.Args["answers"].(map[string]any)
	if !ok || prefill["qb-1"] != "canary" || prefill["qb-2"] != "No breaking changes" || prefill["qb-3"] != "true" {
		t.Fatalf("expected prefilled draft+defaults, got %+v", askEff.Args["answers"])
	}

	// Submitting inline on a batched group must invoke question.submit_batch with batchId.
	subEffects := command(p, s, "submit", 0)
	var runEff page.Run
	foundRun := false
	for _, eff := range subEffects {
		if r, ok := eff.(page.Run); ok {
			runEff = r
			foundRun = true
		}
	}
	if !foundRun || runEff.Action != "question.submit_batch" || runEff.Args["batchId"] != "qbatch-deploy" {
		t.Fatalf("batched submit must run question.submit_batch with batchId, got %+v", subEffects)
	}

	// Finished clears drafts for question.submit_batch.
	p.Do(page.Finished{Action: "question.submit_batch"}, s)
	if got := answers(command(p, s, "submit", 0)); len(got) != 0 {
		t.Fatalf("drafts should be cleared after submit_batch succeeds, got %v", got)
	}
}

func TestBuildBatchFormSpecAndSubmitArgs(t *testing.T) {
	s := batchSampleData()
	grp, ok := BatchGroupForRecord(s.questions[0], s)
	if !ok {
		t.Fatal("BatchGroupForRecord returned false for batched record")
	}

	spec := BuildBatchFormSpec(grp, map[string]string{"qb-1": "prod"})
	fp := spec.New().(*form.Page)
	fields := fp.Fields()
	if len(fields) != 3 {
		t.Fatalf("form fields = %d, want 3", len(fields))
	}
	if fields[0].Name != "qb-1" || fields[0].Type != domain.PropEnum || fields[0].Value != "prod" {
		t.Fatalf("unexpected field[0]: %+v", fields[0])
	}
	if fields[1].Name != "qb-2" || fields[1].Type != domain.PropText || fields[1].Value != "No breaking changes" {
		t.Fatalf("unexpected field[1]: %+v", fields[1])
	}
	if fields[2].Name != "qb-3" || fields[2].Type != domain.PropBool || fields[2].Value != true {
		t.Fatalf("unexpected field[2]: %+v", fields[2])
	}

	// Submitting the draft form emits form.Submitted, which BatchSubmitArgs maps to question.submit_batch args.
	effs := fp.Do(page.Command{Name: "submit"}, s)
	var submitted form.Submitted
	found := false
	for _, eff := range effs {
		if res, ok := eff.(page.Result); ok {
			if sub, ok := res.Value.(form.Submitted); ok {
				submitted = sub
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("expected form.Submitted result from batch form, got %+v", effs)
	}
	args := BatchSubmitArgs(grp.BatchID, submitted.Values)
	if args["batchId"] != "qbatch-deploy" {
		t.Fatalf("batchId = %v, want qbatch-deploy", args["batchId"])
	}
	ansMap, ok := args["answers"].(map[string]any)
	if !ok || ansMap["qb-1"] != "prod" || ansMap["qb-2"] != "No breaking changes" || ansMap["qb-3"] != "true" {
		t.Fatalf("unexpected BatchSubmitArgs answers: %+v", ansMap)
	}
}
