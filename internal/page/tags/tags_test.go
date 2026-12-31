package tags

import (
	"encoding/json"
	"iter"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

type snap struct {
	page.Snapshot
	records []domain.Record
	schemas []domain.NounSchema
	uses    map[string]int
}

func (snap) Flag(_ string, fallback bool) bool { return fallback }

func (s snap) Epoch() int64                            { return 1 }
func (s snap) Version() int64                          { return 1 }
func (s snap) FilterMode(string) domain.FilterModeSpec { return domain.FilterModeSpec{ID: "all"} }
func (s snap) Schemas() []domain.NounSchema            { return s.schemas }
func (s snap) TagsInUse() map[string]int               { return s.uses }
func (s snap) Label(ref domain.Ref) string             { return ref.ID }
func (s snap) Style(string) (string, string)           { return "#", "pink" }
func (s snap) Records(kind string) iter.Seq[domain.Record] {
	return func(yield func(domain.Record) bool) {
		for _, r := range s.records {
			if r.Kind == kind && !yield(r) {
				return
			}
		}
	}
}

func plainText(sc *render.Screen) string {
	w, h := sc.Size()
	var b strings.Builder
	for y := range h {
		for x := range w {
			r := sc.CellAt(x, y).Rune
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestTagsDeclarativeNavigationClickAndResume(t *testing.T) {
	s := snap{
		records: []domain.Record{
			{Kind: "tag", ID: "tag-alpha", Props: map[string]any{"name": "alpha", "description": "First tag", "color": "cyan", domain.TagStrip: true}},
			{Kind: "tag", ID: "tag-beta", Props: map[string]any{"name": "beta", "description": "Second tag", "color": "amber"}},
		},
		schemas: []domain.NounSchema{
			{Kind: "tag", Plural: "Tags", Properties: []domain.PropertySpec{
				{Name: "name", Label: "Name", Type: domain.PropString},
				{Name: "description", Label: "Description", Type: domain.PropString},
				{Name: domain.TagStrip, Label: "Leaves the Text", Type: domain.PropBool},
			}},
			{Kind: "task", Plural: "Tasks", Properties: []domain.PropertySpec{
				{Name: "priority", Label: "Priority", Type: domain.PropString},
			}},
		},
		uses: map[string]int{"alpha": 3, "beta": 1},
	}

	p := Spec().New()
	p.Do(page.Settle{W: 110, H: 24}, s)
	pal := render.DefaultPalette()
	sc := render.NewScreen(110, 24)
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 110, H: 24}, Palette: pal, Live: true}, s)
	txt := plainText(sc)

	for _, want := range []string{"Tags", "2 tags", "#alpha", "#beta", "The tag itself", "Every noun", "Tasks", "First tag", "Leaves the Text"} {
		if !strings.Contains(txt, want) {
			t.Errorf("missing %q in tags render:\n%s", want, txt)
		}
	}

	// Clicking beta tag selects it; enter moves to fields; tab cycles parts.
	var betaHit render.HitZone
	for y := range 24 {
		if hz, ok := sc.HitAt(5, y); ok && hz.Kind == "tag" && hz.ID == "beta" {
			betaHit = hz
			break
		}
	}
	if betaHit.Kind != "tag" {
		t.Fatalf("missing tag hit zone for beta")
	}
	p.Do(page.Click{Kind: betaHit.Kind, ID: betaHit.ID, Index: betaHit.Index}, s)
	if f := p.Facts(s); f.Focused.ID != "tag-beta" {
		t.Fatalf("after clicking beta got focused=%q", f.Focused.ID)
	}

	p.Do(page.Command{Name: "open"}, s)
	p.Do(page.Command{Name: "part", N: 1}, s)
	if f := p.Facts(s); f.Extra["side"] != sideFields || f.Extra["part"] != "fills_in:*" {
		t.Fatalf("after open+tab got extra=%+v", f.Extra)
	} else if f.Guards["side"] != sideFields || f.Extra["nestedNav"] != "true" { // space, x and esc need them
		t.Fatalf("after open+tab got guards=%v extra=%v", f.Guards, f.Extra)
	}

	raw, err := json.Marshal(p.(page.Keeper).Keep(s))
	if err != nil {
		t.Fatal(err)
	}
	p2 := Spec().New()
	p2.Do(page.Settle{W: 110, H: 24}, s)
	p2.(page.Keeper).Resume(raw, s)
	if f := p2.Facts(s); f.Focused.ID != "tag-beta" || f.Extra["side"] != sideFields || f.Extra["part"] != "fills_in:*" {
		t.Fatalf("after Resume got focused=%q extra=%+v", f.Focused.ID, f.Extra)
	}
}

func TestResumeWithoutTheKeptTagShowsItsNeighbour(t *testing.T) {
	tag := func(name, about string) domain.Record {
		return domain.Record{Kind: "tag", ID: "tag-" + name, Props: map[string]any{"name": name, "description": about}}
	}
	s := snap{
		records: []domain.Record{tag("alpha", "First tag"), tag("beta", "Second tag"), tag("gamma", "Third tag")},
		schemas: []domain.NounSchema{{Kind: "tag", Plural: "Tags", Properties: []domain.PropertySpec{
			{Name: "name", Label: "Name", Type: domain.PropString},
			{Name: "description", Label: "Description", Type: domain.PropString},
		}}},
	}
	before := Spec().New()
	before.Do(page.Settle{W: 110, H: 24}, s)
	before.Do(page.Select{Index: 1}, s)
	raw, err := json.Marshal(before.(page.Keeper).Keep(s))
	if err != nil {
		t.Fatal(err)
	}

	s.records = []domain.Record{s.records[0], s.records[2]}
	after := Spec().New().(*Page)
	after.Resume(raw, s)
	after.Do(page.Settle{W: 110, H: 24}, s)
	if f := after.Facts(s); f.Focused.ID != "tag-gamma" {
		t.Fatalf("the cursor is on %q, want the neighbour tag-gamma", f.Focused.ID)
	}
	sc := render.NewScreen(110, 24)
	after.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 110, H: 24}, Palette: render.DefaultPalette(), Live: true}, s)
	var right strings.Builder
	for _, line := range strings.Split(strings.TrimSuffix(plainText(sc), "\n"), "\n") {
		right.WriteString(string([]rune(line)[43:]) + "\n")
	}
	if got := right.String(); !strings.Contains(got, "Third tag") || strings.Contains(got, "First tag") || strings.Contains(got, "alpha") {
		t.Fatalf("the right side does not show the neighbour:\n%s", got)
	}
}
