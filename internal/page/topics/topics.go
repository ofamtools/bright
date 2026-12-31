// Package topics is the Topics page: every topic as a tree on the left, and on the right all
// that was said about the chosen one in any pane, and what else is linked to it.
// How it looks is in view.json.
package topics

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/page/talk"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewSpec []byte

const (
	sideTopics  = "topics"
	sideContent = "content"
	stopAbout   = "about"
	stopBadges  = "badges"
	stopTalk    = "talk"
	scrollStep  = 3
	sortEvery   = 300 * time.Millisecond
)

// Page keeps the sorted records, and where the owner reads.
type Page struct {
	host         *declarative.Host
	data         records
	search       *searchbox.Box
	ruler        *render.Screen
	stamp        string
	builtAt      time.Time
	wake         time.Time
	loaded       bool
	topicID      string
	side, stop   string
	badge        string
	read         talk.Reader
	fix          talk.Fix
	mine         bool
	lastW, lastH int
}

// Spec registers the page. Only f stays here (minor.turn also binds f when a turn is focused);
// the others are in minor.page.topics, and Z runs turn.toggle_replies through minor.turn.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page { return newPage() },
		Keys: []page.Key{
			{Name: "f", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "mine"}},
		},
	}
}

func newPage() *Page {
	p := &Page{side: sideTopics, stop: stopTalk, search: searchbox.New(), ruler: render.NewScreen(1, 1)}
	p.host = declarative.New(declarative.Spec{
		View: viewSpec, Arrange: presenter.NewList, MinW: 30, MinH: 10, Chrome: 5, Margin: true,
		Stamp: p.viewStamp, Read: p.readTree, Do: p.do,
		Painters: map[string]declarative.Painter{
			"dots": p.drawDots, "badges": p.drawBadges, "talk": p.drawTalk, "talkScroll": p.drawTalkScroll,
		},
	})
	return p
}

func (p *Page) viewStamp(s page.Snapshot) string {
	ver := int64(0)
	if s != nil {
		ver = page.Version(s, "setting", "binding")
	}
	talkAt := 0
	if list := p.shown(); len(list) > 0 {
		talkAt = p.read.At(list)
	}
	return fmt.Sprintf("%s|%d|%t|%s|%s|%s|%s|%t|%d|%d|%d|%q",
		p.stamp, ver, p.loaded, p.topicID, p.side, p.stop, p.badge, p.mine, p.lastW, p.lastH, talkAt, p.search.Text())
}

func (p *Page) WakeAt() time.Time                   { return p.wake }
func (p *Page) Draw(c page.Canvas, s page.Snapshot) { p.host.Draw(c, s) }

func (p *Page) shown() []talk.Exchange {
	said := p.data.saidAbout(p.topicID)
	if p.mine {
		return talk.Mine(said)
	}
	return said
}

func (p *Page) focusedBadge() (badge, int) {
	badges := p.data.linkedTo(p.topicID)
	i := max(0, slices.IndexFunc(badges, func(b badge) bool { return b.kindName() == p.badge }))
	if i >= len(badges) {
		return badge{}, -1
	}
	return badges[i], i
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	f := p.host.Facts(s)
	f.Badge, f.Search = page.Badge{Text: "◈ Topics", Color: "teal"}, p.search.Facts()
	f.ModeFor, f.NewKind, f.Extra = "topic", "topic", map[string]string{"side": p.side, "stop": p.stop}
	f.Guards = map[string]string{"side": p.side, "stop": p.stop}
	if rec, ok := p.data.topics().Get(p.topicID); ok {
		f.Focused, f.HasFocused = rec, true
	} else {
		f.Focused, f.HasFocused = domain.Record{}, false
		f.About = p.aboutEmpty(s)
	}
	if p.side == sideContent {
		f.Extra["nestedNav"] = "true" // esc goes back to the topics list
		f.Cursor = page.Cursor{}
		switch p.stop {
		case stopTalk:
			if list := p.shown(); len(list) > 0 {
				if ex, ok := p.read.Current(list); ok {
					f.Focused, f.HasFocused = ex.Turn(), true
					f.Cursor = page.Cursor{At: p.read.At(list), Size: len(list), Chrome: 1, RowHeight: 1}
					f.Extra["wheel"] = "text"
				}
			}
		case stopBadges:
			if b, i := p.focusedBadge(); i >= 0 {
				if recs := b.records(); len(recs) == 1 {
					f.Focused, f.HasFocused = recs[0], true
				} else {
					f.Focused, f.HasFocused = domain.Record{}, false
					f.About = p.aboutBadge(b, s)
				}
			}
		}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	out := p.host.Do(in, s)
	p.settle()
	return out
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.read.SetScroll(in.Scrolloff, page.ScrollsPastEnd(s))
		p.refresh(s, false)
		return nil, false
	case page.Search:
		before := p.search.Text()
		p.search.Do(in)
		p.refresh(s, true)
		if text := p.search.Text(); text != "" && text != before {
			p.choose(p.data.bestMatch())
		}
		return nil, true
	case page.Select:
		if p.side == sideTopics {
			p.choose(in.Index)
		} else if p.stop == stopTalk {
			p.read.Show(p.shown(), in.Index)
		}
		return nil, true
	case page.Column:
		p.column(in.Step)
		return nil, true
	case page.Window:
		if !in.Vertical {
			p.toSide(in.Step > 0)
		}
		return nil, true
	case page.Show:
		p.reveal(in.Record, s)
		return nil, true
	case page.Reveal:
		p.reveal(in.Record, s)
		return nil, true
	case page.Created:
		p.reveal(in.Record, s)
		return nil, true
	case page.Click:
		return p.click(in, s), true
	case page.Wheel:
		if in.Kind == "row" {
			cur, _ := p.host.Current()
			p.choose(cur + in.Delta)
		} else {
			p.read.ScrollBy(in.Delta * scrollStep)
		}
		return nil, true
	case page.Command:
		return p.command(in, s), true
	}
	return nil, false
}

func (p *Page) refresh(s page.Snapshot, now bool) {
	if s == nil {
		return
	}
	stamp := fmt.Sprintf("%d %q %s", page.Version(s), p.search.Text(), searchbox.Mode(s, "topic").ID)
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
	p.host.Refresh(s)
	if p.data.rowOf(p.topicID) >= 0 {
		p.host.Focus(p.topicID)
		return
	}
	p.topicID = ""
	cur, _ := p.host.Current()
	p.choose(cur)
}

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
	id := rows[max(0, min(i, len(rows)-1))].topicID()
	p.host.Focus(id)
	if id != p.topicID {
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
			p.badge = badges[next].kindName()
		} else if next < 0 {
			p.side = sideTopics
		}
	case step < 0:
		p.side = sideTopics
	}
}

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
	case "topics", "esc":
		p.side = sideTopics
	case "column":
		p.column(in.N)
	case "move":
		if p.stop == stopTalk && p.read.Step(in.N*scrollStep) {
			return nil
		}
		stops := p.stops()
		if next := slices.Index(stops, p.stop) + in.N; next >= 0 && next < len(stops) {
			p.stop = stops[next]
		}
	case "scroll":
		_, talkRows := p.talkRoom()
		p.read.ScrollBy(in.N * max(scrollStep, talkRows/2))
	case "replies":
		if ex, ok := p.read.Current(p.shown()); ok {
			return []page.Effect{page.Run{Action: "turn.toggle_replies", Args: map[string]any{"id": ex.Turn().ID}}}
		}
	case "mine":
		p.mine = !p.mine
		text := "Showing every text again"
		if p.mine {
			text = page.JoinHints("Showing only your texts", page.Hint("shows every text", page.CommandKey(s, "topics", "mine", 0, "f")))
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
		if id := ex.Turn().StringProp("paneId"); id == "" {
			return []page.Effect{page.Status{Text: "This exchange has no pane", IsErr: true}}
		} else if s.PaneAlive(id) {
			return []page.Effect{page.Attach{Pane: id, OnAgents: true}}
		} else {
			return []page.Effect{page.Open{Ref: domain.Ref{Kind: "pane", ID: id}}}
		}
	}
	out, ok := p.fix.Do(in, p.data.topics(), s)
	if ok && in.Name == talk.FixTo && p.fix.Replaces() {
		p.read.Leave(p.shown())
	}
	return out
}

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
			return []page.Effect{page.Open{Ref: ex.Turn().Ref()}}
		}
	case stopBadges:
		b, i := p.focusedBadge()
		if i < 0 {
			return nil
		}
		if recs := b.records(); len(recs) == 1 {
			return []page.Effect{page.Open{Ref: recs[0].Ref()}}
		} else {
			pick := page.Pick{Title: b.title() + " of " + p.data.topics().Title(p.topicID), Hint: "enter opens it", Arg: "record"}
			for _, rec := range recs {
				pick.Choices = append(pick.Choices, page.Choice{ID: rec.Kind + ":" + rec.ID, Label: rec.Title(), Detail: rec.StringProp("status"), Badge: domain.AgeSince(rec.UpdatedAt, s.Now())})
			}
			return []page.Effect{pick}
		}
	case stopAbout:
		rec, _ := p.data.topics().Get(p.topicID)
		return []page.Effect{page.Form{Record: rec}}
	}
	return nil
}

func (p *Page) talkRoom() (w, rows int) {
	if p.lastW < 30 || p.lastH < 10 {
		return 0, 1
	}
	switch {
	case p.lastW >= 150:
		w = p.lastW - 59
	case p.lastW >= 110:
		w = p.lastW - 49
	case p.lastW >= 84:
		w = p.lastW - 39
	case p.lastW >= 60:
		w = p.lastW - 35
	default:
		w = p.lastW - 4
	}
	y := 5 + len(p.data.aboutLines(p.topicID))
	if len(p.data.linkedTo(p.topicID)) > 0 {
		y += 2
	}
	return w, max(1, p.lastH-2-(y+1))
}

func (p *Page) settle() {
	if stops := p.stops(); !slices.Contains(stops, p.stop) {
		p.stop = stops[len(stops)-1]
	}
	if b, i := p.focusedBadge(); i >= 0 {
		p.badge = b.kindName()
	}
	if p.topicID == "" {
		p.side = sideTopics
	}
	if w, rows := p.talkRoom(); w > 0 {
		var lines []talk.Line
		if ex, ok := p.read.Current(p.shown()); ok {
			lines = talk.Body(ex, p.look(ex, time.Time{}), w, render.DefaultPalette())
		}
		p.read.Settle(lines, rows)
	}
}

func (p *Page) look(ex talk.Exchange, now time.Time) talk.Look {
	return talk.Look{Topics: p.data.topics(), Chosen: p.topicID, Where: p.data.whereSaid(ex), Now: now, Pills: p.data.names(), Style: p.data.writtenIn()}
}

func (p *Page) Keep(s page.Snapshot) any {
	stop := ""
	if p.side == sideContent {
		stop = p.stop
	}
	rawRead, _ := json.Marshal(p.read.Keep())
	var readVal value.FieldValue
	_ = readVal.UnmarshalJSON(rawRead)
	return p.host.Keep(s,
		declarative.Text("topic", p.topicID), declarative.Text("search", p.search.Text()),
		declarative.Text("side", p.side), declarative.Text("stop", stop),
		declarative.Text("badge", p.badge), declarative.Flag("mine", p.mine),
		value.Field{Name: "read", Value: readVal},
	)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Topic, Search, Side, Stop, Badge string
		Read                             talk.Kept
		Mine                             bool
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	p.search.Return(k.Search)
	p.mine, p.topicID, p.stamp = k.Mine, k.Topic, ""
	p.host.Resume(raw, s)
	p.refresh(s, true)
	if p.topicID != k.Topic || k.Topic == "" {
		return
	}
	if k.Side == sideContent {
		p.side, p.stop = sideContent, k.Stop
	}
	p.badge = k.Badge
	p.read.Return(k.Read)
	p.settle()
}

func (p *Page) readTree(s page.Snapshot) declarative.Reading {
	about, rows := p.data.topics(), p.data.tree()
	lines := make([]declarative.Line, len(rows))
	for i, r := range rows {
		rec, _ := about.Get(r.topicID())
		lines[i] = r.line(rec, about, s)
	}
	return declarative.Reading{Lines: lines, Wake: p.wake, Values: func() []value.Field { return p.pageValues(s) }}
}

func (p *Page) pageValues(s page.Snapshot) []value.Field {
	about, rows := p.data.topics(), p.data.tree()
	e0, e2, e3, e4 := "No topics yet.", "After your next exchange with an agent, Mabuchii sorts what you said by topic.",
		"Older conversations: mabu topic sort_older says how many calls that takes.", "n makes a topic by hand."
	if !p.loaded {
		e0, e2, e3, e4 = "Reading the topics…", "", "", ""
	} else if s != nil && !s.Flag(domain.TopicsSetting, true) {
		e2, e3, e4 = "Sorting by topic is off: the setting "+domain.TopicsSetting+" in Config turns it on.", "n makes a topic by hand.", ""
	}
	count := fmt.Sprint(len(about.All()))
	if p.search.Text() != "" {
		found := 0
		for _, r := range rows {
			if r.found() {
				found++
			}
		}
		count = fmt.Sprintf("%d of %s found", found, count)
	}
	out := []value.Field{
		declarative.Flag("hasTopics", len(about.All()) > 0), declarative.Flag("onTopics", p.side == sideTopics),
		declarative.Flag("hasChosen", p.topicID != ""),
		declarative.Text("empty0", e0), declarative.Flag("hasEmptyMore", e2 != ""),
		declarative.Text("empty2", e2), declarative.Text("empty3", e3),
		declarative.Flag("hasEmpty4", e4 != ""), declarative.Text("empty4", e4),
		declarative.Text("treeCount", count), declarative.Text("hint", p.hint(s)),
	}
	if p.topicID == "" {
		return out
	}
	rec, _ := about.Get(p.topicID)
	exCount := plural(len(p.data.saidAbout(p.topicID)), "exchange")
	w, _ := p.talkRoom()
	dotsEnd := w - runewidth.StringWidth(exCount) - 2
	dotsW := max(0, dotsEnd-page.DrawRightDots(p.ruler, 16, dotsEnd, -1, rec, 0, render.Palette{}, s))
	aboutMap := map[string]string{}
	for _, al := range p.data.aboutLines(p.topicID) {
		k, v := al.parts()
		aboutMap[k] = v
	}
	list := p.shown()
	others := len(p.data.saidAbout(p.topicID)) - len(list)
	talkEmpty, talkPos, talkNote := "Nothing was said about this yet.", "", ""
	if others > 0 {
		talkEmpty = fmt.Sprintf("Only %s that you did not send. f shows them.", plural(others, "text"))
	}
	if len(list) > 0 {
		idx := p.read.At(list)
		talkPos, talkNote = fmt.Sprintf("%d of %d", idx+1, len(list)), talk.StepNote(idx, len(list))
		if others > 0 {
			talkNote = strings.TrimPrefix(talkNote+" · ", " · ") + fmt.Sprintf("%d not from you hidden", others)
		}
	}
	return append(out,
		declarative.Toned("topicTitle", about.Mark(p.topicID)+" "+about.Title(p.topicID), cmp.Or(rec.StringProp("color"), "teal")),
		value.Field{Name: "dotsW", Value: value.IntOf(dotsW)},
		declarative.Text("exchangeCount", exCount),
		declarative.Flag("focusAbout", p.side == sideContent && p.stop == stopAbout),
		declarative.Flag("focusTalk", p.side == sideContent && p.stop == stopTalk && len(list) > 0),
		declarative.Text("aboutDesc", aboutMap[""]),
		declarative.Flag("hasAlso", aboutMap["Also"] != ""), declarative.Text("aboutAlso", aboutMap["Also"]),
		declarative.Flag("hasParent", aboutMap["Part of"] != ""), declarative.Text("aboutParent", aboutMap["Part of"]),
		declarative.Flag("hasParts", aboutMap["Parts"] != ""), declarative.Text("aboutParts", aboutMap["Parts"]),
		declarative.Flag("hasBadges", len(p.data.linkedTo(p.topicID)) > 0),
		declarative.Flag("hasTalk", len(list) > 0), declarative.Text("talkEmpty", talkEmpty),
		declarative.Text("talkPos", talkPos), declarative.Text("talkNote", talkNote),
	)
}

func (p *Page) hint(s page.Snapshot) string {
	cmdKey := func(cmd string, step int, fb string) string {
		return page.CommandKey(s, "topics", cmd, step, fb)
	}
	mineLabel := "only my texts"
	if p.mine {
		mineLabel = "every text"
	}
	mine := page.Hint(mineLabel, cmdKey("mine", 0, "f"))
	open := cmdKey("open", 0, "enter")
	if p.side == sideTopics {
		return page.JoinHints(
			page.Hint("topic", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
			page.Hint("look inside", open),
			page.Hint("find", page.ActionKey(s, "ui.search.open", "/")),
			page.Hint("rename", cmdKey("rename", 0, "R")),
			page.Hint("merge", cmdKey("merge", 0, "m")),
			page.Hint("put below", cmdKey("below", 0, ">")),
			page.Hint("new", page.ActionKey(s, "record.create", "n")),
			mine,
		)
	}
	rest := page.JoinHints(page.Hint("topics", "esc"), page.Hint("go to pane", cmdKey("pane", 0, "a")), mine)
	moveDown, moveUp := cmdKey("move", 1, "j"), cmdKey("move", -1, "k")
	sideways := func(label string) string {
		return page.Hint(label, cmdKey("column", -1, "h"), cmdKey("column", 1, "l"))
	}
	switch p.stop {
	case stopTalk:
		return page.JoinHints(sideways("older, newer"), page.Hint("scroll", moveDown, moveUp),
			page.Hint("change topic", cmdKey("fix", 0, "c")), page.Hint("Feed", open), rest)
	case stopBadges:
		return page.JoinHints(sideways("badge"), page.Hint("open it", open), page.Hint("up, down", moveDown, moveUp), rest)
	}
	return page.JoinHints(page.Hint("edit the topic", open), page.Hint("down", moveDown), rest)
}

func (p *Page) drawDots(at declarative.Place) {
	if rec, ok := p.data.topics().Get(p.topicID); ok {
		page.DrawRightDots(at.Canvas.Screen, at.Rect.X+16, at.Rect.X+at.Rect.W, at.Rect.Y, rec, at.Canvas.Palette.Bg, at.Canvas.Palette, at.Snapshot)
	}
}

func (p *Page) drawBadges(at declarative.Place) {
	pal, x, right := at.Canvas.Palette, at.Rect.X, at.Rect.X+at.Rect.W
	_, focused := p.focusedBadge()
	for i, b := range p.data.linkedTo(p.topicID) {
		bw := runewidth.StringWidth(b.title()) + 2
		if x+bw > right {
			break
		}
		fg, bg, bold := pal.Text, pal.SurfaceHi, false
		if p.side == sideContent && p.stop == stopBadges && at.Canvas.Live && i == focused {
			fg, bg, bold = pal.Bg, pal.Focus, true
		}
		at.Canvas.Screen.DrawBadge(x, at.Rect.Y, right+1, b.title(), fg, bg, bold)
		at.Canvas.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: at.Rect.Y, W: bw, H: 1}, Scope: "page", Kind: "badge", ID: b.kindName(), Index: i})
		x += bw + 2
	}
}

func (p *Page) drawTalkScroll(at declarative.Place) {
	list := p.shown()
	if len(list) == 0 {
		return
	}
	w, talkRows := p.talkRoom()
	body := talk.Body(list[p.read.At(list)], p.look(list[p.read.At(list)], at.Snapshot.Now()), w, at.Canvas.Palette)
	at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y, p.read.Scroll(), min(talkRows, len(body)-p.read.Scroll()), len(body), at.Canvas.Palette, at.Canvas.Palette.Bg)
}

func (p *Page) drawTalk(at declarative.Place) {
	list := p.shown()
	if len(list) == 0 {
		return
	}
	pal, x, w := at.Canvas.Palette, at.Rect.X+2, at.Rect.W-2
	if p.lastW < 60 {
		x, w = at.Rect.X, at.Rect.W
	}
	idx := p.read.At(list)
	body := talk.Body(list[idx], p.look(list[idx], at.Snapshot.Now()), w, pal)
	shown := min(at.Rect.H, len(body)-p.read.Scroll())
	at.Canvas.Screen.AddHit(render.HitZone{Rect: render.Rect{X: at.Rect.X, Y: at.Rect.Y - 1, W: at.Rect.W, H: shown + 1}, Scope: "page", Kind: "stop", ID: stopTalk})
	mark := p.data.topics().Color(p.topicID, pal)
	for i := range shown {
		if p.side == sideContent && p.stop == stopTalk && at.Canvas.Live && p.lastW >= 60 {
			at.Canvas.Screen.SetCell(at.Rect.X, at.Rect.Y+i, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
		}
		body[p.read.Scroll()+i].Draw(at.Canvas.Screen, x, at.Rect.Y+i, w, mark, pal)
	}
}
