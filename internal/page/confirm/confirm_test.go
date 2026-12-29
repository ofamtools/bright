package confirm

import (
	"testing"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestDialogDefaultsToCancelAndToggles(t *testing.T) {
	spec := Spec(Options{
		Title: "Confirm Archive", Badge: "ARCHIVE", TargetLabel: "Task 1",
		TargetIcon: "◆", TargetColor: "cyan", Body: "Archive this?",
		ConfirmLabel: "Archive", CancelLabel: "Cancel",
	})
	d := spec.New().(*Dialog)
	if d.Choice() != 0 || d.Confirming() {
		t.Fatalf("default choice = %d, want 0 (Cancel)", d.Choice())
	}
	if f := d.Facts(nil); f.Cursor.At != 0 || f.Cursor.Size != 2 {
		t.Fatalf("facts cursor = %+v, want at=0 size=2", f.Cursor)
	}
	d.Do(page.Select{Index: 5}, nil)
	if d.Choice() != 1 || !d.Confirming() {
		t.Fatalf("clamped choice = %d, want 1", d.Choice())
	}
	d.Do(page.Command{Name: "toggle"}, nil)
	if d.Choice() != 0 {
		t.Fatalf("after toggle = %d, want 0", d.Choice())
	}
	// Submit on Cancel emits Close + Cancelled.
	effs := d.Do(page.Command{Name: "submit"}, nil)
	if len(effs) != 2 {
		t.Fatalf("submit on cancel effects = %#v", effs)
	}
	if _, ok := effs[0].(page.Close); !ok {
		t.Fatalf("first effect = %T, want page.Close", effs[0])
	}
	if res, ok := effs[1].(page.Result); !ok {
		t.Fatalf("second effect = %T, want page.Result", effs[1])
	} else if _, ok := res.Value.(Cancelled); !ok {
		t.Fatalf("result value = %T, want Cancelled", res.Value)
	}
	// Column +1 moves to Confirm, submit emits Accepted.
	d.Do(page.Column{Step: 1}, nil)
	effs = d.Do(page.Command{Name: "submit"}, nil)
	if res, ok := effs[1].(page.Result); !ok {
		t.Fatalf("second effect = %T, want page.Result", effs[1])
	} else if _, ok := res.Value.(Accepted); !ok {
		t.Fatalf("result value = %T, want Accepted", res.Value)
	}
	pal := render.DefaultPalette()
	if d.Accent(pal) != pal.Amber {
		t.Fatal("soft confirm must use Amber accent")
	}
	sc := render.NewScreen(80, 24)
	d.Draw(page.Canvas{
		Screen:  sc,
		Area:    render.Rect{X: 10, Y: 4, W: 60, H: 16},
		Palette: pal,
	}, nil)

	choices := map[int]render.HitZone{}
	for y := 0; y < 24; y++ {
		for x := 0; x < 80; x++ {
			for _, z := range sc.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "choice" {
					choices[z.Index] = z
				}
			}
		}
	}
	if len(choices) != 2 {
		t.Fatalf("expected 2 modal choice hit zones, got %d (%+v)", len(choices), choices)
	}
	d.Do(page.Click{Kind: "choice", ID: "cancel", Index: 0}, nil)
	if d.Choice() != 0 {
		t.Fatalf("choice after clicking cancel = %d, want 0", d.Choice())
	}
	d.Do(page.Click{Kind: "choice", ID: "confirm", Index: 1}, nil)
	if d.Choice() != 1 || !d.Confirming() {
		t.Fatalf("choice after clicking confirm = %d, want 1", d.Choice())
	}
}
