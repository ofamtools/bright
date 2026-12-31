package bypane

import (
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/bypane/sections"
	"ofam.dev/mabuchii/internal/page/bypane/worklinks"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/talk"
)

const noTopic, moreTasks, moreLanes, moreDocs, leastRead = "+none", sections.MoreTasks, sections.MoreLanes, sections.MoreDocs, 5

const headingH = declarative.DefaultHeadingHeight

// place is something on the right side that can have the focus.
type place struct{ stop, id string }

// showTopicsSection says the Topics section is currently visible in the middle slot.
func (p *Page) showTopicsSection() bool {
	if len(p.uses) == 0 {
		return false
	}
	if p.det.badgeSectionOn() {
		b, i := p.focusedBadge()
		return i >= 0 && b.Kind() == sections.TopicsBadgeKind
	}
	return true
}

// activeSectionRows returns the rows shown in the non-topic middle section: either the selected
// badge's items (when ui.by_pane_badge_section is on) or the classic Documents & Links rows.
// Results are memoized per (reloadSeq, paneID, badge) so repeated layout/focus/draw passes within
// a frame do not rebuild and re-sort every badge record.
func (p *Page) activeSectionRows() []sections.DocRow {
	if !p.det.badgeSectionOn() {
		return p.det.docRows()
	}
	b, i := p.focusedBadge()
	if i < 0 || b.Kind() == sections.TopicsBadgeKind {
		return nil
	}
	recs := b.Records()
	if p.badgeRowsCache != nil &&
		p.badgeRowsSeq == p.reloadSeq &&
		p.badgeRowsPane == p.paneID &&
		p.badgeRowsKind == b.Kind() &&
		p.badgeRowsLabel == b.Label() &&
		p.badgeRowsCount == len(recs) {
		return p.badgeRowsCache
	}
	rows := sections.RowsForBadge(b, p.paneID)
	p.badgeRowsSeq = p.reloadSeq
	p.badgeRowsPane = p.paneID
	p.badgeRowsKind = b.Kind()
	p.badgeRowsLabel = b.Label()
	p.badgeRowsCount = len(recs)
	p.badgeRowsCache = rows
	return rows
}

// docsOn says the non-topic middle section has rows to show.
func (p *Page) docsOn() bool {
	if p.det.badgeSectionOn() {
		return len(p.activeSectionRows()) > 0
	}
	return p.det.showDocs() && len(p.det.docRows()) > 0
}

// asRows says that topics are rows that open, and not a line of badges.
func (p *Page) asRows() bool { return p.det.asRows() && p.showTopicsSection() }

// stacked says that a topic is open as a row. Its exchanges then stand in it, and the
// conversation below is closed, so no text is on screen twice.
func (p *Page) stacked() bool { return p.asRows() && p.topic != "" && !p.talkZoom }

// topicUses is the rows of topics, with the exchanges that have none at the end.
func (p *Page) topicUses() []talk.Use {
	if p.loose.Count() == 0 {
		return p.uses
	}
	return append(slices.Clip(p.uses), p.loose)
}

func (p *Page) topicIDs() []string {
	var out []string
	for _, use := range p.topicUses() {
		out = append(out, use.TopicID())
	}
	return out
}

func workIDs(items []worklinks.Item) []string {
	var out []string
	for _, item := range items {
		out = append(out, item.ID())
	}
	return out
}

func (p *Page) taskRows(most sections.Caps) ([]string, int) {
	return sections.Listed(workIDs(p.det.onTasks()), moreTasks, p.more, most.Tasks, p.row, "")
}
func (p *Page) laneRows(most sections.Caps) ([]string, int) {
	return sections.Listed(workIDs(p.det.inLanes()), moreLanes, p.more, most.Lanes, p.row, "")
}
func (p *Page) docRows(most sections.Caps) ([]string, int) {
	return sections.Listed(sections.DocIDs(p.activeSectionRows()), moreDocs, p.more, most.Docs, p.doc, "")
}
func (p *Page) topicRows(most sections.Caps) ([]string, int) {
	return sections.Listed(p.topicIDs(), chipMore, p.more, most.Topics, p.chip, p.topic)
}

func (p *Page) workHeight(most sections.Caps) int {
	tasks, _ := p.taskRows(most)
	lanes, _ := p.laneRows(most)
	return headingH + max(1, len(tasks)+len(lanes)+len(p.det.facts(most.Facts)))
}

func (p *Page) docsHeight(most sections.Caps) int {
	if !p.docsOn() {
		return 0
	}
	rows, _ := p.docRows(most)
	return headingH + len(rows)
}

func (p *Page) topicsHeight(most sections.Caps) int {
	switch {
	case !p.showTopicsSection():
		return 0
	case !p.asRows():
		return headingH
	}
	rows, _ := p.topicRows(most)
	return headingH + len(rows)
}

// share gives each list its rows, so that a good part of the page is left for reading. The
// list that shows all of its rows takes what is left, but never all of it.
func (p *Page) share(lay layout) (sections.Caps, int) {
	contentEnd := overviewLimit(lay)
	room := max(0, contentEnd-lay.workY)
	badges := 0
	if lines := sections.BadgeLineCount(p.badges(), lay.w, badgeGap); lines > 0 {
		badges = lines + 1
	}
	left := func(most sections.Caps) int {
		return room - badges - p.workHeight(most) - p.docsHeight(most) - p.topicsHeight(most) - headingH
	}
	most := sections.Roomy
	for _, less := range sections.ShrinkLadder {
		if left(most) >= min(12, room/2) {
			break
		}
		most = less
	}
	if spare := left(most) - leastRead; p.more != "" && spare > 0 {
		switch p.more {
		case moreTasks:
			most.Tasks = min(most.Tasks+spare, len(p.det.onTasks()))
		case moreLanes:
			most.Lanes = min(most.Lanes+spare, len(p.det.inLanes()))
		case moreDocs:
			most.Docs = min(most.Docs+spare, len(p.activeSectionRows()))
		case chipMore:
			most.Topics = min(most.Topics+spare, len(p.topicUses()))
		}
	}
	if lay.termOpen {
		return most, max(0, left(most))
	}
	return most, max(1, left(most))
}

func (p *Page) workSteps(most sections.Caps) []string {
	tasks, _ := p.taskRows(most)
	lanes, _ := p.laneRows(most)
	return slices.Concat(
		sections.Steps(workIDs(p.det.onTasks()), tasks, moreTasks, p.more),
		sections.Steps(workIDs(p.det.inLanes()), lanes, moreLanes, p.more))
}

func (p *Page) docSteps(most sections.Caps) []string {
	rows, _ := p.docRows(most)
	return sections.Steps(sections.DocIDs(p.activeSectionRows()), rows, moreDocs, p.more)
}

func (p *Page) topicSteps(most sections.Caps) []string {
	rows, _ := p.topicRows(most)
	return sections.Steps(p.topicIDs(), rows, chipMore, p.more)
}

// places is everything on the right side that can have the focus, from the top.
func (p *Page) places() []place {
	if p.talkZoom {
		return []place{{stopTalk, ""}}
	}
	most := p.layout().most
	var out []place
	for _, id := range p.workSteps(most) {
		out = append(out, place{stopWork, id})
	}
	if len(out) == 0 {
		out = append(out, place{stopWork, ""})
	}
	if len(p.badges()) > 0 {
		out = append(out, place{stopBadges, ""})
	}
	if p.docsOn() {
		for _, id := range p.docSteps(most) {
			out = append(out, place{stopDocs, id})
		}
	}
	if p.asRows() {
		for _, id := range p.topicSteps(most) {
			if out = append(out, place{stopTopics, id}); id == p.topic {
				out = append(out, place{stopTalk, ""})
			}
		}
		if p.topic != "" {
			return append(out, place{stopTopics, chipAll})
		}
	} else if p.showTopicsSection() && len(p.chips()) > 0 {
		out = append(out, place{stopTopics, ""})
	}
	if len(p.shown()) > 0 {
		out = append(out, place{stopTalk, ""})
	}
	return out
}

func (p *Page) here() place {
	switch {
	case p.stop == stopWork:
		return place{p.stop, p.row}
	case p.stop == stopDocs:
		return place{p.stop, p.doc}
	case p.stop == stopTopics && p.asRows():
		return place{p.stop, p.chip}
	}
	return place{p.stop, ""}
}

func (p *Page) goTo(at place) {
	switch p.stop = at.stop; {
	case at.stop == stopWork:
		p.row = at.id
	case at.stop == stopDocs:
		p.doc = at.id
	case at.stop == stopTopics && p.asRows():
		p.chip = at.id
	}
}

// listIDs excludes the expand/collapse controls. The viewport is derived
// from the focused ID, so restore the same ordinal before laying out rows.
func (p *Page) listIDs(list string) []string {
	switch list {
	case moreTasks:
		return workIDs(p.det.onTasks())
	case moreLanes:
		return workIDs(p.det.inLanes())
	case moreDocs:
		return sections.DocIDs(p.activeSectionRows())
	case chipMore:
		return p.topicIDs()
	}
	return nil
}

func (p *Page) keepRow() func() {
	id := p.focusedRow()
	if id == "" {
		return nil
	}
	list, pane := p.listOf(), p.paneID
	at := slices.Index(p.listIDs(list), id)
	if at < 0 {
		return nil
	}
	return func() {
		if p.paneID != pane {
			return
		}
		if list == chipMore {
			p.settleTopics()
		}
		if ids := p.listIDs(list); len(ids) > 0 && !slices.Contains(ids, id) {
			p.setRowFor(list, ids[min(at, len(ids)-1)])
		}
	}
}

// settleFocus handles initial focus, collapsed rows and vanished sections.
func (p *Page) settleFocus() {
	places := p.places()
	if slices.Contains(places, p.here()) {
		return
	}
	i := slices.IndexFunc(places, func(at place) bool { return at.stop == p.stop })
	if i < 0 {
		i = len(places) - 1
	}
	p.goTo(places[i])
}

// move goes to the next thing above or below. Inside a long text it scrolls first.
func (p *Page) move(step int) {
	if p.talkZoom {
		p.scroll(step * scrollStep)
		return
	}
	if p.stop == stopTalk && p.scroll(step*scrollStep) {
		return
	}
	places := p.places()
	next := slices.Index(places, p.here()) + step
	if next < 0 && p.nestedOn {
		p.side = sideTabBar
		return
	}
	if next >= 0 && next < len(places) {
		p.goTo(places[next])
	}
}

// cursor is the place in the list in focus, for counts and for the first and last row.
func (p *Page) cursor() (at, n int) {
	switch {
	case p.stop == stopTalk && p.stacked():
		n = len(p.shown())
		return n - 1 - p.story.At(p.shown()), n // the newest is on top
	case p.stop == stopTalk:
		return p.read.At(p.shown()), len(p.shown())
	case p.stop == stopWork:
		rows := p.workSteps(p.layout().most)
		return max(0, slices.Index(rows, p.row)), len(rows)
	case p.stop == stopDocs:
		rows := p.docSteps(p.layout().most)
		return max(0, slices.Index(rows, p.doc)), len(rows)
	case p.stop == stopTopics && p.asRows() && p.chip != chipAll:
		rows := p.topicSteps(p.layout().most)
		return max(0, slices.Index(rows, p.chip)), len(rows)
	}
	return 0, 0
}

func (p *Page) toRow(i int) {
	pick := func(rows []string, dst *string) {
		if len(rows) > 0 {
			*dst = rows[max(0, min(i, len(rows)-1))]
		}
	}
	switch {
	case p.stop == stopTalk && p.stacked():
		p.story.Show(p.shown(), len(p.shown())-1-i)
	case p.stop == stopTalk:
		p.read.Show(p.shown(), i)
	case p.stop == stopWork:
		pick(p.workSteps(p.layout().most), &p.row)
	case p.stop == stopDocs:
		pick(p.docSteps(p.layout().most), &p.doc)
	case p.stop == stopTopics && p.asRows():
		pick(p.topicSteps(p.layout().most), &p.chip)
	}
}

// reading is the exchange that the owner reads.
func (p *Page) reading() (talk.Exchange, bool) {
	if p.stacked() {
		return p.story.Current(p.shown())
	}
	return p.read.Current(p.shown())
}

func (p *Page) turn(step int) {
	shown := p.shown()
	at := p.read.At(shown)
	if p.stacked() {
		at = p.story.At(shown)
	}
	if step < 0 && p.nestedOn && !p.talkZoom && (len(shown) == 0 || at <= 0) {
		p.side = sidePanes
		return
	}
	if p.stacked() {
		p.story.Show(shown, at+step)
		return
	}
	p.read.Show(shown, at+step)
}

func (p *Page) scroll(lines int) bool {
	if p.stacked() {
		return p.story.Scroll(p.shown(), lines, p.bodyIn(p.contentW()-storyIn))
	}
	return p.read.Step(lines)
}

// opens says that enter opens or closes the row in focus on this page.
func (p *Page) opens() bool {
	return p.stop == stopTopics && p.asRows() ||
		p.stop == stopWork && (p.row == moreTasks || p.row == moreLanes) ||
		p.stop == stopDocs && p.doc == moreDocs
}

func (p *Page) foldHint() string {
	switch {
	case p.stop == stopTopics && p.chip == chipAll:
		return "every topic"
	case p.stop == stopTopics && p.chip == p.topic || p.more != "" && p.more == p.focusedRow():
		return "close it"
	}
	return "open it here"
}

func (p *Page) focusedRow() string {
	return map[string]string{stopWork: p.row, stopDocs: p.doc, stopTopics: p.chip}[p.stop]
}

// showAll opens a list to all of its rows, on the first one that was not there, or closes it.
func (p *Page) showAll(more string) {
	if p.more == more {
		p.more = ""
		return
	}
	most := p.layout().most
	ids, shown := p.topicIDs(), []string(nil)
	switch more {
	case moreTasks:
		ids, shown = workIDs(p.det.onTasks()), firstOf(p.taskRows(most))
	case moreLanes:
		ids, shown = workIDs(p.det.inLanes()), firstOf(p.laneRows(most))
	case moreDocs:
		ids, shown = sections.DocIDs(p.activeSectionRows()), firstOf(p.docRows(most))
	default:
		shown, p.topic = firstOf(p.topicRows(most)), ""
	}
	p.more = more
	next := ids[min(len(shown)-1, len(ids)-1)]
	p.setRowFor(more, next)
}

func firstOf(rows []string, _ int) []string { return rows }

func (p *Page) setRowFor(more, next string) {
	switch more {
	case chipMore:
		p.chip = next
	case moreDocs:
		p.doc = next
	default:
		p.row = next
	}
}

// listOf is the list that the row in focus stands in.
func (p *Page) listOf() string {
	switch {
	case p.stop == stopTopics:
		return chipMore
	case p.stop == stopDocs:
		return moreDocs
	case p.row == moreTasks || slices.Contains(workIDs(p.det.onTasks()), p.row):
		return moreTasks
	}
	return moreLanes
}

// fold is h and l on a row: l opens it, or goes into it when it is open; h closes it, then its
// long list, and then goes back to the panes.
func (p *Page) fold(step int) {
	row, list := p.focusedRow(), p.listOf()
	isTopic := p.stop == stopTopics && row != chipMore && row != chipAll
	switch {
	case step > 0 && row == list && p.more != list:
		p.showAll(list)
	case step > 0 && isTopic && row == p.topic:
		p.stop = stopTalk
	case step > 0 && isTopic:
		p.toggleTopic()
	case step < 0 && isTopic && row == p.topic:
		p.topic = ""
	case step < 0 && p.more == list:
		p.more = ""
		p.setRowFor(list, list)
	case step < 0:
		p.side = sidePanes
	}
}

// toggleTopic is enter on a row of the topics. One topic is open at a time.
func (p *Page) toggleTopic() {
	switch p.chip {
	case chipMore:
		p.showAll(chipMore)
	case chipAll:
		p.topic, p.stop = "", stopTalk
	case p.topic:
		p.topic = ""
	default:
		p.topic, p.more, p.story = p.chip, "", talk.NewStack()
	}
}

// readTopic opens a topic and goes into it, or goes to the conversation about every topic.
func (p *Page) readTopic(id string) {
	p.side, p.stop, p.topic = sideContent, stopTalk, ""
	if id != chipAll {
		p.topic, p.chip, p.more, p.story = id, id, "", talk.NewStack()
	}
}

// closeTopic is esc. What the owner read in the topic is then in front in the conversation.
func (p *Page) closeTopic() {
	was := p.topic
	ex, ok := p.reading()
	if p.topic = ""; p.stop != stopTalk {
		return
	}
	if p.stop, p.chip = stopTopics, was; ok {
		p.read.Show(p.shown(), slices.IndexFunc(p.shown(), func(e talk.Exchange) bool { return e.Turn().ID == ex.Turn().ID }))
	}
}

func (p *Page) focusedWork() (worklinks.Item, bool) {
	if p.stop != stopWork {
		return worklinks.Item{}, false
	}
	items := slices.Concat(p.det.onTasks(), p.det.inLanes())
	i := slices.IndexFunc(items, func(item worklinks.Item) bool { return item.ID() == p.row })
	if i < 0 {
		return worklinks.Item{}, false
	}
	return items[i], true
}

func (p *Page) focusedDoc() (sections.DocRow, bool) {
	if p.stop != stopDocs {
		return sections.DocRow{}, false
	}
	docs := p.activeSectionRows()
	i := slices.IndexFunc(docs, func(d sections.DocRow) bool { return d.ID() == p.doc })
	if i < 0 {
		return sections.DocRow{}, false
	}
	return docs[i], true
}

func (p *Page) focusedBadgeRecord() (domain.Record, bool) {
	if p.stop != stopBadges {
		return domain.Record{}, false
	}
	b, idx := p.focusedBadge()
	if idx < 0 {
		return domain.Record{}, false
	}
	if b.Kind() == sections.TopicsBadgeKind {
		if len(p.uses) > 0 {
			if rec, ok := p.det.about().Get(p.uses[0].TopicID()); ok && !rec.Ref().IsZero() {
				return rec, true
			}
		}
		return domain.Record{}, false
	}
	if rows := sections.RowsForBadge(b, p.paneID); len(rows) > 0 && !rows[0].Record().Ref().IsZero() {
		return rows[0].Record(), true
	}
	if recs := b.Records(); len(recs) > 0 && !recs[0].Ref().IsZero() {
		return recs[0], true
	}
	return domain.Record{}, false
}

func (p *Page) openDoc() []page.Effect {
	if p.doc == moreDocs {
		p.showAll(moreDocs)
		return nil
	}
	if item, ok := p.focusedDoc(); ok {
		if item.Action() != "" {
			return []page.Effect{page.Run{Action: item.Action(), Args: item.ActionArgs()}}
		}
		return []page.Effect{page.Open{Ref: item.Record().Ref()}}
	}
	return nil
}

// openWork is enter on a task, on a lane, or on the row that has more of them.
func (p *Page) openWork(s page.Snapshot) []page.Effect {
	if p.row == moreTasks || p.row == moreLanes {
		p.showAll(p.row)
		return nil
	}
	item, ok := p.focusedWork()
	if !ok {
		return p.command(page.Command{Name: "lane"}, s)
	}
	return []page.Effect{page.Open{Ref: item.Record().Ref()}}
}
