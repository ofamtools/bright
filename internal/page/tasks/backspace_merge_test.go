package tasks

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func TestBackspaceAtFrontAppendsTextToAboveAndPreservesRelativeCaret(t *testing.T) {
	fullSpec, _ := Specs()
	p := fullSpec.New().(*Page)
	s := newFakeSnap()
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "First item", "status": "todo", "level": 1}),
		rec("task", "t2", map[string]any{"title": "Second item", "status": "todo", "level": 1}),
	}

	// Select second task and enter insert mode at the front (i -> caret 0).
	p.Do(page.Select{Index: 1}, s)
	p.Do(page.Command{Name: "edit", Arg: "i"}, s)
	if caret, _ := p.b.editCaret(); caret != 0 {
		t.Fatalf("expected caret 0 after 'i', got %d", caret)
	}

	// Backspace at caret 0 appends t2's text onto t1, deletes t2, and puts caret right at the join point.
	effects := p.Do(page.Edit{Op: "backspace"}, s)
	if !p.b.isEditing() || p.b.editingID() != "t1" {
		t.Fatalf("expected editing t1 after backspace merge, got editing=%v id=%q", p.b.isEditing(), p.b.editingID())
	}
	if got := p.b.editText(); got != "First itemSecond item" {
		t.Fatalf("merged editText = %q, want %q", got, "First itemSecond item")
	}
	wantCaret := len([]rune("First item"))
	if caret, _ := p.b.editCaret(); caret != wantCaret {
		t.Fatalf("caret after merge = %d, want %d (join point)", caret, wantCaret)
	}

	var patched, deleted bool
	for _, ef := range effects {
		switch e := ef.(type) {
		case page.Patch:
			if e.Ref == (domain.Ref{Kind: "task", ID: "t1"}) && e.Props["title"] == "First itemSecond item" {
				patched = true
			}
		case page.Delete:
			if e.Ref == (domain.Ref{Kind: "task", ID: "t2"}) {
				deleted = true
			}
		}
	}
	if !patched || !deleted {
		t.Fatalf("expected Patch(t1) and Delete(t2), got patched=%v deleted=%v effects=%#v", patched, deleted, effects)
	}

	// Backspace at caret 0 on the very first row must be a no-op (never deletes row 0).
	p.b.editBuf.moveTo(0)
	if eff := p.Do(page.Edit{Op: "backspace"}, s); len(eff) != 0 {
		t.Fatalf("backspace at front of first row should be no-op, got %#v", eff)
	}
}
