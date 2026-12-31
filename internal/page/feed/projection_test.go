package feed

import (
	"iter"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

type feedWindow struct {
	fakeSnap
	version int64
	run     func(page.Snapshot)
}

func (s *feedWindow) NounVersion(...string) int64 { return s.version }
func (s *feedWindow) BackgroundEnabled() bool     { return s.version != 0 }
func (s *feedWindow) ProjectionRevision() string  { return "" }
func (s *feedWindow) BackgroundProjection(run func(page.Snapshot)) bool {
	if s.run != nil {
		panic("duplicate projection")
	}
	s.run = run
	return true
}
func (s *feedWindow) Records(kind string) iter.Seq[domain.Record] {
	if s.BackgroundEnabled() && (kind == "turn" || kind == "document") {
		panic("scan on UI")
	}
	return s.fakeSnap.Records(kind)
}

func TestFeedProjectsOnlyBetweenFrames(t *testing.T) {
	s := &feedWindow{version: 1}
	spec, _ := Specs(nil)
	p := spec.New().(*Page)
	finish := func(id string) {
		t.Helper()
		if s.run == nil {
			t.Fatal("missing projection")
		}
		run := s.run
		s.run = nil
		run(&feedWindow{fakeSnap: fakeSnap{records: map[string][]domain.Record{
			"turn":     {{Kind: "turn", ID: id}},
			"document": {{Kind: "document", ID: id}},
		}}})
	}
	p.refreshProjection(s)
	s.version++
	p.refreshProjection(s)
	finish("one")
	if len(p.filteredTurns(s)) != 0 {
		t.Fatal("worker changed the active picture")
	}
	p.refreshProjection(s)
	if rows := p.filteredTurns(s); len(rows) != 1 || rows[0].ID != "one" {
		t.Fatal("write starved the pending reading")
	}
	finish("two")
	p.refreshProjection(s)
	if rows := p.filteredTurns(s); len(rows) != 1 || rows[0].ID != "two" {
		t.Fatal("did not catch up")
	}
	if rows := p.signalRecords(s); len(rows) != 1 || rows[0].ID != "two" {
		t.Fatal("signal projection did not catch up")
	}
	if s.run != nil {
		t.Fatal("unchanged frame restarted projection")
	}
}
