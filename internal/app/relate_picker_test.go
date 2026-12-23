package app

import (
	"context"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page/tasks"
)

func TestRelatePickerStartsWithTop8NounsAndSupportsNestedHLNavigation(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	tk, err := st.Create(ctx, "task", "tk-rel-src", map[string]any{
		"title":  "Source Task",
		"status": "in_progress",
	})
	if err != nil {
		t.Fatalf("create source task: %v", err)
	}
	doc, err := st.Create(ctx, "document", "doc-rel-tgt", map[string]any{
		"title": "Target Architecture Doc",
		"path":  "docs/arch.md",
	})
	if err != nil {
		t.Fatalf("create target doc: %v", err)
	}

	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	a.refreshCacheIfNeeded()

	// 1. Press `g r` -> opens Relate To modal at Level 1 (Nouns), with default top 8 nouns first!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "r", Rune: 'r'})
	if a.ui.overlay != overlayPicker || a.ui.picker == nil || !a.ui.picker.canDrill {
		t.Fatalf("expected drillable noun picker on g r, got overlay=%q picker=%+v", a.ui.overlay, a.ui.picker)
	}
	wantTop8 := []string{"task", "project", "pane", "lane", "document", "pr", "question", "command"}
	if len(a.ui.picker.items) < len(wantTop8) {
		t.Fatalf("expected at least %d noun items, got %d", len(wantTop8), len(a.ui.picker.items))
	}
	for i, wantKind := range wantTop8 {
		if a.ui.picker.items[i].id != wantKind {
			t.Fatalf("top noun #%d = %q, want %q", i, a.ui.picker.items[i].id, wantKind)
		}
	}

	// 2. Drop to Normal mode (`esc`), navigate to "document" (index 4), press `l` -> drills into Document records!
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.ui.overlayInsert {
		t.Fatalf("expected Normal mode inside picker after esc")
	}
	for i := 0; i < 4; i++ {
		a.HandleKeyForTest(keymap.Key{Name: "j", Rune: 'j'})
	}
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	if a.ui.picker == nil || a.ui.picker.parent == nil || a.ui.overlayInsert {
		t.Fatalf("expected Level 2 record picker in Normal mode with parent, got picker=%+v insert=%v", a.ui.picker, a.ui.overlayInsert)
	}
	if len(a.ui.picker.items) != 1 || a.ui.picker.items[0].id != doc.ID {
		t.Fatalf("expected Target Architecture Doc in Level 2, got %+v", a.ui.picker.items)
	}

	// 3. Press `h` -> goes back up a level to Nouns with cursor preserved on "document" (index 4)!
	a.HandleKeyForTest(keymap.Key{Name: "h", Rune: 'h'})
	if a.ui.picker == nil || a.ui.picker.parent != nil {
		t.Fatalf("expected h to pop back to Level 1 Nouns, got parent=%+v", a.ui.picker.parent)
	}
	if a.ui.overlayIdx != 4 || a.ui.picker.items[a.ui.overlayIdx].id != "document" {
		t.Fatalf("expected parent cursor restored to document (4), got idx=%d", a.ui.overlayIdx)
	}

	// 4. Press `l` (into documents) -> `l` (into edges) -> `h` (back to documents) -> `enter` (edges) -> `enter` (confirm)!
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	if !strings.Contains(a.ui.picker.title, "Choose Relation Edge") {
		t.Fatalf("expected Level 3 edge picker, got title=%q", a.ui.picker.title)
	}
	a.HandleKeyForTest(keymap.Key{Name: "h", Rune: 'h'})
	if !strings.Contains(a.ui.picker.title, "Documents") {
		t.Fatalf("expected h from edges to return to Documents list, got title=%q", a.ui.picker.title)
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	a.HandleKeyForTest(keymap.Key{Name: "enter"})

	rels, err := st.Related(ctx, tk.Ref(), "relates_to")
	if err != nil || len(rels) != 1 || rels[0].To != doc.Ref() {
		t.Fatalf("expected relates_to edge tk -> doc, got rels=%+v err=%v", rels, err)
	}

	// 5. Editing setting:ui.relate_top_nouns reorders the top nouns in `g r`!
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: "ui.relate_top_nouns"}, "value", "pr,link,task"); err != nil {
		t.Fatalf("update ui.relate_top_nouns: %v", err)
	}
	a.ui.cache.epoch = -1
	a.refreshCacheIfNeeded()
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "r", Rune: 'r'})
	for i, want := range []string{"pr", "link", "task"} {
		if a.ui.picker.items[i].id != want {
			t.Fatalf("after editing ui.relate_top_nouns: item #%d = %q, want %q", i, a.ui.picker.items[i].id, want)
		}
	}
}
