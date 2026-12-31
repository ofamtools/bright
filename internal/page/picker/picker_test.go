package picker

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type snap struct {
	page.Snapshot
	mode  string
	flags map[string]bool
}

func (s snap) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), s.mode)
}
func (s snap) Flag(setting string, fallback bool) bool {
	if v, ok := s.flags[setting]; ok {
		return v
	}
	return fallback
}
func (s snap) Schemas() []domain.NounSchema               { return nil }
func (s snap) Record(domain.Ref) (domain.Record, bool)    { return domain.Record{}, false }
func (s snap) Text(rec domain.Record, prop string) string { return rec.StringProp(prop) }

func open(ask Ask) (*Page, func(mode string, s page.Snapshot, names ...string) []page.Effect) {
	spec := Spec(ask)
	p := spec.New().(*Page)
	return p, func(mode string, s page.Snapshot, names ...string) (out []page.Effect) {
		for _, name := range names {
			guards := p.Facts(s).Guards
			if mode == "insert" {
				switch name {
				case "enter":
					out = append(out, p.Do(page.Command{Name: "normal"}, s)...)
					continue
				case "ctrl+s", "alt+n":
					if guards["canCreate"] == "true" {
						out = append(out, p.Do(page.Command{Name: "create"}, s)...)
					}
					continue
				}
			} else if mode == "normal" {
				switch name {
				case "enter":
					out = append(out, p.Do(page.Command{Name: "confirm"}, s)...)
					continue
				case "n":
					if guards["canNew"] == "true" {
						out = append(out, p.Do(page.Command{Name: "new_record"}, s)...)
						continue
					}
					if guards["canCreate"] == "true" && guards["rowKey.n"] != "true" {
						out = append(out, p.Do(page.Command{Name: "create"}, s)...)
						continue
					}
				case "e":
					if guards["canEdit"] == "true" {
						out = append(out, p.Do(page.Command{Name: "edit_record"}, s)...)
						continue
					}
				case "q":
					if guards["rowKey.q"] != "true" {
						out = append(out, p.Do(page.Command{Name: "close"}, s)...)
						continue
					}
				case "i", "a", "A", "/":
					if guards["rowKey."+name] != "true" {
						out = append(out, p.Do(page.Command{Name: "insert"}, s)...)
						continue
					}
				case "ctrl+s", "alt+n":
					if guards["canCreate"] == "true" {
						out = append(out, p.Do(page.Command{Name: "create"}, s)...)
						continue
					}
				}
			}
			for _, k := range spec.Keys {
				if k.Name == name && k.Mode == mode {
					out = append(out, p.Do(k.Intent, s)...)
				}
			}
		}
		return out
	}
}

func TestFilterAndConfirm(t *testing.T) {
	items := []Item{
		{ID: "t1", Label: "Alpha Task"},
		{ID: "t2", Label: "Beta Bug"},
		{ID: "t3", Label: "Gamma Build"},
	}
	p, press := open(Ask{Title: "Pick", Items: items, Insert: true})
	s := snap{mode: "fuzzy"}

	for _, r := range "bb" {
		p.Do(page.Type{Rune: r}, s)
	}
	if got := p.Filtered(s); len(got) != 1 || got[0].ID != "t2" {
		t.Fatalf("fuzzy filter got %+v", got)
	}
	if got := press("insert", s, "enter"); len(got) != 0 || p.Facts(s).Editing || p.Facts(s).EditText != "bb" {
		t.Fatalf("enter while the filter is typed must only leave it, gave %+v", got)
	}
	if got := press("normal", s, "enter"); !reflect.DeepEqual(got, []page.Effect{page.Result{Value: Picked{items[1]}}}) {
		t.Fatalf("confirm gave %+v", got)
	}
}

func TestDrillAndBack(t *testing.T) {
	items := []Item{{ID: "doc", Label: "Documents"}}
	p, press := open(Ask{Title: "Nouns", Items: items, CanDrill: true, HasParent: true, Insert: true})
	press("insert", nil, "esc")
	if p.Facts(nil).Editing {
		t.Fatal("esc should leave insert mode")
	}
	if got := p.Do(page.Column{Step: 1}, nil); !reflect.DeepEqual(got, []page.Effect{page.Result{Value: Drilled{Item: items[0], Insert: false}}}) {
		t.Fatalf("l gave %+v", got)
	}
	wantBack := []page.Effect{page.Close{}, page.Result{Value: Back{}}}
	if got := p.Do(page.Column{Step: -1}, nil); !reflect.DeepEqual(got, wantBack) {
		t.Fatalf("h gave %+v", got)
	}
}

func TestCreateAndEmptyConfirm(t *testing.T) {
	// Non-creatable empty picker stays inert on confirm.
	plain, pressPlain := open(Ask{Title: "Plain", Items: []Item{{ID: "p1", Label: "One"}}, Insert: true})
	for _, r := range "missing" {
		plain.Do(page.Type{Rune: r}, nil)
	}
	pressPlain("insert", nil, "enter")
	if got := pressPlain("normal", nil, "enter"); got != nil {
		t.Fatalf("non-creatable empty confirm should do nothing, got %+v", got)
	}

	// Creatable picker with non-matching query leaves insert on first enter,
	// then asks to create on normal confirm or clicking the create row.
	p, press := open(Ask{Title: "Tasks", Items: []Item{{ID: "t1", Label: "One"}}, Insert: true, CreateKinds: []string{"task"}})
	for _, r := range "new item" {
		p.Do(page.Type{Rune: r}, nil)
	}
	if got := press("insert", nil, "enter"); got != nil || p.Facts(nil).Editing {
		t.Fatalf("insert enter should only exit filter, got %+v editing=%v", got, p.Facts(nil).Editing)
	}
	wantAsk := []page.Effect{page.Result{Value: Create{Query: "new item", Kinds: []string{"task"}, Insert: false, AskFirst: true}}}
	if got := press("normal", nil, "enter"); !reflect.DeepEqual(got, wantAsk) {
		t.Fatalf("normal confirm on missing creatable item gave %+v, want %+v", got, wantAsk)
	}
	if got := p.Do(page.Click{Kind: "create_missing", ID: "new item"}, nil); !reflect.DeepEqual(got, wantAsk) {
		t.Fatalf("clicking create_missing gave %+v, want %+v", got, wantAsk)
	}
	press("normal", nil, "i")
	want := []page.Effect{page.Result{Value: Create{Query: "new item", Kinds: []string{"task"}, Insert: true}}}
	if got := press("insert", nil, "ctrl+s"); !reflect.DeepEqual(got, want) {
		t.Fatalf("ctrl+s gave %+v", got)
	}
}

func TestReadlineWrapAroundAndSelectClamp(t *testing.T) {
	items := []Item{
		{ID: "i0", Label: "Zero"},
		{ID: "i1", Label: "One"},
		{ID: "i2", Label: "Two"},
		{ID: "i3", Label: "Three"},
	}
	s := snap{mode: "fuzzy"}
	p, _ := open(Ask{Title: "Pick", Items: items, Insert: true})

	// ctrl+p at index 0 wraps to bottom (n-1)
	p.Do(page.Edit{Op: "previous"}, s)
	if got := p.Facts(s).Cursor.At; got != 3 {
		t.Fatalf("ctrl+p from 0 = %d, want 3", got)
	}
	// ctrl+n at n-1 wraps to 0
	p.Do(page.Edit{Op: "next"}, s)
	if got := p.Facts(s).Cursor.At; got != 0 {
		t.Fatalf("ctrl+n from 3 = %d, want 0", got)
	}

	// ui.readline_wrap=false disables wrapping
	noWrap := snap{mode: "fuzzy", flags: map[string]bool{"ui.readline_wrap": false}}
	p.Do(page.Edit{Op: "previous"}, noWrap)
	if got := p.Facts(noWrap).Cursor.At; got != 0 {
		t.Fatalf("ctrl+p with wrap disabled = %d, want 0", got)
	}

	// page.Select always clamps
	p.Do(page.Select{Index: 99}, s)
	if got := p.Facts(s).Cursor.At; got != 3 {
		t.Fatalf("Select(99) = %d, want 3", got)
	}
	p.Do(page.Select{Index: -5}, s)
	if got := p.Facts(s).Cursor.At; got != 0 {
		t.Fatalf("Select(-5) = %d, want 0", got)
	}

	// Empty filtered list stays inert
	empty, _ := open(Ask{Title: "Empty", Items: nil, Insert: true})
	empty.Do(page.Edit{Op: "previous"}, s)
	empty.Do(page.Edit{Op: "next"}, s)
	if c := empty.Facts(s).Cursor; c.At != 0 || c.Size != 0 || !c.HasViewport {
		t.Fatalf("empty cursor = %+v", c)
	}
}

func TestViewportPersistsAcrossScrollAndDraw(t *testing.T) {
	items := make([]Item, 20)
	for i := range items {
		items[i] = Item{ID: fmt.Sprintf("id-%02d", i), Label: fmt.Sprintf("Item %02d", i)}
	}
	s := snap{mode: "fuzzy"}
	p, _ := open(Ask{Title: "Pick", Items: items, Insert: true})

	// Box 60x16 -> titleH=1, previewH=4 -> visibleRows = 16 - 5 - 1 - 4 = 6
	p.Do(page.Settle{W: 60, H: 16}, s)
	c := p.Facts(s).Cursor
	if !c.HasViewport || c.ViewTop != 0 || c.ViewBottom != 5 {
		t.Fatalf("initial viewport = [%d,%d] has=%v, want [0,5]", c.ViewTop, c.ViewBottom, c.HasViewport)
	}

	// Scroll to bottom -> viewport [14, 19]
	p.Do(page.Select{Index: 19}, s)
	c = p.Facts(s).Cursor
	if c.ViewTop != 14 || c.ViewBottom != 19 {
		t.Fatalf("scrolled viewport = [%d,%d], want [14,19]", c.ViewTop, c.ViewBottom)
	}

	// Jump to ViewTop (H motion) -> viewport must stay [14, 19], and Draw renders Item 14 at top!
	p.Do(page.Select{Index: c.ViewTop}, s)
	c = p.Facts(s).Cursor
	if c.At != 14 || c.ViewTop != 14 || c.ViewBottom != 19 {
		t.Fatalf("after H viewport = at:%d [%d,%d], want at:14 [14,19]", c.At, c.ViewTop, c.ViewBottom)
	}
	sc := render.NewScreen(60, 16)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 60, H: 16}, Palette: render.DefaultPalette(), Live: true}, s)
	var rowText strings.Builder
	for x := range 60 {
		rowText.WriteRune(max(' ', sc.CellAt(x, 4).Rune))
	}
	if !strings.Contains(rowText.String(), "Item 14") {
		t.Fatalf("top visible row after H must render Item 14, got %q", rowText.String())
	}
}

func TestClickMovesCursorAndDoubleClickConfirms(t *testing.T) {
	items := []Item{
		{ID: "i0", Label: "Alpha"},
		{ID: "i1", Label: "Beta"},
		{ID: "i2", Label: "Gamma"},
	}
	s := snap{mode: "fuzzy"}
	p, _ := open(Ask{Title: "Pick", Items: items, Insert: true})
	p.Do(page.Settle{W: 60, H: 18}, s)

	sc := render.NewScreen(60, 18)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 60, H: 18}, Palette: render.DefaultPalette(), Live: true}, s)

	// Locate registered modal item hit zones for all 3 rows.
	hitsByIdx := map[int]render.HitZone{}
	for y := 0; y < 18; y++ {
		for x := 0; x < 60; x++ {
			for _, z := range sc.HitsAt(x, y) {
				if z.Scope == "modal" && z.Kind == "item" {
					hitsByIdx[z.Index] = z
				}
			}
		}
	}
	if len(hitsByIdx) != 3 {
		t.Fatalf("expected 3 modal item hit zones, got %d (%+v)", len(hitsByIdx), hitsByIdx)
	}
	if hitsByIdx[2].ID != "i2" {
		t.Fatalf("hit[2].ID = %q, want i2", hitsByIdx[2].ID)
	}

	// Single click moves cursor without confirming.
	eff := p.Do(page.Click{Kind: "item", ID: "i2", Index: 2, Double: false}, s)
	if eff != nil {
		t.Fatalf("single click should not emit effects, got %+v", eff)
	}
	if got := p.Facts(s).Cursor.At; got != 2 {
		t.Fatalf("cursor after single click = %d, want 2", got)
	}

	// Double click moves cursor and confirms item 1.
	eff = p.Do(page.Click{Kind: "item", ID: "i1", Index: 1, Double: true}, s)
	want := []page.Effect{page.Result{Value: Picked{Item: items[1]}}}
	if !reflect.DeepEqual(eff, want) {
		t.Fatalf("double click effects = %+v, want %+v", eff, want)
	}
	if got := p.Facts(s).Cursor.At; got != 1 {
		t.Fatalf("cursor after double click = %d, want 1", got)
	}
}

func TestRowKeysActInNormalAndTypeInInsert(t *testing.T) {
	rows := []Item{{ID: "a", Label: "Apple"}, {ID: "b", Label: "Pear"}, {ID: "c", Label: "Plum"}}
	p, press := open(Ask{
		Title: "Fruit", Items: rows, RowKeys: []RowKey{{Key: "p", Label: "pick", Name: "pick"}},
		Reload: func() []Item { return []Item{{ID: "c", Label: "Plum", Badge: "new"}, rows[0], rows[1]} },
	})
	s := snap{mode: "substring"}

	press("normal", s, "/")
	if got := press("insert", s, "p"); got != nil {
		t.Fatalf("p in INSERT gave %+v, want it left to typing", got)
	}
	p.Do(page.Type{Rune: 'p'}, s)
	press("insert", s, "esc")
	p.Do(page.Select{Index: 1}, s) // Pear and Plum start with p, Apple comes last
	want := []page.Effect{page.Result{Value: RowKeyed{Item: rows[2], Name: "pick"}}}
	if got := press("normal", s, "p"); !reflect.DeepEqual(got, want) {
		t.Fatalf("p in NORMAL gave %+v, want %+v", got, want)
	}

	p.Do(Refresh(), s)
	got := p.Filtered(s)
	if len(got) != 3 || got[1].Badge != "new" || p.Facts(s).Cursor.At != 1 {
		t.Fatalf("after refresh rows = %+v at %d, want the same order and cursor", got, p.Facts(s).Cursor.At)
	}
}

func TestEnteringFilterPutsCaretAtEndForEveryKey(t *testing.T) {
	items := []Item{{ID: "a", Label: "Alpha"}, {ID: "b", Label: "Beta"}}
	s := snap{mode: "fuzzy"}
	for _, key := range []string{"i", "a", "A", "/"} {
		for _, leave := range []string{"esc", "enter"} {
			p, press := open(Ask{Title: "Pick", Items: items, Insert: true})
			for _, r := range "alp" {
				p.Do(page.Type{Rune: r}, s)
			}
			press("insert", s, leave)
			if p.Facts(s).Editing {
				t.Fatalf("leave=%s: expected normal mode", leave)
			}
			press("normal", s, key)
			f := p.Facts(s)
			if !f.Editing || f.Caret != len("alp") {
				t.Fatalf("leave=%s key=%s: editing=%v caret=%d, want true and %d", leave, key, f.Editing, f.Caret, len("alp"))
			}
			p.Do(page.Type{Rune: 'h'}, s)
			if got := p.Facts(s).EditText; got != "alph" {
				t.Fatalf("leave=%s key=%s: typing after re-enter gave %q, want %q", leave, key, got, "alph")
			}
		}
	}
}

func TestTheWheelScrollsPastTheLastItem(t *testing.T) {
	items := make([]Item, 20)
	for i := range items {
		items[i] = Item{ID: fmt.Sprintf("id-%02d", i), Label: fmt.Sprintf("Item %02d", i)}
	}
	s := snap{mode: "fuzzy"}
	p, _ := open(Ask{Title: "Pick", Items: items})
	p.Do(page.Settle{W: 60, H: 16, Scrolloff: 2}, s) // 6 rows
	p.Do(page.Select{Index: 19}, s)
	p.Do(page.Wheel{Delta: 30}, s)
	if c := p.Facts(s).Cursor; c.At != 19 || c.ViewTop != 17 {
		t.Fatalf("past the end: at %d, first %d, want 19 and 17", c.At, c.ViewTop)
	}
}

func TestPickerStatusBadgesAlignAndDimInactiveRows(t *testing.T) {
	items := []Item{
		{ID: "p1", Label: "Live Needs Input", Badge: "? needs_input", Color: "orange"},
		{ID: "p2", Label: "Live Running", Badge: "● running", Color: "amber"},
		{ID: "p3", Label: "Old Exited Pane", Badge: "■ exited", Color: "zinc", Dim: true},
	}
	s := snap{mode: "fuzzy"}
	p, _ := open(Ask{Title: "ID", Items: items, Insert: true})
	p.Do(page.Settle{W: 80, H: 16}, s)

	sc := render.NewScreen(80, 16)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 80, H: 16}, Palette: pal, Live: true}, s)

	rowLine := func(y int) string {
		var b strings.Builder
		for x := range 80 {
			b.WriteRune(max(' ', sc.CellAt(x, y).Rune))
		}
		return b.String()
	}
	r0, r1, r2 := rowLine(4), rowLine(5), rowLine(6)
	idx0 := strings.Index(r0, "Live Needs Input")
	idx1 := strings.Index(r1, "Live Running")
	idx2 := strings.Index(r2, "Old Exited Pane")
	if idx0 < 0 || idx1 < 0 || idx2 < 0 {
		t.Fatalf("missing labels in rows:\n%s\n%s\n%s", r0, r1, r2)
	}
	if idx0 != idx1 || idx1 != idx2 {
		t.Fatalf("labels must align behind max badge width: idx0=%d idx1=%d idx2=%d", idx0, idx1, idx2)
	}

	// Unfocused dim row uses muted foreground; focused row keeps pal.Text.
	if got := sc.CellAt(idx2, 6).FG; got != pal.Muted {
		t.Fatalf("unfocused dim row label FG = %v, want pal.Muted (%v)", got, pal.Muted)
	}
	if got := sc.CellAt(idx0, 4).FG; got != pal.Text {
		t.Fatalf("focused row label FG = %v, want pal.Text (%v)", got, pal.Text)
	}

	// Filtering by status text matches Badge.
	for _, r := range "running" {
		p.Do(page.Type{Rune: r}, s)
	}
	got := p.Filtered(s)
	if len(got) != 1 || got[0].ID != "p2" {
		t.Fatalf("filtering by status 'running' got %+v, want p2", got)
	}
}
