package app

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/dispatch"
)

// Whatever an action that the owner starts warns about reaches him, and nothing about the action
// has to say so.
func TestWarningsReachTheOwner(t *testing.T) {
	h := newUI(t)
	h.a.switchPage(pageTasks)
	h.screen()

	short := dispatch.Result{Message: "Done", Done: 1, Warnings: []string{"but look"}}
	_ = h.a.finished("mine.short", nil, short, nil)
	h.wantStatus("Done · but look", false)
	_ = h.a.finished("mine.same", nil, dispatch.Result{Message: "But look", Warnings: []string{"but look"}}, nil)
	if h.a.ui.statusMsg != "But look" {
		t.Fatalf("said twice: %q", h.a.ui.statusMsg)
	}

	// A lane without panes gives two long warnings.
	lane, err := h.st.Create(t.Context(), "lane", "", map[string]any{"title": "Bare", "laneStatus": "planned"})
	if err != nil {
		t.Fatal(err)
	}
	h.invent("mine.start", "record.set", map[string]any{"kind": "lane", "id": lane.ID, "key": "laneStatus", "value": "running"})
	h.a.queue.asRemote(func() { _ = h.a.runAction("mine.start", nil) })
	if strings.Contains(h.a.ui.statusMsg, "warning") || !h.a.ui.waitingWarnings().isEmpty() {
		t.Fatalf("an agent's action warns the owner: %q", h.a.ui.statusMsg)
	}
	if err := h.a.runAction("mine.start", nil); err != nil {
		t.Fatal(err)
	}
	way := " · 2 warnings: " + h.a.wayToPage(pageResult) + " opens them"
	h.wantStatus(way, false)
	h.line(way)
	if h.a.ui.page != pageTasks {
		t.Fatalf("the owner was taken to %q", h.a.ui.page)
	}

	// An answer that opens meanwhile stays, and the warnings still wait.
	h.invent("mine.list", "task.list", nil)
	title := h.list("task")[0].Title()
	_ = h.a.runAction("mine.list", nil)
	h.line(title)
	h.press("g", "j")
	h.text("Result")
	pickFocused(h.a)
	h.line("is running without paneId")
	h.line("has no orchestratorPaneId")
	h.press("esc")
	h.line(title)
}
