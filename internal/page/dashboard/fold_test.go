package dashboard

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

func TestFoldingAChildFoldsTheTaskAboveIt(t *testing.T) {
	row := func(id string, b board.Branch) board.Row {
		return board.Row{Record: domain.Record{Kind: "task", ID: id}, Branch: b}
	}
	p := newPage()
	p.view.Board = &board.Board{Sections: []board.Section{{ID: board.Tasks, Rows: []board.Row{
		row("a", board.Branch{Folds: true, Open: true}), row("a1", board.Branch{Depth: 1}), row("b", board.Branch{Folds: true})}}}}
	p.fold("toggle", "b")
	if !p.unfolded["b"] {
		t.Error("b did not unfold")
	}
	p.fold("toggle", "a1")
	if open, chosen := p.unfolded["a"]; open || !chosen || p.show.ID != "a" {
		t.Errorf("a is open: %v, and the cursor goes to %q", open, p.show.ID)
	}
	if p.fold("collapse_all", ""); p.unfolded[""] || p.unfolded["b"] {
		t.Errorf("still unfolded: %v", p.unfolded)
	}
}
