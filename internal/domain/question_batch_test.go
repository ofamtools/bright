package domain_test

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

func TestQuestionBatchIDGeneration(t *testing.T) {
	id1 := domain.NewQuestionBatchID()
	id2 := domain.NewQuestionBatchID()
	if !strings.HasPrefix(id1, domain.QuestionBatchIDPrefix) {
		t.Fatalf("id1 = %q, want prefix %q", id1, domain.QuestionBatchIDPrefix)
	}
	if id1 == id2 {
		t.Fatalf("expected distinct batch IDs, got %q twice", id1)
	}
}

func TestQuestionBatchParseQuestions(t *testing.T) {
	raw := []any{
		map[string]any{
			"title":    "Target environment?",
			"prompt":   "Choose where to deploy first.",
			"choices":  []any{"staging", "canary", "prod"},
			"default":  "canary",
			"required": true,
			"kind":     "choice",
		},
		map[string]any{
			"prompt": "Any rollout notes to include in the release changelog?",
			"kind":   "text",
		},
	}
	items, err := domain.ParseBatchQuestions(raw)
	if err != nil {
		t.Fatalf("ParseBatchQuestions: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("len = %d, want 2", len(items))
	}
	if items[0].Title != "Target environment?" || !items[0].Required || items[0].Default != "canary" || len(items[0].Choices) != 3 {
		t.Fatalf("unexpected item[0]: %+v", items[0])
	}
	if items[1].Title == "" || items[1].Prompt == "" {
		t.Fatalf("item[1] should derive title from prompt: %+v", items[1])
	}

	jsonItems, err := domain.ParseBatchQuestions(`[{"title":"Confirm?","required":true,"kind":"confirm"}]`)
	if err != nil || len(jsonItems) != 1 || jsonItems[0].Title != "Confirm?" || !jsonItems[0].Required {
		t.Fatalf("JSON parse failed: items=%+v err=%v", jsonItems, err)
	}

	if _, err := domain.ParseBatchQuestions([]any{}); err == nil {
		t.Fatal("expected error for empty questions array")
	}
	if _, err := domain.ParseBatchQuestions([]any{map[string]any{"required": true}}); err == nil {
		t.Fatal("expected error for question missing title and prompt")
	}
}

func TestQuestionBatchParseAnswers(t *testing.T) {
	m, err := domain.ParseBatchAnswers(map[string]any{"q1": "canary", "q2": "ship Friday"})
	if err != nil {
		t.Fatalf("map parse: %v", err)
	}
	if m["q1"] != "canary" || m["q2"] != "ship Friday" {
		t.Fatalf("unexpected map result: %+v", m)
	}

	arr, err := domain.ParseBatchAnswers([]any{
		map[string]any{"id": "q1", "answer": "staging"},
		map[string]any{"questionId": "q2", "answer": "hold"},
	})
	if err != nil {
		t.Fatalf("array parse: %v", err)
	}
	if arr["q1"] != "staging" || arr["q2"] != "hold" {
		t.Fatalf("unexpected array result: %+v", arr)
	}

	jsonMap, err := domain.ParseBatchAnswers(`{"q1":"yes"}`)
	if err != nil || jsonMap["q1"] != "yes" {
		t.Fatalf("json map parse failed: %+v err=%v", jsonMap, err)
	}

	if _, err := domain.ParseBatchAnswers(map[string]any{}); err == nil {
		t.Fatal("expected error for empty answers")
	}
}

func TestQuestionBatchGroupingAndBadges(t *testing.T) {
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	recs := []domain.Record{
		{
			Kind: "question", ID: "q-2", CreatedAt: now,
			Props: map[string]any{
				"title": "Second Q", "status": "open",
				"batchId": "qbatch-1", "batchTitle": "Release Checks", "batchIndex": 2, "batchTotal": 3,
				"taskId": "task-1", "paneId": "pane-1", "laneId": "lane-1",
			},
		},
		{
			Kind: "question", ID: "q-1", CreatedAt: now,
			Props: map[string]any{
				"title": "First Q", "status": "answered", "answer": "Yes",
				"batchId": "qbatch-1", "batchTitle": "Release Checks", "batchIndex": 1, "batchTotal": 3,
			},
		},
		{
			Kind: "question", ID: "q-3", CreatedAt: now,
			Props: map[string]any{
				"title": "Third Q", "status": "open",
				"batchId": "qbatch-1", "batchTitle": "Release Checks", "batchIndex": 3, "batchTotal": 3,
			},
		},
		{
			Kind: "question", ID: "q-solo", CreatedAt: now,
			Props: map[string]any{"title": "Standalone", "status": "open"},
		},
	}

	groups := domain.GroupQuestionBatches(recs)
	if len(groups) != 1 {
		t.Fatalf("expected 1 batch group, got %d", len(groups))
	}
	g := groups[0]
	if g.BatchID != "qbatch-1" || g.Title != "Release Checks" || g.Total != 3 || g.Answered != 1 || g.Open != 2 {
		t.Fatalf("unexpected batch group: %+v", g)
	}
	if g.Records[0].ID != "q-1" || g.Records[1].ID != "q-2" || g.Records[2].ID != "q-3" {
		t.Fatalf("records not sorted by batchIndex: %v", []string{g.Records[0].ID, g.Records[1].ID, g.Records[2].ID})
	}
	if got := domain.BatchBadge(g.Records[0]); got != "[Batch 1/3]" {
		t.Fatalf("BatchBadge = %q, want [Batch 1/3]", got)
	}
	if got := domain.BatchBadge(recs[3]); got != "" {
		t.Fatalf("standalone BatchBadge = %q, want empty", got)
	}
}

func TestQuestionBatchFormatMarkdown(t *testing.T) {
	md := domain.FormatBatchAnswerMarkdown("Deploy Gate", "qbatch-abc", []domain.BatchAnswerItem{
		{ID: "q1", Index: 1, Title: "Target env", Answer: "canary"},
		{ID: "q2", Index: 2, Title: "Notes", Answer: "line one\nline two"},
	})
	want := "[Questionnaire Answered: Deploy Gate (qbatch-abc)]\n1. Target env: canary\n2. Notes: line one\n   line two"
	if md != want {
		t.Fatalf("FormatBatchAnswerMarkdown:\ngot:\n%s\nwant:\n%s", md, want)
	}
}
