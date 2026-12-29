package app

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func TestCenteredModalBoxClampsAndCenters(t *testing.T) {
	bounds := render.Rect{X: 0, Y: 1, W: 140, H: 40}
	box := centeredModalBox(bounds, 60, 60)
	if box.W != 84 || box.H != 24 {
		t.Fatalf("centeredModalBox(60%%,60%%) = %+v, want 84x24", box)
	}
	if box.X != (140-84)/2 || box.Y != 1+(40-24)/2 {
		t.Fatalf("box not centered: %+v", box)
	}

	// Percentages below 30% or above 95% are clamped.
	small := centeredModalBox(bounds, 5, 5)
	if small.W != 64 || small.H != 18 {
		t.Fatalf("min clamp = %+v, want 64x18", small)
	}
	large := centeredModalBox(bounds, 120, 120)
	if large.W != 133 || large.H != 38 {
		t.Fatalf("max clamp = %+v, want 133x38", large)
	}
}

func TestModalFrameDimBackdropOnlyDimsOutsideBox(t *testing.T) {
	scr := render.NewScreen(40, 14)
	pal := render.DefaultPalette()
	scr.Clear(pal.Bg)
	bounds := render.Rect{X: 0, Y: 0, W: 40, H: 14}
	scr.FillRect(bounds, 'x', pal.Text, pal.Bg, 0)

	box := render.Rect{X: 8, Y: 3, W: 24, H: 8}
	f := newModalFrame(scr, box, pal)
	f.dimBackdrop(bounds)
	f.drawBox(pal.Focus)
	f.drawTitle("Modal Title", 0)
	f.drawFooter("esc close")

	if scr.CellAt(2, 1).Attrs&vt.AttrDim == 0 {
		t.Fatalf("expected outside cell (2,1) to have AttrDim, got %+v", scr.CellAt(2, 1))
	}
	if scr.CellAt(box.X+2, box.Y+1).Attrs&vt.AttrDim != 0 {
		t.Fatalf("expected inside modal title cell not to be dimmed, got %+v", scr.CellAt(box.X+2, box.Y+1))
	}
}

func TestModalTrapKeyIsolatesBracketsAndTwoStepEsc(t *testing.T) {
	for _, k := range []string{"[", "]"} {
		if !modalIsolatedKey(k) {
			t.Fatalf("expected %q to be isolated", k)
		}
		left, closed := false, false
		if !modalTrapKey(keymap.Key{Name: k}, false, func() { left = true }, func() { closed = true }) {
			t.Fatalf("expected modalTrapKey to consume %q", k)
		}
		if left || closed {
			t.Fatalf("trapping %q must not leave insert or close modal", k)
		}
	}

	left, closed := false, false
	if !modalTrapKey(keymap.Key{Name: "esc"}, true, func() { left = true }, func() { closed = true }) {
		t.Fatal("expected esc in insert mode to be consumed")
	}
	if !left || closed {
		t.Fatalf("esc in insert mode: left=%v closed=%v, want left=true closed=false", left, closed)
	}

	left, closed = false, false
	if !modalTrapKey(keymap.Key{Name: "esc"}, false, func() { left = true }, func() { closed = true }) {
		t.Fatal("expected esc in normal mode to be consumed")
	}
	if left || !closed {
		t.Fatalf("esc in normal mode: left=%v closed=%v, want left=false closed=true", left, closed)
	}
}

func TestTypedFormAndDropdownCommandsUsePageUpdateNotFakeRecords(t *testing.T) {
	// Form SetField + SetError deliver typed page.Update intents (never page.Show fake records).
	setIn := form.SetField(0, "project")
	if _, ok := any(setIn).(page.Update); !ok {
		t.Fatalf("form.SetField returned %T, want page.Update", setIn)
	}
	errIn := form.SetError("required")
	if _, ok := any(errIn).(page.Update); !ok {
		t.Fatalf("form.SetError returned %T, want page.Update", errIn)
	}

	fp := form.Spec(form.Ask{
		Draft: true,
		Fields: []form.Field{
			{Name: "kind", Label: "kind", Type: domain.PropRef, TargetKind: "noun", Value: "task"},
			{Name: "id", Label: "id", Type: domain.PropRef, TargetKind: "task", Value: "t1"},
		},
		Depends: map[string]string{"id": "kind"},
	}).New().(*form.Page)
	fp.Do(setIn, nil)
	if fs := fp.Fields(); fs[0].Value != "project" || fs[1].TargetKind != "project" || fs[1].Value != nil {
		t.Fatalf("typed SetField did not update field & clear dependent ref: %+v", fs)
	}

	// Dropdown PushDropdownLevel + AddDropdownItem deliver typed page.Update intents.
	dd := form.DropdownSpec(form.DropdownAsk{
		Title:       "Root",
		MultiSelect: true,
		CanDrill:    true,
		Items:       []picker.Item{{ID: "a", Label: "Alpha"}},
	}).New().(*form.Dropdown)
	dd.Do(form.AddDropdownItem(picker.Item{ID: "b", Label: "Beta"}, true), nil)
	if !dd.IsSelected("b") {
		t.Fatal("typed AddDropdownItem did not auto-select added item")
	}
	dd.Do(form.PushDropdownLevel("Child", "Alpha", []picker.Item{{ID: "c", Label: "Child Item"}}), nil)
	if dd.Title() != "Child" {
		t.Fatalf("typed PushDropdownLevel title = %q, want Child", dd.Title())
	}
}
