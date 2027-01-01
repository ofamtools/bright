package app

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// pageTabsUI is a window, and an agent that writes to the same store from outside it.
type pageTabsUI struct {
	*hubUI
	agent *dispatch.Dispatcher
}

func newPageTabsUI(t *testing.T, w int) *pageTabsUI {
	t.Setenv("MABUCHII_PANE_ID", "")
	t.Setenv("MABUCHII_TASK_ID", "")
	u := newHub(t, w, 30)
	u.set("setting", domain.TabsPlaceSetting, "value", domain.TabsAtTop)
	return &pageTabsUI{hubUI: u, agent: dispatch.New(u.st, catalog.NewDefault(), nil, nil)}
}

func (u *pageTabsUI) write(action string, args map[string]any) {
	u.t.Helper()
	if _, err := u.agent.Execute(context.Background(), action, args); err != nil {
		u.t.Fatal(err)
	}
}

func (u *pageTabsUI) make(names ...string) {
	u.t.Helper()
	for _, name := range names {
		u.write("page.create", map[string]any{"title": name, "slug": strings.ToLower(name), "body": "# " + name})
	}
}

func (u *pageTabsUI) bar() string {
	u.t.Helper()
	return strings.TrimRight(strings.SplitN(u.screen(), "\n", 2)[0], " ")
}

func (u *pageTabsUI) want(has string, not ...string) {
	u.t.Helper()
	bar := u.bar()
	if !strings.Contains(bar, has) {
		u.t.Fatalf("%q is missing:\n%s", has, bar)
	}
	for _, s := range not {
		if strings.Contains(bar, s) {
			u.t.Fatalf("%q must not be there:\n%s", s, bar)
		}
	}
}

// later moves everything that was kept about a page into the past.
func (u *pageTabsUI) later(id string, by time.Duration) {
	u.t.Helper()
	rec, err := u.st.Get(context.Background(), domain.Ref{Kind: "page", ID: id})
	if err != nil {
		u.t.Fatal(err)
	}
	past := map[string]any{}
	for _, prop := range []string{"newsAt", "seenAt", "tabClosedAt"} {
		if at, err := time.Parse(time.RFC3339Nano, rec.StringProp(prop)); err == nil {
			past[prop] = at.Add(-by).Format(time.RFC3339Nano)
		}
	}
	if err := u.st.NoteOnPage(context.Background(), id, past); err != nil {
		u.t.Fatal(err)
	}
}

func TestAgentPageHasASignUntilYouLookAtIt(t *testing.T) {
	u := newPageTabsUI(t, 200)
	u.add("page", "old", map[string]any{"title": "Oldpage"})
	u.set("page", "old", "unread", true)
	u.make("Audit")
	u.want("● Audit", "Oldpage", "new")
	if u.a.ui.page != pageTasks {
		t.Fatalf("the new page moved the owner to %q", u.a.ui.page)
	}

	clickHitCenter(u.a, findHitZone(t, u.a, "shell", "tab", "custom:audit", -1))
	u.want("▤ Audit", "●")
	u.press("g", "5")
	u.want("▤ Audit", "●")

	u.write("page.update", map[string]any{"id": "audit", "body": "# Audit"}) // the same text
	u.want("▤ Audit", "↻")
	u.write("page.update", map[string]any{"id": "audit", "body": "# Two"})
	u.write("page.update", map[string]any{"id": "audit", "body": "# Three"})
	u.want("↻ Audit", "▤ Audit", "+")

	u.a.openCustomPage("audit")
	u.press("g", "5")
	if err := u.a.runAction("page.update", map[string]any{"id": "audit", "body": "# By me"}); err != nil {
		t.Fatal(err)
	}
	if err := u.a.runAction("record.create", map[string]any{"kind": "page", "props": map[string]any{"title": "Mine", "unread": true}}); err != nil {
		t.Fatal(err)
	}
	u.want("▤ Audit", "↻", "●", "Mine")

	u.set("setting", domain.PageTabsSetting, "value", false)
	u.write("page.update", map[string]any{"id": "audit", "body": "# Four"})
	u.want("Tasks", "Audit")
}

func TestPageTabGoesByItselfOrWhenClosed(t *testing.T) {
	u := newPageTabsUI(t, 200)
	u.make("Audit")
	u.a.openCustomPage("audit")
	u.press("g", "5")
	u.later("audit", 59*time.Minute)
	u.want("▤ Audit")
	u.later("audit", 2*time.Minute)
	u.want("Tasks", "Audit")

	u.write("page.update", map[string]any{"id": "audit", "body": "# Two"})
	u.a.openCustomPage("audit")
	u.press("g", "b")
	u.later("audit", 48*time.Hour)
	u.press("g", "5")
	u.want("📌 Audit")
	u.a.openCustomPage("audit")
	u.press("g", "b", "g", "5") // the pin key once more takes the tab off
	u.want("Tasks", "Audit")

	u.write("page.update", map[string]any{"id": "audit", "body": "# Three"})
	u.want("↻ Audit")
	if err := u.a.runAction("page.close_tab", map[string]any{"id": "audit"}); err != nil {
		t.Fatal(err)
	}
	u.want("Tasks", "Audit")
	if rec, err := u.st.Get(context.Background(), domain.Ref{Kind: "page", ID: "audit"}); err != nil || !rec.BoolProp("unread") {
		t.Fatalf("closing the tab must leave the page, still unread: %v %v", rec.Props, err)
	}
}

func TestPageTabsNeverPushOthersAway(t *testing.T) {
	for _, w := range []int{180, 132, 80} {
		var before string
		for _, n := range []int{0, 1, 3, 8} {
			t.Run(fmt.Sprintf("%d columns, %d pages", w, n), func(t *testing.T) {
				u := newPageTabsUI(t, w)
				for i := range n {
					u.make(fmt.Sprintf("Report%d", i+1))
				}
				bar := u.bar()
				t.Log("\n" + bar)
				if n == 0 {
					before = bar
					return
				}
				core, _, ok := strings.Cut(before, "Decisions")
				if ok {
					core += "Decisions"
				}
				if w < 180 {
					core, _, _ = strings.Cut(before, " 9 ")
				}
				if !strings.HasPrefix(bar, core) {
					t.Errorf("the core tabs moved:\n%s\n%s", before, bar)
				}
				for _, badge := range []string{"✦", "NORMAL"} {
					if strings.Contains(before, badge) && !strings.Contains(bar, badge) {
						t.Errorf("%s is gone:\n%s", badge, bar)
					}
				}
				tabs := strings.Count(bar, "●")
				more := 0
				if at := strings.Index(bar, "+"); at >= 0 {
					fmt.Sscanf(bar[at:], "+%d new", &more)
				}
				if tabs > 3 || tabs+more != n {
					t.Errorf("%d tabs and +%d for %d new pages:\n%s", tabs, more, n, bar)
				}
				if more > 0 {
					clickHitCenter(u.a, findHitZone(t, u.a, "shell", "badge", "pages", -1))
					if screen := u.screen(); !strings.Contains(screen, "● new") || !strings.Contains(screen, fmt.Sprintf("%d not opened yet", n)) {
						t.Errorf("+N new opens the list of pages:\n%s", screen)
					}
				}
			})
		}
	}
}

func TestPageTabsKeepTheirPlace(t *testing.T) {
	bar := &pageTabs{}
	for _, step := range []struct{ chosen, want string }{
		{"a", "a"},
		{"b a", "a b"},
		{"c b a", "a b c"},
		{"d c b", "d b c"}, // a goes, d takes its place
		{"b d c", "d b c"},
		{"b c", "b c"},
	} {
		bar.place(strings.Fields(step.chosen), 0, time.Time{})
		if got := strings.Join(bar.shown(), " "); got != step.want {
			t.Fatalf("after %q the tabs are %q, want %q", step.chosen, got, step.want)
		}
	}
}

func TestOtherWindowsSeeThatAPageWasLookedAt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bright.db")
	open := func() (*App, *store.Store) {
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = st.Close() })
		if err := store.SeedDefaults(t.Context(), st); err != nil {
			t.Fatal(err)
		}
		cat := catalog.NewDefault()
		a := New(Options{Store: st, Catalog: cat, Mux: &hubMux{recent: map[string][]string{}}, Dispatcher: dispatch.New(st, cat, nil, nil)})
		a.SetSize(200, 38)
		return a, st
	}
	draw := func(a *App) string {
		if _, _, err := a.RenderFrame(io.Discard); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSuffix(screenText(a), "\n"), "\n")
		if len(lines) > 1 {
			lines = lines[:len(lines)-1] // exclude bottom mouse action-dots bar
		}
		return strings.Join(lines, "\n")
	}
	first, st := open()
	second, other := open()
	notice := func() bool {
		new, err := other.CheckOutside(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return new
	}
	notice()
	if _, err := dispatch.New(st, catalog.NewDefault(), nil, nil).Execute(t.Context(), "page.create", map[string]any{"title": "Audit", "slug": "audit"}); err != nil {
		t.Fatal(err)
	}
	notice() // a running window does this twice a second
	if bar := draw(second); !strings.Contains(bar, "● Audit") {
		t.Fatalf("the second window has no new tab:\n%s", bar)
	}
	events := func() int {
		evs, err := st.Events(t.Context(), 5000)
		if err != nil {
			t.Fatal(err)
		}
		return len(evs)
	}
	was := events()
	first.openCustomPage("audit")
	if now := events(); now != was {
		t.Errorf("looking at a page wrote %d history rows", now-was)
	}
	if !notice() {
		t.Fatal("the second window did not notice")
	}
	if bar := draw(second); strings.Contains(bar, "●") || !strings.Contains(bar, "▤ Audit") {
		t.Fatalf("the second window still shows the sign:\n%s", bar)
	}
}

func TestWhatWaitsIsAlwaysInTheTopBar(t *testing.T) {
	for _, w := range []int{80, 132, 180} {
		for _, pins := range []int{0, 2, 8} {
			t.Run(fmt.Sprintf("%d columns, %d pins", w, pins), func(t *testing.T) {
				u := newPageTabsUI(t, w)
				for i := range pins {
					u.add("page", fmt.Sprintf("pin%d", i+1), map[string]any{"title": fmt.Sprintf("Pinned%d with a name", i+1), "pinned": true})
				}
				for i := range 2 {
					u.add("decision", fmt.Sprintf("ask%d", i), map[string]any{"title": "Which one?", "status": "open", "direction": "from_agent", "seenAt": "2026-01-01T00:00:00Z"})
				}
				u.make("Report1", "Report2", "Report3")
				check := func(where, name string, signs ...string) {
					t.Helper()
					bar := u.bar()
					more := 0
					if before, _, ok := strings.Cut(bar, " new"); ok {
						fmt.Sscanf(before[strings.LastIndex(before, "+"):], "+%d", &more)
					}
					if got := strings.Count(bar, "● Report") + more; got != 3 {
						t.Errorf("%s: %d of 3 new pages are told:\n%s", where, got, bar)
					}
					for _, sign := range append(signs, name, "? 2Q") {
						if !strings.Contains(bar, sign) {
							t.Errorf("%s: %q is gone:\n%s", where, sign, bar)
						}
					}
					if hidden := pins - strings.Count(bar, "📌 P"); hidden > 0 && !strings.Contains(bar, fmt.Sprintf("📌 +%d", hidden)) {
						t.Errorf("%s: %d pinned pages are not told:\n%s", where, hidden, bar)
					}
				}
				check("Tasks", "[5] Tasks", "NORMAL")
				u.press("g", "9")
				check("the widest main tab", "[9] Decisions", "NORMAL")
				if pins > 0 {
					u.a.openCustomPage(fmt.Sprintf("pin%d", pins))
					check("the last pin", "📌 Pinn", "NORMAL")
				}
				u.add("page", "mine", map[string]any{"title": "Mine"})
				u.a.openCustomPage("mine")
				check("a page without a tab", "▤ Mine", "NORMAL")
				u.press("g", "2")
				u.a.ui.majorMode = "terminal"
				check("live", "[2] Panes", "ctrl+a d")
				u.a.ui.majorMode = "normal"
				if hidden := pins - strings.Count(u.bar(), "📌 P"); hidden > 0 {
					clickHitCenter(u.a, findHitZone(t, u.a, "shell", "badge", "pins", -1))
					if screen := u.screen(); !strings.Contains(screen, "Page Pins") {
						t.Errorf("📌 +N opens the list of pages:\n%s", screen)
					}
				}
			})
		}
	}
}

func TestMessagesStayInASmallTopBar(t *testing.T) {
	u := newPageTabsUI(t, 80)
	for i := range 8 {
		u.add("page", fmt.Sprintf("pin%d", i+1), map[string]any{"title": "Pinned with a name", "pinned": true})
	}
	u.make("Report1")
	u.press("g", "2")
	u.a.ui.majorMode = "terminal"
	u.bar()
	pal := u.a.ui.cache.palette
	badges := append(u.a.topBadges(pal, domain.Facts{}), topBadge{label: "✉ 12  3 flagged", id: "messages"}, topBadge{label: "? 12Q", id: "questions"})
	bar := u.a.planTopBar(80, "", badges, pal)
	var got []string
	for _, b := range bar.badges {
		got = append(got, b.label)
	}
	if got := strings.Join(got, "|"); !strings.HasPrefix(got, "ctrl+a d|✉ 12 ") || !strings.HasSuffix(got, "|? 12Q") {
		t.Errorf("the badges are %q", got)
	}
}
