package result

import (
	"testing"

	"ofam.dev/mabuchii/internal/page"
)

func TestMinorModeGuardsAndEscBack(t *testing.T) {
	if Spec().KeysFirst {
		t.Fatal("result Spec must not set KeysFirst")
	}
	p := Spec().New().(*Page)
	f := p.Facts(nil)
	if f.Guards["resultActive"] != "true" || f.Guards["resultReading"] != "false" || f.Guards["resultActing"] != "false" {
		t.Fatalf("initial Guards = %v", f.Guards)
	}
	if f.Extra["nestedNav"] != "true" {
		t.Fatalf("expected nestedNav=true, got %v", f.Extra)
	}
	eff := p.Do(page.Command{Name: "esc"}, nil)
	if len(eff) != 1 {
		t.Fatalf("esc on empty result = %#v, want page.Back", eff)
	}
	if _, ok := eff[0].(page.Back); !ok {
		t.Fatalf("esc effect = %T, want page.Back", eff[0])
	}
}
