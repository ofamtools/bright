package focus

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// Each release of a held callback models one completed background read.
// There is no timing dependency between submitting a read and consuming it.
type heldProjection struct {
	countedData
	run      func(page.Snapshot)
	revision string
}

func (s *heldProjection) BackgroundProjection(run func(page.Snapshot)) bool {
	if s.run != nil {
		panic("overlapping Focus reads")
	}
	s.run = run
	return true
}

func (s *heldProjection) ProjectionRevision() string { return s.revision }
func (s *heldProjection) Dots(domain.Record) ([]domain.DotSpec, render.DotRenderOptions) {
	panic("dot projection on the UI")
}

func TestProjectionSwapsOnlyBetweenPictures(t *testing.T) {
	s := &heldProjection{countedData: countedData{&pagingData{data: data{records: []domain.Record{
		rec("setting", "ui.focus_page_size", props{"value": 2}),
		rec("document", "one", nil), rec("document", "two", nil), rec("document", "three", nil),
	}}}, map[string]int64{}}}
	p := newPage()
	size := page.Settle{W: 80, H: 24}
	finish := func() {
		t.Helper()
		if s.run == nil {
			t.Fatal("expected projection")
		}
		run := s.run
		s.run = nil
		run(s.countedData)
	}
	check := func(id string) {
		t.Helper()
		if got := p.Facts(s).Focused.ID; got != id {
			t.Fatalf("focused %q, want %q", got, id)
		}
	}
	p.Do(size, s)
	check("")
	if s.scans != 0 {
		t.Fatal("projection ran on caller")
	}
	finish()
	p.Do(size, s)
	p.Do(page.Select{Index: 1}, s)
	check("two")
	s.nouns["unrelated"]++
	p.Draw(page.Canvas{Screen: render.NewScreen(80, 24), Area: render.Rect{W: 80, H: 24}, Palette: render.DefaultPalette(), Live: true}, s)
	if s.run != nil {
		t.Fatal("unrelated noun expired projection")
	}
	s.revision = "seen"
	check("two")
	finish()
	p.Do(size, s)
	check("two")
	p.Do(page.Command{Name: "pager", N: 1}, s)
	finish()
	check("two")
	expect(t, do(p, s, "open"), page.Open{Ref: s.records[2].Ref()})
	p.Do(size, s)
	check("three")
	s.query = "two"
	check("three")
	finish()
	s.query = "one"
	p.Do(size, s)
	check("three")
	finish()
	p.Do(size, s)
	check("one")
}
