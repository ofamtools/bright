package app

import (
	"strings"
	"testing"
)

func TestRulePickerGuidedFourStepFlow(t *testing.T) {
	h := newUI(t)

	// Launch guided rule creator (Step 1: Target Noun).
	h.a.openGuidedRulePicker()
	if !strings.Contains(h.screen(), "New Rule (1/4)") {
		t.Fatalf("expected Step 1 Noun picker title in screen")
	}

	// Step 1: filter & select "task".
	h.text("task")
	pickFocused(h.a)

	// Step 2: Property picker for task.
	scr2 := h.screen()
	if !strings.Contains(scr2, "New Rule (2/4)") || !strings.Contains(scr2, "status") {
		t.Fatalf("expected Step 2 Property picker for task with status property:\n%s", scr2)
	}
	h.text("status")
	pickFocused(h.a)

	// Step 3: Target Value picker shows enum options for task.status.
	scr3 := h.screen()
	if !strings.Contains(scr3, "New Rule (3/4)") || !strings.Contains(scr3, "blocked") {
		t.Fatalf("expected Step 3 Value picker with enum option blocked:\n%s", scr3)
	}
	h.press("/")
	h.text("blocked")
	pickFocused(h.a)

	// Step 4: Action picker from live catalog.
	scr4 := h.screen()
	if !strings.Contains(scr4, "New Rule (4/4)") || !strings.Contains(scr4, "record.set") {
		t.Fatalf("expected Step 4 Action picker with record.set:\n%s", scr4)
	}
	h.text("record.set")
	pickFocused(h.a)

	// Rule record must be created with enabled=true and edit form opened for tweaking.
	created := h.find("rule", "title", "When task.status -> blocked: record.set")
	if !created.BoolProp("enabled") {
		t.Fatalf("expected guided-created rule enabled=true, got false")
	}
	if created.StringProp("targetKind") != "task" || created.StringProp("property") != "status" ||
		created.StringProp("toValue") != "blocked" || created.StringProp("action") != "record.set" {
		t.Fatalf("unexpected created rule props: %#v", created.Props)
	}
	if h.a.ui.overlay != overlayForm {
		t.Fatalf("expected edit form opened after guided rule creation, got overlay=%q", h.a.ui.overlay)
	}
}

func TestRulePickerBoolAndCustomValue(t *testing.T) {
	h := newUI(t)

	// Step 1: pick task.
	h.a.openGuidedRulePicker()
	h.text("task")
	pickFocused(h.a)

	// Step 2: pick bool property "starred".
	h.text("starred")
	pickFocused(h.a)

	// Step 3: bool choices ("true", "false", "*", custom) must be offered.
	scr3 := h.screen()
	if !strings.Contains(scr3, "true") || !strings.Contains(scr3, "false") {
		t.Fatalf("expected bool options true/false in Step 3:\n%s", scr3)
	}
	// Choose custom value input instead to test custom value path.
	h.press("/")
	h.text("Custom value")
	pickFocused(h.a)
	h.text("true")
	h.press("enter")

	// Step 4: pick summary.refresh.
	h.text("summary.refresh")
	pickFocused(h.a)

	created := h.find("rule", "title", "When task.starred -> true: summary.refresh")
	if created.StringProp("property") != "starred" || created.StringProp("toValue") != "true" || created.StringProp("action") != "summary.refresh" {
		t.Fatalf("unexpected custom-value rule props: %#v", created.Props)
	}
}
