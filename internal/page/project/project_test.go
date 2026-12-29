package project

import (
	"testing"

	"ofam.dev/mabuchii/internal/page"
)

func TestSpecAndCommands(t *testing.T) {
	sp := Spec()
	if !sp.KeysFirst {
		t.Fatal("expected KeysFirst=true so esc returns from Project Review")
	}
	p := sp.New().(*Page)
	p.Do(page.OpenRecord{Ref: page.Open{}.Ref}, nil)
	p.Do(page.Command{Name: "tab", N: 1}, nil)
	if p.tab != tabContext {
		t.Fatalf("tab = %q, want %q", p.tab, tabContext)
	}
	p.Do(page.Command{Name: "tab", N: -1}, nil)
	if p.tab != tabReview {
		t.Fatalf("tab = %q, want %q", p.tab, tabReview)
	}
	effs := p.Do(page.Command{Name: "back"}, nil)
	if len(effs) != 1 {
		t.Fatalf("back effects = %#v, want [page.Back{}]", effs)
	}
	if _, ok := effs[0].(page.Back); !ok {
		t.Fatalf("back effect = %T, want page.Back", effs[0])
	}
}
