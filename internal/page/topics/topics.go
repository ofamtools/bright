// Package topics is the Topics page: every topic as a tree on the left, and on the right all
// that was said about the chosen one in any pane, and what else is linked to it.
package topics

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
	"bright/internal/page/talk"
	"bright/internal/render"
)

const (
	sideTopics  = "topics"
	sideContent = "content"

	stopAbout  = "about"
	stopBadges = "badges"
	stopTalk   = "talk"

	scrollStep = 3
	sortEvery  = 300 * time.Millisecond
)

// Page keeps the sorted records, and where the owner reads.
type Page struct {
	rows    list.List
	data    records
	search  *searchbox.Box
	stamp   string
	builtAt time.Time
	wake    time.Time
	loaded  bool

	topicID string // the chosen topic, kept while topics come and go
	side    string
	stop    string
	badge   string // the noun of the badge in focus
	read    talk.Reader
	fix     talk.Fix
	mine    bool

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
		key("esc", "side==content", page.Command{Name: "topics"}),
		key("l", "side==topics", page.Command{Name: "inside"}),
		key("right", "side==topics", page.Command{Name: "inside"}),
		key("a", "side==content", page.Command{Name: "pane"}),
		key("f", "", page.Command{Name: "mine"}),
		key("c", "side==content", page.Command{Name: "fix"}),
		key("R", "side==topics", page.Command{Name: "rename"}),
		key("m", "side==topics", page.Command{Name: "merge"}),
		key(">", "side==topics", page.Command{Name: "below"}),
		key(domain.RepliesKey, "side==content && stop==talk", page.Command{Name: "replies"}),
	}
	for name, step := range map[string]int{"j": 1, "down": 1, "k": -1, "up": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: inside, Intent: page.Command{Name: "move", N: step}})
	}
	for name, step := range map[string]int{"l": 1, "right": 1, "h": -1, "left": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: inside, Intent: page.Column{Step: step}})
	}
	for name, step := range map[string]int{"ctrl+d": 1, "pgdn": 1, "ctrl+u": -1, "pgup": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: "side==content && stop==talk", Intent: page.Command{Name: "scroll", N: step}})
	}
	return page.Spec{
		New:  func() page.Page { return &Page{side: sideTopics, stop: stopTalk, search: searchbox.New()} },
		Keys: keys, KeysFirst: true,
	}
}

// WakeAt asks for a redraw when records changed that were not sorted yet.
func (p *Page) WakeAt() time.Time { return p.wake }

func (p *Page) shown() []talk.Exchange {
	said := p.data.saidAbout(p.topicID)
	if p.mine {
		return talk.Mine(said)
	}
	return said
}

func (p *Page) focusedBadge() (badge, int) {
	badges := p.data.linkedTo(p.topicID)
	i := max(0, slices.IndexFunc(badges, func(b badge) bool { return b.kind == p.badge }))
	if i >= len(badges) {
		return badge{}, -1
	}
	return badges[i], i
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	n := len(p.data.tree())
	f := page.Facts{
		Badge:   page.Badge{Text: "◈ Topics", Color: "teal"},
		Search:  p.search.Facts(),
		ModeFor: "topic",
		NewKind: "topic",
		Extra:   map[string]string{"side": p.side, "stop": p.stop},
	}
	if rec, ok := p.data.topics().Get(p.topicID); ok {
		f.Focused, f.HasFocused = rec, true
	}
	if p.side == sideTopics {
		top, bottom := p.rows.ViewRange(n)
		f.Cursor = page.Cursor{At: p.rows.At(n), Size: n, Chrome: 5, RowHeight: 1, ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true}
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
		p.rows.SetScrolloff(in.Scrolloff)
		p.refresh(s, false)
	case page.Search:
		before := p.search.Text()
		p.search.Do(in)
		p.refresh(s, true)
		if text := p.search.Text(); text != "" && text != before {
			p.choose(p.data.bestMatch())
		}
	case page.Select:
		if p.side == sideTopics {
			p.choose(in.Index)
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
		p.reveal(in.Record, s)
	case page.Reveal:
		p.reveal(in.Record, s)
	case page.Created:
		p.reveal(in.Record, s)
	case page.Click:
		out = p.click(in, s)
	case page.Wheel:
		if in.Kind == "row" {
			p.choose(p.rows.At(len(p.data.tree())) + in.Delta)
		} else {
			p.read.ScrollBy(in.Delta * scrollStep)
		}
	case page.Command:
		out = p.command(in, s)
	}
	p.settle()
	return out
}

// refresh sorts the records again when they or the search changed, and stays on the topic.
func (p *Page) refresh(s page.Snapshot, now bool) {
	stamp := fmt.Sprintf("%d %d %q %s", s.Epoch(), s.Version(), p.search.Text(), searchbox.Mode(s, "topic").ID)
	switch {
	case stamp == p.stamp:
		p.wake = time.Time{}
		return
	case p.loaded && !now && s.Now().Sub(p.builtAt) < sortEvery:
		p.wake = p.builtAt.Add(sortEvery)
		return
	}
	p.data = load(s, p.search.Matcher(s, "topic"))
	p.stamp, p.builtAt, p.loaded, p.wake = stamp, s.Now(), true, time.Time{}
	if i := p.data.rowOf(p.topicID); i >= 0 {
		p.rows.Select(i, len(p.data.tree()))
		return
	}
	p.topicID = ""
	p.choose(p.rows.At(len(p.data.tree())))
}

// reveal goes to a topic, or to a turn under its first topic. A search that hides it ends.
func (p *Page) reveal(rec domain.Record, s page.Snapshot) {
	topic := rec.ID
	p.refresh(s, true)
	if rec.Kind == "turn" {
		topic = ""
		if links := p.data.topics().Of(rec.ID); len(links) > 0 {
			topic = links[0].TopicID
		}
	}
	if _, ok := p.data.topics().Get(topic); !ok {
		return
	}
	if p.data.rowOf(topic) < 0 {
		p.search.Do(page.Search{Op: "clear"})
		p.refresh(s, true)
	}
	p.choose(p.data.rowOf(topic))
	p.side = sideTopics
	if rec.Kind == "turn" {
		p.toSide(true)
		p.read.Stay(rec.ID)
	}
}

func (p *Page) choose(i int) {
	rows := p.data.tree()
	if len(rows) == 0 {
		return
	}
	p.rows.Select(i, len(rows))
	if id := rows[p.rows.At(len(rows))].id; id != p.topicID {
		p.topicID, p.badge = id, ""
		p.read.Stay("")
	}
}

func (p *Page) toSide(content bool) {
	if content && p.topicID != "" && p.side == sideTopics {
		p.side, p.stop = sideContent, stopTalk
	} else if !content {
		p.side = sideTopics
	}
}

// column is h and l: between exchanges, between badges, and out to the topics on the left.
func (p *Page) column(step int) {
	switch {
	case p.side == sideTopics:
		p.toSide(step > 0)
	case p.stop == stopTalk:
		p.read.Show(p.shown(), p.read.At(p.shown())+step)
	case p.stop == stopBadges:
		badges := p.data.linkedTo(p.topicID)
		_, i := p.focusedBadge()
		if next := i + step; next >= 0 && next < len(badges) {
			p.badge = badges[next].kind
		} else if next < 0 {
			p.side = sideTopics
		}
	case step < 0:
		p.side = sideTopics
	}
}

// stops are the things on the right side that can have the focus, from the top.
func (p *Page) stops() []string {
	out := []string{stopAbout}
	if len(p.data.linkedTo(p.topicID)) > 0 {
		out = append(out, stopBadges)
	}
	if len(p.shown()) > 0 {
		out = append(out, stopTalk)
	}
	return out
}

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
	case "row":
		p.side = sideTopics
		p.choose(in.Index)
		if in.Double {
			p.toSide(true)
		}
	case "badge":
		p.side, p.stop, p.badge = sideContent, stopBadges, in.ID
		if in.Double {
			return p.open(s)
		}
	case "stop":
		p.side, p.stop = sideContent, in.ID
	}
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "open":
		return p.open(s)
	case "inside":
		p.toSide(true)
	case "topics":
		p.side = sideTopics
	case "move":
		p.move(in.N)
	case "scroll":
		p.read.ScrollBy(in.N * max(scrollStep, p.layout().talkRows/2))
	case "replies":
		if ex, ok := p.read.Current(p.shown()); ok {
			return []page.Effect{page.Run{Action: "turn.toggle_replies", Args: map[string]any{"id": ex.Turn().ID}}}
		}
	case "mine":
		p.mine = !p.mine
		text := "Showing every text again"
		if p.mine {
			text = "Showing only your texts · f shows every text"
		}
		return []page.Effect{page.Status{Text: text}}
	case "record":
		kind, id, _ := strings.Cut(in.Arg, ":")
		return []page.Effect{page.Open{Ref: domain.Ref{Kind: kind, ID: id}}}
	case "rename", "merge", "below":
		return p.change(in.Name)
	case "pane", "fix":
		ex, ok := p.read.Current(p.shown())
		if !ok {
			return []page.Effect{page.Status{Text: "Nothing was said about this yet", IsErr: true}}
		}
		if in.Name == "fix" {
			p.stop = stopTalk
			return p.fix.Start(ex, p.data.topics(), p.topicID)
		}
		return p.toPane(ex, s)
	}
	out, ok := p.fix.Do(in, p.data.topics(), s)
	if ok && in.Name == talk.FixTo && p.fix.Replaces() {
		p.read.Leave(p.shown())
	}
	return out
}

func (p *Page) toPane(ex talk.Exchange, s page.Snapshot) []page.Effect {
	id := ex.Turn().StringProp("paneId")
	if id == "" {
		return []page.Effect{page.Status{Text: "This exchange has no pane", IsErr: true}}
	}
	if s.PaneAlive(id) {
		return []page.Effect{page.Attach{Pane: id, OnAgents: true}}
	}
	return []page.Effect{page.Open{Ref: domain.Ref{Kind: "pane", ID: id}}}
}

// change asks for a new name, the topic to merge into, or the topic it is part of.
func (p *Page) change(what string) []page.Effect {
	about := p.data.topics()
	rec, ok := about.Get(p.topicID)
	if !ok {
		return nil
	}
	args := map[string]any{"id": rec.ID}
	if what == "rename" {
		args["title"] = rec.Title()
		return []page.Effect{page.Ask{Action: "topic.rename", Args: args}}
	}
	pick := page.Pick{Title: "Merge " + rec.Title() + " into", Hint: "all that was said moves there, its name becomes another name", Action: "topic.merge", Arg: "into", Args: args}
	if what == "below" {
		pick = page.Pick{Title: "Put " + rec.Title() + " below", Hint: "it becomes a part of that topic", Action: "topic.move", Arg: "under", Args: args}
		if about.Parent(rec.ID) != "" {
			pick.Choices = append(pick.Choices, page.Choice{ID: "", Label: "No topic", Detail: "It stands alone again"})
		}
	}
	for _, other := range about.All() {
		if other.ID != rec.ID && (what == "merge" || !about.Within(other.ID, rec.ID)) {
			pick.Choices = append(pick.Choices, page.Choice{ID: other.ID, Label: other.Title(), Detail: other.StringProp("description"), Badge: about.Title(about.Parent(other.ID)), Color: other.StringProp("color")})
		}
	}
	return []page.Effect{pick}
}

// open is enter: it goes to the right side, or opens the thing in focus.
func (p *Page) open(s page.Snapshot) []page.Effect {
	if p.topicID == "" {
		return nil
	}
	if p.side == sideTopics {
		p.toSide(true)
		return nil
	}
	switch p.stop {
	case stopTalk:
		if ex, ok := p.read.Current(p.shown()); ok {
			return []page.Effect{page.Follow{Record: ex.Turn()}}
		}
	case stopBadges:
		b, i := p.focusedBadge()
		if i < 0 {
			return nil
		}
		if len(b.recs) == 1 {
			return []page.Effect{page.Open{Ref: b.recs[0].Ref()}}
		}
		pick := page.Pick{Title: b.label + " of " + p.data.topics().Title(p.topicID), Hint: "enter opens it", Arg: "record"}
		for _, rec := range b.recs {
			pick.Choices = append(pick.Choices, page.Choice{ID: rec.Kind + ":" + rec.ID, Label: rec.Title(), Detail: rec.StringProp("status"), Badge: domain.AgeSince(rec.UpdatedAt, s.Now())})
		}
		return []page.Effect{pick}
	case stopAbout:
		rec, _ := p.data.topics().Get(p.topicID)
		return []page.Effect{page.Form{Record: rec}}
	}
	return nil
}

// settle brings the focus and the scroll positions back into range.
func (p *Page) settle() {
	if stops := p.stops(); !slices.Contains(stops, p.stop) {
		p.stop = stops[len(stops)-1]
	}
	if b, i := p.focusedBadge(); i >= 0 {
		p.badge = b.kind
	}
	if p.topicID == "" {
		p.side = sideTopics
	}
	lay := p.layout()
	if !lay.ok {
		return
	}
	p.rows.SettleHeightsWithScrolloff(len(p.data.tree()), lay.listRows, p.rows.Scrolloff(), func(int, bool) int { return 1 })
	var lines []talk.Line
	if ex, ok := p.read.Current(p.shown()); ok {
		lines = talk.Body(ex, p.look(ex, time.Time{}), lay.w, render.DefaultPalette())
	}
	p.read.Settle(lines, lay.talkRows)
}

func (p *Page) look(ex talk.Exchange, now time.Time) talk.Look {
	return talk.Look{Topics: p.data.topics(), Chosen: p.topicID, Where: p.data.whereSaid(ex), Now: now, Pills: p.data.names(), Plain: p.data.asWritten()}
}
