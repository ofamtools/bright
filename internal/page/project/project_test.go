package project

import (
	"testing"

	"ofam.dev/mabuchii/internal/page"
)

func TestSpecAndCommands(t *testing.T) {
	sp := Spec()
	if sp.KeysFirst {
		t.Fatal("expected KeysFirst=false so Project Review uses minor.page.project_review and nestedNav")
	}
	p := sp.New().(*Page)
	p.Do(page.OpenRecord{Ref: page.Open{}.Ref}, nil)
	if f := p.Facts(nil); f.Guards["tab"] != tabReview || f.Guards["projectBoard"] != "true" {
		t.Fatalf("guards = %v, want tab=%q projectBoard=true", f.Guards, tabReview)
	}
	p.Do(page.Command{Name: "tab", N: 1}, nil)
	if p.tab != tabContext {
		t.Fatalf("tab = %q, want %q", p.tab, tabContext)
	}
	p.Do(page.Command{Name: "tab", N: -1}, nil)
	if p.tab != tabReview {
		t.Fatalf("tab = %q, want %q", p.tab, tabReview)
	}
	for _, cmd := range []string{"back", "esc"} {
		effs := p.Do(page.Command{Name: cmd}, nil)
		if len(effs) != 1 {
			t.Fatalf("%s effects = %#v, want [page.Back{}]", cmd, effs)
		}
		if _, ok := effs[0].(page.Back); !ok {
			t.Fatalf("%s effect = %T, want page.Back", cmd, effs[0])
		}
	}
}
