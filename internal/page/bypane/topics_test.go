package bypane

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/talk"
	"ofam.dev/mabuchii/internal/render"
)

// talkShop is the shop with topics: the checkout form in turns 1 and 3, guests (a part of it)
// in turn 3, git in turn 2.
func talkShop() *data {
	d := shop()
	d.add("topic", "topi-form", 0, map[string]any{"title": "Checkout form", "color": "violet"})
	d.add("topic", "topi-guest", 0, map[string]any{"title": "Guest checkout", "parentId": "topi-form"})
	d.add("topic", "topi-git", 0, map[string]any{"title": "Main branch"})
	d.add("turn", "turn-5", 4*time.Minute, map[string]any{"paneId": "pane-ask", "prompt": "The button is too small and push main please", "response": "The button is bigger.\n\nMain is pushed."})
	d.about("turn-1", "topi-form")
	d.about("turn-2", "topi-git")
	d.about("turn-3", "topi-guest")
	d.about("turn-5", "topi-form", "The button is too small", "The button is bigger.")
	d.about("turn-5", "topi-git", "push main please", "Main is pushed.")
	return d
}

func TestOneTopicOfAPane(t *testing.T) {
	d := talkShop()
	d.unset = domain.ByPaneTopicRowsSetting
	p := open(d, 132, 40)
	show := func() string { return strings.Join(frame(p, d, 132, 40), "\n") }
	if got := show(); !strings.Contains(got, "TOPICS    All 4    ◈ Checkout form 3    ◈ Main branch 2    ◈ Guest checkout 1") || !strings.Contains(got, "4 of 4") {
		t.Fatalf("the row counts the topics of the pane, a topic with its parts:\n%s", got)
	}
	press(p, d, "inside", "k", "l", "open") // up to the topics, to the first one, only that
	got := show()
	if !strings.Contains(got, "CONVERSATION   ◈ Checkout form   3 of 3   newest · h older · esc every topic") {
		t.Fatalf("enter shows only the exchanges about the topic:\n%s", got)
	}
	if !strings.Contains(got, "▎The button is too small and push main please") || !strings.Contains(got, "▎The button is bigger.") || strings.Contains(got, "▎Main is pushed.") {
		t.Fatalf("only the parts about it have a mark:\n%s", got)
	}
	press(p, d, "h", "h")
	if got := show(); !strings.Contains(got, "1 of 3") || !strings.Contains(got, "Make the checkout one step.") {
		t.Fatalf("h skips the exchange about something else:\n%s", got)
	}
	if f := p.Facts(d); f.Extra["topic"] != "topi-form" {
		t.Fatalf("esc must know that a topic is chosen: %v", f.Extra)
	}
	press(p, d, "topic") // what esc sends
	if got := show(); !strings.Contains(got, "1 of 4") {
		t.Fatalf("esc shows every topic again, on the same exchange:\n%s", got)
	}
	if pick, ok := press(p, d, "topics")[0].(page.Pick); !ok || len(pick.Choices) != 4 || pick.Choices[1].Label != "Checkout form" || pick.Choices[1].Badge != "3 exchanges" {
		t.Fatalf("o lists the topics of the pane, got %#v", pick)
	}
}

// The words about something else are dim in the same line.
func TestTheRestIsDim(t *testing.T) {
	d := talkShop()
	d.unset = domain.ByPaneTopicRowsSetting
	p := open(d, 132, 40)
	p.Do(page.Command{Name: "topic", Arg: "topi-form"}, d)
	p.Do(page.Settle{W: 132, H: 40}, d)
	pal, screen := render.DefaultPalette(), render.NewScreen(132, 40)
	p.Draw(page.Canvas{Screen: screen, Area: render.Rect{W: 132, H: 40}, Palette: pal, Live: true}, d)
	lay := p.layout()
	y := lay.talkY + headingH + 3 // below heading spacing, who said it, its topics and a blank line
	if a, b := screen.CellAt(lay.x+2, y), screen.CellAt(lay.x+2+len("The button is too small and "), y); a.FG != pal.Text || b.FG != pal.Muted || b.Rune != 'p' {
		t.Fatalf("got %+v and %+v", a, b)
	}
}

func TestAWrongTopicIsFixedOnTheSpot(t *testing.T) {
	d := talkShop()
	p := open(d, 132, 40)
	which := press(p, d, "fix")[0].(page.Pick) // two topics: it asks which one is wrong
	if which.Arg != talk.FixWhich || len(which.Choices) != 3 {
		t.Fatalf("got %#v", which)
	}
	to := p.Do(page.Command{Name: which.Arg, Arg: "topi-git"}, d)[0].(page.Pick)
	if to.Create != "topic" || to.Choices[0].Label != "No topic" {
		t.Fatalf("got %#v", to)
	}
	run := p.Do(page.Command{Name: to.Arg, Arg: "topi-guest"}, d)[0].(page.Run)
	if run.Action != "topic.change" || run.Args["turnId"] != "turn-5" || run.Args["id"] != "topi-git" || run.Args["topic"] != "Guest checkout" {
		t.Fatalf("got %#v", run)
	}
	// With a topic chosen, that is the wrong one.
	p.Do(page.Command{Name: "topic", Arg: "topi-form"}, d)
	to = press(p, d, "fix")[0].(page.Pick)
	run = p.Do(page.Command{Name: to.Arg, Arg: to.Choices[0].ID}, d)[0].(page.Run)
	if run.Action != "topic.unlink" || run.Args["id"] != "topi-form" {
		t.Fatalf("got %#v", run)
	}
}

func TestTopicsAreOffWithTheSetting(t *testing.T) {
	d := talkShop()
	d.off = true
	if got := strings.Join(frame(open(d, 132, 40), d, 132, 40), "\n"); strings.Contains(got, "TOPICS") || strings.Contains(got, "topic") || strings.Contains(got, "◈") {
		t.Fatalf("nothing about topics is shown:\n%s", got)
	}
}

// Both ways to read a conversation scroll past the end up to the margin, and come back when the setting goes off.
func TestAConversationScrollsPastItsEnd(t *testing.T) {
	for _, topic := range []string{"", "topi-form"} {
		d := talkShop()
		d.offSettings = map[string]bool{}
		p := open(d, 132, 40)
		settle := func() { p.Do(page.Settle{W: 132, H: 40, Scrolloff: 3}, d) }
		left := func() int {
			if p.stacked() {
				return len(p.story.Shown(p.shown(), p.bodyIn(p.layout().w-storyIn)))
			}
			return len(p.talkLines) - p.read.Scroll()
		}
		press(p, d, "inside")
		if topic != "" {
			p.Do(page.Command{Name: "topic", Arg: topic}, d)
		} else {
			p.Do(page.Select{Index: slices.IndexFunc(p.shown(), func(ex talk.Exchange) bool { return ex.Turn().ID == "turn-1" })}, d)
		}
		settle()
		if f := p.Facts(d); f.Extra["wheel"] != "text" {
			t.Fatalf("topic %q: the shell must know that the wheel scrolls text: %v", topic, f.Extra)
		}
		for range 100 {
			p.Do(page.Wheel{Delta: 3}, d)
			settle()
		}
		frame(p, d, 132, 40)
		settle()
		if got := left(); got != 4 {
			t.Errorf("topic %q: %d lines are left past the end, want 4", topic, got)
		}
		d.offSettings[domain.ScrollPastEndSetting] = true
		settle()
		if got := left(); got < p.layout().talkRows-1 {
			t.Errorf("topic %q: with the setting off %d lines are in sight of %d", topic, got, p.layout().talkRows)
		}
	}
}

func TestByPaneHeadingsHaveSpaceBeforeAndAfter(t *testing.T) {
	d := talkShop()
	d.disable(domain.NestedPaneNavSetting)
	p := open(d, 140, 46)
	lines := frame(p, d, 140, 46)
	lay := p.layout()
	rightSlice := func(y int) string {
		if y < 0 || y >= len(lines) {
			return ""
		}
		r := []rune(lines[y])
		if lay.x >= len(r) {
			return ""
		}
		return strings.TrimSpace(string(r[lay.x:]))
	}
	for _, want := range []string{"WORKING ON", "TOPICS", "CONVERSATION"} {
		idx := -1
		for y := range lines {
			if strings.Contains(rightSlice(y), want) {
				idx = y
				break
			}
		}
		if idx <= 0 || idx >= len(lines)-1 {
			t.Fatalf("heading %q not found in interior rows:\n%s", want, strings.Join(lines, "\n"))
		}
		if before := rightSlice(idx - 1); before != "" {
			t.Errorf("heading %q (row %d) should have blank space before it, got %q", want, idx, before)
		}
		if after := rightSlice(idx + 1); after != "" {
			t.Errorf("heading %q (row %d) should have blank space after it, got %q", want, idx, after)
		}
	}
}

func TestConversationScrollMarkersAboveAndBelow(t *testing.T) {
	d := shop()
	d.disable(domain.NestedPaneNavSetting)
	p := open(d, 132, 36)
	press(p, d, "open", "h", "h") // select turn-1 (60+ bullet lines)

	// At top of long conversation: bottom marker visible, top marker absent.
	top := strings.Join(frame(p, d, 132, 36), "\n")
	if strings.Contains(top, scrollMoreAbove) {
		t.Errorf("at scroll=0 should not show top marker:\n%s", top)
	}
	if !strings.Contains(top, scrollMoreBelow) {
		t.Errorf("at scroll=0 of long conversation should show bottom marker %q:\n%s", scrollMoreBelow, top)
	}

	// Scroll down into the middle: both top and bottom markers visible.
	press(p, d, "j", "j")
	mid := strings.Join(frame(p, d, 132, 36), "\n")
	if !strings.Contains(mid, scrollMoreAbove) || !strings.Contains(mid, scrollMoreBelow) {
		t.Errorf("mid-scroll should show both markers (%q and %q):\n%s", scrollMoreAbove, scrollMoreBelow, mid)
	}

	// Scroll all the way to the bottom (with scroll-past-end disabled): top marker visible, bottom absent.
	d.disable(domain.ScrollPastEndSetting)
	for range 40 {
		press(p, d, "j")
	}
	bot := strings.Join(frame(p, d, 132, 36), "\n")
	if !strings.Contains(bot, scrollMoreAbove) {
		t.Errorf("at bottom should show top marker %q:\n%s", scrollMoreAbove, bot)
	}
	if strings.Contains(bot, scrollMoreBelow) {
		t.Errorf("at bottom should not show bottom marker %q:\n%s", scrollMoreBelow, bot)
	}
}
