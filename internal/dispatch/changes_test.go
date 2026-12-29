package dispatch

import (
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

func TestChangeCheckNamesWhatNobodyCanTry(t *testing.T) {
	log := []buildinfo.ChangelogEntry{
		{Version: "v9.0.2", Details: []buildinfo.Change{{Text: "Has steps", Steps: []buildinfo.Step{{Key: "enter", Does: "opens"}}}, {Text: "Has nothing"}}},
		{Version: "v9.0.1", Details: []buildinfo.Change{{Text: "To look at", Look: "the bottom line"}}},
	}
	if _, err := checkChanges("change.check", "", log); err == nil || !strings.Contains(err.Error(), "v9.0.2: 1 of 2") || !strings.Contains(err.Error(), "- Has nothing") {
		t.Fatalf("the newest version has a change without steps: %v", err)
	}
	if res, err := checkChanges("change.check", "v9.0.1", log); err != nil || !strings.Contains(res.Message, "all 1 changes") {
		t.Fatalf("a look line is enough: %v %v", res.Message, err)
	}
}

func TestBrokenChangeAsksForANoteAndMakesALinkedTask(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(t.Context(), st); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, nil)
	ref := domain.Ref{Kind: "change", ID: "v9.0.1-1"}
	if _, err := st.Create(t.Context(), ref.Kind, ref.ID, map[string]any{"title": "Swap panes", "version": "v9.0.1", "state": domain.ChangeNew}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Execute(t.Context(), "change.mark", map[string]any{"id": ref.ID, "state": domain.ChangeBroken}); err == nil {
		t.Fatal("broken without a note must ask for one")
	}
	if _, err := d.Execute(t.Context(), "change.mark", map[string]any{"id": ref.ID, "state": domain.ChangeBroken, "note": "nothing moves"}); err != nil {
		t.Fatal(err)
	}
	rec, _ := st.Get(t.Context(), ref)
	task, err := st.Get(t.Context(), domain.Ref{Kind: "task", ID: rec.StringProp("taskId")})
	if err != nil || rec.StringProp("state") != domain.ChangeBroken || rec.StringProp("note") != "nothing moves" || task.Title() != "Fix: nothing moves" {
		t.Fatalf("change %#v, task %q, %v", rec.Props, task.Title(), err)
	}
	if _, err := d.Execute(t.Context(), "change.mark", map[string]any{"id": ref.ID, "state": domain.ChangeWorks}); err != nil {
		t.Fatal(err)
	}
	if rec, _ := st.Get(t.Context(), ref); rec.StringProp("state") != domain.ChangeWorks {
		t.Fatalf("works is one step: %#v", rec.Props)
	}
}
