package tasks

import (
	"iter"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Count the full list reads across a complete frame, including settling and both
// palettes. A cache shared only by Facts calls would still scan in Draw.
type taskReadSnapshot struct {
	*searchFakeSnap
	taskReads int
}

func (s *taskReadSnapshot) Records(kind string) iter.Seq[domain.Record] {
	if kind == "task" {
		s.taskReads++
	}
	return s.fakeSnap.Records(kind)
}

func TestSteadyTaskFrameReusesOutlineAndRefreshesOnChange(t *testing.T) {
	s := &taskReadSnapshot{searchFakeSnap: &searchFakeSnap{fakeSnap: newFakeSnap()}}
	s.records["task"] = makeTreeRecords()
	full, _ := Specs()
	p := full.New()
	frame := func() page.Facts {
		renderPageText(p, s, s.w, s.h)
		return p.Facts(s)
	}
	before := frame()
	reads := s.taskReads
	if got := frame(); got.Cursor.Size != before.Cursor.Size || s.taskReads != reads {
		t.Fatalf("unchanged frame read tasks %d more times, size %d", s.taskReads-reads, got.Cursor.Size)
	}
	p.Do(Fold("collapse", "root1"), s)
	if got := frame(); got.Cursor.Size != 3 {
		t.Fatalf("folded size %d", got.Cursor.Size)
	}
	s.search = "Stat"
	if got := frame(); got.Cursor.Size != 6 {
		t.Fatalf("search size %d", got.Cursor.Size)
	}
	s.records["task"] = append(s.records["task"], task("added", "todo"))
	s.version++
	if got := frame(); got.Cursor.Size != 7 {
		t.Fatalf("new snapshot size %d", got.Cursor.Size)
	}
}
