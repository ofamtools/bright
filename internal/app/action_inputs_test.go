package app

import (
	"context"
	"errors"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/store"
)

func TestActionInputsAutoPromptChaining(t *testing.T) {
	h := newUI(t)
	ctx := context.Background()

	// Create a distinct task + child task so we can verify rename + cascade end-to-end.
	orig, err := h.st.Create(ctx, "task", "task-alpha", map[string]any{
		"title": "Alpha AutoPrompt Target",
	})
	if err != nil {
		t.Fatalf("create task-alpha: %v", err)
	}
	child, err := h.st.Create(ctx, "task", "task-alpha-child", map[string]any{
		"title":    "Alpha Child",
		"parentId": orig.ID,
	})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}

	// 1. When all required inputs are already present, promptMissingInputsAndRun returns false.
	if prompted := h.a.promptMissingInputsAndRun("record.rename", map[string]any{
		"kind":  "task",
		"id":    orig.ID,
		"newId": "task-already-filled",
	}); prompted {
		t.Fatal("expected promptMissingInputsAndRun=false when all required inputs are present")
	}

	// 2. Launch auto-prompt chain for record.rename with all 3 required inputs missing:
	//    Step 1: kind (ref_picker -> noun)
	//    Step 2: id   (ref_picker -> dynamically resolved targetKind=task!)
	//    Step 3: newId (text_input)
	if prompted := h.a.promptMissingInputsAndRun("record.rename", nil); !prompted {
		t.Fatal("expected promptMissingInputsAndRun=true when required inputs are missing")
	}
	scr1 := h.screen()
	if !strings.Contains(scr1, "Rename / relink record (1/3)") {
		t.Fatalf("expected step 1/3 picker title, got:\n%s", scr1)
	}

	// Pick noun "task" in Step 1.
	h.press("t", "a", "s", "k", "enter")
	scr2 := h.screen()
	if !strings.Contains(scr2, "Rename / relink record (2/3)") || !strings.Contains(scr2, "Alpha AutoPrompt Target") {
		t.Fatalf("expected step 2/3 task ref picker with Alpha AutoPrompt Target, got:\n%s", scr2)
	}

	// Pick "Alpha AutoPrompt Target" in Step 2.
	h.press("A", "l", "p", "h", "a", " ", "A", "u", "t", "o", "P", "r", "o", "m", "p", "t", "enter")
	scr3 := h.screen()
	if !strings.Contains(scr3, "Rename / relink record (3/3)") {
		t.Fatalf("expected step 3/3 text input title, got:\n%s", scr3)
	}

	// Enter new ID "task-beta" and submit.
	for _, ch := range "task-beta" {
		h.press(string(ch))
	}
	h.press("enter")
	h.screen()

	// Verify record.rename executed and cascaded cleanly in SQLite!
	if _, err := h.st.Get(ctx, orig.Ref()); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("expected task-alpha removed after chained rename, got err=%v", err)
	}
	renamed, err := h.st.Get(ctx, domain.Ref{Kind: "task", ID: "task-beta"})
	if err != nil {
		t.Fatalf("expected task-beta after chained rename: %v", err)
	}
	if renamed.StringProp("title") != "Alpha AutoPrompt Target" {
		t.Fatalf("renamed title = %q, want Alpha AutoPrompt Target", renamed.StringProp("title"))
	}
	updatedChild, err := h.st.Get(ctx, child.Ref())
	if err != nil {
		t.Fatalf("get child: %v", err)
	}
	if updatedChild.StringProp("parentId") != "task-beta" {
		t.Fatalf("child.parentId = %q, want task-beta", updatedChild.StringProp("parentId"))
	}
}

func TestActionInputsEnumAndBoolPickersChain(t *testing.T) {
	h := newUI(t)
	ctx := context.Background()

	tk, err := h.st.Create(ctx, "task", "task-enum-test", map[string]any{
		"title":  "Enum Picker Target",
		"status": "todo",
	})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}

	// Use record.set with declarative enum + bool inputs to exercise enum_picker and bool_picker chaining!
	prompted := h.a.promptMissingInputsAndRun("record.set", map[string]any{
		"kind": "task",
		"id":   tk.ID,
		"key":  "status",
		"inputs": []map[string]any{
			{
				"name":    "value",
				"label":   "Status",
				"type":    "string",
				"options": []string{"todo", "review", "done"},
			},
			{
				"name":  "ack",
				"label": "Confirm Flag",
				"type":  "bool",
			},
		},
	})
	if !prompted {
		t.Fatal("expected promptMissingInputsAndRun=true for missing value and declarative inputs")
	}

	// Step 1: `value` is enriched into an enum_picker by declarative inputs,
	// followed by Step 2: `ack` (bool_picker from declarative inputs).
	scr := h.screen()
	if !strings.Contains(scr, "(1/2)") || !strings.Contains(scr, "review") {
		t.Fatalf("expected 1/2 enum picker with review option, got:\n%s", scr)
	}
	for _, ch := range "review" {
		h.press(string(ch))
	}
	h.press("enter")

	scr2 := h.screen()
	if !strings.Contains(scr2, "(2/2)") || !strings.Contains(scr2, "true") || !strings.Contains(scr2, "false") {
		t.Fatalf("expected 2/2 bool picker with true/false options, got:\n%s", scr2)
	}
	h.press("enter")
	h.screen()

	updated, err := h.st.Get(ctx, tk.Ref())
	if err != nil {
		t.Fatalf("get updated task: %v", err)
	}
	if updated.StringProp("status") != "review" {
		t.Fatalf("task status = %q, want review", updated.StringProp("status"))
	}

	// Also test pure enum_picker on task.pick_status with explicit declarative enum input for `status`.
	promptedEnum := h.a.promptMissingInputsAndRun("task.pick_status", map[string]any{
		"id": tk.ID,
		"inputs": []map[string]any{
			{
				"name":    "status",
				"label":   "Next Status",
				"type":    "string",
				"options": []string{"in_progress", "blocked"},
			},
		},
	})
	if !promptedEnum {
		t.Fatal("expected promptMissingInputsAndRun=true for declarative enum status")
	}
	scrEnum := h.screen()
	if !strings.Contains(scrEnum, "in_progress") || !strings.Contains(scrEnum, "blocked") {
		t.Fatalf("expected enum picker choices in_progress/blocked, got:\n%s", scrEnum)
	}
	h.press("b", "l", "o", "c", "k", "e", "d", "enter")
	h.screen()

	updated2, err := h.st.Get(ctx, tk.Ref())
	if err != nil {
		t.Fatalf("get updated task 2: %v", err)
	}
	if updated2.StringProp("status") != "blocked" {
		t.Fatalf("task status after enum picker = %q, want blocked", updated2.StringProp("status"))
	}
}
