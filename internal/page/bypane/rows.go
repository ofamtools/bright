package bypane

import (
	"slices"
	"time"

	"bright/internal/page"
	"bright/internal/page/talk"
	"bright/internal/render"
)

const (
	noTopic   = "+none" // the row of the exchanges without a topic
	moreTasks = "+tasks"
	moreLanes = "+lanes"

	leastRead = 5 // lines that a long list leaves for reading
)

// caps is how many rows each list shows at most.
type caps struct{ tasks, lanes, topics, facts int }

// place is something on the right side that can have the focus.
type place struct{ stop, id string }

// asRows says that topics are rows that open, and not a line of badges.
func (p *Page) asRows() bool { return p.det.asRows() && len(p.uses) > 0 }

// stacked says that a topic is open as a row. Its exchanges then stand in it, and the
// conversation below is closed, so no text is on screen twice.
func (p *Page) stacked() bool { return p.asRows() && p.topic != "" }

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

func workIDs(items []workItem) []string {
	var out []string
	for _, item := range items {
		out = append(out, item.id())
	}
	return out
}

// listed is the rows of one list that are on screen: the first ones and a row with how many
// more there are, or as much of the whole list as fits, around the one in focus. must is
// always among the first ones.
func (p *Page) listed(ids []string, more string, most int, focus, must string) (rows []string, rest int) {
	n := len(ids)
	if n <= most+1 && p.more != more { // the row with the rest is as long as one more
		return ids, 0
	}
	if p.more == more {
		at := max(0, slices.Index(ids, focus))
		if focus == more {
			at = n - 1
		}
		from := max(0, min(at-most/2, n-most))
		return append(slices.Clone(ids[from:min(n, from+most)]), more), 0
	}
	rows = slices.Clone(ids[:most])
	if must != "" && slices.Contains(ids, must) && !slices.Contains(rows, must) {
		rows[most-1] = must
	}
	return append(rows, more), n - most
}

func (p *Page) taskRows(most caps) ([]string, int) {
	return p.listed(workIDs(p.det.onTasks()), moreTasks, most.tasks, p.row, "")
}

func (p *Page) laneRows(most caps) ([]string, int) {
	return p.listed(workIDs(p.det.inLanes()), moreLanes, most.lanes, p.row, "")
}

func (p *Page) topicRows(most caps) ([]string, int) {
	return p.listed(p.topicIDs(), chipMore, most.topics, p.chip, p.topic)
}

func (p *Page) workHeight(most caps) int {
	tasks, _ := p.taskRows(most)
	lanes, _ := p.laneRows(most)
	return 1 + max(1, len(tasks)+len(lanes)+len(p.det.facts(most.facts))) + 1
}

func (p *Page) topicsHeight(most caps) int {
	switch {
	case len(p.uses) == 0:
		return 0
	case !p.asRows():
		return 2
	}
	rows, _ := p.topicRows(most)
	return 1 + len(rows) + 1
}

// share gives each list its rows, so that a good part of the page is left for reading. The
// list that shows all of its rows takes what is left, but never all of it.
func (p *Page) share(lay layout) (caps, int) {
	contentEnd := lay.footY - 1
	if lay.termOpen && !lay.termFull {
		contentEnd = lay.termY - 1
	}
	room := max(0, contentEnd-lay.workY)
	badges := 0
	if places := placeBadges(p.det.chips(), lay.w); len(places) > 0 {
		badges = places[len(places)-1].line + 2
	}
	left := func(most caps) int {
		return room - badges - p.workHeight(most) - p.topicsHeight(most) - 1 // the heading of the conversation
	}
	most := caps{2, 3, 5, 3}
	for _, less := range []caps{{2, 3, 3, 3}, {2, 2, 3, 3}, {1, 2, 3, 3}, {1, 2, 2, 3}, {1, 1, 1, 2}, {1, 1, 1, 1}} {
		if left(most) >= min(12, room/2) {
			break
		}
		most = less
	}
	if spare := left(most) - leastRead; p.more != "" && spare > 0 {
		switch p.more {
		case moreTasks:
			most.tasks = min(most.tasks+spare, len(p.det.onTasks()))
		case moreLanes:
			most.lanes = min(most.lanes+spare, len(p.det.inLanes()))
		case chipMore:
			most.topics = min(most.topics+spare, len(p.topicUses()))
		}
	}
	if lay.termOpen {
		return most, max(0, left(most))
	}
	return most, max(1, left(most))
}

// steps is every row of a list that the focus can go to, also those not on screen.
func (p *Page) steps(ids, shown []string, more string) []string {
	if p.more == more {
		return append(slices.Clone(ids), more)
	}
	return shown
}

func (p *Page) workSteps(most caps) []string {
	tasks, _ := p.taskRows(most)
	lanes, _ := p.laneRows(most)
	return slices.Concat(
		p.steps(workIDs(p.det.onTasks()), tasks, moreTasks),
		p.steps(workIDs(p.det.inLanes()), lanes, moreLanes))
}

func (p *Page) topicSteps(most caps) []string {
	rows, _ := p.topicRows(most)
	return p.steps(p.topicIDs(), rows, chipMore)
}

// places is everything on the right side that can have the focus, from the top.
func (p *Page) places() []place {
	most := p.layout().most
	var out []place
	for _, id := range p.workSteps(most) {
		out = append(out, place{stopWork, id})
	}
	if len(out) == 0 {
		out = append(out, place{stopWork, ""})
	}
	if len(p.det.chips()) > 0 {
		out = append(out, place{stopBadges, ""})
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
	} else if len(p.chips()) > 0 {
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
	case p.stop == stopTopics && p.asRows():
		return place{p.stop, p.chip}
	}
	return place{p.stop, ""}
}

func (p *Page) goTo(at place) {
	switch p.stop = at.stop; {
	case at.stop == stopWork:
		p.row = at.id
	case at.stop == stopTopics && p.asRows():
		p.chip = at.id
	}
}

// settleFocus moves the focus from a thing that is gone to the first one of its sort, or else
// to the last one of all.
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
	if p.stop == stopTalk && p.scroll(step*scrollStep) {
		return
	}
	places := p.places()
	if next := slices.Index(places, p.here()) + step; next >= 0 && next < len(places) {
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
	case p.stop == stopTopics && p.asRows() && p.chip != chipAll:
		rows := p.topicSteps(p.layout().most)
		return max(0, slices.Index(rows, p.chip)), len(rows)
	}
	return 0, 0
}

// toRow goes to a row of the list in focus.
func (p *Page) toRow(i int) {
	switch {
	case p.stop == stopTalk && p.stacked():
		p.story.Show(p.shown(), len(p.shown())-1-i)
	case p.stop == stopTalk:
		p.read.Show(p.shown(), i)
	case p.stop == stopWork:
		if rows := p.workSteps(p.layout().most); len(rows) > 0 {
			p.row = rows[max(0, min(i, len(rows)-1))]
		}
	case p.stop == stopTopics && p.asRows():
		if rows := p.topicSteps(p.layout().most); len(rows) > 0 {
			p.chip = rows[max(0, min(i, len(rows)-1))]
		}
	}
}

// body lays out one exchange for the open topic.
func (p *Page) body(now time.Time, pal render.Palette) func(talk.Exchange) []talk.Line {
	look, w := p.look(now), columns(p.lastW).w-storyIn
	return func(ex talk.Exchange) []talk.Line { return talk.Body(ex, look, w, pal) }
}

// reading is the exchange that the owner reads.
func (p *Page) reading() (talk.Exchange, bool) {
	if p.stacked() {
		return p.story.Current(p.shown())
	}
	return p.read.Current(p.shown())
}

// turn goes to a newer exchange, or to an older one.
func (p *Page) turn(step int) {
	if p.stacked() {
		p.story.Show(p.shown(), p.story.At(p.shown())+step)
		return
	}
	p.read.Show(p.shown(), p.read.At(p.shown())+step)
}

func (p *Page) scroll(lines int) bool {
	if p.stacked() {
		return p.story.Scroll(p.shown(), lines, p.body(time.Time{}, render.DefaultPalette()))
	}
	return p.read.Step(lines)
}

// opens says that enter opens or closes the row in focus on this page.
func (p *Page) opens() bool {
	return p.stop == stopTopics && p.asRows() || p.stop == stopWork && (p.row == moreTasks || p.row == moreLanes)
}

func (p *Page) foldHint() string {
	switch {
	case p.stop == stopTopics && p.chip == chipAll:
		return "enter every topic"
	case p.stop == stopTopics && p.chip == p.topic || p.more != "" && p.more == p.focusedRow():
		return "enter close it"
	}
	return "enter open it here"
}

func (p *Page) focusedRow() string {
	if p.stop == stopWork {
		return p.row
	}
	return p.chip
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
		ids = workIDs(p.det.onTasks())
		shown, _ = p.taskRows(most)
	case moreLanes:
		ids = workIDs(p.det.inLanes())
		shown, _ = p.laneRows(most)
	default:
		shown, _ = p.topicRows(most)
		p.topic = "" // a long list and an open topic do not fit together
	}
	p.more = more
	next := ids[min(len(shown)-1, len(ids)-1)]
	if more == chipMore {
		p.chip = next
	} else {
		p.row = next
	}
}

// listOf is the list that the row in focus stands in.
func (p *Page) listOf() string {
	switch {
	case p.stop == stopTopics:
		return chipMore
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
		if p.stop == stopWork {
			p.row = list
		} else {
			p.chip = list
		}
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

func (p *Page) focusedWork() (workItem, bool) {
	if p.stop != stopWork {
		return workItem{}, false
	}
	items := slices.Concat(p.det.onTasks(), p.det.inLanes())
	i := slices.IndexFunc(items, func(item workItem) bool { return item.id() == p.row })
	if i < 0 {
		return workItem{}, false
	}
	return items[i], true
}

// openWork is enter on a task, on a lane, or on the row that has more of them.
func (p *Page) openWork(s page.Snapshot) []page.Effect {
	if p.row == moreTasks || p.row == moreLanes {
		p.showAll(p.row)
		return nil
	}
	item, ok := p.focusedWork()
	switch {
	case !ok:
		return p.command(page.Command{Name: "lane"}, s)
	case item.record().Kind == "task":
		return []page.Effect{page.Follow{Record: item.record()}}
	}
	return []page.Effect{page.Open{Ref: item.record().Ref()}}
}
