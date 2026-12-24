package form

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/picker"
	"bright/internal/render"
)

type flagSnap struct {
	page.Snapshot
	flags map[string]bool
}

func (f flagSnap) FilterMode() string { return "fuzzy" }
func (f flagSnap) Flag(setting string, fallback bool) bool {
	if v, ok := f.flags[setting]; ok {
		return v
	}
	return fallback
}

func openForm(ask Ask) (*Page, func(mode string, names ...string) []page.Effect) {
	spec := Spec(ask)
	p := spec.New().(*Page)
	return p, func(mode string, names ...string) (out []page.Effect) {
		for _, name := range names {
			for _, k := range spec.Keys {
				if k.Name == name && k.Mode == mode {
					out = append(out, p.Do(k.Intent, nil)...)
				}
			}
		}
		return out
	}
}

func TestLiveFieldCommitsAndDraftValidation(t *testing.T) {
	p, press := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "Old"}},
		Fields: []Field{
			{Name: "title", Label: "Title", Type: domain.PropString, Value: "Old"},
			{Name: "done", Label: "Done", Type: domain.PropBool, Value: false},
		},
	})
	press("normal", "enter")
	if !p.Facts(nil).Editing {
		t.Fatal("enter on string field should start editing")
	}
	p.Do(page.Type{Rune: '!'}, nil)
	got := press("insert", "enter")
	want := []page.Effect{page.Result{Value: CommitField{Index: 0, Name: "title", Value: "Old!"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("save edit gave %+v", got)
	}
	press("normal", "tab")
	got = press("normal", "space")
	want = []page.Effect{page.Result{Value: CommitField{Index: 1, Name: "done", Value: true}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("bool toggle gave %+v", got)
	}

	// Draft form validates required fields and integer types, and clears dependent refs.
	d, dpress := openForm(Ask{
		Draft: true,
		Fields: []Field{
			{Name: "kind", Label: "kind", Type: domain.PropRef, TargetKind: "noun", Value: "task"},
			{Name: "id", Label: "id", Type: domain.PropRef, TargetKind: "task", Value: "t1"},
			{Name: "count", Label: "count", Type: domain.PropInt, Value: "abc"},
		},
		Required: map[string]bool{"id": true},
		Depends:  map[string]string{"id": "kind"},
	})
	d.Do(SetField(0, "project"), nil)
	if fs := d.Fields(); fs[1].TargetKind != "project" || fs[1].Value != nil {
		t.Fatalf("changing kind did not clear dependent id: %+v", fs[1])
	}
	if eff := dpress("normal", "ctrl+s"); len(eff) != 1 || eff[0] != (page.Status{Text: "id is required", IsErr: true}) {
		t.Fatalf("missing required gave %+v", eff)
	}
	d.Do(SetField(1, "p1"), nil)
	if eff := dpress("normal", "ctrl+s"); len(eff) != 1 || eff[0] != (page.Status{Text: "count must be an integer", IsErr: true}) {
		t.Fatalf("invalid int gave %+v", eff)
	}
}

func TestDropdownSingleMultiAndInlineCreate(t *testing.T) {
	spec := DropdownSpec(DropdownAsk{
		Title:       "Tags",
		MultiSelect: true,
		AllowCreate: true,
		Items:       []picker.Item{{ID: "ops", Label: "#ops"}, {ID: "ui", Label: "#ui"}},
		Selected:    map[string]bool{"ops": true},
	})
	dd := spec.New().(*Dropdown)
	for _, r := range "newtag" {
		dd.Do(page.Type{Rune: r}, nil)
	}
	if eff := dd.Do(page.Command{Name: "confirm"}, nil); eff != nil {
		t.Fatalf("creating inline tag should keep dropdown open, got %+v", eff)
	}
	eff := dd.Do(page.Command{Name: "confirm"}, nil)
	want := []page.Effect{page.Close{}, page.Result{Value: DropdownConfirmed{Multi: true, Chosen: []string{"ops", "newtag"}}}}
	if !reflect.DeepEqual(eff, want) {
		t.Fatalf("multi confirm gave %+v", eff)
	}
}

func TestDropdownReadlineWrapAndViewport(t *testing.T) {
	items := make([]picker.Item, 20)
	for i := range items {
		items[i] = picker.Item{ID: fmt.Sprintf("opt-%02d", i), Label: fmt.Sprintf("Option %02d", i)}
	}
	dd := DropdownSpec(DropdownAsk{Title: "Options", Items: items}).New().(*Dropdown)
	s := flagSnap{}

	// ctrl+p at 0 wraps to 19; ctrl+n at 19 wraps to 0
	dd.Do(page.Edit{Op: "previous"}, s)
	if got := dd.Facts(s).Cursor.At; got != 19 {
		t.Fatalf("ctrl+p from 0 = %d, want 19", got)
	}
	dd.Do(page.Edit{Op: "next"}, s)
	if got := dd.Facts(s).Cursor.At; got != 0 {
		t.Fatalf("ctrl+n from 19 = %d, want 0", got)
	}

	// Opt-out setting disables wrap
	noWrap := flagSnap{flags: map[string]bool{"ui.readline_wrap": false}}
	dd.Do(page.Edit{Op: "previous"}, noWrap)
	if got := dd.Facts(noWrap).Cursor.At; got != 0 {
		t.Fatalf("ctrl+p with wrap disabled = %d, want 0", got)
	}

	// Settle with H=16 -> previewH=3 -> visibleRows = 16 - 6 - 3 = 7 -> [0, 6]
	dd.Do(page.Settle{W: 60, H: 16}, s)
	c := dd.Facts(s).Cursor
	if !c.HasViewport || c.ViewTop != 0 || c.ViewBottom != 6 {
		t.Fatalf("initial dropdown viewport = [%d,%d] has=%v, want [0,6]", c.ViewTop, c.ViewBottom, c.HasViewport)
	}

	// Scroll to bottom -> [13, 19]
	dd.Do(page.Select{Index: 19}, s)
	c = dd.Facts(s).Cursor
	if c.ViewTop != 13 || c.ViewBottom != 19 {
		t.Fatalf("scrolled dropdown viewport = [%d,%d], want [13,19]", c.ViewTop, c.ViewBottom)
	}

	// Select ViewTop (H motion) keeps viewport anchored at [13, 19] and Draw renders Option 13 first
	dd.Do(page.Select{Index: c.ViewTop}, s)
	c = dd.Facts(s).Cursor
	if c.At != 13 || c.ViewTop != 13 || c.ViewBottom != 19 {
		t.Fatalf("after H viewport = at:%d [%d,%d], want at:13 [13,19]", c.At, c.ViewTop, c.ViewBottom)
	}
	sc := render.NewScreen(60, 16)
	dd.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 60, H: 16}, Palette: render.DefaultPalette(), Live: true}, s)
	var rowText strings.Builder
	for x := range 60 {
		rowText.WriteRune(max(' ', sc.CellAt(x, 4).Rune))
	}
	if !strings.Contains(rowText.String(), "Option 13") {
		t.Fatalf("top visible row after H must render Option 13, got %q", rowText.String())
	}

	// All-fit case (n <= maxRows) reports [0, n-1]
	small := DropdownSpec(DropdownAsk{Title: "Small", Items: items[:4]}).New().(*Dropdown)
	small.Do(page.Settle{W: 60, H: 16}, s)
	sc2 := small.Facts(s).Cursor
	if !sc2.HasViewport || sc2.ViewTop != 0 || sc2.ViewBottom != 3 {
		t.Fatalf("small dropdown viewport = [%d,%d] has=%v, want [0,3]", sc2.ViewTop, sc2.ViewBottom, sc2.HasViewport)
	}
}

func TestFormPageViewport(t *testing.T) {
	fields := make([]Field, 15)
	for i := range fields {
		fields[i] = Field{Name: fmt.Sprintf("f%d", i), Label: fmt.Sprintf("Field %d", i), Type: domain.PropString}
	}
	p, _ := openForm(Ask{Fields: fields})
	// H=16 -> previewH=5 -> avail = 16 - 6 - 5 = 5 -> [0, 4]
	p.Do(page.Settle{W: 60, H: 16}, nil)
	c := p.Facts(nil).Cursor
	if !c.HasViewport || c.ViewTop != 0 || c.ViewBottom != 4 {
		t.Fatalf("initial form viewport = [%d,%d] has=%v, want [0,4]", c.ViewTop, c.ViewBottom, c.HasViewport)
	}
	p.Do(page.Select{Index: 12}, nil)
	c = p.Facts(nil).Cursor
	if c.ViewTop != 8 || c.ViewBottom != 12 {
		t.Fatalf("scrolled form viewport = [%d,%d], want [8,12]", c.ViewTop, c.ViewBottom)
	}
}
