package opus

import (
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

// command is one palette entry. A command that cannot run says why.
type command struct {
	group string
	name  string
	key   string
	why   string   // reason it is unavailable
	of    []string // a second choice, when the command needs one
	risky string   // consequence shown before it runs
	done  string
}

// palette runs any command by name, over a dimmed page.
type palette struct {
	commands []command
	recent   []string
	open     bool
	query    input
	at       cursor
	picking  *command
	asking   *command
	target   string
	safe     bool // the safe button has focus
	undo     string
	clock    clock
	notice   toast
}

func newPalette() proto.Component {
	agents := []string{"1 claude, Keep needs_input after a turn", "4 codex, Rebase the scheduler branch", "6 claude, Label new issues", "8 omp, no task"}
	return newComponent(proto.KindOverlay, "Command palette",
		"Every command by name, with its key. Some ask for a second choice, risky ones confirm on the safe button, and unavailable ones say why.",
		&palette{open: true, query: newInput(""), recent: []string{"Go to an agent"}, commands: []command{
			{group: "Go to", name: "Go to an agent", key: "g a", of: agents, done: "Showing"},
			{group: "Go to", name: "Go to questions", key: "g q", done: "Showing questions"},
			{group: "Agents", name: "Start an agent", key: "a", of: []string{"claude", "codex", "gemini", "omp"}, done: "Started"},
			{group: "Agents", name: "Rename this pane", key: "R", why: "no pane is selected"},
			{group: "Agents", name: "Stop an agent", key: "X", of: agents, risky: "It stops in the middle of its turn. The transcript stays.", done: "Stopped"},
			{group: "Tasks", name: "New task", key: "n", done: "Opened a new task"},
			{group: "Tasks", name: "Archive finished tasks", key: "", risky: "14 tasks leave the list. Search still finds them.", done: "Archived 14 tasks"},
			{group: "Tasks", name: "Merge the pull request", key: "m", why: "checks are still running"},
			{group: "View", name: "Change the theme", key: "T", of: []string{"Bright dark", "Bright light", "Ocean", "Plain, no colour"}, done: "Theme is"},
			{group: "View", name: "Hide the sidebar", key: "b", done: "Sidebar hidden"},
		}})
}

type choice struct {
	cmd  int // index in commands, or -1 for a second choice
	text string
	hits []int
}

func (l *palette) choices() []choice {
	var out []choice
	scores := map[int]int{}
	if l.picking != nil {
		for _, o := range l.picking.of {
			if hits, _, ok := fuzzy(l.query.value(), o); ok {
				out = append(out, choice{-1, o, hits})
			}
		}
		return out
	}
	for i, cmd := range l.commands {
		if hits, score, ok := fuzzy(l.query.value(), cmd.name); ok {
			scores[i] = score
			out = append(out, choice{i, cmd.name, hits})
		}
	}
	slices.SortStableFunc(out, func(a, b choice) int {
		if !l.query.empty() {
			return scores[b.cmd] - scores[a.cmd]
		}
		return l.lastUse(a.text) - l.lastUse(b.text)
	})
	return out
}

func (l *palette) lastUse(name string) int {
	if i := slices.Index(l.recent, name); i >= 0 {
		return i
	}
	return len(l.recent)
}

func (l *palette) hints() []proto.Hint {
	switch {
	case l.asking != nil:
		return keys("tab", "other button", "enter", "press", "esc", "cancel")
	case l.picking != nil:
		return keys("type", "narrow", "up/down", "move", "enter", "choose", "esc", "all commands")
	case l.open:
		return keys("type", "find", "up/down", "move", "enter", "run", "esc", "close")
	case l.undo != "":
		return keys(":", "commands", "u", "undo")
	}
	return keys(":", "commands")
}

func (l *palette) handle(k keymap.Key) bool {
	switch {
	case l.asking != nil:
		switch k.Name {
		case "tab", "backtab", "left", "right", "h", "l":
			l.safe = !l.safe
		case "enter":
			cmd := *l.asking
			l.asking = nil
			if !l.safe {
				l.finish(cmd)
			}
		case "esc":
			l.asking = nil
		default:
			return false
		}
		return true
	case !l.open:
		switch {
		case k.Name == ":" || k.Name == "ctrl+p" || k.Name == "enter":
			l.open, l.picking = true, nil
			l.query.set("")
			l.at.set(0)
		case k.Name == "u" && l.undo != "":
			l.notice.show("✓ Undone: "+l.undo, 40)
			l.undo = ""
		default:
			return false
		}
		return true
	}
	list := l.choices()
	l.at.clamp(len(list))
	switch {
	case k.Name == "esc":
		switch {
		case !l.query.empty():
			l.query.set("")
		case l.picking != nil:
			l.picking = nil
		default:
			l.open = false
		}
	case l.at.arrows(k, len(list)):
		return true
	case k.Name == "enter":
		if len(list) > 0 {
			l.run(list[l.at.at()])
		}
		return true
	default:
		if !l.query.handle(k) {
			return false
		}
	}
	l.at.set(0)
	return true
}

func (l *palette) run(ch choice) {
	l.target = ""
	cmd := l.picking
	if ch.cmd >= 0 {
		cmd = &l.commands[ch.cmd]
		if cmd.why != "" {
			return
		}
		if cmd.of != nil {
			l.picking = cmd
			l.query.set("")
			l.at.set(0)
			return
		}
	} else {
		l.target = strings.SplitN(ch.text, ",", 2)[0]
	}
	if cmd.risky != "" {
		l.asking, l.safe = cmd, true
		return
	}
	l.finish(*cmd)
}

func (l *palette) finish(cmd command) {
	l.open, l.picking = false, nil
	l.recent = append([]string{cmd.name}, slices.DeleteFunc(slices.Clone(l.recent), func(s string) bool { return s == cmd.name })...)
	text := strings.TrimSpace(cmd.done + " " + l.target)
	l.notice.show("✓ "+text, 60)
	l.undo = ""
	if cmd.group != "Go to" && cmd.name != "Stop an agent" {
		l.undo = text
	}
}

func (l *palette) tick(now time.Time) bool {
	changed := l.notice.step(l.clock.steps(now, 80*time.Millisecond))
	if changed && l.notice.text() == "" {
		l.undo = ""
	}
	return changed
}

func (l *palette) draw(c canvas, p render.Palette) {
	if tooSmall(c, 40, 12, p) {
		return
	}
	state := []span{tx("● ", p.Emerald), tx("Connected", p.TextDim)}
	if t := l.notice.text(); t != "" {
		state = []span{tx(t, p.Emerald)}
	}
	page := screenFrame(c, []span{bo("Tasks", p.Text)}, "5 open", state, nil, l.hints(), p)
	for i, row := range [][2]string{{"Keep needs_input after a turn", "Doing"}, {"Clean up merged worktrees", "Doing"}, {"Rebase the scheduler branch", "Blocked"}, {"Rewrite the hooks guide", "Todo"}, {"Review #222", "In review"}} {
		page.put(0, i*2, page.w()-14, row[0], p.TextDim, 0)
		page.right(min(page.w(), 70), i*2, tx(row[1], p.Muted))
	}
	if !l.open && l.asking == nil {
		return
	}
	c.sub(0, 0, c.w(), c.h()-1).dim(p.Bg, 60)
	if l.asking != nil {
		l.drawAsk(c, p)
		return
	}
	l.drawList(c, p)
}

func (l *palette) drawList(c canvas, p render.Palette) {
	list := l.choices()
	l.at.clamp(len(list))
	w := min(c.w()-4, 68)
	h := min(len(l.commands)+5, c.h()-3)
	box := c.sub((c.w()-w)/2, 1, w, h)
	box.fill(p.Surface)
	in := box.inset(2, 1)
	x := 0
	if l.picking != nil {
		x = in.spans(0, 0, in.w()/2, tx(l.picking.name, p.TextDim), tx("  ›  ", p.Muted))
	}
	ask := "What do you want to do?"
	if l.picking != nil {
		ask = "Which one?"
	}
	l.query.draw(in, x, 0, in.w()-x, ask, p)
	in.hline(0, 1, in.w(), '─', p.Border)
	body := in.sub(0, 2, in.w(), in.h()-2)
	if len(list) == 0 {
		body.text(0, 0, "Nothing is called “"+l.query.value()+"”.", p.TextDim)
		body.text(0, 1, "Esc clears what you typed.", p.Muted)
		return
	}
	from, to := l.at.window(len(list), body.h())
	for y, ch := range list[from:to] {
		row := body.sub(0, y, body.w(), 1)
		if from+y == l.at.at() {
			row.fill(p.FocusBg)
			row.cell(0, 0, '▸', p.Focus, 0)
		}
		if ch.cmd < 0 {
			row.spans(2, 0, row.w()-3, marked(ch.text, ch.hits, p.Text, p.Blue)...)
			continue
		}
		cmd := l.commands[ch.cmd]
		fg := p.Text
		if cmd.why != "" {
			fg = p.Muted
		}
		row.put(2, 0, 8, cmd.group, p.Muted, 0)
		name := marked(cmd.name, ch.hits, fg, p.Blue)
		if cmd.of != nil {
			name = append(name, tx(" …", p.Muted))
		}
		end := row.spans(10, 0, row.w()-11, name...)
		if cmd.why != "" {
			s := cut(cmd.why, row.w()-end-3)
			row.right(row.w()-1, 0, span{s, p.Muted, italic})
		} else {
			row.right(row.w()-1, 0, tx(cmd.key, p.TextDim))
		}
	}
}

func (l *palette) drawAsk(c canvas, p render.Palette) {
	title := l.asking.name + "?"
	if l.target != "" {
		title = strings.Replace(l.asking.name, "an agent", l.target, 1) + "?"
	}
	in := modal(c, 60, 8, title, p.Border, p)
	for i, s := range wrap(l.asking.risky, in.w()) {
		in.text(0, i, s, p.TextDim)
	}
	word := strings.Fields(l.asking.name)[0]
	right := in.w() - width(word) - 4
	button(in, right-12, 3, "Cancel", l.safe, false, p)
	button(in, right, 3, word, !l.safe, true, p)
}
