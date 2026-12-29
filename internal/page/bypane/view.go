package bypane

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/bypane/worklinks"
	"bright/internal/page/declarative"
	"bright/internal/page/talk"
	"bright/internal/render"
	"bright/internal/tui/value"
	"bright/internal/vt"
)

const (
	badgeGap = 2
	ageW     = 4
	turnsW   = 9
	storyIn  = 2
)

var (
	text  = declarative.Text
	flag  = declarative.Flag
	toned = declarative.Toned
	words = declarative.Words
)

type layout struct {
	ok, single                      bool
	listX, listW, listTop, listRows int
	x, w, workY, badgeY, badgeLines int
	most                            caps
	topicY, talkY, talkRows         int
	termOpen, termFull              bool
	termY, termH, footY             int
}

func columns(w int) layout {
	lay := layout{listX: 2}
	switch {
	case w >= 150:
		lay.listW = 48
	case w >= 110:
		lay.listW = 40
	case w >= 84:
		lay.listW = 32
	case w >= 60:
		lay.listW = 26
	default:
		lay.single, lay.listW = true, w-4
	}
	lay.x, lay.w = lay.listX+lay.listW+3, w-lay.listW-7
	if lay.single {
		lay.x, lay.w = 2, w-4
	}
	return lay
}

// arrange says where each part of the right side stands. The caps also count while no list is on screen.
func (p *Page) arrange() layout {
	w, h := p.lastW, p.lastH
	if w < 30 || h < 10 {
		return layout{most: roomy}
	}
	lay := columns(w)
	if p.nestedOn {
		lay = nestedColumns(w)
	}
	lay.ok, lay.listTop, lay.listRows, lay.workY, lay.footY, lay.most = true, 3, h-5, 3, h-1, roomy
	p.placeDrawer(&lay)
	if lay.termFull {
		return lay
	}
	lay.most, lay.talkRows = p.share(lay)
	y := lay.workY + p.workHeight(lay.most)
	if lines := badgeLineCount(p.det.chips(), lay.w); lines > 0 {
		lay.badgeY, lay.badgeLines = y, lines
		y += lines + 1
	}
	lay.topicY, lay.talkY = y, y+p.topicsHeight(lay.most)
	return lay
}

func badgeLineCount(badges []badge, w int) int {
	if len(badges) == 0 {
		return 0
	}
	x, lines := 0, 1
	for _, b := range badges {
		bw := runewidth.StringWidth(b.label) + 2
		if x > 0 && x+bw > w {
			x, lines = 0, lines+1
		}
		x += bw + badgeGap
	}
	return lines
}

type fact struct{ label, text string }

func (d detail) facts(most int) []fact {
	out := slices.DeleteFunc([]fact{{"Branch", d.branch}, {"Note", d.note}, {"Now", d.now}}, func(f fact) bool { return f.text == "" })
	return out[:min(len(out), most)]
}

func moreText(rest int) string {
	if rest == 0 {
		return "− show fewer"
	}
	return fmt.Sprintf("+ %d more", rest)
}

func sectionName(group int, stablePanes bool) string {
	if group == groupPanes && stablePanes {
		return "PANES"
	}
	return [...]string{"NEEDS YOU", "WORKING", "IDLE", "CLOSED"}[group]
}

func stateName(state int) string {
	return [...]string{"needs you", "working", "idle", "closed"}[state]
}

func stateMark(state int) (string, string) {
	switch state {
	case stateNeedsYou:
		return "?", "orange"
	case stateWorking:
		return "●", "emerald"
	case stateIdle:
		return "○", "slate"
	}
	return "·", "zinc"
}

func colorToken(c vt.Color, pal render.Palette) string {
	for _, pair := range []struct {
		col  vt.Color
		name string
	}{
		{pal.Amber, "amber"}, {pal.Orange, "orange"}, {pal.NoProject, "orange"}, {pal.Gold, "gold"},
		{pal.Emerald, "emerald"}, {pal.Jade, "jade"}, {pal.Teal, "teal"}, {pal.Lime, "lime"},
		{pal.Cyan, "cyan"}, {pal.Sky, "sky"}, {pal.Rose, "rose"}, {pal.Crimson, "crimson"},
		{pal.Magenta, "magenta"}, {pal.Orchid, "orchid"}, {pal.Pink, "pink"}, {pal.Blue, "blue"},
		{pal.Indigo, "indigo"}, {pal.Violet, "violet"}, {pal.Accent, "violet"}, {pal.Plum, "plum"},
		{pal.Slate, "slate"}, {pal.Zinc, "zinc"}, {pal.Muted, "muted"}, {pal.Border, "border"}, {pal.Text, "text"},
	} {
		if c == pair.col {
			return pair.name
		}
	}
	return "dim"
}

func (p *Page) hint() string {
	if p.nestedOn {
		switch {
		case p.side == sideTabBar:
			return "h/l tab · j/enter body · tab cycle · esc rail"
		case p.side == sideTerminal && p.activeStageTab() == tabLive:
			return "enter/i attach · [ copy mode · j/k scroll · tab switch · h/esc rail"
		case p.side == sideContent && p.activeStageTab() == tabArtifacts:
			return "j/k select · enter open · tab switch · h/esc rail"
		}
	}
	if p.side == sideTerminal {
		return "enter/i attach · [ copy mode · j/k scroll · z zoom · v close · esc panes"
	}
	drawer := ""
	if p.drawerAllowed {
		drawer = " · v terminal"
		if p.drawerOpen {
			drawer = " · v close terminal"
		}
	}
	rest := drawer + " · a go to pane · t k task · L lane · f only my texts"
	if p.mine {
		rest = drawer + " · a go to pane · t k task · L lane · f every text"
	}
	if len(p.chips()) > 0 {
		rest = " · o topics" + rest
	}
	if p.side == sidePanes {
		return "j/k pane · enter look inside" + rest
	}
	esc := " · esc panes"
	if p.stacked() {
		esc = " · esc close the topic"
	} else if p.topic != "" {
		esc = " · esc every topic"
	}
	switch p.stop {
	case stopTalk:
		fix := ""
		if p.topicsOn() {
			fix = " · c change topic"
		}
		return "h/l older, newer · j/k scroll · space expand" + fix + " · enter Feed" + esc + rest
	case stopBadges:
		return "h/l badge · enter open it · j/k up, down" + esc + rest
	case stopTopics:
		if p.asRows() {
			return p.foldHint() + " · j/k up, down" + esc + rest
		}
		return "h/l topic · enter show only that · j/k up, down" + esc + rest
	}
	if p.opens() {
		return p.foldHint() + " · j/k up, down" + esc + rest
	}
	return "enter open it · j/k up, down" + esc + rest
}

func (p *Page) readPanes(s page.Snapshot) declarative.Reading {
	rows := p.data.panes()
	stable := p.data.stable()
	out := declarative.Reading{Values: func() []value.Field { return p.pageValues(s, rows) }}
	for _, row := range rows {
		row := row
		out.Lines = append(out.Lines, declarative.Line{
			Key: rowKey(row), Section: sectionName(row.group, stable), Heading: true, Record: row.rec,
			Values: func() []value.Field { return p.paneRowValues(s, row) },
		})
	}
	return out
}

func (p *Page) pageValues(s page.Snapshot, rows []paneRow) []value.Field {
	openIDs := map[string]struct{}{}
	for _, r := range rows {
		if r.open {
			openIDs[r.rec.ID] = struct{}{}
		}
	}
	openCount := len(openIDs)
	emptyText := "No pane is open, and no closed pane has a conversation."
	if !p.loaded {
		emptyText = "Reading the panes…"
	}
	w, _ := p.host.Size()
	lay := columns(w)
	fields := []value.Field{
		text("emptyText", emptyText), flag("single", lay.single), text("side", p.side),
		text("openCount", fmt.Sprintf("%d open", openCount)), text("hint", p.hint()), text("paneID", p.paneID),
	}
	if p.det.known() {
		d := p.det
		_, stateTone := stateMark(d.pane().state)
		head := []declarative.Word{{Text: d.pane().title, Tone: "text", Bold: true}}
		if d.pane().project != "" {
			head = append(head, declarative.Word{Text: "   ◆ " + d.pane().project, Tone: colorToken(d.pane().color, p.pal)})
		}
		toggle := " ▸ terminal "
		if p.drawerOpen {
			toggle = " ▾ terminal "
		}
		state, showToggle := stateName(d.pane().state), p.drawerAllowed && lay.w >= 52
		headW := lay.w - runewidth.StringWidth(state) - 2
		if showToggle {
			headW -= runewidth.StringWidth(toggle) + 2
		}
		fields = append(fields,
			words("paneHead", head...), toned("paneState", state, stateTone), flag("showToggle", showToggle), text("toggleLabel", toggle),
			value.Field{Name: "headDotsW", Value: value.IntOf(p.dotRoom(d.pane().rec, headW, s))})
	}
	return fields
}

func (p *Page) paneRowValues(s page.Snapshot, row paneRow) []value.Field {
	w, _ := p.host.Size()
	lay := columns(w)
	titleW := lay.listW - 5 - ageW - 1
	if lay.listW >= 40 {
		titleW -= 14
	}
	mark, markTone := stateMark(row.state)
	titleTone, dimTone := "text", "dim"
	if row.state == stateClosed {
		titleTone, dimTone = "muted", "muted"
	} else if row.assigned {
		titleTone = colorToken(row.color, p.pal)
	}
	return []value.Field{
		text("groupName", sectionName(row.group, p.data.stable())), flag("isNeedsYou", row.group == groupNeedsYou),
		toned("bar", "▎", colorToken(row.color, p.pal)), toned("mark", mark, markTone),
		toned("title", row.title, titleTone), {Name: "dotsW", Value: value.IntOf(p.dotRoom(row.rec, titleW, s))},
		text("need", row.need), toned("age", fmt.Sprintf("%*s", ageW, domain.AgeSince(row.at, p.now)), dimTone),
	}
}

func (p *Page) drawRight(at declarative.Place) {
	p.drawOverview(at.Canvas, at.Snapshot, at.Rect.Y-2, at.Rect.X, at.Rect.W, at.Rect.Y)
}

func (p *Page) drawOverview(c page.Canvas, s page.Snapshot, baseY, rectX, rectW, minY int) {
	lay := p.layout()
	if !p.det.known() || !lay.ok {
		return
	}
	drawSub := func(h *declarative.Host, y, height int) {
		if height <= 0 {
			return
		}
		top := baseY + y
		if top < minY {
			height -= minY - top
			top = minY
		}
		if height <= 0 {
			return
		}
		sub := c
		sub.Area = render.Rect{X: rectX, Y: top, W: rectW, H: height}
		h.Refresh(s)
		h.Draw(sub, s)
	}
	if lay.termFull {
		drawSub(p.drawerHost, lay.termY, lay.termH)
		return
	}
	limit := lay.footY - 1
	if lay.termOpen {
		limit = lay.termY - 1
	}
	drawSub(p.workHost, lay.workY, min(p.workHeight(lay.most)-1, limit-lay.workY))
	if lay.badgeY > 0 && lay.badgeY < limit {
		drawSub(p.badgesHost, lay.badgeY, min(lay.badgeLines, limit-lay.badgeY))
	}
	if lay.topicY < limit && (p.asRows() || len(p.chips()) > 0) {
		th := p.topicsHeight(lay.most) - 1
		if p.stacked() {
			th = limit - lay.topicY
			rows, _ := p.topicRows(lay.most)
			p.storyLines, p.storyFrom = p.story.Shown(p.shown(), p.bodyIn(lay.w-storyIn)), slices.Index(rows, p.topic)+1
		}
		drawSub(p.topicsHost, lay.topicY, min(th, limit-lay.topicY))
	}
	if !p.stacked() && lay.talkY < limit && lay.talkRows > 0 {
		h := min(2, limit-lay.talkY)
		p.talkLines = nil
		if ex, ok := p.read.Current(p.shown()); ok {
			p.talkLines = p.bodyIn(lay.w)(ex)
			h = min(min(lay.talkRows, max(0, len(p.talkLines)-p.read.Scroll()))+1, limit-lay.talkY)
		}
		drawSub(p.talkHost, lay.talkY, h)
	}
	if lay.termOpen {
		drawSub(p.drawerHost, lay.termY, lay.termH)
	}
}

func (p *Page) readWork(s page.Snapshot) declarative.Reading {
	d, lay := p.det, p.layout()
	var counts []string
	if n := len(d.onTasks()); n > 1 {
		counts = append(counts, plural(n, "task"))
	}
	if n := len(d.inLanes()); n > 1 {
		counts = append(counts, plural(n, "lane"))
	}
	out := declarative.Reading{Values: func() []value.Field { return []value.Field{text("workCounts", strings.Join(counts, " · "))} }}
	facts := d.facts(lay.most.facts)
	if len(d.onTasks())+len(d.inLanes())+len(facts) == 0 {
		out.Lines = []declarative.Line{{Key: "empty", Values: func() []value.Field {
			return []value.Field{flag("isEmpty", true), flag("sel", p.side == sideContent && p.stop == stopWork)}
		}}}
		return out
	}
	addItems := func(label string, items []worklinks.Item, ids []string, rest int) {
		for i, id := range ids {
			id, lbl := id, ""
			if i == 0 {
				lbl = label
			}
			at := slices.IndexFunc(items, func(item worklinks.Item) bool { return item.ID() == id })
			if at < 0 {
				out.Lines = append(out.Lines, declarative.Line{Key: id, Values: func() []value.Field {
					return []value.Field{flag("isMore", true), flag("sel", p.side == sideContent && p.stop == stopWork && p.row == id), text("label", lbl), text("moreText", moreText(rest))}
				}})
				continue
			}
			item := items[at]
			out.Lines = append(out.Lines, declarative.Line{Key: id, Record: item.Record(), Values: func() []value.Field {
				mark, markTone, fg, primary := "·", "muted", "dim", false
				if at == 0 && item.Role() != "" {
					mark, markTone, fg, primary = "●", "emerald", "text", true
					if item.Role() == "last" {
						markTone = "muted"
					}
				}
				titleW := lay.w - 28 // what the other columns of view.json leave
				if lay.w >= 64 {
					titleW -= 9
				}
				return []value.Field{
					flag("isItem", true), flag("sel", p.side == sideContent && p.stop == stopWork && p.row == id), flag("isPrimary", primary),
					text("label", lbl), toned("mark", mark, markTone), toned("title", item.Name(), fg),
					{Name: "dotsW", Value: value.IntOf(p.dotRoom(item.Record(), titleW, s))}, toned("role", item.Role(), markTone),
					toned("state", strings.ReplaceAll(item.State(), "_", " "), item.State()),
					text("age", fmt.Sprintf("%*s", ageW, domain.AgeSince(item.At(), p.now))),
				}
			}})
		}
	}
	tasks, moreT := p.taskRows(lay.most)
	lanes, moreL := p.laneRows(lay.most)
	addItems("Task", d.onTasks(), tasks, moreT)
	addItems("Lane", d.inLanes(), lanes, moreL)
	for i, f := range facts {
		f := f
		out.Lines = append(out.Lines, declarative.Line{Key: "fact:" + strconv.Itoa(i), Values: func() []value.Field {
			return []value.Field{flag("isFact", true), text("label", f.label), text("val", f.text)}
		}})
	}
	return out
}

func (p *Page) readBadges(page.Snapshot) declarative.Reading {
	_, focused := p.focusedBadge()
	onBadges := p.side == sideContent && p.stop == stopBadges
	var out declarative.Reading
	for i, b := range p.det.chips() {
		i, b := i, b
		out.Lines = append(out.Lines, declarative.Line{Key: b.kind, Values: func() []value.Field {
			return []value.Field{text("label", " "+b.label+" "), flag("urgent", b.urgent), flag("sel", onBadges && i == focused)}
		}})
	}
	return out
}

func (p *Page) readTopics(page.Snapshot) declarative.Reading {
	about := p.det.about()
	if !p.asRows() {
		chips := p.chips()
		focused, onTopics := p.chipAt(chips), p.side == sideContent && p.stop == stopTopics
		bgTone := colorToken(about.Color(p.topic, p.pal), p.pal)
		out := declarative.Reading{Values: func() []value.Field { return []value.Field{flag("asRows", false), flag("onTopics", onTopics)} }}
		for i, c := range chips {
			i, c := i, c
			chosen := c.id == p.topic || c.id == chipAll && p.topic == ""
			out.Lines = append(out.Lines, declarative.Line{Key: c.id, Values: func() []value.Field {
				return []value.Field{text("label", " "+c.label+" "), flag("chosen", chosen), text("bg", bgTone), flag("sel", onTopics && i == focused)}
			}})
		}
		return out
	}
	uses := p.topicUses()
	rows, rest := p.topicRows(p.layout().most)
	out := declarative.Reading{Values: func() []value.Field {
		return []value.Field{flag("asRows", true), text("useCount", fmt.Sprint(len(p.uses)))}
	}}
	for _, id := range rows {
		id := id
		if id == chipMore {
			out.Lines = append(out.Lines, declarative.Line{Key: id, Values: func() []value.Field {
				return []value.Field{flag("isMore", true), flag("sel", p.side == sideContent && p.stop == stopTopics && p.chip == id), text("moreText", moreText(rest))}
			}})
			continue
		}
		open, fold := id == p.topic, "▸ "
		if open {
			fold = "▾ "
		}
		title, tone := "· No topic", "muted"
		if id != noTopic {
			title, tone = about.Mark(id)+" "+about.Title(id), colorToken(about.Color(id, p.pal), p.pal)
		}
		use := uses[slices.Index(p.topicIDs(), id)]
		tw := []declarative.Word{{Text: title, Tone: tone, Bold: open}}
		if open {
			list := p.shown()
			tw = append(tw, declarative.Word{Text: fmt.Sprintf("   %d of %d", len(list)-p.story.At(list), len(list)), Tone: "dim"})
		}
		out.Lines = append(out.Lines, declarative.Line{Key: id, Values: func() []value.Field {
			return []value.Field{
				flag("isTopic", true), flag("sel", p.side == sideContent && p.stop == stopTopics && p.chip == id),
				text("fold", fold), words("title", tw...),
				text("turns", fmt.Sprintf("%*s", turnsW, plural(use.Count(), "turn"))),
				text("age", fmt.Sprintf("%*s", ageW, domain.AgeSince(use.Last(), p.now))),
			}
		}})
		if open {
			at := p.story.At(p.shown())
			for idx, placed := range p.storyLines {
				placed := placed
				out.Lines = append(out.Lines, declarative.Line{Key: "story:" + strconv.Itoa(idx), Values: func() []value.Field {
					return []value.Field{flag("isStory", true), flag("sel", p.side == sideContent && p.stop == stopTalk && placed.At() == at)}
				}})
			}
			out.Lines = append(out.Lines, declarative.Line{Key: "story:blank", Values: func() []value.Field { return []value.Field{flag("isBlank", true)} }})
		}
	}
	if p.stacked() {
		out.Lines = append(out.Lines, declarative.Line{Key: chipAll, Values: func() []value.Field {
			return []value.Field{flag("isAll", true), flag("sel", p.side == sideContent && p.stop == stopTopics && p.chip == chipAll), text("allNote", "every topic, "+plural(len(p.mineOnly()), "turn"))}
		}})
	}
	return out
}

func (p *Page) drawStoryLine(at declarative.Place) {
	idx := at.Line - p.storyFrom
	if idx < 0 || idx >= len(p.storyLines) {
		return
	}
	p.storyLines[idx].Line().Draw(at.Canvas.Screen, at.Rect.X+storyIn, at.Rect.Y, max(0, at.Rect.W-storyIn), p.det.about().Color(p.topic, at.Canvas.Palette), at.Canvas.Palette)
}

func (p *Page) readTalk(page.Snapshot) declarative.Reading {
	list, others := p.shown(), len(p.det.said())-len(p.mineOnly())
	return declarative.Reading{Values: func() []value.Field {
		head := []declarative.Word{{Text: "CONVERSATION", Tone: "cyan", Bold: true, Cut: true}}
		if len(list) == 0 {
			msg := "Nothing was said in this pane yet."
			if others > 0 {
				msg = fmt.Sprintf("Only %s that you did not send. f shows them.", plural(others, "text"))
			}
			return []value.Field{words("talkHead", head...), text("emptyTalk", msg), flag("onTalk", false)}
		}
		at := p.read.At(list)
		if p.topic != "" {
			about := p.det.about()
			head = append(head, declarative.Word{Text: "   " + about.Mark(p.topic) + " " + about.Title(p.topic), Tone: colorToken(about.Color(p.topic, p.pal), p.pal), Bold: true})
		}
		head = append(head, declarative.Word{Text: fmt.Sprintf("   %d of %d", at+1, len(list)), Tone: "text"})
		note := talk.StepNote(at, len(list))
		if p.topic != "" {
			note = strings.TrimPrefix(note+" · esc every topic", " · ")
		}
		if others > 0 {
			note = strings.TrimPrefix(note+" · ", " · ") + fmt.Sprintf("%d not from you hidden", others)
		}
		if note != "" {
			head = append(head, declarative.Word{Text: "   " + note, Tone: "muted"})
		}
		return []value.Field{words("talkHead", head...), text("emptyTalk", ""), flag("onTalk", p.side == sideContent && p.stop == stopTalk)}
	}}
}

func (p *Page) drawTalkScroll(at declarative.Place) {
	if len(p.talkLines) == 0 {
		return
	}
	shown := min(p.layout().talkRows, max(0, len(p.talkLines)-p.read.Scroll()))
	at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y, p.read.Scroll(), shown, len(p.talkLines), at.Canvas.Palette, at.Canvas.Palette.Bg)
}

func (p *Page) drawTalkBody(at declarative.Place) {
	if len(p.talkLines) == 0 {
		return
	}
	mark, scroll := p.det.about().Color(p.topic, at.Canvas.Palette), p.read.Scroll()
	for i := range min(at.Rect.H, max(0, len(p.talkLines)-scroll)) {
		p.talkLines[scroll+i].Draw(at.Canvas.Screen, at.Rect.X, at.Rect.Y+i, at.Rect.W, mark, at.Canvas.Palette)
	}
}
