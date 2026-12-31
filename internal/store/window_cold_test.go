package store

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
)

var (
	coldDoc     = domain.Ref{Kind: "document", ID: "doc-1"}
	warmTask    = domain.Ref{Kind: "task", ID: "task-1"}
	oldTask     = domain.Ref{Kind: "task", ID: "task-old"}
	warmProject = domain.Ref{Kind: "project", ID: "project-1"}
)

// coldStore has three documents and an archived task. A window of it leaves out even that few.
func coldStore(t *testing.T) *Store {
	t.Helper()
	st := openStore(t, filepath.Join(t.TempDir(), "bright.db"))
	save(t, st, domain.Ref{Kind: "setting", ID: WindowLazyMinSetting}, map[string]any{"value": 0})
	save(t, st, warmProject, map[string]any{"title": "Project"})
	save(t, st, warmTask, map[string]any{"title": "Task"})
	save(t, st, oldTask, map[string]any{"title": "Old", "archived": true})
	for _, id := range []string{"doc-1", "doc-2", "doc-3"} {
		save(t, st, domain.Ref{Kind: "document", ID: id}, map[string]any{"title": id})
	}
	for _, to := range []domain.Ref{coldDoc, warmProject} {
		if _, err := st.Relate(t.Context(), warmTask, "about", to, nil); err != nil {
			t.Fatal(err)
		}
	}
	return st
}

func openWindow(t *testing.T, st *Store) *Window {
	t.Helper()
	w := st.NewWindow()
	if _, err := w.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	return w
}

// comes shows new frames until one has it.
func comes(t *testing.T, w *Window, what string, has func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !has(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s did not come", what)
		}
		if _, err := w.Show(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAWindowLeavesOutWhatNobodyAskedFor(t *testing.T) {
	now := openWindow(t, coldStore(t)).Latest()
	if now.holds(coldDoc) || now.holds(oldTask) || !now.holds(warmTask) {
		t.Errorf("read: document %v, archived task %v, task %v", now.holds(coldDoc), now.holds(oldTask), now.holds(warmTask))
	}
	links := now.Relations()
	if len(links) != 1 || links[0].To != warmProject {
		t.Errorf("relations %v", links)
	}
	if all, active := now.Counts(true), now.Counts(false); all["document"] != 3 || all["task"] != 2 || active["task"] != 1 {
		t.Errorf("counts %v, active %v", all, active)
	}
}

func TestTheSettingsReadEverythingAtTheStart(t *testing.T) {
	st := coldStore(t)
	save(t, st, domain.Ref{Kind: "setting", ID: WindowLazyKindsSetting}, map[string]any{"value": ""})
	save(t, st, domain.Ref{Kind: "setting", ID: WindowLoadArchivedSetting}, map[string]any{"value": true})
	now := openWindow(t, st).Latest()
	if !now.holds(coldDoc) || !now.holds(oldTask) || len(now.Relations()) != 2 {
		t.Errorf("something is left out: %v", now.Relations())
	}
}

// The database is closed while the snapshot answers, so it can not have read anything.
func TestASnapshotAsksForWhatIsMissingAndReadsNothing(t *testing.T) {
	st := coldStore(t)
	var asked []demand
	m := newMirror(st).asking(func(d demand) { asked = append(asked, d) })
	if _, err := m.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	now := m.shown()
	expect := func(what string, want ...demand) {
		t.Helper()
		if !slices.Equal(asked, want) {
			t.Errorf("%s asks for %v, want %v", what, asked, want)
		}
		asked = nil
	}
	now.List(domain.Query{Kind: "task"})
	now.List(domain.Query{})
	now.Record(warmTask)
	now.Record(domain.Ref{Kind: "document", ID: "nowhere"})
	now.Links(warmProject)
	expect("what is there")
	if got := now.List(domain.Query{Kind: "document"}); len(got) != 0 {
		t.Errorf("documents %v", got)
	}
	expect("a list", demandKind("document", false))
	now.List(domain.Query{Kind: "task", IncludeArchived: true})
	expect("a list with archived records", demandKind("task", true))
	now.Record(oldTask)
	expect("a record", demandRef(oldTask))
	now.Links(warmTask)
	expect("the links of a task", demandRef(warmTask))
	if _, err := now.look(coldDoc); !errors.Is(err, ErrStillReading) || !errors.Is(err, ErrNotFound) {
		t.Errorf("a document that is not read gives %v", err)
	}
}

func TestWhatAWindowAsksForComes(t *testing.T) {
	st := coldStore(t)
	w := openWindow(t, st)
	version := w.Version("document")
	comes(t, w, "the documents", func() bool { return len(w.List(domain.Query{Kind: "document"})) == 3 })
	if w.Version("document") == version {
		t.Error("the version of the documents did not move")
	}
	comes(t, w, "the link to a document", func() bool { return len(w.Links(warmTask)) == 2 })
	comes(t, w, "the archived task", func() bool { _, ok := w.Record(oldTask); return ok })
	save(t, st, coldDoc, map[string]any{"title": "New"})
	if rec, ok := w.Record(coldDoc); !ok || rec.Title() != "New" {
		t.Errorf("after a write the window has %v", rec)
	}
	if n := w.Latest().Counts(true)["document"]; n != 3 {
		t.Errorf("%d documents", n)
	}
	st.mu.Lock()
	st.moveEpochBlindLocked() // as after a write that says nothing: everything is read again
	st.mu.Unlock()
	save(t, st, warmTask, map[string]any{"title": "Again"})
	comes(t, w, "the task", func() bool { rec, _ := w.Record(warmTask); return rec.Title() == "Again" })
	if now := w.Latest(); !now.holds(coldDoc) || !now.holds(oldTask) || len(now.Links(warmTask)) != 2 {
		t.Error("what was read before is gone after everything was read again")
	}
}

func TestTheStoreAnswersForWhatAWindowLeavesOut(t *testing.T) {
	st := coldStore(t)
	w := openWindow(t, st)
	refs := []domain.Ref{coldDoc, warmTask, oldTask, warmProject}
	sameAsTables(t, st, refs)
	for _, q := range []domain.Query{{Kind: "document"}, {Kind: "task", Filters: map[string]string{"archived": "true"}}} {
		if got, err := st.List(t.Context(), q); err != nil || len(got) == 0 {
			t.Errorf("the list of %+v is %v (%v)", q, got, err)
		}
	}
	if w.Latest().holds(coldDoc) {
		t.Error("the store made the window read a document")
	}
	save(t, st, coldDoc, map[string]any{"title": "Mine"}) // who writes finds it at once
	if rec, err := st.Get(t.Context(), coldDoc); err != nil || rec.Title() != "Mine" {
		t.Errorf("after a write it is %v (%v)", rec, err)
	}
	if err := st.Delete(t.Context(), domain.Ref{Kind: "document", ID: "doc-2"}); err != nil {
		t.Fatal(err)
	}
	sameAsTables(t, st, append(refs, domain.Ref{Kind: "document", ID: "doc-2"}))
}
