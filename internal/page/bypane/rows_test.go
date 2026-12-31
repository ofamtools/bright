package bypane

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/bypane/sections"
	"ofam.dev/mabuchii/internal/page/bypane/worklinks"
)

func (d *data) link(from, edge, to string) {
	ref := func(s string) domain.Ref { kind, id, _ := strings.Cut(s, ":"); return domain.Ref{Kind: kind, ID: id} }
	d.rels = append(d.rels, domain.Relation{From: ref(from), Edge: edge, To: ref(to)})
	d.epoch++
}

// Every lane that a lane, a turn or a link ties to the pane is there, once, the current one
// first; so are the tasks of the pane, its turns and its lanes.
func TestEveryLaneAndTaskOfAPane(t *testing.T) {
	d := shop()
	lane := func(id, title, status string, at int, props map[string]any) {
		props["title"], props["laneStatus"] = title, status
		d.add("lane", id, time.Duration(at)*time.Minute, props)
	}
	lane("lane-led", "Shop rework", "running", 9, map[string]any{"orchestratorPaneId": "pane-ask", "taskId": "task-2"})
	lane("lane-turn", "Guest prices", "done", 5, map[string]any{})
	lane("lane-link", "Old steps", "merged", 7, map[string]any{})
	lane("lane-other", "Not here", "running", 9, map[string]any{"paneId": "pane-work"})
	d.link("pane:pane-ask", "works_on", "lane:lane-link")
	d.link("pane:pane-ask", "works_on", "lane:lane-1")
	d.link("pane:pane-ask", "works_on", "task:task-3")
	d.add("turn", "turn-5", 5*time.Minute, map[string]any{"paneId": "pane-ask", "prompt": "And prices?", "laneId": "lane-turn", "taskId": "task-3"})
	d.add("task", "task-2", 0, map[string]any{"title": "Rework the shop", "status": "todo"})
	d.add("task", "task-3", time.Minute, map[string]any{"title": "Prices", "status": "done"})

	p := open(d, 132, 40)
	names := func(items []worklinks.Item) string {
		var out []string
		for _, item := range items {
			out = append(out, strings.TrimSpace(item.Name()+" "+item.Role()))
		}
		return strings.Join(out, ", ")
	}
	if got := names(p.det.lanes); got != "One-step form current, Shop rework leads, Guest prices, Old steps" {
		t.Errorf("lanes: %s", got)
	}
	if got := names(p.det.tasks); got != "Checkout in one step current, Prices, Rework the shop" {
		t.Errorf("tasks: %s", got)
	}
	d.unset = domain.ByPaneAllLanesSetting
	if p = open(d, 132, 40); len(p.det.lanes) != 1 || len(p.det.tasks) != 1 {
		t.Errorf("with the setting off there is one of each: %s; %s", names(p.det.lanes), names(p.det.tasks))
	}
}

// Many lanes stay a few rows until "+N more" opens them in place, the conversation keeps its
// room, every one can be reached and opened, and h closes the list.
func TestManyLanesOpenInPlace(t *testing.T) {
	d := shop()
	d.disable(sections.BadgeSectionSetting)
	d.disable(sections.DocRowsSetting)
	for i := range 60 {
		d.add("lane", fmt.Sprintf("lane-x%02d", i), time.Duration(-i)*time.Hour, map[string]any{"title": fmt.Sprintf("Older lane %02d", i), "paneId": "pane-ask", "laneStatus": "done"})
	}
	for _, size := range [][2]int{{180, 50}, {132, 40}, {80, 24}} {
		w, h := size[0], size[1]
		p := open(d, w, h)
		show := func() string { return strings.Join(frame(p, d, w, h), "\n") }
		closed := show()
		if !strings.Contains(closed, "● One-step form") || !strings.Contains(closed, " more") || strings.Contains(closed, "Older lane 09") || !strings.Contains(closed, "May guests pay?") {
			t.Fatalf("%dx%d: a few lanes and the conversation:\n%s", w, h, closed)
		}
		press(p, d, "inside", "k", "k") // over the badges to the last row of the lanes
		if p.row != moreLanes {
			t.Fatalf("%dx%d: the focus is on %q", w, h, p.row)
		}
		press(p, d, "open")
		if got := show(); !strings.Contains(got, "show fewer") || !strings.Contains(got, "CONVERSATION") || !strings.Contains(got, "May guests pay?") {
			t.Fatalf("%dx%d: the list opens and the conversation stays:\n%s", w, h, got)
		}
		p.Do(page.Select{Index: p.Facts(d).Cursor.Size - 2}, d) // the last lane
		if got := press(p, d, "open"); len(got) != 1 || got[0].(page.Open).Ref.ID != "lane-x59" || !strings.Contains(show(), "Older lane 59") {
			t.Fatalf("%dx%d: enter opens the last lane, got %#v", w, h, got)
		}
		press(p, d, "h")
		if got := show(); p.row != moreLanes || got != strings.Join(frameAt(d, w, h, moreLanes), "\n") {
			t.Fatalf("%dx%d: h closes the list again, on its last row:\n%s", w, h, got)
		}
	}
}

// frameAt is a new page with the focus on a row of the work.
func frameAt(d *data, w, h int, row string) []string {
	p := open(d, w, h)
	p.side, p.stop, p.row = sideContent, stopWork, row
	return frame(p, d, w, h)
}

// A topic opens in place with its exchanges, the newest first; no text is on screen twice,
// and what has no topic has a row too.
func TestATopicOpensInPlace(t *testing.T) {
	d := talkShop()
	d.add("turn", "turn-6", 5*time.Minute, map[string]any{"paneId": "pane-ask", "prompt": "Thanks.", "response": "You are welcome.", "summary": "A made-up summary"})
	p := open(d, 132, 49) // room for the rows of the documents too
	show := func() string { return strings.Join(frame(p, d, 132, 49), "\n") }
	line := func(text string) int {
		return slices.IndexFunc(strings.Split(show(), "\n"), func(l string) bool { return strings.Contains(l, text) })
	}
	if got := show(); line("▸ ◈ Checkout form") < 0 || line("3 turns") != line("▸ ◈ Checkout form") || line("▸ · No topic") < 0 || !strings.Contains(got, "5 of 5") {
		t.Fatalf("closed rows, and the conversation below:\n%s", got)
	}
	press(p, d, "inside", "k", "k") // up to the last topic, and to the one above it
	p.Do(page.Select{Index: 0}, d)
	press(p, d, "open")
	got := show()
	at := []int{line("▾ ◈ Checkout form"), line("The button is bigger."), line("May guests pay?"), line("Yes, guests can pay now."), line("▸ ◈ Main branch"), line("▸ CONVERSATION")}
	if at[0] < 0 || !slices.IsSorted(at) || strings.Contains(got, "You are welcome.") || strings.Count(got, "The button is bigger.") != 1 {
		t.Fatalf("the exchanges stand in the topic, and the conversation is closed: %v\n%s", at, got)
	}
	if strings.Count(got, "◈ Checkout form") != 1 || strings.Count(got, "◈ Main branch") != 2 {
		t.Fatalf("an exchange names only its other topics:\n%s", got)
	}
	press(p, d, "j", "h") // into it, and to the older exchange
	if line("▾ ◈ Checkout form   2 of 3") < 0 {
		t.Fatalf("the row says which exchange is read:\n%s", show())
	}
	if f := p.Facts(d); f.Focused.ID != "turn-3" || f.Extra["stop"] != stopTalk {
		t.Fatalf("h goes to the older exchange, got %s at %v", f.Focused.ID, f.Extra)
	}
	press(p, d, "topic") // what esc sends
	if got := show(); p.chip != "topi-form" || p.stop != stopTopics || !strings.Contains(got, "4 of 6") && !strings.Contains(got, "3 of 5") {
		t.Fatalf("esc closes it, and the conversation is at the same exchange:\n%s", got)
	}
	p.Do(page.Select{Index: 3}, d) // the turns without a topic
	press(p, d, "open")
	if got := show(); !strings.Contains(got, "▾ · No topic") || !strings.Contains(got, "You are welcome.") || strings.Contains(got, "summary") {
		t.Fatalf("what has no topic is there too:\n%s", got)
	}
}
