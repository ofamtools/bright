package bypane

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/bypane/sections"
	"ofam.dev/mabuchii/internal/page/bypane/worklinks"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/panenav"
	"ofam.dev/mabuchii/internal/page/talk"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"
)

const (
	badgeGap, ageW, turnsW, storyIn = 2, 4, 9, 2
	scrollMoreAbove                 = "^^^ ...more text... ^^^"
	scrollMoreBelow                 = "vvv ...more text... vvv"
)

var text, flag, toned, words = declarative.Text, declarative.Flag, declarative.Toned, declarative.Words

type layout struct {
	ok, single                      bool
	listX, listW, listTop, listRows int
	x, w, workY, badgeY, badgeLines int
	most                            sections.Caps
	docY, topicY, talkY, talkRows   int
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
		return layout{most: sections.Roomy}
	}
	lay := columns(w)
	if p.nestedOn {
		lay = nestedColumns(w, p.hideRail)
	}
	lay.ok, lay.listTop, lay.listRows, lay.workY, lay.footY, lay.most = true, 3, h-5, 2, h-1-p.headSub, sections.Roomy
	p.placeDrawer(&lay)
	if lay.termFull {
		return lay
	}
	if p.talkZoom {
		topY := lay.workY
		if p.nestedOn {
			topY = max(topY, 3)
		}
		limit := overviewLimit(lay)
		lay.talkY = topY
		lay.talkRows = max(0, limit-topY-headingH)
		return lay
	}
	lay.most, lay.talkRows = p.share(lay)
	y := lay.workY + p.workHeight(lay.most)
	if lines := sections.BadgeLineCount(p.badges(), lay.w, badgeGap); lines > 0 {
		lay.badgeY, lay.badgeLines = y+1, lines
		y += lines + 1
	}
	if dh := p.docsHeight(lay.most); dh > 0 {
		lay.docY = y
		y += dh
	}
	lay.topicY, lay.talkY = y, y+p.topicsHeight(lay.most)
	return lay
}

type fact struct{ label, text string }

func (d detail) facts(most int) []fact {
	out := slices.DeleteFunc([]fact{{"Agent", d.agent}, {"Folder", d.folder}, {"Branch", d.branch}, {"Note", d.note}, {"Now", d.now}}, func(f fact) bool { return f.text == "" })
	return out[:min(len(out), most)]
}

func stateName(state int) string { return [...]string{"needs you", "working", "idle", "closed"}[state] }

func (p *Page) hint(s page.Snapshot) string {
	cmdKey := func(command string, step int, fallback string) string {
		return page.CommandKey(s, keysPage, command, step, fallback)
	}
	open := cmdKey("open", 0, "enter")
	if p.side == sideTerminal {
		return page.JoinHints(
			page.Hint("attach", open, cmdKey("drawer_attach", 0, "i")),
			page.Hint("copy mode", cmdKey("drawer_copy", 0, "[")),
			page.Hint("scroll", cmdKey("drawer_scroll", 1, "j"), cmdKey("drawer_scroll", -1, "k")),
			page.Hint("zoom", cmdKey("drawer_zoom", 0, "z")),
			page.Hint("close", cmdKey("toggle_drawer", 0, "v")),
			page.Hint("panes", "esc"),
		)
	}
	drawer, topics := "", ""
	if p.drawerAllowed {
		label := "terminal"
		if p.drawerOpen {
			label = "close terminal"
		}
		drawer = page.Hint(label, cmdKey("toggle_drawer", 0, "v"))
	}
	if len(p.chips()) > 0 {
		topics = page.Hint("topics", cmdKey("topics", 0, "o"))
	}
	rest := page.JoinHints(topics, drawer,
		page.Hint("go to pane", cmdKey("pane", 0, "a")),
		page.Hint("task", cmdKey("task", 0, "t k")),
		page.Hint("lane", cmdKey("lane", 0, "L")),
		page.Hint(map[bool]string{true: "every text", false: "only my texts"}[p.mine], cmdKey("mine", 0, "f")))
	if p.side == sidePanes {
		return page.JoinHints(
			page.Hint("pane", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
			page.Hint("look inside", open), rest)
	}
	esc := page.Hint("panes", "esc")
	if p.stacked() {
		esc = page.Hint("close the topic", "esc")
	} else if p.topic != "" {
		esc = page.Hint("every topic", "esc")
	}
	upDown := page.Hint("up, down", cmdKey("move", 1, "j"), cmdKey("move", -1, "k"))
	sideways := func(label string) string {
		return page.Hint(label, cmdKey("column", -1, "h"), cmdKey("column", 1, "l"))
	}
	switch p.stop {
	case stopTalk:
		change := ""
		if p.topicsOn() {
			change = page.Hint("change topic", cmdKey("fix", 0, "c"))
		}
		return page.JoinHints(sideways("older, newer"),
			page.Hint("scroll", cmdKey("move", 1, "j"), cmdKey("move", -1, "k")),
			page.Hint("expand", page.OtherCommandKey(s, keysPage, "open", 0, "space")),
			change, esc, rest)
	case stopBadges:
		if p.det.badgeSectionOn() {
			return page.JoinHints(sideways("switch section"), page.Hint("browse", open), upDown, esc, rest)
		}
		return page.JoinHints(sideways("badge"), page.Hint("open it", open), upDown, esc, rest)
	case stopTopics:
		if p.asRows() {
			return page.JoinHints(page.Hint(p.foldHint(), open), upDown, esc, rest)
		}
		return page.JoinHints(sideways("topic"), page.Hint("show only that", open), upDown, esc, rest)
	}
	if p.opens() {
		return page.JoinHints(page.Hint(p.foldHint(), open), upDown, esc, rest)
	}
	return page.JoinHints(page.Hint("open it", open), upDown, esc, rest)
}

func (p *Page) readPanes(s page.Snapshot) declarative.Reading {
	rows := p.data.panes()
	stable := p.data.stable()
	out := declarative.Reading{Values: func() []value.Field { return p.pageValues(s, rows) }}
	for _, row := range rows {
		row := row
		out.Lines = append(out.Lines, declarative.Line{
			Key: rowKey(row), Section: panenav.SectionName(panenav.Section(row.group), stable), Heading: true, Record: row.rec,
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
		text("openCount", fmt.Sprintf("%d open", openCount)), text("hint", p.hint(s)), text("paneID", p.paneID),
		flag("headSubagents", p.headSub > 0),
	}
	if p.det.known() {
		d := p.det
		_, stateTone := panenav.StateTone(panenav.State(d.pane().state))
		head := []declarative.Word{{Text: d.pane().title, Tone: "text", Bold: true}}
		if d.pane().project != "" {
			head = append(head, declarative.Word{Text: "   ◆ " + d.pane().project, Tone: panenav.ColorTone(d.pane().color, p.pal)})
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
	mark, markTone := panenav.StateTone(panenav.State(row.state))
	titleTone, dimTone := "text", "dim"
	if row.state == stateClosed {
		titleTone, dimTone = "muted", "muted"
	} else if row.assigned {
		titleTone = panenav.ColorTone(row.color, p.pal)
	}
	return []value.Field{
		text("groupName", panenav.SectionName(panenav.Section(row.group), p.data.stable())), flag("isNeedsYou", row.group == groupNeedsYou),
		toned("bar", "▎", panenav.ColorTone(row.color, p.pal)), toned("mark", mark, markTone),
		toned("title", row.title, titleTone), {Name: "dotsW", Value: value.IntOf(p.dotRoom(row.rec, titleW, s))},
		flag("hasSubagents", dotstrip.SubagentRows(row.rec, s) > 0),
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
		top := baseY + y
		if top < minY {
			height, top = height-(minY-top), minY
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
	limit := overviewLimit(lay)
	if p.talkZoom {
		if lay.talkY < limit {
			p.talkLines = nil
			if ex, ok := p.read.Current(p.shown()); ok {
				p.talkLines = p.bodyIn(lay.w)(ex)
			}
			drawSub(p.talkHost, lay.talkY, limit-lay.talkY)
		}
		if lay.termOpen {
			drawSub(p.drawerHost, lay.termY, lay.termH)
		}
		return
	}
	drawSub(p.workHost, lay.workY, min(p.workHeight(lay.most), limit-lay.workY))
	if lay.badgeY > 0 && lay.badgeY < limit {
		drawSub(p.badgesHost, lay.badgeY, min(lay.badgeLines, limit-lay.badgeY))
	}
	if lay.docY > 0 && lay.docY < limit {
		drawSub(p.docsHost, lay.docY, min(p.docsHeight(lay.most), limit-lay.docY))
	}
	if lay.topicY < limit && p.showTopicsSection() && (p.asRows() || len(p.chips()) > 0) {
		th := p.topicsHeight(lay.most)
		if p.stacked() {
			th = limit - lay.topicY
			rows, _ := p.topicRows(lay.most)
			body := p.bodyIn(lay.w - storyIn)
			shown := p.shown()
			p.storyLines, p.storyFrom = p.story.Shown(shown, body), slices.Index(rows, p.topic)+1
			p.storyAbove, p.storyBelow = p.story.HasAbove(shown), p.story.HasBelow(shown, body)
		}
		drawSub(p.topicsHost, lay.topicY, min(th, limit-lay.topicY))
	}
	if !p.stacked() && lay.talkY < limit && lay.talkRows > 0 {
		h := min(headingH+1, limit-lay.talkY)
		p.talkLines = nil
		if ex, ok := p.read.Current(p.shown()); ok {
			p.talkLines = p.bodyIn(lay.w)(ex)
			h = min(min(lay.talkRows, max(0, len(p.talkLines)-p.read.Scroll()))+headingH, limit-lay.talkY)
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
		counts = append(counts, sections.Plural(n, "task"))
	}
	if n := len(d.inLanes()); n > 1 {
		counts = append(counts, sections.Plural(n, "lane"))
	}
	hidden := p.talkHidden(lay)
	hiddenLabel := ""
	if hidden {
		n := len(p.shown())
		if n == 0 {
			n = len(p.det.said())
		}
		if lay.w >= 64 {
			hiddenLabel = fmt.Sprintf(" ⤢ Conversation (%d) ", n)
		} else {
			hiddenLabel = fmt.Sprintf(" ⤢ Convo (%d) ", n)
		}
	}
	out := declarative.Reading{Values: func() []value.Field {
		return []value.Field{
			text("workCounts", strings.Join(counts, " · ")),
			text("paneID", p.paneID),
			flag("talkHidden", hidden),
			text("talkHiddenLabel", hiddenLabel),
		}
	}}
	facts := d.facts(lay.most.Facts)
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
					return []value.Field{flag("isMore", true), flag("sel", p.side == sideContent && p.stop == stopWork && p.row == id), text("label", lbl), text("moreText", sections.MoreText(rest))}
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
	onBadges, badgeSec, selIdx := p.side == sideContent && p.stop == stopBadges, p.det.badgeSectionOn(), max(0, focused)
	var out declarative.Reading
	for i, b := range p.badges() {
		i, b := i, b
		out.Lines = append(out.Lines, declarative.Line{Key: b.Kind(), Values: func() []value.Field {
			return []value.Field{
				text("label", " "+b.Label()+" "),
				flag("urgent", b.Urgent()),
				flag("unread", b.Kind() == sections.UnreadBadgeKind),
				flag("chosen", badgeSec && i == focused),
				flag("sel", onBadges && i == selIdx),
			}
		}})
	}
	return out
}

func (p *Page) readDocs(page.Snapshot) declarative.Reading {
	docs := p.activeSectionRows()
	rows, rest := p.docRows(p.layout().most)
	onDocs := p.side == sideContent && p.stop == stopDocs
	title := "DOCUMENTS & LINKS"
	if p.det.badgeSectionOn() {
		if b, i := p.focusedBadge(); i >= 0 {
			title = sections.BadgeSectionHeading(b)
		}
	}
	out := declarative.Reading{Values: func() []value.Field {
		return []value.Field{text("sectionTitle", title), text("docCount", strconv.Itoa(len(docs)))}
	}}
	for _, id := range rows {
		id := id
		if id == moreDocs {
			out.Lines = append(out.Lines, declarative.Line{Key: id, Values: func() []value.Field {
				return []value.Field{flag("isMore", true), flag("sel", onDocs && p.doc == id), text("moreText", sections.MoreText(rest))}
			}})
			continue
		}
		if at := slices.IndexFunc(docs, func(d sections.DocRow) bool { return d.ID() == id }); at >= 0 {
			item := docs[at]
			out.Lines = append(out.Lines, declarative.Line{Key: id, Record: item.Record(), Values: func() []value.Field {
				return []value.Field{
					flag("isDoc", true), flag("sel", onDocs && p.doc == id),
					toned("glyph", item.Glyph()+" ", item.Tone()), text("title", item.Title()), text("meta", item.Meta()),
					text("age", fmt.Sprintf("%*s", ageW, domain.AgeSince(item.At(), p.now))),
				}
			}})
		}
	}
	return out
}

func (p *Page) readTopics(page.Snapshot) declarative.Reading {
	about := p.det.about()
	if !p.asRows() {
		chips := p.chips()
		focused, onTopics := p.chipAt(chips), p.side == sideContent && p.stop == stopTopics
		bgTone := panenav.ColorTone(about.Color(p.topic, p.pal), p.pal)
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
				return []value.Field{flag("isMore", true), flag("sel", p.side == sideContent && p.stop == stopTopics && p.chip == id), text("moreText", sections.MoreText(rest))}
			}})
			continue
		}
		open, fold := id == p.topic, "▸ "
		if open {
			fold = "▾ "
		}
		title, tone := "· No topic", "muted"
		if id != noTopic {
			title, tone = about.Mark(id)+" "+about.Title(id), panenav.ColorTone(about.Color(id, p.pal), p.pal)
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
				text("turns", fmt.Sprintf("%*s", turnsW, sections.Plural(use.Count(), "turn"))),
				text("age", fmt.Sprintf("%*s", ageW, domain.AgeSince(use.Last(), p.now))),
			}
		}})
		if open {
			list := p.shown()
			at := p.story.At(list)
			for idx, placed := range p.storyLines {
				if placed.At() < 0 || placed.At() >= len(list) {
					continue
				}
				turnID, selected := list[placed.At()].Turn().ID, placed.At() == at
				out.Lines = append(out.Lines, declarative.Line{Key: "story:" + strconv.Itoa(idx), Values: func() []value.Field {
					return []value.Field{flag("isStory", true), text("turnID", turnID), flag("sel", p.side == sideContent && p.stop == stopTalk && selected)}
				}})
			}
			out.Lines = append(out.Lines, declarative.Line{Key: "story:blank", Values: func() []value.Field { return []value.Field{flag("isBlank", true)} }})
		}
	}
	if p.stacked() {
		out.Lines = append(out.Lines, declarative.Line{Key: chipAll, Values: func() []value.Field {
			return []value.Field{flag("isAll", true), flag("sel", p.side == sideContent && p.stop == stopTopics && p.chip == chipAll), text("allNote", "every topic, "+sections.Plural(len(p.mineOnly()), "turn"))}
		}})
	}
	return out
}

func (p *Page) drawStoryLine(at declarative.Place) {
	idx := at.Line - p.storyFrom
	if idx < 0 || idx >= len(p.storyLines) {
		return
	}
	x, w := at.Rect.X+storyIn, max(0, at.Rect.W-storyIn)
	if idx == 0 && p.storyAbove {
		drawScrollMoreMarker(at.Canvas.Screen, x, at.Rect.Y, w, scrollMoreAbove, at.Canvas.Palette)
		return
	}
	if idx == len(p.storyLines)-1 && p.storyBelow && (len(p.storyLines) > 1 || !p.storyAbove) {
		drawScrollMoreMarker(at.Canvas.Screen, x, at.Rect.Y, w, scrollMoreBelow, at.Canvas.Palette)
		return
	}
	p.storyLines[idx].Line().Draw(at.Canvas.Screen, x, at.Rect.Y, w, p.det.about().Color(p.topic, at.Canvas.Palette), at.Canvas.Palette)
}

func (p *Page) readTalk(s page.Snapshot) declarative.Reading {
	list, others := p.shown(), len(p.det.said())-len(p.mineOnly())
	showZoom := p.convoZoomAllowed && p.hasTurns()
	zoomLabel := " ⤢ Zoom "
	if p.talkZoom {
		zoomLabel = " ← Zoom out "
	}
	showAccordion := false
	if len(list) > 0 {
		showAccordion = len(p.chainFor(list[p.read.At(list)])) > 1
	}
	accordionOn := p.accordionActive()
	accLabel := p.accordionLabel()
	return declarative.Reading{Values: func() []value.Field {
		head := []declarative.Word{{Text: "CONVERSATION", Tone: "cyan", Bold: true, Cut: true}}
		if len(list) == 0 {
			msg := "Nothing was said in this pane yet."
			if others > 0 {
				msg = fmt.Sprintf("Only %s that you did not send. f shows them.", sections.Plural(others, "text"))
			}
			return []value.Field{
				words("talkHead", head...), text("emptyTalk", msg), flag("onTalk", false),
				text("paneID", p.paneID), flag("showAccordion", false), flag("accordionOn", accordionOn), text("accordionLabel", accLabel),
				flag("showTalkZoom", showZoom), flag("talkZoom", p.talkZoom), text("talkZoomLabel", zoomLabel),
			}
		}
		at := p.read.At(list)
		if p.topic != "" {
			about := p.det.about()
			head = append(head, declarative.Word{Text: "   " + about.Mark(p.topic) + " " + about.Title(p.topic), Tone: panenav.ColorTone(about.Color(p.topic, p.pal), p.pal), Bold: true})
		}
		head = append(head, declarative.Word{Text: fmt.Sprintf("   %d of %d", at+1, len(list)), Tone: "text"})
		note := talk.StepNote(at, len(list))
		if p.topic != "" {
			note = page.JoinHints(note, page.Hint("every topic", "esc"))
		}
		if others > 0 {
			note = strings.TrimPrefix(note+" · ", " · ") + fmt.Sprintf("%d not from you hidden", others)
		}
		if note != "" {
			head = append(head, declarative.Word{Text: "   " + note, Tone: "muted"})
		}
		return []value.Field{
			words("talkHead", head...), text("emptyTalk", ""), flag("onTalk", p.side == sideContent && p.stop == stopTalk),
			text("paneID", p.paneID), flag("showAccordion", showAccordion), flag("accordionOn", accordionOn), text("accordionLabel", accLabel),
			flag("showTalkZoom", showZoom), flag("talkZoom", p.talkZoom), text("talkZoomLabel", zoomLabel),
		}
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
	if len(p.talkLines) == 0 || at.Rect.H <= 0 {
		return
	}
	mark, scroll := p.det.about().Color(p.topic, at.Canvas.Palette), p.read.Scroll()
	rows := min(at.Rect.H, max(0, len(p.talkLines)-scroll))
	if rows <= 0 {
		return
	}
	hasAbove := scroll > 0
	hasBelow := scroll+at.Rect.H < len(p.talkLines)
	for i := range rows {
		if i == 0 && hasAbove {
			drawScrollMoreMarker(at.Canvas.Screen, at.Rect.X, at.Rect.Y+i, at.Rect.W, scrollMoreAbove, at.Canvas.Palette)
			continue
		}
		if i == rows-1 && hasBelow && (rows > 1 || !hasAbove) {
			drawScrollMoreMarker(at.Canvas.Screen, at.Rect.X, at.Rect.Y+i, at.Rect.W, scrollMoreBelow, at.Canvas.Palette)
			continue
		}
		line := p.talkLines[scroll+i]
		line.Draw(at.Canvas.Screen, at.Rect.X, at.Rect.Y+i, at.Rect.W, mark, at.Canvas.Palette)
		if kind, id := line.Hit(); kind != "" {
			at.Canvas.Screen.AddHit(render.HitZone{
				Rect: render.Rect{X: at.Rect.X, Y: at.Rect.Y + i, W: at.Rect.W, H: 1}, Scope: "page", Kind: kind, ID: id,
			})
		}
	}
}

func drawScrollMoreMarker(scr *render.Screen, x, y, w int, label string, pal render.Palette) {
	if w <= 0 {
		return
	}
	lw := runewidth.StringWidth(label)
	if w > lw {
		pad := (w - lw) / 2
		scr.DrawTruncated(x+pad, y, w-pad, label, pal.Cyan, pal.Bg, vt.AttrItalic)
		return
	}
	scr.DrawTruncated(x, y, w, label, pal.Cyan, pal.Bg, vt.AttrItalic)
}
