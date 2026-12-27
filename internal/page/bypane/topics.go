package bypane

import (
	"fmt"
	"slices"
	"time"

	"bright/internal/page"
	"bright/internal/page/talk"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	chipAll    = "+all"
	chipMore   = "+more"
	chipTitleW = 26
	topicLabel = "TOPICS"
)

// topicChip is one badge in the row of topics.
type topicChip struct {
	id, label string
	x, w      int
}

// topicsOn is false while topics are turned off or nothing is sorted yet.
func (p *Page) topicsOn() bool { return len(p.det.about().All()) > 0 }

// chips is the row of topics: all, then those of this pane, the last one spoken of first,
// and how many do not fit. The chosen one is always there.
func (p *Page) chips() []topicChip {
	uses := slices.Clone(p.uses)
	if len(uses) == 0 || p.asRows() {
		return nil
	}
	if i := slices.IndexFunc(uses, func(u talk.Use) bool { return u.TopicID() == p.topic }); i > 0 {
		chosen := uses[i]
		uses = slices.Insert(slices.Delete(uses, i, i+1), 0, chosen)
	}
	x, room := len(topicLabel)+3, columns(p.lastW).w
	var out []topicChip
	add := func(id, label string, keep int) bool {
		w := runewidth.StringWidth(label) + 2
		if x+w > room-keep {
			return false
		}
		out = append(out, topicChip{id, label, x, w})
		x += w + badgeGap
		return true
	}
	add(chipAll, fmt.Sprintf("All %d", len(p.mineOnly())), 0)
	const moreW = 11
	for i, use := range uses {
		id, keep := use.TopicID(), moreW
		if i == len(uses)-1 {
			keep = 0
		}
		about := p.det.about()
		if !add(id, fmt.Sprintf("%s %s %d", about.Mark(id), runewidth.Truncate(about.Title(id), chipTitleW, "…"), use.Count()), keep) {
			add(chipMore, fmt.Sprintf("%d more", len(uses)-i), 0)
			break
		}
	}
	return out
}

// look is how the conversation is shown: with topics, unless they are turned off.
func (p *Page) look(now time.Time) talk.Look {
	chosen := p.topic
	if chosen == noTopic {
		chosen = ""
	}
	return talk.Look{Topics: p.det.about(), Chosen: chosen, Within: p.stacked(), Now: now, Pills: p.data.names(), Plain: p.data.asWritten()}
}

func (p *Page) chipAt(chips []topicChip) int {
	return max(0, slices.IndexFunc(chips, func(c topicChip) bool { return c.id == p.chip }))
}

func (p *Page) stepTopic(step int) {
	chips := p.chips()
	switch next := p.chipAt(chips) + step; {
	case next < 0:
		p.side = sidePanes
	case next < len(chips):
		p.chip = chips[next].id
	}
}

// openTopic is enter on the topics.
func (p *Page) openTopic() []page.Effect {
	if p.asRows() {
		p.toggleTopic()
		return nil
	}
	chips := p.chips()
	if len(chips) == 0 {
		return nil
	}
	switch chip := chips[p.chipAt(chips)]; chip.id {
	case chipAll:
		p.only("")
	case chipMore:
		return p.pickTopic()
	default:
		p.only(chip.id)
	}
	return nil
}

// only shows the exchanges about one topic, or every one, and stays on the exchange on
// screen if it is one of them.
func (p *Page) only(topic string) {
	ex, had := p.read.Current(p.shown())
	p.topic, p.chip = topic, topic
	list := p.shown()
	if len(list) == 0 {
		p.topic, p.chip, list = "", "", p.shown()
	}
	p.side, p.stop = sideContent, stopTalk
	if i := slices.IndexFunc(list, func(e talk.Exchange) bool { return had && e.Turn().ID == ex.Turn().ID }); i >= 0 {
		p.read.Show(list, i)
		return
	}
	p.read.Stay("")
}

func (p *Page) pickTopic() []page.Effect {
	about := p.det.about()
	if len(p.uses) == 0 {
		text := "Nothing in this pane has a topic yet"
		if !p.topicsOn() {
			text = "There are no topics yet"
		}
		return []page.Effect{page.Status{Text: text, IsErr: true}}
	}
	pick := page.Pick{Title: "Topics of " + p.det.pane().title, Hint: "enter shows only that", Arg: "topic"}
	pick.Choices = append(pick.Choices, page.Choice{ID: chipAll, Label: "Every topic", Badge: plural(len(p.mineOnly()), "exchange")})
	for _, use := range p.uses {
		rec, _ := about.Get(use.TopicID())
		pick.Choices = append(pick.Choices, page.Choice{ID: rec.ID, Label: rec.Title(), Detail: rec.StringProp("description"), Badge: plural(use.Count(), "exchange"), Color: rec.StringProp("color")})
	}
	return []page.Effect{pick}
}

// topicCommand is false for a command that is not about topics.
func (p *Page) topicCommand(in page.Command, s page.Snapshot) ([]page.Effect, bool) {
	switch in.Name {
	case "topics":
		return p.pickTopic(), true
	case "topic":
		switch {
		case p.asRows() && in.Arg == "":
			p.closeTopic()
		case p.asRows():
			p.readTopic(in.Arg)
		case in.Arg == chipAll:
			p.only("")
		default:
			p.only(in.Arg)
		}
		return nil, true
	case "fix":
		ex, ok := p.reading()
		if !ok {
			return []page.Effect{page.Status{Text: "Nothing was said here yet", IsErr: true}}, true
		}
		p.side, p.stop = sideContent, stopTalk
		return p.fix.Start(ex, p.det.about(), p.topic), true
	}
	out, ok := p.fix.Do(in, p.det.about(), s)
	if ok && in.Name == talk.FixTo && p.topic != "" && (p.fix.Replaces() || p.topic == noTopic) {
		if p.stacked() {
			p.story.Leave(p.shown())
		} else {
			p.read.Leave(p.shown())
		}
	}
	return out, ok
}

// settleTopics counts the topics when the exchanges changed, and leaves a topic that nothing
// is about any more.
func (p *Page) settleTopics() {
	if key := fmt.Sprint(p.paneID, p.builtAt.UnixNano(), p.mine); key != p.counted {
		said := p.mineOnly()
		p.uses, p.counted = p.det.about().Uses(said), key
		p.loose = talk.UseOf(noTopic, p.det.about().Without(said))
	}
	if p.topic != "" && (len(p.shown()) == 0 || p.topic == noTopic && !p.asRows()) {
		p.topic, p.chip = "", ""
	}
}

func (p *Page) drawTopics(c page.Canvas, lay layout) {
	chips := p.chips()
	if len(chips) == 0 {
		return
	}
	pal, about := c.Palette, p.det.about()
	x, y := c.Area.X+lay.x, c.Area.Y+lay.topicY
	p.focusOn(c, lay, stopTopics, y, 1)
	c.Screen.DrawText(x, y, len(topicLabel), topicLabel, pal.Cyan, pal.Bg, vt.AttrBold)
	focused := p.chipAt(chips)
	for i, chip := range chips {
		fg, bg, bold := pal.Text, pal.SurfaceHi, false
		if chip.id == p.topic || chip.id == chipAll && p.topic == "" {
			fg, bg, bold = pal.Bg, about.Color(p.topic, pal), true
		}
		if p.side == sideContent && p.stop == stopTopics && c.Live && i == focused {
			fg, bg, bold = pal.Bg, pal.Focus, true
		}
		c.Screen.DrawBadge(x+chip.x, y, x+lay.w+1, chip.label, fg, bg, bold)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x + chip.x, Y: y, W: chip.w, H: 1}, Scope: "page", Kind: "topic", ID: chip.id, Index: i})
	}
}
