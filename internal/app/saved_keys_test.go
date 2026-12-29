package app

import (
	"context"
	"maps"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/buildinfo"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/store"
)

// TestKeysOfAnotherVersion has a window beside data that an older or a newer daemon saved.
func TestKeysOfAnotherVersion(t *testing.T) {
	ctx := context.Background()
	old := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = old })
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	put := func(id string, props map[string]any) {
		t.Helper()
		if _, err := st.Upsert(ctx, "binding", id, props); err != nil {
			t.Fatal(err)
		}
	}
	window := func(version string) (map[string]keymap.Binding, *App) {
		buildinfo.Version = version
		a := newTestAppWithStore(t, st)
		a.refreshCacheIfNeeded()
		out := map[string]keymap.Binding{}
		for _, b := range a.keymap.AllBindings() {
			out[b.ID] = b
		}
		return out, a
	}
	by, err := st.SavedBy(ctx)
	if err != nil || by == "" {
		t.Fatalf("saved by %q, %v", by, err)
	}
	same, _ := window(by)

	// An older window: the daemon has given two keys to actions that came later.
	put("bind.page.g1", map[string]any{"action": "ui.page.later"})
	put("bind.page.g2", map[string]any{"action": "ui.page.later", "key": "g &"})
	put("mine", map[string]any{"key": "g 2", "mode": "normal", "action": "ui.page.goto", "args": map[string]any{"page": "tasks"}})
	keys, a := window("v0.3.100")
	if keys["bind.page.g1"].Action != "ui.page.place" {
		t.Errorf("g 1 does %q in the older window", keys["bind.page.g1"].Action)
	}
	if b, on := keys["bind.page.g2"]; on {
		t.Errorf("%+v came back on a key that the owner uses", b)
	}
	if got := a.ui.statusMsg; !strings.Contains(got, "newer Mabuchii") || !strings.Contains(got, "g 1") || !strings.Contains(got, "g &") {
		t.Errorf("it says %q", got)
	}
	if keys, _ := window(by); keys["bind.page.g1"].Action != "ui.page.later" {
		t.Error("nothing is newer, so the key should stay and say that its action is unknown")
	}

	// A newer window: the last three releases are not saved yet.
	for _, id := range []string{"bind.page.g1", "bind.page.g2", "mine"} {
		if err := st.Delete(ctx, domain.Ref{Kind: "binding", ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SeedDefaults(ctx, st); err != nil {
		t.Fatal(err)
	}
	changes, err := st.List(ctx, domain.Query{Kind: "change"})
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range changes {
		if buildinfo.Newer(rec.StringProp("version"), "v0.3.115") {
			if err := st.Delete(ctx, rec.Ref()); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, id := range []string{"spec.ui.page.prs", "spec.ui.page.dirty", "spec.record.show_in_finder"} {
		if err := st.Delete(ctx, domain.Ref{Kind: "binding", ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	put("mine", map[string]any{"key": "g ~", "mode": "normal", "action": "ui.page.goto", "args": map[string]any{"page": "tasks"}})
	put("bind.page.g1", map[string]any{"action": "ui.page.goto", "args": map[string]any{"page": "1"}})
	keys, a = window(by)
	want := maps.Clone(same)
	delete(want, "spec.ui.page.dirty")         // came in v0.3.116, and the owner has the key
	delete(want, "spec.record.show_in_finder") // came in v0.3.114, so the owner has deleted it
	for id := range want {
		if _, on := keys[id]; !on {
			t.Errorf("%s has no key", id)
		}
	}
	for _, id := range []string{"spec.ui.page.dirty", "spec.record.show_in_finder"} {
		if b, on := keys[id]; on {
			t.Errorf("%s has the key %s", id, b.Key)
		}
	}
	if keys["bind.page.g1"].Action != "ui.page.goto" || a.pageNumbers() != domain.NumberOfPage {
		t.Errorf("g 1 does %q, and the numbers in the list are those of the %s", keys["bind.page.g1"].Action, a.pageNumbers())
	}
	if taken := a.takenNumbers(); taken["1"] || !strings.Contains(a.bindingLabel(keys["bind.page.g1"]), a.pageRows()[0].Title) {
		t.Errorf("g 1 has the label %q, and its number counts as taken: %v", a.bindingLabel(keys["bind.page.g1"]), taken["1"])
	}
	if got := a.ui.statusMsg; !strings.Contains(got, "g ~") || !strings.Contains(got, "g F") {
		t.Errorf("it says %q", got)
	}
}
