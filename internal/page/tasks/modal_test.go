package tasks

import (
	"fmt"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestModalBoxSizingAndClamping(t *testing.T) {
	s := newFakeSnap()

	// Default 86% x 86% on a spacious terminal (160x44 -> body 160x42).
	body := render.Rect{X: 0, Y: 1, W: 160, H: 42}
	box := ModalBox(body, s)
	if box.W != 137 || box.H != 36 {
		t.Fatalf("default ModalBox(160x42) = %+v, want W=137 H=36 (~86%%)", box)
	}
	if box.X != (160-box.W)/2 || box.Y != 1+(42-box.H)/2 {
		t.Fatalf("ModalBox not centered inside body: got %+v", box)
	}

	// Custom width/height settings respected within [50, 95].
	s.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_modal_width_pct", map[string]any{"value": 90}),
		rec("setting", "ui.tasks_modal_height_pct", map[string]any{"value": 88}),
	}
	custom := ModalBox(body, s)
	if custom.W != 144 || custom.H != 36 {
		t.Fatalf("custom ModalBox(90%%x88%%) = %+v, want W=144 H=36", custom)
	}

	// Out-of-range settings clamp cleanly to [50, 95].
	s.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_modal_width_pct", map[string]any{"value": 15}),
		rec("setting", "ui.tasks_modal_height_pct", map[string]any{"value": 120}),
	}
	clamped := ModalBox(body, s)
	if clamped.W != 80 || clamped.H != 39 {
		t.Fatalf("clamped ModalBox(15%%->50%%, 120%%->95%%) = %+v, want W=80 H=39", clamped)
	}

	// Small terminals stay strictly within body bounds with safe margins.
	s.records["setting"] = nil
	for _, sz := range [][2]int{{80, 22}, {60, 16}, {40, 10}, {24, 8}} {
		smallBody := render.Rect{X: 0, Y: 1, W: sz[0], H: sz[1]}
		got := ModalBox(smallBody, s)
		if got.W <= 0 || got.H <= 0 ||
			got.X < smallBody.X || got.Y < smallBody.Y ||
			got.X+got.W > smallBody.X+smallBody.W || got.Y+got.H > smallBody.Y+smallBody.H {
			t.Fatalf("ModalBox(%dx%d) out of bounds: %+v vs body %+v", sz[0], sz[1], got, smallBody)
		}
	}
}

func TestModalMultilineEditingAndExpandedRows(t *testing.T) {
	_, modalSpec := Specs()
	modal := modalSpec.New()

	var bodyLines []string
	for i := 1; i <= 12; i++ {
		bodyLines = append(bodyLines, fmt.Sprintf("Line %02d detail for roomier task editor modal", i))
	}
	fullBody := strings.Join(bodyLines, "\n")

	s := newFakeSnap()
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{
			"title":    domain.CompactTaskTitle(fullBody),
			"body":     fullBody,
			"status":   "in_progress",
			"priority": "p1",
			"level":    1,
		}),
		rec("task", "t2", map[string]any{
			"title":    "Sibling task",
			"status":   "todo",
			"priority": "p2",
			"level":    1,
		}),
	}

	// In a tall roomier modal (120x34 -> listAvail=29 -> default expansion up to 14 lines),
	// all 12 multiline body lines render cleanly without cramped truncation.
	box := ModalBox(render.Rect{X: 0, Y: 1, W: 140, H: 38}, s)
	scr := renderScreen(modal, s, box.W, box.H)
	txt := screenPlain(scr)
	if !strings.Contains(txt, "Line 01") || !strings.Contains(txt, "Line 12") {
		t.Fatalf("roomier modal should show full 12-line focused task body without truncation:\n%s", txt)
	}

	// Entering inline edit mode wraps the full multiline body with visible cursor inside modal.
	modal.Do(page.Command{Name: "edit", Arg: "A"}, s)
	for _, r := range " EXTRA_TAIL" {
		modal.Do(page.Type{Rune: r}, s)
	}
	scrEdit := renderScreen(modal, s, box.W, box.H)
	txtEdit := screenPlain(scrEdit)
	if !strings.Contains(txtEdit, "TASKS · INSERT") || !strings.Contains(txtEdit, "EXTRA_TAIL") {
		t.Fatalf("modal multiline edit missing INSERT badge or appended text:\n%s", txtEdit)
	}
	cx, cy, vis := scrEdit.Cursor()
	if !vis || cx <= 0 || cx >= box.W-1 || cy <= 0 || cy >= box.H-1 {
		t.Fatalf("modal edit cursor (%d,%d,vis=%v) outside modal %dx%d", cx, cy, vis, box.W, box.H)
	}

	// Explicit ui.tasks_expand_max_lines still overrides modal expansion when configured.
	modal.Do(page.Command{Name: "commit"}, s)
	s.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_expand_max_lines", map[string]any{"value": 4}),
	}
	scrCap := renderScreen(modal, s, box.W, box.H)
	txtCap := screenPlain(scrCap)
	if strings.Contains(txtCap, "Line 12") || !strings.Contains(txtCap, "more lines") {
		t.Fatalf("explicit ui.tasks_expand_max_lines=4 must be respected in modal:\n%s", txtCap)
	}
}

func TestTasksSplitWidthAndInteractiveResize(t *testing.T) {
	s := newFakeSnap()

	// Default 42% preserves exact max(36, w*42/100) for all split widths.
	for _, w := range []int{88, 100, 120, 140, 180, 200} {
		want := max(36, w*42/100)
		if got := tasksSplitWidth(w, s); got != want {
			t.Fatalf("tasksSplitWidth(%d, default) = %d, want %d", w, got, want)
		}
	}

	// Configurable ui.tasks_drawer_width_pct with [25, 70] clamping.
	cases := []struct {
		raw  int
		w    int
		want int
	}{
		{25, 140, 35},
		{10, 140, 35}, // clamped to 25%
		{55, 140, 77},
		{70, 140, 98},
		{95, 140, 98}, // clamped to 70%
		{25, 88, 24},  // min 24 cols when shrunk below default
	}
	for _, tc := range cases {
		s.records["setting"] = []domain.Record{
			rec("setting", "ui.tasks_drawer_width_pct", map[string]any{"value": tc.raw}),
		}
		if got := tasksSplitWidth(tc.w, s); got != tc.want {
			t.Fatalf("tasksSplitWidth(w=%d, pct=%d) = %d, want %d", tc.w, tc.raw, got, tc.want)
		}
	}

	// Interactive resize commands persist via page.Patch onto setting:ui.tasks_drawer_width_pct.
	fullSpec, _ := Specs()
	full := fullSpec.New()
	s.records["setting"] = nil

	// Verify `[` and `]` are NOT claimed in pageKeys (they belong to global ui.page.prev/next).
	for _, k := range fullSpec.Keys {
		if k.Name == "[" || k.Name == "]" {
			t.Fatalf("tasks pageKeys must not override global %q keybinding", k.Name)
		}
	}

	effShrink := full.Do(page.Command{Name: "drawer_shrink"}, s)
	var patch page.Patch
	foundPatch := false
	for _, e := range effShrink {
		if pt, ok := e.(page.Patch); ok {
			patch, foundPatch = pt, true
		}
	}
	if !foundPatch || patch.Ref != (domain.Ref{Kind: "setting", ID: "ui.tasks_drawer_width_pct"}) || patch.Props["value"] != 37 {
		t.Fatalf("drawer_shrink effects = %#v, want Patch setting:ui.tasks_drawer_width_pct=37", effShrink)
	}

	effGrow := full.Do(page.Command{Name: "drawer_grow"}, s)
	foundPatch = false
	for _, e := range effGrow {
		if pt, ok := e.(page.Patch); ok {
			patch, foundPatch = pt, true
		}
	}
	if !foundPatch || patch.Ref != (domain.Ref{Kind: "setting", ID: "ui.tasks_drawer_width_pct"}) || patch.Props["value"] != 47 {
		t.Fatalf("drawer_grow effects = %#v, want Patch setting:ui.tasks_drawer_width_pct=47", effGrow)
	}

	// Clamping at bounds: 25 - 5 -> 25, 70 + 5 -> 70.
	s.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_drawer_width_pct", map[string]any{"value": 25}),
	}
	for _, e := range full.Do(page.Command{Name: "drawer_shrink"}, s) {
		if pt, ok := e.(page.Patch); ok && pt.Props["value"] != 25 {
			t.Fatalf("expected lower clamp 25, got %v", pt.Props["value"])
		}
	}
	s.records["setting"] = []domain.Record{
		rec("setting", "ui.tasks_drawer_width_pct", map[string]any{"value": 70}),
	}
	for _, e := range full.Do(page.Command{Name: "drawer_grow"}, s) {
		if pt, ok := e.(page.Patch); ok && pt.Props["value"] != 70 {
			t.Fatalf("expected upper clamp 70, got %v", pt.Props["value"])
		}
	}
}
