package app

import (
	"context"
	"strings"
	"testing"
)

// The Work pages section leads the Prototypes page and is where it opens; the setting
// ui.prototypes_work_pages_first set to false puts the gallery back in its old order.
func TestWorkPagesLeadThePrototypesPage(t *testing.T) {
	h := newUI(t)
	h.resize(150, 44)
	h.press("g", "9")
	h.wantScreen("Work pages", "Worktrees", "1 · Worktrees", "2 · Worktree page", "feat/tasks-lanes")
	scr := h.screen()
	if work, neon := strings.Index(scr, "Work pages"), strings.Index(scr, "Neon"); neon >= 0 && work > neon {
		t.Fatalf("Work pages is not the first tab:\n%s", scr)
	}
	h.press("l", "l", "l")
	h.wantScreen("5 · Code review")
	h.press("L")
	if strings.Contains(h.screen(), "5 · Code review") {
		t.Fatalf("L did not leave the Work pages tab:\n%s", h.screen())
	}

	off := newUI(t)
	if _, err := off.st.Upsert(context.Background(), "setting", prototypesWorkFirstSetting, map[string]any{"value": false}); err != nil {
		t.Fatal(err)
	}
	off.a.refreshCacheIfNeeded()
	tabsAtTop(t, off.a)
	off.resize(150, 44)
	off.press("g", "9")
	if strings.Contains(off.screen(), "1 · Worktrees") {
		t.Fatalf("with the setting off the page still opens on Work pages:\n%s", off.screen())
	}
	off.wantScreen("Work pages")
}
