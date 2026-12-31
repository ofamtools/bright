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
