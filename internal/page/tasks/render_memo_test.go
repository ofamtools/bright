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

// countedSnapshot counts by noun, as the app does.
type countedSnapshot struct {
	*taskReadSnapshot
	nouns map[string]int64
}

func (s *countedSnapshot) NounVersion(kinds ...string) (n int64) {
	for _, kind := range kinds {
		n += s.nouns[kind]
	}
	return n
}

func (s *countedSnapshot) Schemas() []domain.NounSchema {
	return []domain.NounSchema{{Kind: "task"}, {Kind: "turn"}, {Kind: "setting"}, {Kind: "lane"}, {Kind: "checklist"}}
}

// An agent that goes on writing, and a setting of another page, leave the list of tasks alone.
func TestOtherNounsDoNotExpireTheTasks(t *testing.T) {
	s := &countedSnapshot{&taskReadSnapshot{searchFakeSnap: &searchFakeSnap{fakeSnap: newFakeSnap()}}, map[string]int64{}}
	s.records["task"] = makeTreeRecords()
	turn := func(answer string) domain.Record {
		return rec("turn", "u1", map[string]any{"taskId": "root1", "prompt": "go", "response": answer})
	}
	s.records["turn"] = []domain.Record{turn("a")}
	full, _ := Specs()
	p := full.New()
	frame := func() { renderPageText(p, s, s.w, s.h); p.Facts(s) }
	frame()
	for _, tc := range []struct {
		noun   string
		reads  bool
		record domain.Record
	}{
		{"turn", false, turn("a longer answer")},
		{"setting", false, rec("setting", "sidebar.width", map[string]any{"value": 30})},
		{"setting", true, rec("setting", "ui.tasks_wrap", map[string]any{"value": false})},
		{"task", true, task("added", "todo")},
	} {
		before := s.taskReads
		if s.nouns[tc.noun]++; tc.noun == "turn" {
			s.records["turn"] = nil
		}
		s.records[tc.noun] = append(s.records[tc.noun], tc.record)
		if frame(); (s.taskReads > before) != tc.reads {
			t.Errorf("a write to %s read the tasks %d times, want any: %v", tc.record.Ref(), s.taskReads-before, tc.reads)
		}
	}
}
