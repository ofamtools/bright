package app

import (
	"slices"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Hold the reader across a write and a UI refresh. Every lookup, including
// the ones normally made against Window.Latest, must see the original task.
func TestPageProjectionKeepsOnePublication(t *testing.T) {
	a, st := newRefCreateTestApp(t)
	ctx := t.Context()
	rec, err := st.Create(ctx, "task", "", map[string]any{"title": "before"})
	if err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	live := a.snapshot()
	if live.ProjectionRevision() != "" {
		t.Fatal("headless host scheduled a background read")
	}
	a.projecting = true
	before := page.Version(live, "task")
	wait := make(chan struct{})
	result := make(chan bool, 1)
	if !live.BackgroundProjection(func(s page.Snapshot) {
		<-wait
		got, ok := s.Record(rec.Ref())
		current, found := s.Current(rec.Ref())
		s.Dots(rec)
		s.ProjectMark(rec)
		s.Workspace("")
		s.FilterMode("*")
		s.MainSize()
		result <- ok && found && got.Title() == "before" && current.Title() == "before" &&
			page.Version(s, "task") == before && slices.ContainsFunc(s.TaskTree(), func(r domain.Record) bool { return r.ID == rec.ID && r.Title() == "before" })
	}) {
		t.Fatal("no projection started")
	}
	_, err = st.Patch(ctx, rec.Ref(), map[string]any{"title": "after"})
	a.refreshCacheIfNeeded()
	close(wait)
	if !<-result {
		t.Fatal("projection mixed the two publications")
	}
	if err != nil {
		t.Fatal(err)
	}
	if after, ok := live.Record(rec.Ref()); !ok || after.Title() != "after" || page.Version(live, "task") == before {
		t.Fatal("the window failed to advance")
	}
}
