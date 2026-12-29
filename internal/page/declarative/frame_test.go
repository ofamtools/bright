package declarative_test

import (
	"fmt"
	"iter"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/onerelease"
	"ofam.dev/mabuchii/internal/page/releases"
	"ofam.dev/mabuchii/internal/render"
)

var now = time.Date(2026, 12, 26, 15, 0, 0, 0, time.Local)

// store has 90 releases, each with two branches.
type store struct {
	page.Snapshot
	recs map[string][]domain.Record
}

func (d store) Now() time.Time                              { return now }
func (d store) Epoch() int64                                { return 1 }
func (d store) Version() int64                              { return 1 }
func (d store) Search() string                              { return "" }
func (d store) Flag(string, bool) bool                      { return true }
func (d store) Starred(domain.Record) bool                  { return false }
func (d store) PaneAlive(string) bool                       { return false }
func (d store) Schemas() []domain.NounSchema                { return nil }
func (d store) Run(domain.Record) page.RunInfo              { return page.RunInfo{} }
func (d store) Records(kind string) iter.Seq[domain.Record] { return slices.Values(d.recs[kind]) }
func (d store) Find(kind, _ string) []domain.Record         { return d.recs[kind] }
func (d store) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), "")
}
func (d store) Record(ref domain.Ref) (domain.Record, bool) {
	for _, r := range d.recs[ref.Kind] {
		if r.ID == ref.ID {
			return r, true
		}
	}
	return domain.Record{}, false
}

func ninety() store {
	d := store{recs: map[string][]domain.Record{}}
	add := func(kind, id string, at time.Time, props map[string]any) {
		d.recs[kind] = append(d.recs[kind], domain.Record{Kind: kind, ID: id, Props: props, CreatedAt: at, UpdatedAt: at})
	}
	add("repo", "one", now, map[string]any{"title": "first-repo"})
	for n := range 90 {
		id, at := fmt.Sprintf("v1.%d.0", 90-n), now.Add(-time.Duration(n)*time.Minute)
		add("release", id, at, map[string]any{"version": id, "summary": fmt.Sprintf("What number %d brought to everybody", n), "state": "out", "tries": 1, "repoId": "one", "madeBy": "queue", "releasedAt": at.Format(time.RFC3339)})
		for part := range 2 {
			add("release_part", fmt.Sprintf("%s-%d", id, part), at, map[string]any{"title": fmt.Sprintf("Branch %d", part), "releaseId": id, "try": 1, "outcome": "went_out"})
		}
	}
	return d
}

// BenchmarkFrame settles and draws a page at 200x60, as the shell does for each picture: still as it was, and
// after a step to another row.
func BenchmarkFrame(b *testing.B) {
	d := ninety()
	area := render.Rect{W: 200, H: 60}
	for name, spec := range map[string]page.Spec{"releases": releases.Spec(), "onerelease": onerelease.Spec()} {
		p := spec.New()
		p.Do(page.Settle{W: area.W, H: area.H, Scrolloff: 3}, d)
		p.Do(page.Reveal{Record: d.recs["release"][0]}, d)
		scr := render.NewScreen(area.W, area.H)
		for _, by := range []int{0, 1} {
			b.Run(fmt.Sprintf("%s/step%d", name, by), func(b *testing.B) {
				b.ReportAllocs()
				for n := range b.N {
					if by > 0 {
						p.Do(page.Wheel{Delta: 1 - n/40%2*2}, d)
					}
					p.Do(page.Settle{W: area.W, H: area.H, Scrolloff: 3}, d)
					scr.BeginFrame(0)
					p.Draw(page.Canvas{Screen: scr, Area: area, Palette: render.DefaultPalette(), Live: true}, d)
				}
			})
		}
	}
}
