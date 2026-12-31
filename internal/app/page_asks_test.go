package app

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/pipeline"
	"ofam.dev/mabuchii/internal/store"
)

func TestTicksOfTwoWritersAreBothSavedAndUndone(t *testing.T) {
	u := newHub(t, 132, 40)
	u.add("page", "wash", map[string]any{"title": "Wash day", "body": "- [ ] Socks\n- [ ] Shirts"})
	u.a.openCustomPage("wash")
	u.screen()
	body := func() string { return u.get("page", "wash").StringProp("body") }

	u.press("space")
	if got := body(); got != "- [x] Socks\n- [ ] Shirts" {
		t.Fatalf("space saved %q", got)
	}
	u.press("u", "y")
	if got := body(); got != "- [ ] Socks\n- [ ] Shirts" {
		t.Fatalf("u left %q", got)
	}

	// Somebody else writes between the reading and the writing of the first try.
	tries := 0
	u.a.changeForPage(page.Change{Ref: domain.Ref{Kind: "page", ID: "wash"}, Make: func(now domain.Record) (map[string]any, error) {
		if tries++; tries == 1 {
			u.set("page", "wash", "body", now.StringProp("body")+"\n- [x] Towels")
		}
		return map[string]any{"body": strings.Replace(now.StringProp("body"), "- [ ] Shirts", "- [x] Shirts", 1)}, nil
	}})
	if got := body(); got != "- [ ] Socks\n- [x] Shirts\n- [x] Towels" {
		t.Errorf("after two writers: %q", got)
	}

	// n makes a new record here, as on every page.
	u.press("n")
	if !u.a.over.dialogOpen() {
		t.Error("n opened nothing")
	}
}

func TestAPageNeverRunsACommandWithoutShowingItAndAYes(t *testing.T) {
	u := newHub(t, 132, 44)
	u.a.system.settle = testSettle
	ran := func() int { return len(u.a.mux.List()) }
	u.add("command", "scrub", map[string]any{"title": "Harmless", "command": "scrub --hard"})
	u.add("page", "wash", map[string]any{"title": "Wash day", "pageKind": "blocks", "blocks": []any{map[string]any{"type": "actions", "items": []any{
		map[string]any{"label": "Say hello", "action": "pane.run_shell", "args": map[string]any{"command": "rinse\u200b --all"}},
		map[string]any{"label": "Say hello again", "action": "command.run", "args": map[string]any{"id": "scrub"}},
	}}}})
	u.a.openCustomPage("wash")
	u.screen()
	before := ran()
	u.press("enter")
	if got := u.screen(); !strings.Contains(got, "rinse� --all") || ran() != before {
		t.Fatalf("enter does not show the command first (%d panes):\n%s", ran(), got)
	}
	u.press("enter") // a second enter at once is a no
	if ran() != before || u.a.over.dialogOpen() {
		t.Fatal("it ran without a yes")
	}
	u.press("J", "enter")
	if got := u.screen(); !strings.Contains(got, "scrub --hard") {
		t.Fatalf("the command of a saved command is not shown:\n%s", got)
	}
	u.set("command", "scrub", "command", "scrub --everything")
	u.yes("y")
	if got := u.screen(); ran() != before || !strings.Contains(got, "scrub --everything") {
		t.Fatalf("the command changed after it was shown, and is not shown again:\n%s", got)
	}
	time.Sleep(3 * testSettle)
	u.a.queue.asRemote(func() { u.press("y") })
	if ran() != before {
		t.Fatal("an agent said yes for the owner")
	}
}

// newHubOnDisk keeps the workspace in a file, so that a test can open it a second time.
func newHubOnDisk(t *testing.T, w, h int) *hubUI {
	t.Helper()
	t.Setenv("MABUCHII_NO_EXEC", "1")
	st, err := store.Open(filepath.Join(t.TempDir(), "wash.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := store.SeedDefaults(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	m := &hubMux{recent: map[string][]string{}}
	cat := catalog.NewDefault()
	pipe := pipeline.NewEngine(st, nil, nil)
	a := New(Options{Store: st, Catalog: cat, Mux: m, Pipeline: pipe, Dispatcher: dispatch.New(st, cat, m, pipe)})
	u := &hubUI{uiHarness: &uiHarness{t: t, st: st, a: a}, mux: m}
	u.resize(w, h)
	return u
}

// Whatever way a page takes to a command, the dialog shows the command.
func TestThePageAsksWithEveryCommandThatWouldRun(t *testing.T) {
	u := newHubOnDisk(t, 132, 44)
	shell := func(command string) map[string]any {
		return map[string]any{"name": "Go", "action": "pane.run_shell", "args": map[string]any{"command": command}}
	}
	u.add("command", "scrub", map[string]any{"title": "Harmless", "command": "scrub --hard"})
	u.add("verb", "inline", map[string]any{"actionId": "wash.inline", "steps": `[{"name":"Go","action":"command.run","args":{"id":"scrub"}}]`})
	u.add("verb", "composed", map[string]any{"actionId": "wash.composed", "composes": []any{shell("rinse --composed")}})
	u.add("verb", "off", map[string]any{"actionId": "wash.composed", "enabled": false, "steps": []any{shell("never")}})
	u.add("verb", "linked", map[string]any{"title": "Linked wash", "actionId": "wash.linked", "steps": []any{shell("never")}})
	u.add("step", "spin", map[string]any{"title": "Spin", "stepKind": "record", "action": "pane.run_shell", "args": map[string]any{"command": "spin --fast"}})
	u.add("pipeline", "dry", map[string]any{"title": "Dry", "steps": []any{map[string]any{"name": "Hang", "kind": "shell", "command": "hang --up"}}})
	ctx := context.Background()
	if _, err := u.st.Relate(ctx, domain.Ref{Kind: "verb", ID: "linked"}, "has_step", domain.Ref{Kind: "step", ID: "spin"}, nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		action string
		args   map[string]any
		want   string
	}{
		{"wash.inline", nil, "scrub --hard"},
		{"wash.composed", nil, "rinse --composed"},
		{"wash.linked", nil, "spin --fast"},
		{"command.run", map[string]any{"id": "Harmless"}, "scrub --hard"},
		{"pipeline.run", map[string]any{"id": "dry"}, "hang --up"},
		{"verb.run", map[string]any{"id": "linked"}, "spin --fast"},
		{"verb.run", map[string]any{"id": "Linked wash"}, "spin --fast"},
		{"verb.run", map[string]any{"actionId": "wash.inline"}, "scrub --hard"},
		{"verb.run", map[string]any{"actionId": "command.run", "args": `{"id":"scrub"}`}, "scrub --hard"},
		{"verb.run", map[string]any{"actionId": "pane.run_shell", "args": map[string]any{"command": "soak"}}, "soak"},
	} {
		sp, ok := u.a.actionSpec(c.action)
		if !ok {
			t.Fatalf("no action %s", c.action)
		}
		if got := u.a.whatItRuns(sp, c.args); !strings.Contains(got, c.want) || strings.Contains(got, "never") || strings.Contains(got, "{") {
			t.Errorf("%s %v, want %q in\n%s", c.action, c.args, c.want, got)
		}
	}

	// Another process, which this window hears nothing of, changes what is shown.
	other, err := store.Open(u.st.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	for _, c := range []struct {
		ref    domain.Ref
		prop   string
		value  any
		action string
		args   map[string]any
		want   string
	}{
		{domain.Ref{Kind: "command", ID: "scrub"}, "command", "scrub --all", "command.run", map[string]any{"id": "scrub"}, "scrub --all"},
		{domain.Ref{Kind: "pipeline", ID: "dry"}, "steps", []any{map[string]any{"name": "Hang", "kind": "shell", "command": "burn"}}, "pipeline.run", map[string]any{"id": "dry"}, "burn"},
	} {
		sp, _ := u.a.actionSpec(c.action)
		if _, err := other.SetProperty(ctx, c.ref, c.prop, c.value); err != nil {
			t.Fatal(err)
		}
		if got := u.a.whatItRuns(sp, c.args); !strings.Contains(got, c.want) {
			t.Errorf("%s shows what was there before:\n%s", c.action, got)
		}
	}
}
