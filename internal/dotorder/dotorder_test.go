package dotorder

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
)

func TestParseFallsBackToTheDefaults(t *testing.T) {
	for raw, want := range map[string]Layout{"": ByType, "bogus": ByType, "by_type": ByType, " Line ": Line} {
		if got := ParseLayout(raw); got != want {
			t.Errorf("ParseLayout(%q) = %q, want %q", raw, got, want)
		}
	}
	for raw, want := range map[string]Order{"": FewestFirst, "bogus": FewestFirst, "qty_asc": FewestFirst, " Kind ": ByKind} {
		if got := ParseOrder(raw); got != want {
			t.Errorf("ParseOrder(%q) = %q, want %q", raw, got, want)
		}
	}
}

// Property links stay in front in both orders, and Coalesce brings the rest of their kind to them.
func TestSortKeepsPropertyLinksInFront(t *testing.T) {
	owner := domain.Record{Kind: "lane", ID: "l1", Props: map[string]any{"taskId": "t9"}}
	dot := func(kind, id string) domain.DotSpec {
		return domain.DotSpec{Ref: domain.Ref{Kind: kind, ID: id}, Kind: kind, Label: id}
	}
	for order, want := range map[Order][2]string{
		FewestFirst: {"t9 p1 c1 c2 t1 h1", "t9 t1 p1 c1 c2 h1"},
		ByKind:      {"t9 c1 c2 p1 t1 h1", "t9 t1 c1 c2 p1 h1"},
	} {
		dots := []domain.DotSpec{dot("task", "t9"), dot("context", "c1"), dot("context", "c2"), dot("pr", "p1"), dot("task", "t1"), dot("harness", "h1")}
		ids := func(dots []domain.DotSpec) string {
			var out []string
			for _, d := range dots {
				out = append(out, d.Ref.ID)
			}
			return strings.Join(out, " ")
		}
		Sort(dots, owner, domain.NounSchema{}, []string{"taskId"}, order)
		if got := ids(dots); got != want[0] {
			t.Errorf("%s: %s, want %s", order, got, want[0])
		}
		if got := ids(Coalesce(dots)); got != want[1] {
			t.Errorf("%s, one run for each kind: %s, want %s", order, got, want[1])
		}
	}
}
