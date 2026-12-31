package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
)

// titles is the list from top to bottom, with a head in brackets.
func (u *pageTabsUI) titles() string {
	u.t.Helper()
	u.a.refreshCacheIfNeeded()
	var out []string
	for _, row := range u.a.sideRows() {
		if row.head {
			out = append(out, "("+row.page.Title+")")
		} else {
			out = append(out, strings.TrimSpace(row.page.Key+" "+row.page.Title))
		}
	}
	return strings.Join(out, ", ")
}

func (u *pageTabsUI) wantTitles(want string) {
	u.t.Helper()
	if got := u.titles(); !strings.HasPrefix(got, want) {
		u.t.Fatalf("the list is\n%s\nwant\n%s\nstatus: %s", got, want, u.a.ui.statusMsg)
	}
}

const firstPages = "1 Focus, 2 Panes, 3 Feed, 4 Agents, 5 Tasks, 6 Pipelines, 7 Data, 8 Config, 9 Decisions"

func TestPageOrderMovesAreOneChangeAndGoBack(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.set("setting", domain.UndoUserOnlySetting, "value", false)
	u.wantTitles(firstPages)
	before := u.titles()

	u.press("g", "5", "g", "\\", "3", "K", "K")
	if !strings.Contains(u.a.ui.statusMsg, "Tasks is at the top, 4 places up, now g 1") {
		t.Fatalf("status: %s", u.a.ui.statusMsg)
	}
	if text := u.get("setting", domain.PageOrderSetting).StringProp("value"); text != "" {
		t.Fatalf("saved before the presses ended: %q", text)
	}
	u.a.tickPageOrder(time.Now().Add(time.Second))
	u.wantTitles("1 Tasks, 2 Focus, 3 Panes, 4 Feed, 5 Agents")
	u.wantSide(22, "▌1 Tasks", "2 Focus", "J K move", "- hide")

	// Somebody else moves a page in between: only yours goes back.
	u.write("page.move", map[string]any{"page": "Data", "after": "Focus"})
	u.a.tickPageOrder(time.Now())
	u.a.refreshCacheIfNeeded()
	u.a.tickPageOrder(time.Now())
	if !strings.Contains(u.a.ui.statusMsg, "put Data under Focus") {
		t.Fatalf("nobody said who moved Data: %s", u.a.ui.statusMsg)
	}
	u.press("u")
	u.wantTitles("1 Focus, 2 Data, 3 Panes, 4 Feed, 5 Agents, 6 Tasks")
	if msg := u.a.ui.statusMsg; msg != "Tasks is back under Agents" {
		t.Fatalf("status: %s", msg)
	}

	u.write("page.order", map[string]any{"reset": true})
	u.a.refreshCacheIfNeeded()
	if got := u.titles(); got != before {
		t.Fatalf("after the reset:\n%s\nwant\n%s", got, before)
	}
	// Nothing of yours is left: u falls through to record.undo, which skips the agent's reset
	// under undo.user_only=true; record.undo_other reverts the agent's reset cleanly.
	u.press("u")
	if !strings.Contains(u.a.ui.statusMsg, "record.undo_other") {
		t.Fatalf("status: %s", u.a.ui.statusMsg)
	}
	if got := u.titles(); got != before {
		t.Fatalf("u undid agent reset:\n%s\nwant\n%s", got, before)
	}
	if err := u.a.runAction("record.undo_other", nil); err != nil {
		t.Fatal(err)
	}
	u.wantTitles("1 Focus, 2 Data")
}

func TestTakenBackPagesAreDoneAgainAndTakenBackAgain(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.press("g", "5", "g", "\\", "-")
	const hidden = "1 Focus, 2 Panes, 3 Feed, 4 Agents, 5 Pipelines"
	u.wantTitles(hidden)
	for range 2 {
		u.press("u")
		u.wantTitles(firstPages)
		if err := u.a.runAction("record.redo", nil); err != nil {
			t.Fatal(err)
		}
		u.a.refreshCacheIfNeeded()
		u.wantTitles(hidden)
	}
}

func TestPageNumbersAreThePlacesYouSee(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.make("Roadmap")
	u.press("g", "b") // not on a page of its own: nothing happens
	u.write("page.order", map[string]any{"set": "tasks\nfeed\n= Daily\nfocus\ndata\n= Rest\nconfig"})
	u.wantTitles("1 Tasks, 2 Feed, ")
	for _, move := range []string{"", "g \\ G", "close"} {
		if move == "close" {
			u.a.toggleSideGroup(groupTarget + "=Daily")
		}
		for _, p := range u.a.pageRows() {
			if p.Key == "" || p.Kind != "builtin" {
				continue
			}
			u.press("g", p.Key)
			if tab := u.a.currentSideRow(u.a.pageRows()); tab != p.ID && p.ID != string(pagePipelines) {
				t.Errorf("g %s opened %s, the list shows %s there", p.Key, tab, p.Title)
			}
		}
	}
	if got := u.titles(); strings.Contains(got, "3 Focus") {
		t.Fatalf("a page of a closed group has a number: %s", got)
	}
	if err := u.a.runAction("ui.page.goto", map[string]any{"page": "4"}); err != nil || !u.a.ui.onPage(pageTasks) {
		t.Fatalf("page=4 is Tasks for an agent, wherever it stands: %v, %s", err, u.a.ui.page)
	}
	if err := u.a.runAction("ui.page.goto", map[string]any{"page": "Roadmap"}); err != nil || u.a.openPageID() != "roadmap" {
		t.Fatalf("a title opens its page: %v", err)
	}
}

func TestPageGroupsAndHiddenPages(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.press("g", "1", "g", "\\", "j", "j", "N")
	u.press("D", "a", "i", "l", "y", "enter")
	u.wantTitles("1 Focus, 2 Panes, (Daily), 3 Feed, 4 Agents")
	if u.a.sideTabs.Row() != groupTarget+"=Daily" {
		t.Fatalf("the keys are on %s", u.a.sideTabs.Row())
	}
	u.press("j", "k", "space")
	u.wantTitles("1 Focus, 2 Panes, (Daily)")
	u.wantSide(22, "2 Panes", "▸ DAILY")
	u.press("space", "k", "-")
	u.wantTitles("1 Focus, (Daily), 2 Feed")
	u.wantSide(22, "1 hidden")
	u.press("+")
	pickFocused(u.a)
	u.wantTitles("1 Focus, 2 Panes, (Daily), 3 Feed")
	u.press("u", "u")
	u.wantTitles("1 Focus, 2 Panes, (Daily), 3 Feed")
	u.press("u")
	u.wantTitles(firstPages)
}

func TestFixedPageOrderStays(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.write("page.move", map[string]any{"page": "Tasks", "top": true})
	u.set("setting", domain.PageOwnOrderSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.wantTitles(firstPages)
	u.press("g", "5", "g", "\\", "K")
	u.wantTitles(firstPages)
	u.press("esc", "g", "1")
	if !u.a.ui.onPage(pageFocus) {
		t.Fatalf("g 1 opened %s", u.a.ui.page)
	}
	u.set("setting", domain.PageOwnOrderSetting, "value", true)
	u.a.refreshCacheIfNeeded()
	u.wantTitles("1 Tasks, 2 Focus")
}

func TestPageOrderInTheLineAtTheTop(t *testing.T) {
	u := newPageTabsUI(t, 180)
	u.press("g", "5")
	u.want("[1] Focus")
	u.press("g", "\\", "3", "H")
	u.press("esc")
	u.want("[2] Tasks")
	u.press("g", "2")
	if !u.a.ui.onPage(pageTasks) {
		t.Fatalf("g 2 opened %s", u.a.ui.page)
	}
	for w := 60; w < 200; w += 7 {
		u.resize(w, 30)
		if bar := u.bar(); !strings.Contains(bar, "[2] Tasks") {
			t.Fatalf("%d columns: the open page is not in the line:\n%s", w, bar)
		}
	}
}

func TestRowsAreDraggedWithTheMouse(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	pointer := func(name string, kind keymap.MouseKind, y int) {
		u.a.HandleKeyForTest(keymap.Key{Name: name, Mouse: keymap.MouseEvent{Kind: kind, X: 4, Y: y}})
		u.screen()
	}
	u.press("g", "1")
	u.screen()
	focusY := findHitZone(t, u.a, "shell", "tab", string(pageFocus), -1).Rect.Y
	panesY := findHitZone(t, u.a, "shell", "tab", string(pageByPane), -1).Rect.Y
	tasksY := findHitZone(t, u.a, "shell", "tab", string(pageTasks), -1).Rect.Y
	pointer("mouse:left", keymap.MousePress, tasksY) // Tasks
	pointer("mouse:motion", keymap.MouseRelease, panesY)
	pointer("mouse:release", keymap.MouseRelease, panesY)
	u.wantTitles("1 Focus, 2 Tasks, 3 Panes")
	if !u.a.ui.onPage(pageFocus) {
		t.Fatal("a drag opened a page")
	}
	pointer("mouse:left", keymap.MousePress, focusY)
	pointer("mouse:motion", keymap.MouseRelease, tasksY)
	u.press("esc")
	pointer("mouse:release", keymap.MouseRelease, tasksY)
	u.wantTitles("1 Focus, 2 Tasks, 3 Panes")
	clickAt(u.a, 4, panesY)
	if !u.a.ui.onPage(pageTasks) {
		t.Fatalf("a click opened %s", u.a.ui.page)
	}
}

// A page of a later release is seen, but moves no number.
func TestLaterPageTakesNoNumber(t *testing.T) {
	order := domain.PageOrderView{Own: true, Text: "feed\nfocus", Numbers: domain.NumberOfPlace}
	rows := []domain.PageRow{{Kind: "builtin", ID: "focus", Group: domain.PagesMain}, {Kind: "builtin", ID: "walker", Token: "walker", Group: domain.PagesMain}, {Kind: "builtin", ID: "feed", Group: domain.PagesMain}}
	for _, opened := range [][]string{nil, {"walker"}} {
		order.Opened = opened
		row, ok := order.Layout(rows).Row("walker")
		if !ok || row.Key != "" || (row.Sign == domain.PageNew) != (opened == nil) {
			t.Errorf("opened %v: %+v", opened, row)
		}
	}
	if feed, _ := order.Layout(rows).Row("feed"); feed.Key != "1" {
		t.Errorf("Feed has the number %q", feed.Key)
	}
}

func TestOldKeysOfNumbersGoToThePlace(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	rec, err := u.st.Get(context.Background(), domain.Ref{Kind: "binding", ID: "bind.page.g4"})
	if err != nil || rec.StringProp("action") != "ui.page.place" {
		t.Fatalf("g 4 runs %s (%v)", rec.StringProp("action"), err)
	}
}
