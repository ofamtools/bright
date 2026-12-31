package pages

import (
	"iter"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type snapshot struct {
	page.Snapshot
	records  []domain.Record
	settings map[string]string
}

func (snapshot) Epoch() int64                      { return 1 }
func (snapshot) Version() int64                    { return 1 }
func (snapshot) Now() time.Time                    { return time.Unix(3000, 0) }
func (snapshot) Flag(_ string, fallback bool) bool { return fallback }
func (snapshot) FilterMode(string) domain.FilterModeSpec {
	return domain.FilterModeSpec{MatchType: "substring"}
}
func (s snapshot) Records(kind string) iter.Seq[domain.Record] {
	if kind != "page" {
		panic(kind)
	}
	return slices.Values(s.records)
}
func (s snapshot) Record(ref domain.Ref) (domain.Record, bool) {
	v, ok := s.settings[ref.ID]
	return domain.Record{Kind: ref.Kind, ID: ref.ID, Props: map[string]any{"value": v}}, ok
}
func inventory() snapshot {
	return snapshot{settings: map[string]string{domain.HiddenPagesSetting: "focus"}, records: []domain.Record{
		{Kind: "page", ID: "a", UpdatedAt: time.Unix(1, 0), Props: map[string]any{"title": "Voyage", "pinned": true, "body": "nautilus", "unread": true}},
		{Kind: "page", ID: "b", UpdatedAt: time.Unix(2, 0), Props: map[string]any{"title": "Island", "hidden": true}},
	}}
}

func TestInventorySearchSortAndActions(t *testing.T) {
	s := inventory()
	p := Spec().New()
	p.Do(page.Settle{W: 120, H: 30}, s)
	if f := p.Facts(s); f.Focused.ID != "a" || f.Cursor.Columns != 2 {
		t.Fatal(f)
	}
	p.Do(page.Click{Kind: "pages.facet", Index: 1}, s)
	p.Do(page.Command{Name: "sort"}, s)
	p.Do(page.Select{}, s)
	if f := p.Facts(s); f.Focused.ID != "b" || f.Cursor.Size != 2 {
		t.Fatal(f)
	}
	effects := p.Do(page.Click{Kind: "pages.action", ID: "hide"}, s)
	if e := effects[0].(page.Run); e.Action != "page.show" || e.Args["page"] != "page:b" {
		t.Fatal(e)
	}
	for _, q := range []string{"nautilus", "pinned", "unread"} {
		p.Do(page.Search{Op: "clear"}, s)
		p.Do(page.Search{Paste: q}, s)
		if f := p.Facts(s); f.Cursor.Size != 1 || f.Focused.ID != "a" {
			t.Fatal(q, f)
		}
	}
	if e := p.Do(page.Command{Name: "edit"}, s)[0].(page.Form); e.Record.ID != "a" {
		t.Fatal(e)
	}
	if e := p.Do(page.Command{Name: "pin"}, s)[0].(page.Run); e.Action != "page.unpin" {
		t.Fatal(e)
	}
	p.Do(page.Search{Op: "clear"}, s)
	p.Do(page.Click{Kind: "pages.facet", Index: 5}, s)
	if f := p.Facts(s); f.Cursor.Size != 2 {
		t.Fatal(f)
	}
	p.Do(page.Select{Index: 1}, s)
	if e := p.Do(page.Command{Name: "hide"}, s)[0].(page.Run); e.Action != "page.show" || e.Args["page"] != "focus" {
		t.Fatal(e)
	}
}

func TestCardAndCompactTargets(t *testing.T) {
	for _, mode := range []string{"cards", "compact"} {
		s := inventory()
		s.settings[domain.PagesViewModeSetting] = mode
		p := Spec().New()
		p.Do(page.Settle{W: 156, H: 30}, s)
		sc := render.NewScreen(156, 30)
		pal := render.DefaultPalette()
		sc.BeginFrame(pal.Bg)
		p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 156, H: 30}, Palette: pal, Live: true}, s)
		for _, id := range []string{"pin", "open", "hide", "edit", "sort"} {
			if _, ok := sc.FindHit("page", "pages.action", id, 0); !ok {
				t.Fatal(mode, id)
			}
		}
		if h, ok := sc.FindHit("page", "pages.card", "page:a", 0); !ok || (h.Rect.H == 1) != (mode == "compact") {
			t.Fatal(mode, h)
		}
		p.Do(page.Command{Name: "down"}, s)
		if c := p.Facts(s).Cursor; c.At != c.Columns {
			t.Fatal(c)
		}
	}
}
