package confirm

import (
	"testing"

	"bright/internal/render"
)

func TestDialogDefaultsToCancelAndToggles(t *testing.T) {
	called := false
	d := New(Options{
		Title: "Confirm Archive", Badge: "ARCHIVE", TargetLabel: "Task 1",
		TargetIcon: "◆", TargetColor: "cyan", Body: "Archive this?",
		ConfirmLabel: "Archive", CancelLabel: "Cancel",
		OnConfirm: func() { called = true },
	})
	if d.Choice() != 0 || d.Confirming() {
		t.Fatalf("default choice = %d, want 0 (Cancel)", d.Choice())
	}
	d.SetChoice(5)
	if d.Choice() != 1 || !d.Confirming() {
		t.Fatalf("clamped choice = %d, want 1", d.Choice())
	}
	d.Toggle()
	if d.Choice() != 0 {
		t.Fatalf("after toggle = %d, want 0", d.Choice())
	}
	d.Accept()
	if !called {
		t.Fatal("Accept must run OnConfirm")
	}
	pal := render.DefaultPalette()
	if d.Accent(pal) != pal.Amber {
		t.Fatal("soft confirm must use Amber accent")
	}
	d.Draw(render.NewScreen(80, 24), render.Rect{X: 10, Y: 4, W: 60, H: 16}, pal)
}
