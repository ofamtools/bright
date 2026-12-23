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
	if a.ui.overlay != overlayPicker || !a.dialogOpen() || !pickerFact(a, "canDrill") {
		t.Fatalf("expected drillable noun picker on g r, got overlay=%q title=%q", a.ui.overlay, dialogTitle(a))
	}
	wantTop8 := []string{"task", "project", "pane", "lane", "document", "pr", "question", "command"}
	items := pickerItems(a)
	if len(items) < len(wantTop8) {
		t.Fatalf("expected at least %d noun items, got %d", len(wantTop8), len(items))
	}
	for i, wantKind := range wantTop8 {
		if items[i].ID != wantKind {
			t.Fatalf("top noun #%d = %q, want %q", i, items[i].ID, wantKind)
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
	if !a.dialogOpen() || !pickerFact(a, "hasParent") || a.ui.overlayInsert {
		t.Fatalf("expected Level 2 record picker in Normal mode with parent, got title=%q insert=%v", dialogTitle(a), a.ui.overlayInsert)
	}
	if items := pickerItems(a); len(items) != 1 || items[0].ID != doc.ID {
		t.Fatalf("expected Target Architecture Doc in Level 2, got %+v", items)
	}

	// 3. Press `h` -> goes back up a level to Nouns with cursor preserved on "document" (index 4)!
	a.HandleKeyForTest(keymap.Key{Name: "h", Rune: 'h'})
	if !a.dialogOpen() || pickerFact(a, "hasParent") {
		t.Fatalf("expected h to pop back to Level 1 Nouns, got hasParent=%v", pickerFact(a, "hasParent"))
	}
	if idx, items := pickerCursor(a), pickerItems(a); idx != 4 || items[idx].ID != "document" {
		t.Fatalf("expected parent cursor restored to document (4), got idx=%d", idx)
	}

	// 4. Press `l` (into documents) -> `l` (into edges) -> `h` (back to documents) -> `enter` (edges) -> `enter` (confirm)!
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	a.HandleKeyForTest(keymap.Key{Name: "l", Rune: 'l'})
	if !strings.Contains(dialogTitle(a), "Choose Relation Edge") {
		t.Fatalf("expected Level 3 edge picker, got title=%q", dialogTitle(a))
	}
	a.HandleKeyForTest(keymap.Key{Name: "h", Rune: 'h'})
	if !strings.Contains(dialogTitle(a), "Documents") {
		t.Fatalf("expected h from edges to return to Documents list, got title=%q", dialogTitle(a))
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
	items = pickerItems(a)
	for i, want := range []string{"pr", "link", "task"} {
		if items[i].ID != want {
			t.Fatalf("after editing ui.relate_top_nouns: item #%d = %q, want %q", i, items[i].ID, want)
		}
	}
}
