// Package bypane is the By pane page: the panes on the left, and on the right what the chosen
// pane works on, the conversation with it one exchange at a time, and badges that open the
// page for what waits there. It only reads.
package bypane

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/talk"
	"bright/internal/render"
)

const (
	sidePanes   = "panes"
	sideContent = "content"

	stopWork   = "work"
	stopBadges = "badges"
	stopTopics = "topics"
	stopTalk   = "talk"

	scrollStep = 3
	// sortEvery is the shortest time between two sorts of the records, however fast they change.
	sortEvery = 300 * time.Millisecond
)

// Page keeps the sorted records, and where the owner reads.
type Page struct {
	panes   list.List
	data    records
	det     detail
	stamp   string
	builtAt time.Time
	wake    time.Time
	loaded  bool

	paneID  string // the chosen pane, kept while panes come and go
	side    string
	stop    string
	badge   string // kind of the badge in focus
	message string // the message that enter went to, while its pane is in front
	read    talk.Reader
	topic   string // only the exchanges about this one
	chip    string // the topic in focus in the row of topics
	fix     talk.Fix
	mine    bool // leave out the texts that the owner did not send

	lastW, lastH int
}

// Spec registers the page. Its keys go first so that esc can leave the right side.
func Spec() page.Spec {
	key := func(name, when string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", When: when, EndsCount: true, Intent: in}
	}
	inside := "side==content && !counting"
	keys := []page.Key{
		key("enter", "", page.Command{Name: "open"}),
		key("esc", "side==content && chosen==topic", page.Command{Name: "topic"}),
		key("esc", "side==content", page.Command{Name: "panes"}),
		key("o", "", page.Command{Name: "topics"}),
		key("c", "", page.Command{Name: "fix"}),
		key("l", "side==panes", page.Command{Name: "inside"}),
		key("right", "side==panes", page.Command{Name: "inside"}),
		key("a", "", page.Command{Name: "pane"}),
		key("t", "", page.Command{Name: "task"}),
		key("L", "", page.Command{Name: "lane"}),
		key("f", "", page.Command{Name: "mine"}),
	}
	for name, step := range map[string]int{"j": 1, "down": 1, "k": -1, "up": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: inside, Intent: page.Command{Name: "move", N: step}})
	}
	// The shell sends h and l only to a page with a cursor, and the badges have none.
	for name, step := range map[string]int{"l": 1, "right": 1, "h": -1, "left": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: inside, Intent: page.Column{Step: step}})
	}
	for name, step := range map[string]int{"ctrl+d": 1, "pgdn": 1, "ctrl+u": -1, "pgup": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: "side==content && stop==talk", Intent: page.Command{Name: "scroll", N: step}})
	}
	return page.Spec{New: func() page.Page { return &Page{side: sidePanes, stop: stopTalk} }, Keys: keys, KeysFirst: true}
}

// WakeAt asks for a redraw when records changed that were not sorted yet.
func (p *Page) WakeAt() time.Time { return p.wake }

// mineOnly is the exchanges that f leaves, and shown the ones about the chosen topic.
func (p *Page) mineOnly() []talk.Exchange {
	if p.mine {
		return talk.Mine(p.det.said())
	}
	return p.det.said()
}

func (p *Page) shown() []talk.Exchange { return p.det.about().Only(p.mineOnly(), p.topic) }

func (p *Page) focusedBadge() (badge, int) {
	i := max(0, slices.IndexFunc(p.det.chips(), func(b badge) bool { return b.kind == p.badge }))
	if i >= len(p.det.chips()) {
		return badge{}, -1
	}
	return p.det.chips()[i], i
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	n := len(p.data.panes())
	f := page.Facts{
		Badge: page.Badge{Text: "◫ By pane", Color: "cyan"},
		Extra: map[string]string{"side": p.side, "stop": p.stop, "topic": p.topic},
	}
	if p.topic != "" {
		f.Extra["chosen"] = "topic"
	}
	if p.message != "" {
		f.Extra["message"] = p.message
	}
	if p.det.known() {
		f.Focused, f.HasFocused = p.det.pane().rec, true
	}
	if p.side == sidePanes {
		top, bottom := p.panes.ViewRange(n)
		f.Cursor = page.Cursor{At: p.panes.At(n), Size: n, Chrome: 5, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true}
		return f
	}
	list := p.shown()
	if ex, ok := p.read.Current(list); ok && p.stop == stopTalk {
		f.Focused = ex.Turn()
		f.Cursor = page.Cursor{At: p.read.At(list), Size: len(list), Chrome: 1, RowHeight: 1}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	var out []page.Effect
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.panes.SetScrolloff(in.Scrolloff)
		p.refresh(s)
	case page.Reveal:
		p.reveal(in.Record, s)
	case page.Select:
		p.message = ""
		if p.side == sidePanes {
			p.choose(in.Index, s)
		} else if p.stop == stopTalk {
			p.read.Show(p.shown(), in.Index)
		}
	case page.Column:
		p.column(in.Step)
	case page.Window:
		if !in.Vertical {
			p.toSide(in.Step > 0)
		}
	case page.Show:
		if i := slices.IndexFunc(p.data.panes(), func(r paneRow) bool { return r.rec.ID == in.Record.ID }); i >= 0 {
			p.choose(i, s)
		}
	case page.Click:
		out = p.click(in, s)
	case page.Wheel:
		if in.Kind == "pane" {
			p.choose(p.panes.At(len(p.data.panes()))+in.Delta, s)
		} else {
			p.read.ScrollBy(in.Delta * scrollStep)
		}
	case page.Command:
		out = p.command(in, s)
	}
	p.settle()
	return out
}

// refresh sorts the records again when they changed, and stays on the same pane.
func (p *Page) refresh(s page.Snapshot) {
	var live strings.Builder
	for rec := range s.LivePanes() {
		live.WriteString(rec.ID + rec.StringProp("runStatus") + " ")
	}
	stamp := fmt.Sprintf("%d %d %q %s", s.Epoch(), s.Version(), s.Search(), live.String())
	now := s.Now()
	switch {
	case stamp == p.stamp:
		p.wake = time.Time{}
		return
	case p.loaded && now.Sub(p.builtAt) < sortEvery:
		p.wake = p.builtAt.Add(sortEvery)
		return
	}
	p.data, p.stamp, p.builtAt, p.loaded, p.wake = load(s), stamp, now, true, time.Time{}
	n := len(p.data.panes())
	if i := slices.IndexFunc(p.data.panes(), func(r paneRow) bool { return r.rec.ID == p.paneID }); i >= 0 {
		p.panes.Select(i, n)
	}
	p.det = detail{}
	if n > 0 {
		row := p.data.panes()[p.panes.At(n)]
		if row.rec.ID != p.paneID {
			p.moveTo(row.rec.ID)
		}
		p.det = p.data.detail(s, row)
	}
}

func (p *Page) choose(i int, s page.Snapshot) {
	n := len(p.data.panes())
	if n == 0 {
		return
	}
	p.panes.Select(i, n)
	row := p.data.panes()[p.panes.At(n)]
	if row.rec.ID == p.paneID && p.det.known() {
		return
	}
	p.moveTo(row.rec.ID)
	p.det = p.data.detail(s, row)
}

// moveTo starts on another pane: at its newest exchange, about any topic.
func (p *Page) moveTo(paneID string) {
	p.paneID, p.badge, p.topic, p.chip = paneID, "", "", ""
	p.read.Stay("")
}

// toSide moves the focus to the right side, where it starts on the conversation, or back.
func (p *Page) toSide(content bool) {
	if content && p.det.known() && p.side == sidePanes {
		p.side, p.stop = sideContent, stopTalk
	} else if !content {
		p.side = sidePanes
	}
}

// column is h and l: between exchanges, between badges, and out to the panes on the left.
func (p *Page) column(step int) {
	switch {
	case p.side == sidePanes:
		p.toSide(step > 0)
	case p.stop == stopTalk:
		p.read.Show(p.shown(), p.read.At(p.shown())+step)
	case p.stop == stopTopics:
		p.stepTopic(step)
	case p.stop == stopBadges:
		_, i := p.focusedBadge()
		if next := i + step; next >= 0 && next < len(p.det.chips()) {
			p.badge = p.det.chips()[next].kind
		} else if next < 0 {
			p.side = sidePanes
		}
	case step < 0:
		p.side = sidePanes
	}
}

// stops are the things on the right side that can have the focus, from the top.
func (p *Page) stops() []string {
	out := []string{stopWork}
	if len(p.det.chips()) > 0 {
		out = append(out, stopBadges)
	}
	if len(p.chips()) > 0 {
		out = append(out, stopTopics)
	}
	if len(p.shown()) > 0 {
		out = append(out, stopTalk)
	}
	return out
}

// move goes to the next thing above or below. Inside a long exchange it scrolls first.
func (p *Page) move(step int) {
	if p.stop == stopTalk && p.read.Step(step*scrollStep) {
		return
	}
	stops := p.stops()
	if next := slices.Index(stops, p.stop) + step; next >= 0 && next < len(stops) {
		p.stop = stops[next]
	}
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "pane":
		p.side = sidePanes
		p.choose(in.Index, s)
		if in.Double {
			p.toSide(true)
		}
	case "badge":
		p.side, p.stop, p.badge = sideContent, stopBadges, in.ID
		if in.Double {
			return p.open(s)
		}
	case "topic":
		p.side, p.stop, p.chip = sideContent, stopTopics, in.ID
		return p.openTopic()
	case "stop":
		p.side, p.stop = sideContent, in.ID
	}
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	if out, ok := p.topicCommand(in, s); ok {
		return out
	}
	switch in.Name {
	case "open":
		return p.open(s)
	case "inside":
		p.toSide(true)
	case "panes":
		p.side = sidePanes
	case "move":
		p.move(in.N)
	case "scroll":
		p.read.ScrollBy(in.N * max(scrollStep, p.layout().talkRows/2))
	case "mine":
		p.mine = !p.mine
		p.read.ScrollBy(-p.read.Scroll())
		others := len(p.det.said()) - len(p.mineOnly())
		if !p.mine {
			return []page.Effect{page.Status{Text: "Showing every text again"}}
		}
		return []page.Effect{page.Status{Text: fmt.Sprintf("Hid %s that you did not send · f shows them", plural(others, "text"))}}
	case "question":
		kind, id, _ := strings.Cut(in.Arg, ":")
		if rec, ok := s.Record(domain.Ref{Kind: kind, ID: id}); ok {
			return []page.Effect{page.Follow{Record: rec}}
		}
		return nil
	case "record":
		kind, id, _ := strings.Cut(in.Arg, ":")
		return []page.Effect{page.Open{Ref: domain.Ref{Kind: kind, ID: id}}}
	}
	if !p.det.known() {
		return nil
	}
	switch in.Name {
	case "pane":
		if !p.det.pane().open {
			return []page.Effect{page.Follow{Record: p.det.pane().rec}}
		}
		return []page.Effect{page.Attach{Pane: p.paneID, OnAgents: true}}
	case "task":
		if p.det.taskKey() == "" {
			return []page.Effect{page.Status{Text: "This pane has no task", IsErr: true}}
		}
		return []page.Effect{page.Follow{Record: domain.Record{Kind: "task", ID: p.det.taskKey()}}}
	case "lane":
		if p.det.laneKey() == "" {
			return []page.Effect{page.Status{Text: "This pane has no lane", IsErr: true}}
		}
		return []page.Effect{page.Open{Ref: domain.Ref{Kind: "lane", ID: p.det.laneKey()}}}
	}
	return nil
}

// open is enter: it goes to the right side, or opens the page for the thing in focus.
func (p *Page) open(s page.Snapshot) []page.Effect {
	if !p.det.known() {
		return nil
	}
	if p.side == sidePanes {
		p.toSide(true)
		return nil
	}
	switch p.stop {
	case stopWork:
		if p.det.taskKey() != "" {
			return p.command(page.Command{Name: "task"}, s)
		}
		return p.command(page.Command{Name: "lane"}, s)
	case stopTalk:
		if ex, ok := p.read.Current(p.shown()); ok {
			return []page.Effect{page.Follow{Record: ex.Turn()}}
		}
	case stopTopics:
		return p.openTopic()
	case stopBadges:
		b, i := p.focusedBadge()
		if i < 0 {
			return nil
		}
		switch {
		case b.kind == "questions":
			groups := questionGroups(b.recs)
			if len(groups) == 1 {
				return []page.Effect{page.Follow{Record: b.recs[0]}}
			}
			// Decisions shows one group at a time, so the owner picks which one.
			pick := page.Pick{Title: b.label + " of " + p.det.pane().title, Hint: "enter opens that group in Decisions", Arg: "question"}
			for _, g := range groups {
				pick.Choices = append(pick.Choices, page.Choice{
					ID: g[0].Ref().String(), Label: questionGroupTitle(g[0]), Detail: g[0].Title(), Badge: plural(len(g), "decision"),
				})
			}
			return []page.Effect{pick}
		case b.kind == "messages":
			return []page.Effect{page.Run{Action: "ui.message.review", Args: map[string]any{"paneId": p.paneID}}}
		case len(b.recs) == 1:
			return []page.Effect{page.Open{Ref: b.recs[0].Ref()}}
		}
		pick := page.Pick{Title: b.label + " of " + p.det.pane().title, Hint: "enter opens it", Arg: "record"}
		for _, rec := range b.recs {
			pick.Choices = append(pick.Choices, page.Choice{
				ID: rec.Kind + ":" + rec.ID, Label: rec.Title(), Detail: rec.StringProp("status"), Badge: domain.AgeSince(rec.UpdatedAt, s.Now()),
			})
		}
		return []page.Effect{pick}
	}
	return nil
}

// settle brings the focus and the scroll positions back into range.
func (p *Page) settle() {
	p.settleTopics()
	if stops := p.stops(); !slices.Contains(stops, p.stop) {
		p.stop = stops[len(stops)-1]
	}
	if _, i := p.focusedBadge(); i >= 0 {
		p.badge = p.det.chips()[i].kind
	}
	if !p.det.known() {
		p.side = sidePanes
	}
	lay := p.layout()
	if !lay.ok {
		return
	}
	rows := p.data.panes()
	p.panes.SettleHeightsWithScrolloff(len(rows), lay.listRows, p.panes.Scrolloff(), func(row int, first bool) int {
		return rowHeight(rows, row, first)
	})
	var lines []talk.Line
	if ex, ok := p.read.Current(p.shown()); ok {
		lines = talk.Body(ex, p.look(time.Time{}), lay.w, render.DefaultPalette())
	}
	p.read.Settle(lines, lay.talkRows)
}

// rowHeight is one line, and more for the heading of a group above it.
func rowHeight(rows []paneRow, row int, first bool) int {
	switch {
	case first:
		return 2
	case row > 0 && row < len(rows) && rows[row].group != rows[row-1].group:
		return 3
	}
	return 1
}
