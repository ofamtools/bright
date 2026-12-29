package app

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/confirm"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/store"
)

func newInvariantsTestApp(t *testing.T) *App {
	t.Helper()
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Create(context.Background(), "task", "task-a", map[string]any{"title": "Alpha", "status": "todo", "level": 1, "order": 10}); err != nil {
		t.Fatal(err)
	}
	a := newTestAppWithStore(t, st)
	a.SetSize(140, 42)
	a.refreshCacheIfNeeded()
	return a
}

// knownGaps reads one list of the debt file that the gates of internal/archtest keep.
func knownGaps(t *testing.T, list string) []string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "archtest", "behavioral_debt.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all map[string]json.RawMessage
	var out []string
	if err = json.Unmarshal(raw, &all); err == nil {
		err = json.Unmarshal(all[list], &out)
	}
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestModalIsolationInvariantInTheApp opens each kind of modal and presses keys that belong to
// the page below. The page stays, and esc closes the modal and nothing else.
func TestModalIsolationInvariantInTheApp(t *testing.T) {
	task := domain.Ref{Kind: "task", ID: "task-a"}
	record := func(a *App) domain.Record { rec, _ := a.lib.storedRecord(task); return rec }
	for name, open := range map[string]func(*App){
		"palette":   func(a *App) { a.executeBoundAction("ui.palette.open", nil) },
		"actions":   func(a *App) { a.executeBoundAction("ui.actions.open", nil) },
		"help":      func(a *App) { a.executeBoundAction("ui.help.open", nil) },
		"tasks":     func(a *App) { a.openTasksModal() },
		"checklist": func(a *App) { a.executeBoundAction("checklist.new_modal", nil) },
		"today":     func(a *App) { a.executeBoundAction("today.open_modal", nil) },
		"card":      func(a *App) { a.openCardModal(record(a)) },
		"form":      func(a *App) { a.openRecordForm(record(a)) },
		"picker":    func(a *App) { a.openPicker("Pick", "", []picker.Item{{ID: "one", Label: "One"}}, func(picker.Item) {}) },
		"confirm":   func(a *App) { a.openDialog(overlayConfirm, confirm.Spec(confirm.Options{Title: "Sure?"}), nil) },
		"about":     func(a *App) { a.openAboutModal() },
	} {
		t.Run(name, func(t *testing.T) {
			a := newInvariantsTestApp(t)
			a.ui.page = pageSchedules
			open(a)
			if !a.ui.hasOverlay() {
				t.Fatal("nothing opened")
			}
			kind := a.ui.currentOverlay()
			for _, key := range []string{"[", "]"} {
				a.HandleKeyForTest(keymap.Key{Name: key, Rune: rune(key[0])})
				if at := a.ui.currentPage(); at != pageSchedules {
					t.Fatalf("%s turned the page below to %s", key, at)
				}
				if now := a.ui.currentOverlay(); now != kind {
					t.Fatalf("%s left %s for %q", key, kind, now)
				}
			}
			for range 3 { // out of the text, out of a search, out of the modal
				if !a.ui.hasOverlay() {
					break
				}
				a.HandleKeyForTest(keymap.Key{Name: "esc"})
			}
			if a.ui.hasOverlay() || a.ui.currentPage() != pageSchedules {
				t.Errorf("after esc: overlay %q on %s", a.ui.currentOverlay(), a.ui.currentPage())
			}
		})
	}
}

// TestUniversalPropertyParityOnTheEditForm: the edit form has a field for every property of a
// record of every noun: core, declared and free.
func TestUniversalPropertyParityOnTheEditForm(t *testing.T) {
	a := newInvariantsTestApp(t)
	at := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	missing := map[string][]string{}
	for _, sc := range a.ui.nounSchemas() {
		rec := domain.Record{ID: "one", Kind: sc.Kind, CreatedAt: at, UpdatedAt: at, Props: map[string]any{"nobodyDeclaredThis": "x"}}
		for _, ps := range sc.Properties {
			if !domain.IsCoreProperty(ps.Name) {
				rec.Props[ps.Name] = "x"
			}
		}
		fields := map[string]bool{}
		for _, f := range a.ui.recordFields(rec) {
			fields[f.Name] = true
		}
		for _, p := range rec.AllProperties() {
			if !fields[p.Name] {
				missing[p.Name] = append(missing[p.Name], sc.Kind)
			}
		}
	}
	known := knownGaps(t, "editFormGaps")
	for _, prop := range slices.Sorted(maps.Keys(missing)) {
		if !slices.Contains(known, prop) {
			t.Errorf("no field for %s in the edit form of %s", prop, strings.Join(missing[prop], ", "))
		}
	}
	for _, prop := range known {
		if missing[prop] == nil {
			t.Errorf("the edit form has %s now, take it out of behavioral_debt.json", prop)
		}
	}
}

func TestEditFormTimestampsPersistAndStayUntouchedWhenUnedited(t *testing.T) {
	a := newInvariantsTestApp(t)
	ref := domain.Ref{Kind: "task", ID: "task-a"}
	before, err := a.store.Get(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}

	// Editing another field via the form does not overwrite createdAt.
	a.openRecordForm(before)
	fp, ok := a.over.activeFormPage()
	if !ok {
		t.Fatal("form did not open")
	}
	titleIdx, createdIdx, updatedIdx := -1, -1, -1
	for i, f := range fp.Fields() {
		switch f.Name {
		case "title":
			titleIdx = i
		case "createdAt":
			createdIdx = i
		case "updatedAt":
			updatedIdx = i
		}
	}
	if titleIdx < 0 || createdIdx < 0 || updatedIdx < 0 {
		t.Fatalf("missing expected form fields: title=%d createdAt=%d updatedAt=%d", titleIdx, createdIdx, updatedIdx)
	}
	a.commitFormFieldValue(titleIdx, "title", "Alpha Revised")
	mid, err := a.store.Get(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if !mid.CreatedAt.Equal(before.CreatedAt) {
		t.Fatalf("editing title changed createdAt from %v to %v", before.CreatedAt, mid.CreatedAt)
	}

	// Explicitly editing createdAt and updatedAt persists via Store.Patch.
	wantCreated := "2025-05-01T10:20:30Z"
	wantUpdated := "2025-06-02T11:22:33Z"
	a.commitFormFieldValue(createdIdx, "createdAt", wantCreated)
	a.commitFormFieldValue(updatedIdx, "updatedAt", wantUpdated)
	after, err := a.store.Get(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if got := after.CreatedAt.UTC().Format(time.RFC3339); got != wantCreated {
		t.Fatalf("createdAt = %q, want %q", got, wantCreated)
	}
	if got := after.UpdatedAt.UTC().Format(time.RFC3339); got != wantUpdated {
		t.Fatalf("updatedAt = %q, want %q", got, wantUpdated)
	}
}
