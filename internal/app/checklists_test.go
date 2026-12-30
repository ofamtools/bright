package app

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/checklists"
)

func TestChecklistsPageEndToEndAndSeeding(t *testing.T) {
	ctx := context.Background()
	a, st, _ := newFeedTestRig(t)

	// 1. Verify checklist, checklist_item nouns and ui.checklists_split setting are seeded!
	for _, nounID := range []string{"checklist", "checklist_item"} {
		nRec, err := st.Get(ctx, domain.Ref{Kind: "noun", ID: nounID})
		if err != nil {
			t.Fatalf("seeded noun:%s missing: %v", nounID, err)
		}
		sc := nRec.NounSchema()
		if sc.EffectiveLabelProp() != "title" || len(sc.Columns) == 0 || sc.Columns[0] != "title" {
			t.Fatalf("noun:%s label/columns invalid: label=%q cols=%v", nounID, sc.EffectiveLabelProp(), sc.Columns)
		}
	}
	splitSet, err := st.Get(ctx, domain.Ref{Kind: "setting", ID: "ui.checklists_split"})
	if err != nil {
		t.Fatalf("setting ui.checklists_split missing: %v", err)
	}
	if !splitSet.BoolProp("value") {
		t.Fatalf("ui.checklists_split default = false, want true")
	}

	// 2. Navigate via `g O` to Checklists page!
	a.HandleKeyForTest(keymap.Key{Name: "g", Rune: 'g'})
	a.HandleKeyForTest(keymap.Key{Name: "O", Rune: 'O'})
	if a.ui.currentPage() != pageChecklists {
		t.Fatalf("g O must open pageChecklists, got %s", a.ui.currentPage())
	}

	// 3. Create a checklist with `N`, name it "Ship Prep", press enter
	a.HandleKeyForTest(keymap.Key{Name: "N", Rune: 'N'})
	for _, r := range "Ship Prep" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})

	lists, err := st.List(ctx, domain.Query{Kind: "checklist"})
	if err != nil {
		t.Fatalf("list checklists: %v", err)
	}
	var shipPrep domain.Record
	foundShipPrep := false
	for _, l := range lists {
		if l.StringProp("title") == "Ship Prep" {
			shipPrep = l
			foundShipPrep = true
			break
		}
	}
	if !foundShipPrep {
		t.Fatalf("expected Ship Prep checklist in store, got %d lists", len(lists))
	}

	// 4. Customize per-list states via `S` -> "todo, doing, blocked, done" -> enter
	a.HandleKeyForTest(keymap.Key{Name: "S", Rune: 'S'})
	a.HandleKeyForTest(keymap.Key{Name: "ctrl+u"})
	for _, r := range "todo, doing, blocked, done" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "enter"})

	reloaded, err := st.Get(ctx, shipPrep.Ref())
	if err != nil {
		t.Fatalf("get checklist: %v", err)
	}
	gotStates := checklists.ParseStates(reloaded)
	wantStates := []string{"todo", "doing", "blocked", "done"}
	if !slices.Equal(gotStates, wantStates) {
		t.Fatalf("persisted states = %v, want %v", gotStates, wantStates)
	}

	// 5. Add an item with `o`, type text, commit with `esc`, then cycle its custom state with `space`!
	a.HandleKeyForTest(keymap.Key{Name: "o", Rune: 'o'})
	for _, r := range "Tag release" {
		a.HandleKeyForTest(keymap.Key{Name: string(r), Rune: r})
	}
	a.HandleKeyForTest(keymap.Key{Name: "esc"})

	items, err := st.List(ctx, domain.Query{Kind: "checklist_item"})
	if err != nil || len(items) != 1 {
		t.Fatalf("expected 1 checklist_item, got %d (err=%v)", len(items), err)
	}
	if got := items[0].StringProp("state"); got != "todo" {
		t.Fatalf("new item initial state = %q, want todo", got)
	}

	// Cycle state forward twice: todo -> doing -> blocked
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	a.HandleKeyForTest(keymap.Key{Name: "space", Rune: ' '})
	itemAfter, err := st.Get(ctx, items[0].Ref())
	if err != nil {
		t.Fatalf("get item: %v", err)
	}
	if got := itemAfter.StringProp("state"); got != "blocked" {
		t.Fatalf("item state after 2x space = %q, want blocked", got)
	}

	// 6. Render a full frame and verify it renders cleanly without raw IDs!
	var buf bytes.Buffer
	a.renderAndFlush(&buf)
	if buf.Len() == 0 {
		t.Fatalf("expected non-empty rendered frame")
	}
	sw, sh := a.screen.Size()
	var text strings.Builder
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			text.WriteRune(a.screen.CellAt(x, y).Rune)
		}
		text.WriteByte('\n')
	}
	frame := text.String()
	if !strings.Contains(frame, "Ship Prep") || !strings.Contains(frame, "Tag release") || !strings.Contains(frame, "[blocked]") {
		t.Errorf("rendered frame missing expected checklist UI:\n%s", frame)
	}
}
