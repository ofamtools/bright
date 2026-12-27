package app

import (
	"context"
	"testing"
)

// Which release has this: the selected record is "this".
func TestPaletteFindsTheReleaseOfTheSelectedRecord(t *testing.T) {
	h := newUI(t)
	ctx := context.Background()
	if _, err := h.st.Create(ctx, "release", "rel-1", map[string]any{"title": "v9.9.9", "version": "v9.9.9"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.Create(ctx, "release_part", "part-1", map[string]any{"title": "b", "releaseId": "rel-1", "taskId": "task-08", "try": 1}); err != nil {
		t.Fatal(err)
	}
	h.focus("task", "task-08")
	h.palette("record.find_release")
	if got := h.a.ui.statusMsg; got != "Last in v9.9.9" || h.a.ui.statusIsErr {
		t.Errorf("status = %q, want the release of the selected task", got)
	}
}
