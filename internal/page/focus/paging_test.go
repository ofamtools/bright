package focus

import (
	"encoding/json"
	"iter"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func (d data) Version() int64 { return int64(len(d.records)) }
func (d data) Search() string { return "" }
func (d data) FilterMode(string) domain.FilterModeSpec {
	return domain.FilterModeSpec{ID: "substring", MatchType: "substring"}
}

type pagingData struct {
	data
	query string
	scans int
}

func (d *pagingData) Search() string { return d.query }
func (d *pagingData) Records(kind string) iter.Seq[domain.Record] {
	if kind == "document" {
		d.scans++
	}
	return d.data.Records(kind)
}

func TestFocusPagesReuseMatchesAndRestoreSelection(t *testing.T) {
	s := &pagingData{data: data{records: []domain.Record{
		rec("setting", "ui.focus_page_size", props{"value": 2}),
		rec("document", "red one", nil), rec("document", "blue", nil), rec("document", "red two", nil),
		rec("document", "green", nil), rec("document", "red three", nil),
	}}}
	p := newPage()
	check := func(id string, n int) {
		t.Helper()
		f := p.Facts(s)
		if f.Focused.ID != id || f.Cursor.Size != n {
			t.Fatalf("page %s has %d rows at %q, want %d at %q", p.indicator(), f.Cursor.Size, f.Focused.ID, n, id)
		}
	}
	check("red one", 2)
	c := page.Canvas{Screen: render.NewScreen(80, 24), Area: render.Rect{W: 80, H: 24}, Palette: render.DefaultPalette(), Live: true}
	for range 2 {
		p.Do(page.Settle{W: 80, H: 24}, s)
		p.Draw(c, s)
		check("red one", 2)
	}
	p.Do(page.Command{Name: "pager", N: 1}, s)
	check("red two", 2)
	p.Do(page.Show{Record: s.records[5]}, s)
	check("red three", 1)
	if s.scans != 1 || p.indicator() != "Page 3/3 · 5 items" {
		t.Fatalf("document scans %d, indicator %s", s.scans, p.indicator())
	}
	raw, err := json.Marshal(p.Keep(s))
	if err != nil {
		t.Fatal(err)
	}
	p.Do(page.Click{Kind: "action", ID: "previous"}, s)
	check("red two", 2)
	p.Resume(raw, s)
	check("red three", 1)
	s.query = "red"
	check("red one", 2)
	p.Do(page.Command{Name: "pager", Arg: "2"}, s)
	check("red three", 1)
	do(p, s, "filter")
	check("red one", 2)
	s.records[0].Props["value"] = 0
	check("red one", 3)
	s.query = "absent"
	check("", 0)
	if p.Facts(s).Extra["welcome"] != "" {
		t.Fatal("search miss must not show welcome")
	}
}

// countedData counts by noun, as the app does.
type countedData struct {
	*pagingData
	nouns map[string]int64
}

func (d countedData) NounVersion(kinds ...string) (n int64) {
	for _, kind := range kinds {
		n += d.nouns[kind]
	}
	return n
}

func TestOtherNounsDoNotExpireFocus(t *testing.T) {
	s := countedData{&pagingData{data: data{records: []domain.Record{rec("document", "red", nil)}}}, map[string]int64{}}
	p := newPage()
	p.Facts(s)
	for i := range 5 {
		s.records = append(s.records, rec("turn", "u"+string(rune('1'+i)), props{"prompt": "go"}))
	}
	s.nouns["turn"]++ // new prompts show in the list
	p.Facts(s)
	scans := s.scans
	s.records[5] = rec("turn", "u5", props{"prompt": "go", "response": "more"})
	s.records = append(s.records, rec("setting", "sidebar.width", props{"value": 30}))
	s.nouns["turn"]++
	s.nouns["setting"]++
	if p.Facts(s); scans != 2 || s.scans != scans {
		t.Errorf("%d scans, then %d: an old turn or another setting made the list again", scans, s.scans)
	}
	s.nouns["document"]++
	if p.Facts(s); s.scans != scans+1 {
		t.Error("a document did not make the list again")
	}
}
