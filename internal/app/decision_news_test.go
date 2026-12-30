package app

import (
	"io"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func (u *pageTabsUI) ask(id, pane string) {
	u.t.Helper()
	u.add("decision", id, map[string]any{"title": "Which one, " + id + "?", "status": "open", "direction": "from_agent", "paneId": pane})
}

// twoPanes are side by side on Agents. The second one asked.
func twoPanes(t *testing.T) (u *pageTabsUI, quiet, asks render.Rect) {
	u = newSideTabsUI(t, 180, 40)
	u.set("setting", domain.NestedPaneNavSetting, "value", false)
	u.set("setting", domain.PanesReplacesAgentsSetting, "value", false)
	u.a.refreshCacheIfNeeded()
	u.mux.add("p-1", "One", "", "running")
	u.mux.add("p-2", "Two", "", "running")
	u.press("g", "4")
	u.ask("ask1", "p-2")
	u.screen()
	return u, findHitZone(t, u.a, "page", "pane_slot", "p-1", -1).Rect, findHitZone(t, u.a, "page", "pane_slot", "p-2", -1).Rect
}

func (u *pageTabsUI) corners(r render.Rect) (first, last vt.Color) {
	u.a.RenderFrame(io.Discard)
	return u.a.screen.CellAt(r.X, r.Y).FG, u.a.screen.CellAt(r.X+r.W-1, r.Y+r.H-1).FG
}

func TestADecisionIsNewUntilItWasOnTheScreen(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.ask("ask1", "")
	u.want("◆ 1 new decision", "Q ")
	u.wantSide(22, "Decisions", "◆1")
	u.press("g", "2")
	u.want("◆ 1 new decision")
	history := func() int {
		rows, err := u.st.RecordHistory(t.Context(), domain.Ref{Kind: "decision", ID: "ask1"}, 9)
		if err != nil {
			t.Fatal(err)
		}
		return len(rows)
	}
	before := history()

	u.press("g", "8")
	u.screen() // the frame in which it was seen
	u.want("? 1Q", "new decision")
	if s := u.screen(); !strings.Contains(s, "◆ 1 new · N next") || !strings.Contains(s, "◆ Which one, ask1") {
		t.Errorf("the page does not say which one is new:\n%s", s)
	}
	if now := history(); now != before {
		t.Errorf("looking wrote %d history rows", now-before)
	}
	u.press("g", "4")
	u.screen()
	u.press("g", "8")
	if s := u.screen(); strings.Contains(s, "◆ Which one") {
		t.Errorf("it is still new after coming back:\n%s", s)
	}

	// It comes in while nobody is at the keys.
	u.a.queue.keyed(time.Now().Add(-time.Minute))
	u.ask("ask2", "")
	u.want("◆ 1 new decision")
	u.press("k")
	u.screen()
	u.want("? 2Q")
}

func TestTheSignOpensTheFirstNewDecision(t *testing.T) {
	u := newSideTabsUI(t, 180, 40)
	u.ask("old", "p-1")
	u.press("g", "8")
	u.screen()
	u.press("g", "4")
	u.ask("first", "p-2")
	u.ask("second", "p-3")
	u.want("◆ 2 new decisions")
	clickHitCenter(u.a, findHitZone(t, u.a, "shell", "badge", "questions", -1))
	focused := func() string {
		f, _ := u.a.hostedFacts()
		return f.Focused.ID
	}
	if got := focused(); u.a.ui.currentPage() != pageQuestions || got != "first" {
		t.Fatalf("a click opened %q", got)
	}
	u.screen()
	u.press("N")
	if got := focused(); got != "second" {
		t.Errorf("N went to %q", got)
	}
}

func TestThePaneThatAsksHasAGradientBorder(t *testing.T) {
	u, quiet, asks := twoPanes(t)
	pal := u.a.ui.cache.palette
	u.set("setting", domain.DecisionMovementSetting, "value", false)
	if first, last := u.corners(asks); first != pal.Violet || last != pal.Magenta {
		t.Errorf("the corners are %v and %v", first, last)
	}
	for style, start := range map[string]vt.Color{domain.BorderGradientAmber: pal.Amber, domain.BorderGradientTeal: pal.Teal} {
		u.set("setting", domain.DecisionBorderSetting, "value", style)
		if first, last := u.corners(asks); first != start || last != pal.Magenta {
			t.Errorf("%s: the corners are %v and %v", style, first, last)
		}
	}
	if first, last := u.corners(quiet); first != last {
		t.Errorf("the other pane has a gradient too: %v and %v", first, last)
	}
	u.press("l") // the focus goes there
	u.screen()
	if c := u.a.screen.CellAt(asks.X, asks.Y+3); c.Rune != '▌' || c.FG == pal.Amber || c.FG == pal.Magenta {
		t.Errorf("the bar of the focus is %+v", c)
	}
	u.set("setting", domain.DecisionBorderSetting, "value", domain.BorderPlain)
	if first, last := u.corners(asks); first != pal.Magenta || last != pal.Magenta {
		t.Errorf("plain: the corners are %v and %v", first, last)
	}
	u.set("setting", domain.DecisionBorderSetting, "value", domain.BorderOff)
	if first, last := u.corners(asks); first != last || first == pal.Magenta {
		t.Errorf("off: the corners are %v and %v", first, last)
	}
}

func TestTheBorderMovesForFiveSecondsOnly(t *testing.T) {
	u, _, _ := twoPanes(t)
	rec, err := u.st.Get(t.Context(), domain.Ref{Kind: "decision", ID: "ask1"})
	if err != nil {
		t.Fatal(err)
	}
	n := u.a.newDecisions()
	frames := func(from time.Duration) (count int) {
		n.frame(rec.CreatedAt.Add(runTime), rec.CreatedAt.Add(from))
		for at := from; at < 7*time.Second; at += 16 * time.Millisecond {
			if now := rec.CreatedAt.Add(at); n.due(now) {
				count++
				u.a.settleDecisionNews(now)
			}
		}
		return count
	}
	if got := frames(0); got < 50 || got > 76 {
		t.Errorf("%d frames in 5 seconds", got)
	}
	if got := frames(runTime); got > 1 {
		t.Errorf("%d frames after it", got)
	}
	u.press("g", "5")
	u.screen()
	n.visit(pageTasks, false, rec.CreatedAt) // a frame without the list
	u.a.settleDecisionNews(rec.CreatedAt.Add(time.Second))
	if n.due(rec.CreatedAt.Add(2 * time.Second)) {
		t.Error("it draws for a pane that is not on the screen")
	}
}

func TestTheRowRunsAfterANewDecisionAndEnds(t *testing.T) {
	for _, place := range []string{domain.TabsAtSide, domain.TabsAtTop} {
		u := newSideTabsUI(t, 180, 40)
		u.set("setting", domain.TabsPlaceSetting, "value", place)
		u.set("setting", domain.DecisionBorderSetting, "value", domain.BorderOff)
		u.press("g", "4")
		colors := func() int {
			u.screen()
			r, seen := findHitZone(t, u.a, "shell", "tab", string(pageQuestions), -1).Rect, map[vt.Color]bool{}
			for i := range r.W {
				seen[u.a.screen.CellAt(r.X+i, r.Y).BG] = true
			}
			return len(seen)
		}
		if got := colors(); got != 1 {
			t.Errorf("%s: %d colours before", place, got)
		}
		for _, id := range []string{"ask1", "ask2"} {
			u.ask(id, "")
			if got := colors(); got < 5 || !u.a.decisions.due(time.Now().Add(runGap)) {
				t.Errorf("%s: after %s the row has %d colours", place, id, got)
			}
			u.a.decisions.last = time.Now().Add(-runTime)
			if got := colors(); got != 1 || u.a.decisions.due(time.Now().Add(time.Minute)) {
				t.Errorf("%s: it does not end after %s: %d colours", place, id, got)
			}
		}
	}
}

func TestTheSignIsSmallInASmallWindowOrWhenYouSaySo(t *testing.T) {
	u := newPageTabsUI(t, 64)
	u.ask("ask1", "")
	u.ask("ask2", "")
	u.make("Report1", "Report2")
	u.want("◆ 2")
	u.press("g", "2")
	u.a.ui.majorMode = "terminal" // you type in a pane
	u.want("◆ 2", "decisions")
	u.a.ui.majorMode = "normal"
	u.resize(180, 30)
	u.want("◆ 2 new decisions")
	u.set("setting", domain.DecisionTopRowSetting, "value", domain.TopRowBadge)
	u.want("◆ 2", "decisions")
}
