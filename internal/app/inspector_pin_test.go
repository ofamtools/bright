package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/tasks"
)

func TestInspectorPinFreezesTargetAcrossNavigationAndUnpins(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	_, err := st.Create(ctx, "task", "tk-pin-first", map[string]any{
		"title":  "Pinned Alpha Task",
		"status": "in_progress",
		"notes":  "pinned-secret-detail",
	})
	if err != nil {
		t.Fatalf("create task 1: %v", err)
	}
	_, err = st.Create(ctx, "task", "tk-pin-second", map[string]any{
		"title":  "Unpinned Beta Task",
		"status": "todo",
	})
	if err != nil {
		t.Fatalf("create task 2: %v", err)
	}

	a.SetSize(160, 42)
	a.ui.inspectorOpen = true
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	a.refreshCacheIfNeeded()

	renderInspector := func() string {
		var sink bytes.Buffer
		a.RenderFrame(&sink)
		sw, sh := a.screen.Size()
		startX := sw - 36
		var sb strings.Builder
		for y := 0; y < sh; y++ {
			for x := startX; x < sw; x++ {
				r := a.screen.CellAt(x, y).Rune
				if r == 0 {
					r = ' '
				}
				sb.WriteRune(r)
			}
			sb.WriteByte('\n')
		}
		return sb.String()
	}

	// Initially Inspector follows focused task #0 (Pinned Alpha Task).
	insp := renderInspector()
	if !strings.Contains(insp, "Pinned Alpha Task") || strings.Contains(insp, "PINNED") {
		t.Fatalf("expected live Inspector on Alpha Task without PINNED badge:\n%s", insp)
	}

	// Press `g i` to pin/freeze Inspector on Alpha Task!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	if !a.ui.inspectorPinned || a.ui.inspectorPinRef.ID != "tk-pin-first" {
		t.Fatalf("expected inspector pinned to tk-pin-first, got pinned=%v ref=%s", a.ui.inspectorPinned, a.ui.inspectorPinRef)
	}

	// Move cursor down to Beta Task AND switch to a completely different page (Config)!
	a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "8", Rune: '8'})
	if a.ui.page != pageConfig {
		t.Fatalf("expected pageConfig after g8, got %s", a.ui.page)
	}

	insp = renderInspector()
	for _, want := range []string{"PINNED", "Pinned Alpha Task", "pinned-secret-detail", "g i unpin"} {
		if !strings.Contains(insp, want) {
			t.Fatalf("pinned Inspector missing %q after navigating away:\n%s", want, insp)
		}
	}

	// Press `g i` again -> unpins back to live-follow!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	if a.ui.inspectorPinned {
		t.Fatalf("expected second g i to unpin Inspector")
	}

	// Navigate back to Tasks (cursor is still on Beta Task) -> Inspector now shows Beta Task!
	a.ui.page = pageTasks
	a.refreshCacheIfNeeded()
	insp = renderInspector()
	if strings.Contains(insp, "PINNED") {
		t.Fatalf("unpinned Inspector must not show PINNED badge:\n%s", insp)
	}
	if !strings.Contains(insp, "Unpinned Beta Task") {
		t.Fatalf("unpinned Inspector should live-follow Beta Task:\n%s", insp)
	}
}
