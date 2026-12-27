package app

import (
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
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
	u.press("u")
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
	if !u.a.dialogOpen() {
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
	if ran() != before || u.a.dialogOpen() {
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
