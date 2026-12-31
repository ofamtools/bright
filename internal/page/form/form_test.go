package form

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
)

type flagSnap struct {
	page.Snapshot
	flags  map[string]bool
	layout string
}

func (f flagSnap) FilterMode(string) domain.FilterModeSpec { return domain.DefaultFilterModes()[0] }
func (f flagSnap) Style(string) (string, string) {
	return "◆", "cyan"
}
func (f flagSnap) Record(ref domain.Ref) (domain.Record, bool) {
	if f.layout == "" || ref.ID != LayoutSetting {
		return domain.Record{}, false
	}
	return domain.Record{Kind: ref.Kind, ID: ref.ID, Props: map[string]any{"value": f.layout}}, true
}
func (f flagSnap) Flag(setting string, fallback bool) bool {
	if v, ok := f.flags[setting]; ok {
		return v
	}
	return fallback
}

func openForm(ask Ask) (*Page, func(mode string, names ...string) []page.Effect) {
	spec := Spec(ask)
	p := spec.New().(*Page)
	insertCmds := map[string]string{
		"enter":   "save_edit",
		"tab":     "save_and_next",
		"backtab": "save_and_prev",
		"ctrl+s":  "save_and_submit",
	}
	normalCmds := map[string]string{
		"q":     "close",
		":":     "ex_open",
		"-":     "dec",
		"+":     "inc",
		"=":     "inc",
		"enter": "act:enter",
		"space": "act:space",
		"i":     "act:i",
		"a":     "act:a",
		"A":     "act:A",
		"e":     "act:e",
		"alt+v": "layout",
		"alt+a": "all_fields",
		"f":     "pick_place",
	}
	return p, func(mode string, names ...string) (out []page.Effect) {
		for _, name := range names {
			if mode == "insert" {
				if cmd, ok := insertCmds[name]; ok {
					out = append(out, p.Do(page.Command{Name: cmd}, nil)...)
					continue
				}
			} else if mode == "normal" {
				if cmd, ok := normalCmds[name]; ok {
					out = append(out, p.Do(page.Command{Name: cmd}, nil)...)
					continue
				}
			}
			for _, k := range spec.Keys {
				if k.Name == name && k.Mode == mode && k.When != "pasting" {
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
	if got := press("insert", "enter"); len(got) != 0 {
		t.Fatalf("staged edit form save_edit should not commit prematurely, got %+v", got)
	}
	if got := p.Fields()[0].Value; got != "Old!" {
		t.Fatalf("staged title = %v, want Old!", got)
	}
	p.Do(page.Command{Name: "form_next"}, nil)
	if got := press("normal", "space"); len(got) != 0 {
		t.Fatalf("staged bool toggle should not commit prematurely, got %+v", got)
	}
	if got := p.Fields()[1].Value; got != true {
		t.Fatalf("staged done = %v, want true", got)
	}
	eff := p.Do(page.Command{Name: "form_write_force"}, nil)
	if len(eff) != 2 {
		t.Fatalf("force write gave %+v", eff)
	}
	upd, ok := eff[1].(page.Result)
	if !ok {
		t.Fatalf("expected page.Result, got %T", eff[1])
	}
	req, ok := upd.Value.(UpdateRequested)
	if !ok || req.NeedsConfirm || req.Changed["title"] != "Old!" || req.Changed["done"] != true {
		t.Fatalf("force write UpdateRequested = %+v", upd.Value)
	}

	// Draft form validates required fields and integer types, and clears dependent refs.
	d, _ := openForm(Ask{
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
	if eff := d.Do(page.Command{Name: "form_submit"}, nil); len(eff) != 1 || eff[0] != (page.Status{Text: "id is required", IsErr: true}) {
		t.Fatalf("missing required gave %+v", eff)
	}
	d.Do(SetField(1, "p1"), nil)
	if eff := d.Do(page.Command{Name: "form_submit"}, nil); len(eff) != 1 || eff[0] != (page.Status{Text: "count must be an integer", IsErr: true}) {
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
	// H=16 leaves 10 rows, and a field of the scaffold takes two: its label and its input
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

func screenRow(sc *render.Screen, y, w int) string {
	var b strings.Builder
	for x := range w {
		c := sc.CellAt(x, y)
		if c.Width == 0 && c.Rune == 0 {
			continue
		}
		b.WriteRune(max(' ', c.Rune))
	}
	return b.String()
}

func findRuneCol(sc *render.Screen, y, w int, target rune) int {
	for x := range w {
		if sc.CellAt(x, y).Rune == target {
			return x
		}
	}
	return -1
}

func TestFormMultilineDefaultCompactAndExpandModes(t *testing.T) {
	s := flagSnap{}
	p, press := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "T1"}},
		Fields: []Field{
			{Name: "empty", Label: "Empty", Type: domain.PropString, Value: ""},
			{Name: "notes", Label: "Notes", Type: domain.PropString, Value: "first line\nsecond line\nthird line"},
			{Name: "focusNotes", Label: "FocusNotes", Type: domain.PropString, Value: "alpha\nbeta\ngamma", ExpandMode: ExpandFocus},
			{Name: "alwaysNotes", Label: "AlwaysNotes", Type: domain.PropString, Value: "one\ntwo", ExpandMode: ExpandAlways},
		},
	})

	// Empty field starts as 1 compact line both in normal mode and when entering insert mode.
	if h := p.FieldRowHeight(0, 40, s); h != 1 {
		t.Fatalf("empty field normal height = %d, want 1", h)
	}
	press("normal", "enter")
	if h := p.FieldRowHeight(0, 40, s); h != 1 {
		t.Fatalf("empty field insert height = %d, want 1", h)
	}
	// Inserting newlines via ui.readline grows the field dynamically, and enter commits with newlines preserved.
	p.Do(page.Type{Rune: 'A'}, s)
	p.Do(page.Edit{Op: "newline"}, s)
	p.Do(page.Type{Rune: 'B'}, s)
	if h := p.FieldRowHeight(0, 40, s); h != 2 {
		t.Fatalf("2-line insert height = %d, want 2", h)
	}
	press("insert", "enter")
	if got := p.Fields()[0].Value; got != "A\nB" {
		t.Fatalf("save multi-line edit gave %q, want %q", got, "A\nB")
	}
	// After leaving insert mode, default ExpandInsert collapses back to 1 compact line.
	if h := p.FieldRowHeight(0, 40, s); h != 1 {
		t.Fatalf("after commit normal height = %d, want 1", h)
	}

	// Default ExpandInsert: focusing field 1 in normal mode MUST stay 1 compact line!
	p.Do(page.Select{Index: 1}, s)
	if h := p.FieldRowHeight(1, 40, s); h != 1 {
		t.Fatalf("ExpandInsert focused in normal mode height = %d, want 1", h)
	}
	// Render and verify compact preview badge `first line… (+2L)` is visible on the collapsed row.
	sc := render.NewScreen(80, 20)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 80, H: 20}, Palette: render.DefaultPalette(), Live: true}, s)
	row1 := screenRow(sc, 7, 80)
	if !strings.Contains(row1, "first line… (+2L)") {
		t.Fatalf("collapsed focused ExpandInsert row = %q, want compact preview with (+2L)", row1)
	}
	// AlwaysNotes (unfocused, index 3) expands to 2 rows even when unfocused.
	if h := p.FieldRowHeight(3, 40, s); h != 2 {
		t.Fatalf("ExpandAlways unfocused height = %d, want 2", h)
	}
	// FocusNotes (unfocused, index 2) stays 1 line when unfocused.
	if h := p.FieldRowHeight(2, 40, s); h != 1 {
		t.Fatalf("ExpandFocus unfocused height = %d, want 1", h)
	}

	// Entering insert mode on field 1 expands it to 3 rows inline!
	press("normal", "i")
	if h := p.FieldRowHeight(1, 40, s); h != 3 {
		t.Fatalf("ExpandInsert in insert mode height = %d, want 3", h)
	}
	press("insert", "esc")

	// Focusing field 2 (ExpandFocus) in normal mode expands it to 3 rows without entering insert mode.
	p.Do(page.Select{Index: 2}, s)
	if h := p.FieldRowHeight(2, 40, s); h != 3 {
		t.Fatalf("ExpandFocus focused in normal mode height = %d, want 3", h)
	}

	// Global opt-out ui.multiline_compact_fields=false disables compact 1-line collapsing.
	noCompact := flagSnap{flags: map[string]bool{"ui.multiline_compact_fields": false}}
	p.Do(page.Select{Index: 1}, noCompact)
	if h := p.FieldRowHeight(1, 40, noCompact); h != 3 {
		t.Fatalf("opt-out ui.multiline_compact_fields=false height = %d, want 3", h)
	}
}

func TestFormBracketedPasteInsertsNewlineAndNarrowBadgeSurvives(t *testing.T) {
	spec := Spec(Ask{
		Fields: []Field{
			{Name: "body", Label: "Body", Type: domain.PropString, Value: "A very long first line that must truncate cleanly\nsecond\nthird"},
		},
	})
	p := spec.New().(*Page)
	// Verify bracketed paste newline command inserts newline rather than saving/closing
	// (enter in insert mode routes via bindings.json dialog==form && pasting -> newline).
	p.Do(page.Command{Name: "act:i"}, nil)
	if got := p.Facts(nil).Guards["dialog"]; got != "form" {
		t.Fatalf("form Facts.Guards[dialog] = %q, want form", got)
	}
	if eff := p.Do(page.Command{Name: "newline"}, nil); eff != nil || !p.EditingText() {
		t.Fatalf("pasting enter should keep editing and insert newline, got eff=%+v editing=%v", eff, p.EditingText())
	}
	if !strings.HasSuffix(p.EditText(), "\n") {
		t.Fatalf("pasting enter did not append newline: %q", p.EditText())
	}
	p.Do(page.Command{Name: "stop_edit"}, nil)

	// Narrow render still shows `(+2L)` indicator without clipping it off.
	sc := render.NewScreen(48, 12)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 48, H: 12}, Palette: render.DefaultPalette(), Live: true}, flagSnap{})
	row := screenRow(sc, 5, 48)
	if !strings.Contains(row, "(+2L)") {
		t.Fatalf("narrow collapsed row lost line-count badge: %q", row)
	}
}

func TestFormAttachmentPillsAndOptOut(t *testing.T) {
	pal := render.DefaultPalette()
	raw := "Spec @/Users/alice/.local/share/bright/attachments/wireframe.png attached"
	p, press := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t1", Props: map[string]any{"title": "T1"}},
		Fields: []Field{
			{Name: "notes", Label: "Notes", Type: domain.PropString, Value: raw},
		},
	})
	s := flagSnap{}

	// Normal mode collapsed field renders compact pill (non-Focus color).
	sc := render.NewScreen(90, 20)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 90, H: 20}, Palette: pal, Live: true}, s)
	row := screenRow(sc, 5, 90)
	if !strings.Contains(row, "[📎 wireframe.png]") {
		t.Fatalf("expected compact pill in form row, got %q", row)
	}
	pillCol := findRuneCol(sc, 5, 90, '[')
	cell := sc.CellAt(pillCol, 5)
	if cell.BG == pal.Focus || cell.BG == pal.FocusBg || cell.FG == pal.Focus {
		t.Fatalf("form attachment pill must not use Focus color: FG=%v BG=%v", cell.FG, cell.BG)
	}

	// Enter insert mode, verify pill still renders while CommitField preserves exact verbatim @path.
	press("normal", "i")
	scEdit := render.NewScreen(90, 20)
	p.Draw(page.Canvas{Screen: scEdit, Area: render.Rect{W: 90, H: 20}, Palette: pal, Live: true}, s)
	if editRow := screenRow(scEdit, 5, 90); !strings.Contains(editRow, "[📎 wireframe.png]") {
		t.Fatalf("expected compact pill while editing form field, got %q", editRow)
	}
	press("insert", "enter")
	if got := p.Fields()[0].Value; got != raw {
		t.Fatalf("form field value = %q, want %q", got, raw)
	}

	// Opt-out ui.attachment_pills=false renders raw @path text.
	noPills := flagSnap{flags: map[string]bool{"ui.attachment_pills": false}}
	scRaw := render.NewScreen(120, 20)
	p.Draw(page.Canvas{Screen: scRaw, Area: render.Rect{W: 120, H: 20}, Palette: pal, Live: true}, noPills)
	rawRow := screenRow(scRaw, 5, 120)
	if strings.Contains(rawRow, "[📎") || !strings.Contains(rawRow, "@/Users/alice/") {
		t.Fatalf("opt-out ui.attachment_pills=false should render raw path, got %q", rawRow)
	}
}

func TestFormAndDropdownClickFocus(t *testing.T) {
	rec := domain.Record{Kind: "task", ID: "tk-click", Props: map[string]any{"title": "Click Me"}}
	p := Spec(Ask{
		Record: rec,
		Fields: []Field{
			{Name: "title", Label: "Title", Type: domain.PropString, Value: "Click Me"},
			{Name: "priority", Label: "Priority", Type: domain.PropEnum, Options: []string{"low", "high"}, Value: "low"},
			{Name: "done", Label: "Done", Type: domain.PropBool, Value: false},
		},
	}).New().(*Page)
	p.Do(page.Settle{W: 80, H: 20}, nil)

	sc := render.NewScreen(80, 20)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 80, H: 20}, Palette: render.DefaultPalette(), Live: true}, nil)

	fieldHits := map[int]render.HitZone{}
	for y := 0; y < 20; y++ {
		for x := 0; x < 80; x++ {
			for _, z := range sc.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "field" {
					fieldHits[z.Index] = z
				}
			}
		}
	}
	if len(fieldHits) != 3 {
		t.Fatalf("expected 3 modal field hit zones, got %d", len(fieldHits))
	}
	if fieldHits[2].ID != "done" {
		t.Fatalf("field hit[2].ID = %q, want done", fieldHits[2].ID)
	}

	p.Do(page.Click{Kind: "field", ID: "done", Index: 2}, nil)
	if got := p.FieldIndex(); got != 2 {
		t.Fatalf("field index after click = %d, want 2", got)
	}

	// Dropdown option hit zones and click focus.
	dd := DropdownSpec(DropdownAsk{
		FieldIdx: 1,
		Title:    "Priority",
		Items: []picker.Item{
			{ID: "low", Label: "Low"},
			{ID: "med", Label: "Medium"},
			{ID: "high", Label: "High"},
		},
	}).New().(*Dropdown)
	dd.Do(page.Settle{W: 60, H: 18}, nil)

	dsc := render.NewScreen(60, 18)
	dd.Draw(page.Canvas{Screen: dsc, Area: render.Rect{W: 60, H: 18}, Palette: render.DefaultPalette(), Live: true}, nil)

	optHits := map[int]render.HitZone{}
	for y := 0; y < 18; y++ {
		for x := 0; x < 60; x++ {
			for _, z := range dsc.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "option" {
					optHits[z.Index] = z
				}
			}
		}
	}
	if len(optHits) != 3 {
		t.Fatalf("expected 3 modal option hit zones, got %d", len(optHits))
	}
	if optHits[2].ID != "high" {
		t.Fatalf("option hit[2].ID = %q, want high", optHits[2].ID)
	}

	dd.Do(page.Click{Kind: "option", ID: "high", Index: 2}, nil)
	if got := dd.Facts(nil).Cursor.At; got != 2 {
		t.Fatalf("dropdown cursor after click = %d, want 2", got)
	}
}

func TestFormNewlineEditPreservesMultilineAndShowsShiftEnterHint(t *testing.T) {
	p, press := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t-nl"},
		Fields: []Field{{Name: "body", Label: "Body", Type: domain.PropString, Value: "first"}},
	})
	press("normal", "i")
	if eff := p.Do(page.Edit{Op: "newline"}, nil); eff != nil || !p.EditingText() {
		t.Fatalf("newline edit should stay in insert mode, got eff=%+v editing=%v", eff, p.EditingText())
	}
	p.Do(page.Type{Rune: '2'}, nil)
	sc := render.NewScreen(96, 18)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 96, H: 18}, Palette: render.DefaultPalette(), Live: true}, flagSnap{})
	if foot := screenRow(sc, 16, 96); !strings.Contains(foot, "shift+enter newline") {
		t.Fatalf("form footer = %q, want shift+enter newline hint", foot)
	}
	press("insert", "enter")
	if got := p.Fields()[0].Value; got != "first\n2" {
		t.Fatalf("saved field = %q, want %q", got, "first\n2")
	}
}

func TestFormVisualLineReadlineInlineAndPreviewModes(t *testing.T) {
	// The input of the scaffold has the whole width: W=60 leaves 54 columns for the text.
	inlineLine0 := strings.Repeat("a", 54)
	inlineSample := inlineLine0 + "TAIL1234"
	s := flagSnap{}
	p, press := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t-vis"},
		Fields: []Field{{Name: "body", Label: "Body", Type: domain.PropString, Value: inlineSample}},
	})
	press("normal", "i")
	sc := render.NewScreen(60, 18)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 60, H: 18}, Palette: render.DefaultPalette(), Live: true}, s)

	p.Do(page.Edit{Op: "start"}, s)
	if at := p.Facts(s).Caret; at != 54 {
		t.Fatalf("inline ctrl+a caret = %d, want 54", at)
	}
	p.Do(page.Edit{Op: "end"}, s)
	if at := p.Facts(s).Caret; at != len(inlineSample) {
		t.Fatalf("inline ctrl+e caret = %d, want %d", at, len(inlineSample))
	}
	p.Do(page.Edit{Op: "kill-start"}, s)
	if got := p.EditText(); got != inlineLine0 {
		t.Fatalf("inline ctrl+u text = %q, want %q", got, inlineLine0)
	}

	// ctrl+k on visual line 0 kills only to end of line 0.
	p2, press2 := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t-vis2"},
		Fields: []Field{{Name: "body", Label: "Body", Type: domain.PropString, Value: inlineSample}},
	})
	press2("normal", "i")
	p2.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 60, H: 18}, Palette: render.DefaultPalette(), Live: true}, s)
	p2.Do(page.Edit{Op: "start"}, s) // 54
	p2.Do(page.Edit{Op: "left"}, s)  // 53
	p2.Do(page.Edit{Op: "start"}, s) // 0
	p2.Do(page.Edit{Op: "right"}, s) // 1
	p2.Do(page.Edit{Op: "kill-end"}, s)
	if got := p2.EditText(); got != "aTAIL1234" {
		t.Fatalf("inline ctrl+k text = %q, want %q", got, "aTAIL1234")
	}

	// Preview mode (compact=false): W=60 -> iw=56, preview edW=54.
	previewLine0 := strings.Repeat("b", 54)
	previewSample := previewLine0 + "END678"
	noCompact := flagSnap{flags: map[string]bool{"ui.multiline_compact_fields": false}}
	p3, press3 := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t-vis3"},
		Fields: []Field{{Name: "body", Label: "Body", Type: domain.PropString, Value: previewSample}},
	})
	press3("normal", "i")
	p3.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 60, H: 18}, Palette: render.DefaultPalette(), Live: true}, noCompact)
	p3.Do(page.Edit{Op: "start"}, noCompact)
	if at := p3.Facts(noCompact).Caret; at != 54 {
		t.Fatalf("preview ctrl+a caret = %d, want 54", at)
	}
	p3.Do(page.Edit{Op: "end"}, noCompact)
	p3.Do(page.Edit{Op: "kill-start"}, noCompact)
	if got := p3.EditText(); got != previewLine0 {
		t.Fatalf("preview ctrl+u text = %q, want %q", got, previewLine0)
	}

	// Opt-out ui.readline_visual_lines=false falls back to logical lines.
	noVis := flagSnap{flags: map[string]bool{"ui.readline_visual_lines": false}}
	p4, press4 := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t-vis4"},
		Fields: []Field{{Name: "body", Label: "Body", Type: domain.PropString, Value: inlineSample}},
	})
	press4("normal", "i")
	p4.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 60, H: 18}, Palette: render.DefaultPalette(), Live: true}, noVis)
	p4.Do(page.Edit{Op: "start"}, noVis)
	if at := p4.Facts(noVis).Caret; at != 0 {
		t.Fatalf("ctrl+a with ui.readline_visual_lines=false = %d, want 0", at)
	}
}

func screenText60(p *Page, s page.Snapshot, h int) (string, *render.Screen) {
	return screenTextAt(p, s, 60, h)
}

func screenTextAt(p *Page, s page.Snapshot, w, h int) (string, *render.Screen) {
	sc := render.NewScreen(w, h)
	p.Do(page.Settle{W: w, H: h}, s)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: w, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
	var rows []string
	for y := range h {
		rows = append(rows, screenRow(sc, y, w))
	}
	return strings.Join(rows, "\n"), sc
}

func TestEachLayoutShowsTheWholeTextWhileItIsWritten(t *testing.T) {
	text := "one\ntwo\nthree\nfour\nfive\nsix"
	for _, layout := range layouts {
		s := flagSnap{layout: layout}
		p, _ := openForm(Ask{
			Record: domain.Record{Kind: "task", ID: "t"},
			Fields: []Field{
				{Name: "title", Label: "Title", Type: domain.PropString, Value: "A"},
				{Name: "body", Label: "Body", Type: domain.PropText, Value: text},
				{Name: "status", Label: "Status", Type: domain.PropEnum, Options: []string{"todo", "done"}, Value: "todo"},
			},
			StartIdx: 1,
		})
		p.Do(page.Command{Name: "act:e"}, s)
		got, sc := screenText60(p, s, 26)
		for _, line := range strings.Split(text, "\n") {
			if !strings.Contains(got, line) {
				t.Errorf("%s: %q is not on the screen while writing:\n%s", layout, line, got)
			}
		}
		if _, _, on := sc.Cursor(); !on {
			t.Errorf("%s: no caret", layout)
		}
	}
}

func TestEditorialShowsMarkdownAndOnlyTheChosenOption(t *testing.T) {
	s := flagSnap{layout: LayoutEditorial}
	p, _ := openForm(Ask{
		Record: domain.Record{Kind: "task", ID: "t"},
		Fields: []Field{
			{Name: "title", Label: "Title", Type: domain.PropString, Value: "A"},
			{Name: "body", Label: "Body", Type: domain.PropText, Value: "It is **ready**\nSee @/tmp/shot.png"},
			{Name: "status", Label: "Status", Type: domain.PropEnum, Options: []string{"todo", "done"}, Value: "todo"},
		},
	})
	got, _ := screenText60(p, s, 26)
	for _, want := range []string{"It is ready", "[📎 shot.png]", "todo"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q is not on the screen:\n%s", want, got)
		}
	}
	if strings.Contains(got, "**") || strings.Contains(got, "○ done") {
		t.Errorf("the screen has marks, or options that are not chosen:\n%s", got)
	}
}

func TestAFlippedFieldStaysOpenUntilItIsSaved(t *testing.T) {
	s := flagSnap{layout: LayoutEditorial}
	p, _ := openForm(Ask{Record: domain.Record{Kind: "task", ID: "t"}, Fields: []Field{{Name: "title", Label: "Title", Type: domain.PropString, Value: "Old"}}, Flip: true})
	p.Do(page.Command{Name: "act:e"}, s)
	p.Do(page.Type{Rune: '!'}, s)
	want := []page.Effect{page.Result{Value: CommitField{Name: "title", Value: "Old!"}}}
	if got := p.Do(page.Command{Name: "save_edit"}, s); !reflect.DeepEqual(got, want) || !p.EditingText() {
		t.Errorf("saving gave %+v, writing=%v", got, p.EditingText())
	}
	if got := p.Do(page.Command{Name: "stop_edit"}, s); !reflect.DeepEqual(got, []page.Effect{page.Close{}}) {
		t.Errorf("esc gave %+v", got)
	}
}

func TestEveryFieldInViewHasItsInputAndNoSpareLine(t *testing.T) {
	for _, layout := range layouts {
		for h := roomyHeight; h < roomyHeight+6; h++ {
			s := flagSnap{layout: layout}
			var fields []Field
			for i := range 20 {
				fields = append(fields, Field{Name: fmt.Sprint("f", i), Label: fmt.Sprintf("Label%02d", i), Type: domain.PropString, Value: fmt.Sprintf("value%02d", i)})
			}
			for _, start := range []int{0, len(fields) - 1} {
				p, _ := openForm(Ask{Record: domain.Record{Kind: "task", ID: "t"}, Fields: fields, StartIdx: start, Draft: true})
				got, sc := screenText60(p, s, h)
				for i := range fields {
					if strings.Contains(got, fmt.Sprintf("Label%02d", i)) && !strings.Contains(got, fmt.Sprintf("value%02d", i)) {
						t.Errorf("%s, height %d: field %d has a label and no input:\n%s", layout, h, i, got)
					}
				}
				bar := 0
				for y := range h {
					if sc.CellAt(1, y).Rune == '▌' {
						bar++
					}
				}
				if want := RowsFor(1, s); bar != want {
					t.Errorf("%s, height %d: field %d is %d lines high, want %d:\n%s", layout, h, start, bar, want, got)
				}
			}
		}
	}
}

func TestDropdownFilterEnterPutsCaretAtEndForEveryKey(t *testing.T) {
	items := []picker.Item{{ID: "a", Label: "Alpha"}, {ID: "b", Label: "Beta"}}
	spec := DropdownSpec(DropdownAsk{Title: "Options", Items: items})
	press := func(dd *Dropdown, mode, key string) {
		if key == "enter" {
			if mode == "insert" {
				dd.Do(page.Command{Name: "normal"}, nil)
			} else {
				dd.Do(page.Command{Name: "confirm"}, nil)
			}
			return
		}
		if mode == "normal" && (key == "i" || key == "a" || key == "/") {
			dd.Do(page.Command{Name: "insert"}, nil)
			return
		}
		for _, k := range spec.Keys {
			if k.Name == key && k.Mode == mode {
				dd.Do(k.Intent, nil)
			}
		}
	}
	for _, key := range []string{"i", "a", "/"} {
		for _, leave := range []string{"esc", "enter"} {
			dd := spec.New().(*Dropdown)
			for _, r := range "alp" {
				dd.Do(page.Type{Rune: r}, nil)
			}
			press(dd, "insert", leave)
			if dd.Facts(nil).Editing {
				t.Fatalf("leave=%s: expected normal mode", leave)
			}
			press(dd, "normal", key)
			f := dd.Facts(nil)
			if !f.Editing || f.Caret != len("alp") {
				t.Fatalf("leave=%s key=%s: editing=%v caret=%d, want true and %d", leave, key, f.Editing, f.Caret, len("alp"))
			}
			dd.Do(page.Type{Rune: 'h'}, nil)
			if got := dd.Facts(nil).EditText; got != "alph" {
				t.Fatalf("leave=%s key=%s: typing after re-enter gave %q, want %q", leave, key, got, "alph")
			}
		}
	}
}
