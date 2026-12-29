package opus

import (
	"slices"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// thing is one whole record. Views draw a card, a line or a two-cell dot of
// it, and it always carries everything.
type thing struct {
	kind   string
	title  string
	state  string
	say    string // one human sentence about now
	parent string
	when   string
	links  []string
	extra  [][2]string
}

func workWeb() map[string]thing {
	return map[string]thing{
		"signals": {kind: "project", title: "Signals you can trust", state: "active", say: "Every state bright shows is true.", when: "3 weeks", links: []string{"waiting", "scheduler", "guide"}},
		"waiting": {kind: "task", title: "Keep a waiting question after the turn ends", state: "doing", say: "Two of three lanes are finished; the pull request is in review.", parent: "signals", when: "today",
			links: []string{"extractor", "answer", "inbox", "claude1", "pr222", "terminal", "hooks", "review"}, extra: [][2]string{{"priority", "high"}, {"cost", "$1.12 of $2.00"}}},
		"scheduler": {kind: "task", title: "Rebase the scheduler branch", state: "blocked", say: "codex cannot continue until you name a branch.", parent: "signals", when: "today",
			links: []string{"rebase", "codex4", "pr221", "branch"}, extra: [][2]string{{"priority", "normal"}, {"cost", "$0.64 of $2.00"}}},
		"worktrees": {kind: "task", title: "Clean up merged worktrees", state: "doing", say: "Three are gone; one still holds two uncommitted files.", when: "today",
			links: []string{"sweep", "claude6", "files", "cleanup"}, extra: [][2]string{{"priority", "low"}, {"cost", "$0.48 of $1.00"}}},
		"guide": {kind: "task", title: "Rewrite the hooks guide", state: "todo", say: "Waits for the event order to settle.", parent: "signals", when: "Friday",
			links: []string{"hooks", "order"}, extra: [][2]string{{"priority", "normal"}, {"cost", "none yet"}}},
		"labels": {kind: "task", title: "Label new issues every night", state: "done", say: "41 issues were labelled last night.", when: "yesterday",
			links: []string{"triage", "issues"}, extra: [][2]string{{"priority", "normal"}, {"cost", "$0.50"}}},

		"extractor": {kind: "lane", title: "The turn's end keeps the mark", state: "done", say: "Merged after one review.", parent: "waiting", when: "2h", links: []string{"claude1", "pr222"}},
		"answer":    {kind: "lane", title: "An answer clears the mark", state: "doing", say: "The test passes; the hook is next.", parent: "waiting", when: "now", links: []string{"claude1", "terminal"}},
		"inbox":     {kind: "lane", title: "The inbox shows the question", state: "done", say: "It shows within a second.", parent: "waiting", when: "1h", links: []string{"pr222"}},
		"rebase":    {kind: "lane", title: "Move 14 commits to the new base", state: "blocked", say: "Waits for the branch name.", parent: "scheduler", when: "1h", links: []string{"codex4", "branch"}},
		"sweep":     {kind: "lane", title: "Remove them a day after the merge", state: "doing", say: "Asks before it touches local changes.", parent: "worktrees", when: "now", links: []string{"claude6", "files"}},
		"issues":    {kind: "lane", title: "Teach it the size labels", state: "done", say: "It agrees with you 9 times in 10.", parent: "labels", when: "yesterday", links: []string{"triage"}},

		"claude1": {kind: "agent", title: "claude, pane 1", state: "doing", say: "Running the signal tests.", parent: "waiting", when: "now", links: []string{"waiting", "answer", "pr222"}},
		"codex4":  {kind: "agent", title: "codex, pane 4", state: "asking", say: "Asked which branch to use.", parent: "scheduler", when: "1h", links: []string{"scheduler", "branch"}},
		"claude6": {kind: "agent", title: "claude, pane 6", state: "doing", say: "Reading the changes in one worktree.", parent: "worktrees", when: "now", links: []string{"worktrees", "files"}},

		"pr222": {kind: "pr", title: "Keep a waiting question", state: "review", say: "Four checks passed. 31 lines added, 6 removed.", parent: "waiting", when: "2h", links: []string{"waiting", "review", "claude1"}, extra: [][2]string{{"number", "222"}}},
		"pr221": {kind: "pr", title: "Schedule catch-up runs", state: "failing", say: "One test fails on the old base.", parent: "scheduler", when: "1d", links: []string{"scheduler", "codex4"}, extra: [][2]string{{"number", "221"}}},

		"terminal": {kind: "question", title: "Does an answer typed in the terminal count?", state: "asking", say: "claude picked yes and went on; you can still change it.", parent: "waiting", when: "20m", links: []string{"waiting", "claude1"}},
		"branch":   {kind: "question", title: "Which branch should the scheduler sit on?", state: "asking", say: "codex has stopped until you answer.", parent: "scheduler", when: "1h", links: []string{"scheduler", "codex4"}},
		"files":    {kind: "question", title: "Keep the two uncommitted files?", state: "asking", say: "Notes about retries, never committed.", parent: "worktrees", when: "12m", links: []string{"worktrees", "claude6"}},

		"hooks": {kind: "doc", title: "Hooks guide", state: "stale", say: "Describes the events from before panes could ask.", when: "3 weeks", links: []string{"guide", "waiting"}},
		"order": {kind: "doc", title: "The order of events", state: "draft", say: "Two pages; one open point.", when: "today", links: []string{"guide"}},

		"review":  {kind: "pipeline", title: "Review every pull request", state: "doing", say: "Reading the second of three files.", when: "now", links: []string{"pr222"}},
		"cleanup": {kind: "pipeline", title: "Remove old worktrees", state: "done", say: "Next at 03:00.", when: "5h", links: []string{"worktrees"}},
		"triage":  {kind: "pipeline", title: "Nightly triage", state: "done", say: "Next at 02:00.", when: "2h", links: []string{"labels"}},
	}
}

var workStates = []string{"todo", "doing", "blocked", "review", "done"}

// workTone is the meaning of a state: yours to act on, moving, finished, or quiet.
func workTone(state string, p render.Palette) vt.Color {
	switch state {
	case "doing", "review", "active":
		return p.Cyan
	case "asking", "stale":
		return p.Amber
	case "blocked", "failing":
		return p.Rose
	case "done":
		return p.Emerald
	}
	return p.Muted
}

func workMark(state string) string {
	switch state {
	case "done":
		return "●"
	case "doing", "review", "active":
		return "◐"
	case "asking":
		return "?"
	case "blocked", "failing":
		return "✗"
	}
	return "○"
}

func thingColor(kind string, p render.Palette) vt.Color {
	switch kind {
	case "agent":
		return p.Amber
	case "lane":
		return p.Violet
	case "project":
		return p.Text
	}
	return kindColor(kind, p)
}

// dots draws one two-cell mark for every linked record of a kind.
func dots(c canvas, x, y int, web map[string]thing, links []string, kind string, p render.Palette) int {
	for _, id := range links {
		if t := web[id]; t.kind == kind {
			x = c.text(x, y, workMark(t.state), workTone(t.state, p)) + 1
		}
	}
	return x
}

// lit marks the one focused card. Cards have no edges; focus is the only fill.
func lit(c canvas, p render.Palette) {
	c.fill(p.FocusBg)
	c.vline(0, 0, c.h(), '▌', p.Focus)
}

// foot is one quiet line of keys; the dot menu stays at the right, always there.
func foot(c canvas, hs []proto.Hint, p render.Palette) {
	y := c.h() - 1
	fg := p.Text
	if !c.isOn() {
		fg = p.Muted
	}
	end := c.w() - 2
	for _, h := range hs {
		if h.Key == "." {
			end = c.right(end, y, tx(h.Label, p.TextDim)) - 4
			c.pill(end, y, ".", fg, p.SurfaceHi, bold)
			end -= 3
		}
	}
	x := 2
	for _, h := range hs {
		if h.Key == "." {
			continue
		}
		if x+width(h.Key)+width(h.Label)+1 > end {
			return
		}
		x = c.text(x, y, h.Key, fg) + 1
		x = c.text(x, y, h.Label, p.Muted) + 3
	}
}

type menuItem struct {
	id    string
	group string
	label string
	key   string
	tone  func(render.Palette) vt.Color
}

// fuzzyMenu is the one picker of this set: actions, values and records by name.
type fuzzyMenu struct {
	open  bool
	title string
	items []menuItem
	query input
	at    cursor
}

func newFuzzyMenu() fuzzyMenu { return fuzzyMenu{query: newInput("")} }

func (m *fuzzyMenu) isOpen() bool { return m.open }
func (m *fuzzyMenu) close()       { m.open = false }

func (m *fuzzyMenu) show(title string, items []menuItem) {
	m.open, m.title, m.items = true, title, items
	m.query.set("")
	m.at.set(0)
}

func (m *fuzzyMenu) hints() []proto.Hint {
	return keys("type", "narrow", "up/down", "move", "enter", "choose", "esc", "close")
}

type menuHit struct {
	item  menuItem
	hits  []int
	score int
}

func (m *fuzzyMenu) found() []menuHit {
	var out []menuHit
	for _, it := range m.items {
		if hits, score, ok := fuzzy(m.query.value(), it.label); ok {
			out = append(out, menuHit{it, hits, score})
		}
	}
	if !m.query.empty() {
		slices.SortStableFunc(out, func(a, b menuHit) int { return b.score - a.score })
	}
	return out
}

// handle returns the id of a chosen item, or an empty string.
func (m *fuzzyMenu) handle(k keymap.Key) string {
	list := m.found()
	m.at.clamp(len(list))
	switch {
	case k.Name == "esc":
		if m.query.empty() {
			m.open = false
		}
		m.query.set("")
	case k.Name == "enter":
		if len(list) == 0 {
			return ""
		}
		m.open = false
		return list[m.at.at()].item.id
	case m.at.arrows(k, len(list)):
	default:
		if m.query.handle(k) {
			m.at.set(0)
		}
	}
	return ""
}

// draw opens the menu near a row, inside the canvas.
func (m *fuzzyMenu) draw(c canvas, x, y, w int, p render.Palette) {
	list := m.found()
	m.at.clamp(len(list))
	h := min(len(m.items)+5, 17, c.h()-1)
	w = min(w, c.w()-2)
	box := c.sub(max(min(x, c.w()-w-1), 0), max(min(y, c.h()-h-1), 0), w, h)
	box.fill(p.SurfaceHi)
	in := box.inset(2, 1)
	in.put(0, 0, in.w(), m.title, p.TextDim, 0)
	m.query.draw(in, 0, 1, in.w(), "type a few letters", p)
	body := in.sub(0, 3, in.w(), in.h()-3)
	if len(list) == 0 {
		body.text(0, 0, "Nothing here has that name.", p.TextDim)
		return
	}
	groupW := 0
	for _, it := range m.items {
		groupW = max(groupW, width(it.group))
	}
	if groupW > 0 {
		groupW += 2
	}
	from, to := m.at.window(len(list), body.h())
	last := ""
	for i, hit := range list[from:to] {
		row := body.sub(0, i, body.w(), 1)
		if from+i == m.at.at() {
			box.wash(0, 4+i, box.w(), 1, p.FocusBg)
			box.cell(0, 4+i, '▌', p.Focus, 0)
		}
		if hit.item.group != last {
			row.text(0, 0, hit.item.group, p.Muted)
			last = hit.item.group
		}
		fg := vt.Color(p.Text)
		if hit.item.tone != nil {
			fg = hit.item.tone(p)
		}
		end := row.right(row.w(), 0, tx(hit.item.key, p.TextDim))
		row.spans(groupW, 0, end-groupW-1, marked(hit.item.label, hit.hits, fg, p.Amber)...)
	}
}

// byTitle offers records under their human titles, never their ids.
func byTitle(web map[string]thing, kinds ...string) []menuItem {
	var out []menuItem
	for id, t := range web {
		if slices.Contains(kinds, t.kind) {
			out = append(out, menuItem{id: id, group: t.kind, label: t.title})
		}
	}
	slices.SortFunc(out, func(a, b menuItem) int {
		if a.group != b.group {
			return slices.Index(kinds, a.group) - slices.Index(kinds, b.group)
		}
		if a.label < b.label {
			return -1
		}
		return 1
	})
	return out
}

func stateItems() []menuItem {
	var out []menuItem
	for _, s := range workStates {
		out = append(out, menuItem{id: s, label: s, tone: func(p render.Palette) vt.Color { return workTone(s, p) }})
	}
	return out
}

// actionsFor lists everything one record can do, and every record it can jump to.
func actionsFor(web map[string]thing, id string) []menuItem {
	t := web[id]
	do := map[string][]menuItem{
		"task":     {{id: "say:Started a new lane", label: "Start a lane"}, {id: "say:Asked an agent to pick it up", label: "Ask an agent to pick it up"}},
		"lane":     {{id: "say:Showing the lane's pane", label: "Watch it work"}},
		"agent":    {{id: "say:Attached to its pane", label: "Attach to the pane"}, {id: "say:Asked it to finish this turn and stop", label: "Stop after this turn"}},
		"pr":       {{id: "say:Opened the changes", label: "Read the changes"}, {id: "set:done", label: "Merge"}, {id: "say:Copied the link", label: "Copy the link"}},
		"question": {{id: "set:done", label: "Answer it"}, {id: "say:Postponed until tomorrow", label: "Ask me again tomorrow"}},
		"doc":      {{id: "say:Opened it for editing", label: "Edit"}, {id: "say:Asked claude to bring it up to date", label: "Ask claude to update it"}},
		"pipeline": {{id: "set:doing", label: "Run it now"}, {id: "say:Showing the last run", label: "Read the last run"}},
		"project":  {{id: "say:Started a new task", label: "Add a task"}},
	}[t.kind]
	var out []menuItem
	for _, it := range do {
		it.group = "do"
		out = append(out, it)
	}
	out = append(out,
		menuItem{id: "state", group: "change", label: "Change the state", key: "s"},
		menuItem{id: "parent", group: "change", label: "Move under another record"},
		menuItem{id: "props", group: "change", label: "See every property", key: "p"})
	links := t.links
	if t.parent != "" && !slices.Contains(links, t.parent) {
		links = append([]string{t.parent}, links...)
	}
	for _, l := range links {
		out = append(out, menuItem{id: "go:" + l, group: "go to", label: web[l].title, tone: func(p render.Palette) vt.Color { return p.TextDim }})
	}
	return out
}

func properties(web map[string]thing, id string) [][2]string {
	t := web[id]
	parent := "none"
	if t.parent != "" {
		parent = web[t.parent].title
	}
	out := [][2]string{{"title", t.title}, {"state", t.state}, {"about", t.say}, {"part of", parent}, {"last moved", t.when}}
	out = append(out, t.extra...)
	return append(out, [2]string{"kind", t.kind}, [2]string{"id", id})
}
