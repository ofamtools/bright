package app

import (
	"context"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/tasks"
)

const keptText = "Remember every single word of this long note because the title only has room for a short part of it KEEPEND"

func editTaskKeys(a *App, names ...string) {
	for _, n := range names {
		k := keymap.Key{Name: n}
		if len(n) == 1 {
			k.Rune = rune(n[0])
		}
		a.HandleKeyForTest(k)
	}
}

func TestBackspaceOnBlankTaskKeepsFullTextAbove(t *testing.T) {
	a := newTasksModalTestApp(t, 160, 36, keptText)
	a.refreshCacheIfNeeded()
	ref := a.ui.cache.tasks[0].Ref()
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	editTaskKeys(a, "o", "backspace", "!", "esc")

	saved, err := a.store.Get(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	if got := saved.StringProp("body"); got != keptText+"!" {
		t.Fatalf("body = %q, want the full text", got)
	}
	if n := len(a.ui.cache.tasks); n != 1 {
		t.Fatalf("%d tasks left, want 1", n)
	}
}

func TestInlineEditKeepsCustomTitle(t *testing.T) {
	ctx := context.Background()
	a := newTasksModalTestApp(t, 160, 36, "Summary")
	a.refreshCacheIfNeeded()
	ref := a.ui.cache.tasks[0].Ref()
	if _, err := a.store.Patch(ctx, ref, map[string]any{"body": "my exact words"}); err != nil {
		t.Fatal(err)
	}
	a.refreshCacheIfNeeded()
	a.ui.page = pageTasks
	a.tell(pageTasks, tasks.SelectTask(0))
	check := func(when, wantBody string) domain.Record {
		t.Helper()
		got, err := a.store.Get(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		if got.StringProp("title") != "Summary" || got.StringProp("body") != wantBody {
			t.Fatalf("%s: title=%q body=%q", when, got.StringProp("title"), got.StringProp("body"))
		}
		return got
	}

	before := check("setup", "my exact words")
	editTaskKeys(a, "A", "esc")
	if got := check("unchanged", "my exact words"); !got.UpdatedAt.Equal(before.UpdatedAt) || a.tasksEditing() {
		t.Fatal("saving unchanged text must only leave insert mode")
	}

	editTaskKeys(a, "A", "!", "esc")
	check("edited", "my exact words!")

	// Indenting while typing saves through the same rule.
	editTaskKeys(a, "A", "?")
	a.tell(pageTasks, page.Command{Name: "indent"})
	check("indent", "my exact words!?")
}
