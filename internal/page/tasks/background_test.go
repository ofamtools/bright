package tasks

import (
	"maps"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Hold the work until the test releases it, without sleeps or scheduler races.
type heldTaskRead struct {
	*fakeSnap
	run func()
}

func (s *heldTaskRead) ProjectsInBackground() bool { return true }
func (s *heldTaskRead) ProjectionRevision() string { return "live" }
func (s *heldTaskRead) BackgroundProjection(read func(page.Snapshot)) bool {
	frozen := *s.fakeSnap
	frozen.records = maps.Clone(s.records)
	s.run = func() {
		s.run = nil
		read(&frozen)
	}
	return true
}

func TestTasksSwapCompletedProjectionAtSettle(t *testing.T) {
	s := &heldTaskRead{fakeSnap: newFakeSnap()}
	s.records["task"] = []domain.Record{task("one", "todo"), task("two", "todo")}
	full, _ := Specs()
	p := full.New()
	settle := func() { p.Do(page.Settle{W: s.w, H: s.h}, s) }
	settle()
	if s.run == nil || s.reads != 0 {
		t.Fatal("hub should be deferred")
	}
	s.run()
	settle()
	p.Do(page.Select{Index: 1}, s)
	settle()
	s.records["task"] = append([]domain.Record{task("new", "todo")}, s.records["task"]...)
	s.version++
	settle()
	check := func(count, at int) {
		t.Helper()
		f := p.Facts(s)
		if f.Cursor.Size != count || f.Cursor.At != at || f.Focused.ID != "two" {
			t.Fatalf("got size %d, at %d, focused %q", f.Cursor.Size, f.Cursor.At, f.Focused.ID)
		}
	}
	check(2, 1)
	s.run()
	check(2, 1)
	settle()
	check(3, 2)
	if s.run != nil || s.reads != 0 {
		t.Fatal("unchanged projection restarted or scanned turns on the foreground")
	}
}
