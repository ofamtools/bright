package app

import (
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/signals"
)

func TestModalDefault60PctAndConfigurableSettings(t *testing.T) {
	h := newUI(t)
	h.a.screen.Resize(200, 60)
	body := render.Rect{X: 0, Y: 1, W: 200, H: 58}

	got := h.a.modalBox(body)
	if got.W != 120 {
		t.Errorf("default modal width = %d, want 120 (60%% of 200)", got.W)
	}
	if got.H != 34 {
		t.Errorf("default modal height = %d, want 34 (60%% of 58)", got.H)
	}

	// Custom opt-out percentages apply immediately on cache refresh.
	h.a.runAction("record.set", map[string]any{"kind": "setting", "id": "ui.modal_width_pct", "key": "value", "value": 75})
	h.a.runAction("record.set", map[string]any{"kind": "setting", "id": "ui.modal_height_pct", "key": "value", "value": 70})
	h.a.refreshCacheIfNeeded()

	resized := h.a.modalBox(body)
	if resized.W != 150 {
		t.Errorf("configured modal width = %d, want 150 (75%% of 200)", resized.W)
	}
	if resized.H != 40 {
		t.Errorf("configured modal height = %d, want 40 (70%% of 58)", resized.H)
	}
}

func TestInputModalWrapsFullQuestionAndLongMultilineAnswer(t *testing.T) {
	h := newUI(t)
	h.a.screen.Resize(140, 44)

	longQ := "Should we split the authentication middleware into separate OAuth token verification and session cookie refresh layers before deploying to staging?"
	details := "Splitting keeps OAuth JWKS caching isolated from browser cookie rotation and prevents token refresh failures from blocking CLI clients."
	rec, err := h.a.store.Create(context.Background(), "question", "qst-long-wrap", map[string]any{
		"title":     longQ,
		"details":   details,
		"direction": "from_agent",
		"status":    "open",
		"taskId":    "task-01",
	})
	if err != nil {
		t.Fatalf("create question: %v", err)
	}
	h.a.refreshCacheIfNeeded()
	h.a.answerQuestion(rec)

	if h.a.ui.overlay != overlayInput {
		t.Fatalf("overlay = %q, want input", h.a.ui.overlay)
	}
	// Type a long multi-line response that would have clipped in the old single-line 76x8 modal.
	h.text("Yes, split OAuth JWKS verification from cookie rotation")
	h.a.handleKey(keymap.Key{Name: "alt+enter"})
	h.text("and keep a single shared audit trail for both paths.")

	frame := h.screen()
	for _, snippet := range []string{
		"authentication middleware",
		"deploying to staging?",
		"JWKS caching isolated",
		"blocking CLI clients.",
		"split OAuth JWKS verification",
		"shared audit trail for both paths.",
	} {
		if !strings.Contains(frame, snippet) {
			t.Errorf("rendered 60x60 input modal missing %q:\n%s", snippet, frame)
		}
	}

	h.press("enter")
	updated := h.get("question", "qst-long-wrap")
	if updated.StringProp("status") != "answered" {
		t.Fatalf("status = %q, want answered", updated.StringProp("status"))
	}
	if !strings.Contains(updated.StringProp("answer"), "shared audit trail") {
		t.Errorf("answer = %q, want full multiline answer", updated.StringProp("answer"))
	}
}

func TestPickerModalShowsFullDetailInPreviewPane(t *testing.T) {
	h := newUI(t)
	h.a.screen.Resize(140, 44)
	fullDetail := "Detailed explanation that exceeds 18 characters and must remain completely viewable in the modal preview pane"
	h.a.openPicker("Long Option Picker", "Select option", []picker.Item{
		{ID: "opt-1", Label: "Primary Architecture Strategy With Full Context", Badge: "arch", Detail: fullDetail, Color: "cyan"},
	}, func(picker.Item) {})

	frame := h.screen()
	for _, want := range []string{
		"Primary Architecture Strategy With Full Context",
		"Detailed explanation that exceeds 18 characters",
		"viewable in the modal preview pane",
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("picker preview missing %q:\n%s", want, frame)
		}
	}
}

func TestQuestionsPageGroupedBatchFlowZeroModals(t *testing.T) {
	h := newUI(t)
	h.setSetting(domain.TabsPlaceSetting, domain.TabsAtTop)
	h.onePageForQuestions()
	h.a.screen.Resize(160, 48)

	// Create a 3-question batch via question.ask (choices + choices + freeform).
	res, err := h.a.dispatcher.Execute(context.Background(), "question.ask", map[string]any{
		"groupId":    "grp-batch-test",
		"groupTitle": "Release Pipeline Decisions",
		"taskId":     "task-01",
		"questions": []any{
			map[string]any{
				"title":       "Which release channel should receive the build first?",
				"details":     "Canary hits 5% of users before promoting to stable.",
				"choices":     []any{"Canary first", "Stable directly"},
				"recommended": "Canary first",
			},
			map[string]any{
				"title":   "Run full integration tests before tagging?",
				"choices": []any{"Yes, run full suite", "Skip slow tests"},
			},
			map[string]any{
				"title":   "Release notes highlight to include in changelog?",
				"details": "Enter 1-2 lines summarizing the headline change.",
			},
		},
	})
	if err != nil {
		t.Fatalf("question.ask batch: %v", err)
	}
	data, _ := res.Data.(map[string]any)
	qs, _ := data["questions"].([]domain.Record)
	if len(qs) != 3 {
		t.Fatalf("created %d questions, want 3", len(qs))
	}
	h.a.refreshCacheIfNeeded()

	// Jump to [8] Questions via `g q`
	h.press("g", "q")
	if h.a.ui.page != pageQuestions {
		t.Fatalf("page = %q, want questions after g q", h.a.ui.page)
	}

	// Focus our batch group
	h.a.openQuestionsPageFor(qs[0])
	frame := h.screen()
	for _, want := range []string{
		"Release Pipeline Decisions",
		"Which release channel should receive the build first?",
		"Run full integration tests before tagging?",
		"Release notes highlight to include in changelog?",
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("Questions page missing %q:\n%s", want, frame)
		}
	}

	// Answer Q1 with single keypress `2` (no modal!)
	h.press("2")
	if h.a.ui.overlay != overlayNone {
		t.Fatalf("picking choice opened modal %q, want zero modals", h.a.ui.overlay)
	}
	if n := strings.Count(h.screen(), "● 2. Stable directly"); n != 1 || !strings.Contains(h.line("Q1"), "DRAFTED") {
		t.Fatalf("Q1 must be drafted as Stable directly:\n%s", h.screen())
	}

	// Tab -> Q2, pick choice `1`
	h.press("tab")
	h.press("1")
	if n := strings.Count(h.screen(), "● 1. Yes, run full suite"); n != 1 || !strings.Contains(h.line("Q2"), "DRAFTED") {
		t.Fatalf("Q2 must be drafted as Yes, run full suite:\n%s", h.screen())
	}

	// Tab -> Q3 (freeform), press `i` to answer inline, type answer, press `ctrl+s` to submit ALL 3 at once!
	h.press("tab")
	h.press("i")
	if !h.a.pageEditing() || h.a.inputMode() != "insert" || !strings.Contains(h.line("Q3"), "EDITING") {
		t.Fatalf("expected inline editing on Q3, got mode=%q:\n%s", h.a.inputMode(), h.screen())
	}
	h.text("Spacious 60x60 modals and grouped Questions page")
	h.press("ctrl+s")

	for i, wantAns := range []string{
		"Stable directly",
		"Yes, run full suite",
		"Spacious 60x60 modals and grouped Questions page",
	} {
		rec := h.get("question", qs[i].ID)
		if rec.StringProp("status") != "answered" {
			t.Errorf("Q%d status = %q, want answered", i+1, rec.StringProp("status"))
		}
		if rec.StringProp("answer") != wantAns {
			t.Errorf("Q%d answer = %q, want %q", i+1, rec.StringProp("answer"), wantAns)
		}
	}
}

func TestSignalsExtractorAutoGroupsMultipleQuestions(t *testing.T) {
	h := newUI(t)
	_, _ = h.a.store.Patch(context.Background(), domain.Ref{Kind: "setting", ID: domain.ScreenQuestionsSetting}, map[string]any{"value": true})
	ext := signals.NewExtractor(h.a.store)
	n := ext.Scan(context.Background(), "pane-1", "task-01",
		"Should I run migrations now?\nWould you like me to keep legacy endpoints enabled?\n")
	if n != 2 {
		t.Fatalf("captured = %d, want 2", n)
	}
	qs, err := h.a.store.List(context.Background(), domain.Query{Kind: "question"})
	if err != nil {
		t.Fatalf("list questions: %v", err)
	}
	var grouped []domain.Record
	for _, q := range qs {
		if q.StringProp("paneId") == "pane-1" {
			grouped = append(grouped, q)
		}
	}
	if len(grouped) != 2 {
		t.Fatalf("found %d pane-1 questions, want 2", len(grouped))
	}
	g0, g1 := grouped[0].StringProp("groupId"), grouped[1].StringProp("groupId")
	if g0 == "" || g0 != g1 {
		t.Errorf("expected shared non-empty groupId, got %q and %q", g0, g1)
	}
}

func TestQuestionsGroupedOptOutSetting(t *testing.T) {
	h := newUI(t)
	h.onePageForQuestions()
	h.a.runAction("record.set", map[string]any{"kind": "setting", "id": "ui.questions_grouped", "key": "value", "value": false})
	h.a.refreshCacheIfNeeded()

	h.press("g", "q", "h")
	h.line("? All Questions")
	if f, _ := h.a.hostedFacts(); f.Extra["focus"] != "groups" || f.Cursor.Size != 1 {
		t.Fatalf("expected single flat group when ui.questions_grouped=false, got %+v", f.Cursor)
	}
}

func TestFailedQuestionSubmitKeepsDrafts(t *testing.T) {
	h := newUI(t)
	h.onePageForQuestions()
	h.a.openQuestionsPageFor(h.get("question", "qst-agent-01"))
	h.press("i")
	h.text("keep me")
	if err := h.st.Close(); err != nil {
		t.Fatal(err)
	}
	h.press("ctrl+s")
	if !h.a.ui.statusIsErr {
		t.Fatalf("submit to a closed store must report an error, got %q", h.a.ui.statusMsg)
	}
	if f, _ := h.a.hostedFacts(); f.Extra["drafted"] == "" {
		t.Fatal("a failed submit must keep the draft")
	}
}

// onePageForQuestions brings back the page that had decisions and questions together.
func (h *uiHarness) onePageForQuestions() {
	h.a.runAction("record.set", map[string]any{"kind": "setting", "id": domain.DecisionsPageSetting, "key": "value", "value": false})
	h.a.refreshCacheIfNeeded()
}
