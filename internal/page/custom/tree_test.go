package custom

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func TestGraphBlockRendersUndoTreeFoldsAndRunsActions(t *testing.T) {
	rec := doc("undo-demo", map[string]any{
		"pageKind": "blocks",
		"blocks": []any{
			map[string]any{
				"type":  "graph",
				"title": "Undo Tree",
				"nodes": []any{
					map[string]any{"id": "e0", "label": "Create task", "badge": "root", "tone": "cyan"},
					map[string]any{"id": "e1", "parent": "e0", "label": "Rename title", "badge": "branch A", "ref": "task:t-1", "tone": "amber"},
					map[string]any{"id": "e2", "parent": "e1", "label": "Mark done", "badge": "HEAD", "active": true, "action": "record.undo", "args": map[string]any{"steps": 1}, "tone": "emerald"},
					map[string]any{"id": "e3", "parent": "e0", "label": "Alt draft", "badge": "branch B", "collapsed": true, "children": []any{
						map[string]any{"id": "e4", "label": "Hidden redo leaf"},
					}},
				},
			},
		},
	})
	s := data{pages: map[string]domain.Record{"undo-demo": rec}}
	p := newPage()
	p.Do(page.Show{Record: rec}, s)
	p.Do(page.Settle{W: 90, H: 30}, s)

	got := shown(p, s)
	for _, want := range []string{"Undo Tree", "▾ ● [root] Create task", "├─ ▾ ● [branch A] Rename title", "└─ ◉ [HEAD] Mark done", "└─ ▸ ● [branch B] Alt draft", "(1 hidden)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Hidden redo leaf") {
		t.Fatalf("collapsed child should be hidden initially:\n%s", got)
	}

	// Jump to branch A (has both ref and children): enter opens ref, h folds its child, l unfolds.
	press(t, p, s, "next_place") // e0
	press(t, p, s, "next_place") // e1 (Rename title)
	fx := press(t, p, s, "open")
	if len(fx) != 1 {
		t.Fatalf("expected 1 effect on ref tree node, got %#v", fx)
	}
	if op, ok := fx[0].(page.Open); !ok || op.Ref != (domain.Ref{Kind: "task", ID: "t-1"}) {
		t.Fatalf("expected Open(task:t-1), got %#v", fx[0])
	}

	p.Do(page.Column{Step: -1}, s) // fold e1
	p.Do(page.Settle{W: 90, H: 30}, s)
	folded := shown(p, s)
	if strings.Contains(folded, "Mark done") {
		t.Fatalf("expected Mark done hidden after folding parent:\n%s", folded)
	}

	p.Do(page.Column{Step: 1}, s) // unfold e1
	p.Do(page.Settle{W: 90, H: 30}, s)
	unfolded := shown(p, s)
	if !strings.Contains(unfolded, "Mark done") {
		t.Fatalf("expected Mark done visible after unfolding parent:\n%s", unfolded)
	}

	// Jump to e2 (HEAD action node) and press enter -> AskFirst(record.undo).
	press(t, p, s, "next_place")
	fx = press(t, p, s, "open")
	if len(fx) != 1 {
		t.Fatalf("expected 1 effect on action tree node, got %#v", fx)
	}
	if ask, ok := fx[0].(page.AskFirst); !ok || ask.Action != "record.undo" {
		t.Fatalf("expected AskFirst(record.undo), got %#v", fx[0])
	}
}

func TestTreeBlockQueriesLiveStoreAndSurvivesCycles(t *testing.T) {
	s := data{
		tasks: []domain.Record{
			{Kind: "task", ID: "t-root", Props: map[string]any{"title": "Parent task", "status": "in_progress"}},
			{Kind: "task", ID: "t-child", Props: map[string]any{"title": "Child task", "status": "open", "parentId": "t-root"}},
		},
	}
	rec := doc("live-tree", map[string]any{
		"pageKind": "blocks",
		"blocks": []any{
			map[string]any{"type": "tree", "title": "Live Tasks", "kind": "task", "parentKey": "parentId"},
			map[string]any{"type": "graph", "title": "Cycle Guard", "nodes": []any{
				map[string]any{"id": "a", "parent": "b", "label": "Node A"},
				map[string]any{"id": "b", "parent": "a", "label": "Node B"},
			}},
		},
	})
	lines := pageLines(rec, 80, s, folds{})
	var all []string
	for _, l := range lines {
		all = append(all, l.text)
	}
	joined := strings.Join(all, "\n")
	for _, want := range []string{"Live Tasks", "Parent task", "└─ ○ [open] Child task", "Cycle Guard", "Node A", "Node B"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in:\n%s", want, joined)
		}
	}
}
