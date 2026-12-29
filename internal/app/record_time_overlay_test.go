package app

import (
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
)

func overlayRowText(scr *render.Screen, y int) string {
	w, _ := scr.Size()
	var b strings.Builder
	for x := range w {
		r := scr.CellAt(x, y).Rune
		if r == 0 {
			r = ' '
		}
		b.WriteRune(r)
	}
	return b.String()
}

func TestRecordTimeOverlayDrawsOnRightEdgeAndSkipsUnsetProps(t *testing.T) {
	h := newUI(t)
	h.a.screen.Resize(100, 24)

	created := time.Now().Add(-2 * time.Hour).UTC()
	updated := time.Now().Add(-7 * time.Minute).UTC()
	completed := time.Now().Add(-3 * time.Minute).UTC()

	rec1 := domain.Record{
		Kind:      "task",
		ID:        "task-overlay-1",
		CreatedAt: created,
		UpdatedAt: updated,
		Props: map[string]any{
			"title":       "Ship overlay",
			"completedAt": completed.Format(time.RFC3339),
		},
	}
	rec2 := domain.Record{
		Kind:      "task",
		ID:        "task-overlay-2",
		CreatedAt: created,
		UpdatedAt: updated,
		Props:     map[string]any{"title": "No completedAt"},
	}

	// Turn overlay on for completedAt (relative).
	h.a.runAction("ui.time_overlay.pick", map[string]any{"prop": "completedAt", "format": domain.RecordTimeFormatRelative})
	h.a.refreshCacheIfNeeded()

	pal := h.a.ui.cache.palette
	h.a.screen.BeginFrame(pal.Bg)
	h.a.screen.DrawText(2, 4, 40, "Ship overlay", pal.Text, pal.Bg, 0)
	h.a.screen.DrawText(2, 5, 40, "No completedAt", pal.Text, pal.Bg, 0)
	h.a.screen.MarkRecord(rec1, render.Rect{X: 2, Y: 4, W: 70, H: 1})
	h.a.screen.MarkRecord(rec2, render.Rect{X: 2, Y: 5, W: 70, H: 1})
	h.a.chrome.drawRecordTimeOverlay(pal)

	row4 := overlayRowText(h.a.screen, 4)
	row5 := overlayRowText(h.a.screen, 5)
	if !strings.Contains(row4, "3m ago") {
		t.Fatalf("expected 3m ago overlay on row 4, got %q", row4)
	}
	if strings.Contains(row5, "ago") {
		t.Fatalf("expected no overlay on row 5 without completedAt, got %q", row5)
	}

	// Switch to absolute local time via catalog action.
	h.a.runAction("ui.time_overlay.pick", map[string]any{"prop": "updatedAt", "format": domain.RecordTimeFormatAbsolute})
	h.a.refreshCacheIfNeeded()
	h.a.screen.BeginFrame(pal.Bg)
	h.a.screen.MarkRecord(rec1, render.Rect{X: 2, Y: 4, W: 70, H: 1})
	h.a.chrome.drawRecordTimeOverlay(pal)

	wantHHMM := updated.Local().Format("15:04")
	if got := overlayRowText(h.a.screen, 4); !strings.Contains(got, wantHHMM) {
		t.Fatalf("expected local absolute time %q on row 4, got %q", wantHHMM, got)
	}

	// Turn off via catalog action.
	h.a.runAction("ui.time_overlay.pick", map[string]any{"prop": "off"})
	h.a.refreshCacheIfNeeded()
	h.a.screen.BeginFrame(pal.Bg)
	h.a.screen.MarkRecord(rec1, render.Rect{X: 2, Y: 4, W: 70, H: 1})
	h.a.chrome.drawRecordTimeOverlay(pal)
	if got := strings.TrimSpace(overlayRowText(h.a.screen, 4)); got != "" {
		t.Fatalf("expected empty row 4 when overlay off, got %q", got)
	}
}

func TestRecordTimeOverlayPickerListsFocusedSchemaDateTimeProps(t *testing.T) {
	h := newUI(t)
	rec, err := h.st.Create(t.Context(), "task", "task-dt-pick", map[string]any{
		"title":       "Date prop picker check",
		"completedAt": time.Now().Add(-12 * time.Minute).UTC().Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	h.a.refreshCacheIfNeeded()
	h.a.openRecordTimeOverlayPicker(rec, true)

	scr := h.screen()
	for _, want := range []string{"Record Time Overlay", "Off", "Updated At", "Created At", "Completed At"} {
		if !strings.Contains(scr, want) {
			t.Errorf("picker missing %q:\n%s", want, scr)
		}
	}
}

func TestRecordTimeOverlayPickerKeepsAFormatChosenWhileOff(t *testing.T) {
	h := newUI(t)
	h.a.openRecordTimeOverlayPicker(domain.Record{}, false)
	h.screen()
	h.press("/")
	h.text("Local time")
	pickFocused(h.a)
	if scr := h.screen(); !strings.Contains(scr, "Relative time") {
		t.Fatalf("the picker opens again with the new format:\n%s", scr)
	}
	h.press("/")
	h.text("Created At")
	pickFocused(h.a)
	if got := h.get("setting", domain.RecordTimePropSetting).StringProp("value"); got != "createdAt" {
		t.Fatalf("prop = %q, want createdAt", got)
	}
	if got := h.get("setting", domain.RecordTimeFormatSetting).StringProp("value"); got != domain.RecordTimeFormatAbsolute {
		t.Fatalf("format = %q, want %q", got, domain.RecordTimeFormatAbsolute)
	}
}
