package dispatch

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/mabuchii/internal/view"
)

func viewRig(t *testing.T) (*Dispatcher, *store.Store, func(action string, args map[string]any) (Result, error)) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "bright.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, nil)
	d.SetOwner(func() bool { return true })
	return d, st, func(action string, args map[string]any) (Result, error) {
		t.Helper()
		return d.Execute(context.Background(), action, args)
	}
}

func viewNow(t *testing.T, st *store.Store, id string) domain.Record {
	t.Helper()
	rec, err := st.Get(context.Background(), domain.Ref{Kind: "view", ID: id})
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func slotNow(t *testing.T, st *store.Store, id, address string) string {
	t.Helper()
	l, err := view.ReadLayout(viewNow(t, st, id).Props["layout"])
	if err != nil {
		t.Fatal(err)
	}
	node, err := l.Node(address)
	if err != nil {
		return "none"
	}
	raw, _ := json.Marshal(node)
	return string(raw)
}

// Every view that ships with mabuchii passes the check without a note about a wrong name.
func TestBuiltinViewsPassTheCheck(t *testing.T) {
	d, st, _ := viewRig(t)
	lib, err := d.viewLibrary(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range catalog.BuiltinViews() {
		if err := view.Check(viewNow(t, st, v.ID), lib).Added(view.Report{}); err != nil {
			t.Errorf("%s: %v", v.ID, err)
		}
	}
}

// A slot changes by its parameters or by slot=value, undo and reset take it back, and
// view.list knows which views were changed.
func TestSetUndoAndResetASlot(t *testing.T) {
	_, st, do := viewRig(t)
	came := slotNow(t, st, "repo.show", "title")
	state := func() string {
		res, _ := do("view.list", nil)
		for _, r := range res.Data.(viewRows) {
			if r.ID == "repo.show" {
				return r.State
			}
		}
		return ""
	}
	if _, err := do("view.set", map[string]any{"view": "repo.show", "props": map[string]any{"title": "remote|path", "heading.branch": "on {defaultBranch}"}}); err != nil {
		t.Fatal(err)
	}
	if got := slotNow(t, st, "repo.show", "title"); !strings.Contains(got, `"value":["remote","path"]`) || state() != "changed" {
		t.Fatalf("title is %s, view is %s", got, state())
	}
	if _, err := do("record.undo", nil); err != nil || slotNow(t, st, "repo.show", "title") != came || state() != "built-in" {
		t.Fatalf("undo (%v) left %s, view is %s", err, slotNow(t, st, "repo.show", "title"), state())
	}
	for want, args := range map[string]map[string]any{
		"place.branch name branch":  {"slot": "path", "name": "branch"},
		"is changed, but still has": {"slot": "place", "parts": []any{map[string]any{"value": "id"}, map[string]any{"value": "path"}}},
	} {
		args["view"] = "repo.show"
		if res, err := do("view.set", args); err != nil || !strings.Contains(res.Message, want) {
			t.Errorf("%v says %q (%v), want %q", args, res.Message, err, want)
		}
		if _, err := do("view.reset", map[string]any{"view": "repo.show"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := do("view.remove_slot", map[string]any{"view": "repo.show", "slot": "title"}); err != nil {
		t.Fatal(err)
	}
	if _, err := do("view.reset", map[string]any{"view": "repo.show", "slot": "title"}); err != nil || state() != "built-in" {
		t.Fatalf("reset of a slot that was gone: %v, view is %s", err, state())
	}
	if _, err := do("view.set", map[string]any{"view": "repo.show", "slot": "properties", "text": "ALL"}); err == nil || !strings.Contains(err.Error(), "is in the view record.details") {
		t.Fatalf("a slot of a used view: %v", err)
	}
}

// A bad layout is refused by every way to write a view. One that was wrong before can be
// repaired step by step.
func TestNothingWrongIsSaved(t *testing.T) {
	_, st, do := viewRig(t)
	before := catalog.ViewMark(viewNow(t, st, "repo.show").Props)
	bad := `{"show":"stack","parts":[{"value":"defaultBranc"}]}`
	for action, args := range map[string]map[string]any{
		"view.set":      {"view": "repo.show", "slot": "title", "value": "defaultBranc"},
		"record.set":    {"kind": "view", "id": "repo.show", "key": "layout", "value": bad},
		"view.apply":    {"view": "repo.show", "content": `{"layout":` + bad + `}`},
		"record.create": {"kind": "view", "id": "mine", "props": map[string]any{"noun": "repo", "layout": bad}},
	} {
		if _, err := do(action, args); err == nil || !strings.Contains(err.Error(), `unknown property "defaultBranc" of repo. Possible: defaultBranch, `) && !strings.Contains(err.Error(), `unknown property "defaultBranc"`) {
			t.Errorf("%s: %v", action, err)
		}
	}
	if after := catalog.ViewMark(viewNow(t, st, "repo.show").Props); after != before {
		t.Fatal("the view changed")
	}
	st.GuardWrites("view", nil)
	old := map[string]any{"title": "Old", "noun": "repo", "layout": map[string]any{"show": "stack", "parts": []any{map[string]any{"value": "gone"}, map[string]any{"value": "lost"}}}}
	if _, err := st.Create(context.Background(), "view", "old", old); err != nil {
		t.Fatal(err)
	}
	d := New(st, catalog.NewDefault(), nil, nil)
	d.SetOwner(func() bool { return true })
	for _, args := range []map[string]any{{"slot": "1", "value": "path"}, {"slot": "2", "value": "remote"}} {
		args["view"] = "old"
		if _, err := d.Execute(context.Background(), "view.set", args); err != nil {
			t.Errorf("repair of a view that was wrong: %v", err)
		}
	}
}

// The editor's text is checked and saved, opens again after an error, and never overwrites
// a view that changed in the meantime. The file stays only when its text is needed.
func TestEditAView(t *testing.T) {
	d, st, do := viewRig(t)
	path := ""
	edit := func(answers string, texts ...func(string) string) error {
		_, err := d.editView(context.Background(), "view.edit", viewNow(t, st, "repo.show"), func(p string) error {
			path = p
			raw, _ := os.ReadFile(p)
			next := texts[0]
			texts = texts[1:]
			return os.WriteFile(p, []byte(next(string(raw))), 0o600)
		}, strings.NewReader(answers), io.Discard)
		return err
	}
	swap := func(from, to string) func(string) string {
		return func(text string) string { return strings.Replace(text, from, to, 1) }
	}
	kept := func() bool { _, err := os.Stat(path); return err == nil }
	t.Cleanup(func() { _ = os.Remove(path) })

	if err := edit("\n", swap(`"value": "@label"`, `"value": "pth"`), swap(`"pth"`, `"path"`)); err != nil || kept() {
		t.Fatalf("an error, then a good text: %v, file kept: %v", err, kept())
	}
	if got := slotNow(t, st, "repo.show", "title"); !strings.Contains(got, `"value":"path"`) {
		t.Fatalf("title is %s", got)
	}
	err := edit("", func(text string) string {
		if _, err := do("view.set", map[string]any{"view": "repo.show", "slot": "path", "value": "remote"}); err != nil {
			t.Fatal(err)
		}
		return swap("WORKTREES", "TREES")(text)
	})
	if err == nil || !strings.Contains(err.Error(), "nothing was overwritten") || !kept() {
		t.Fatalf("the view changed in the meantime: %v, file kept: %v", err, kept())
	}
	if got := slotNow(t, st, "repo.show", "worktrees"); strings.Contains(got, "TREES (") && !strings.Contains(got, "WORKTREES") {
		t.Fatal("it was overwritten")
	}
}

// view.open finds the view of a noun in a shape, and says which shapes there are.
func TestOpenTheViewOfANoun(t *testing.T) {
	_, _, do := viewRig(t)
	for want, args := range map[string]map[string]any{
		"turn.card": {"kind": "turn", "shape": "card"}, "repo.show": {"kind": "repo"}, "record.show": {"kind": "lane"}, "task.dots": {"view": "task.dots"},
	} {
		res, err := do("view.open", args)
		list, _ := res.Data.(slotList)
		if err != nil || len(list.Slots) == 0 || list.Slots[0].View != want {
			t.Errorf("%v opens %+v (%v), want %s", args, res.Data, err, want)
		}
		for _, line := range strings.Split(list.Slots.Table(), "\n")[1:] {
			if strings.HasPrefix(line, "{") {
				t.Errorf("%s: a slot takes two lines: %q", want, line)
			}
		}
	}
	_, err := do("view.open", map[string]any{"kind": "turn", "shape": "crad"})
	for _, shape := range []string{"Possible:", "card", "open", "show"} {
		if err == nil || !strings.Contains(err.Error(), shape) {
			t.Errorf("a shape that is not there: %v, want it to name %q", err, shape)
		}
	}
}
