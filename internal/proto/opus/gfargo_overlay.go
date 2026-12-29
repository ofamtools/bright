package opus

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type found struct {
	kind string
	name string
	text []string
}

type match struct {
	index int
	hits  []int
	score int
}

// finder is an fzf-shaped picker summoned over a task to link records to it.
type finder struct {
	items  []found
	query  input
	at     cursor
	marked map[int]bool
	open   bool
	linked []found
}

func newFinder() proto.Component {
	var items []found
	add := func(kind, name string, text ...string) { items = append(items, found{kind, name, text}) }
	add("doc", "Hooks guide", "docs/hooks.md, 214 lines", "", "Events arrive in order for one pane.", "`agent.done` clears the state unless a", "question is waiting.")
	add("pr", "#222 Keep a waiting question", "claude ⋅ in review ⋅ +31 −6", "", "✓ 4 checks passed", "A waiting question now wins over the", "event that ends the turn.")
	add("pr", "#221 Schedule catch-up runs", "codex ⋅ failing ⋅ +212 −48", "", "✗ TestCatchUpSkipsPausedSchedules")
	add("pr", "#219 Token tracking per turn", "claude ⋅ approved ⋅ +148 −12", "", "✓ 3 checks passed")
	add("question", "Which branch should codex rebase onto?", "asked by pane 4, 6 minutes ago", "", "main", "release/0.4")
	add("question", "Keep the two files in pr-214?", "asked by pane 1, 3 days ago", "", "docs/hooks.md", "notes/retry.txt")
	add("pane", "1 claude, Keep needs_input", "working ⋅ 18 steps ⋅ $1.12", "", "$ go test ./internal/signals/...", "ok   bright/internal/signals  1.840s")
	add("pane", "4 codex, Rebase the scheduler", "needs input ⋅ 9 steps ⋅ $0.64")
	add("doc", "Daemon and Unix sockets", "docs/daemon.md, 388 lines", "", "The daemon owns every pane, so agents", "keep running when the window closes.")
	add("doc", "Release checklist", "docs/release.md, 62 lines")
	add("pipeline", "nightly-triage", "every day at 02:00 ⋅ 5 steps", "", "Last run failed: limit reached after", "41 of 50 issues.")
	add("pipeline", "worktree-cleanup", "every day at 03:30 ⋅ 3 steps")
	add("pipeline", "pr-review", "after a pull request opens ⋅ 4 steps")
	add("link", "Go 1.27 release notes", "go.dev/doc/go1.27")
	add("link", "DEC mode 2026, synchronized output", "github.com/contour-terminal")
	return newComponent(proto.KindOverlay, "Find and link",
		"The fzf shape: type to narrow, tab marks several, enter links them and leaves one line behind.",
		&finder{items: items, query: newInput(""), marked: map[int]bool{}, open: true})
}

func (f *finder) matches() []match {
	var out []match
	raw := f.query.value()
	// Smart case: a capital letter in the query asks for an exact-case match.
	strict := strings.ContainsFunc(raw, unicode.IsUpper)
	for i, it := range f.items {
		if strict && !strings.Contains(it.name, strings.TrimSpace(raw)) {
			continue
		}
		if hits, score, ok := fuzzy(raw, it.name); ok {
			out = append(out, match{i, hits, score})
		}
	}
	slices.SortStableFunc(out, func(a, b match) int { return b.score - a.score })
	return out
}

func (f *finder) hints() []proto.Hint {
	if !f.open {
		out := keys("enter", "find again")
		if len(f.linked) > 0 {
			out = append(out, keys("z", "unlink last")...)
		}
		return out
	}
	verb := "link"
	if n := len(f.marked); n > 0 {
		verb = fmt.Sprintf("link %d", n)
	}
	back := "close"
	if f.query.value() != "" {
		back = "clear"
	}
	return keys("type", "narrow", "up/down", "move", "tab", "mark", "enter", verb, "esc", back)
}

func (f *finder) handle(k keymap.Key) bool {
	if !f.open {
		switch {
		case k.Name == "enter" || k.Name == "/":
			f.open = true
		case k.Name == "z" && len(f.linked) > 0:
			f.linked = f.linked[:len(f.linked)-1]
		default:
			return false
		}
		return true
	}
	ms := f.matches()
	if f.at.arrows(k, len(ms)) {
		return true
	}
	switch k.Name {
	case "esc":
		if f.query.value() != "" {
			f.query.set("")
		} else {
			f.close()
		}
		return true
	case "tab", "backtab":
		if len(ms) == 0 {
			return true
		}
		f.at.clamp(len(ms))
		i := ms[f.at.at()].index
		if f.marked[i] = !f.marked[i]; !f.marked[i] {
			delete(f.marked, i)
		}
		step := 1
		if k.Name == "backtab" {
			step = -1
		}
		f.at.set(f.at.at() + step)
		f.at.clamp(len(ms))
		return true
	case "enter":
		f.link(ms)
		return true
	}
	before := f.query.value()
	used := f.query.handle(k)
	if f.query.value() != before {
		f.at.set(0)
	}
	return used
}

func (f *finder) link(ms []match) {
	var picked []found
	for i, it := range f.items {
		if f.marked[i] {
			picked = append(picked, it)
		}
	}
	if len(picked) == 0 && len(ms) > 0 {
		f.at.clamp(len(ms))
		picked = append(picked, f.items[ms[f.at.at()].index])
	}
	if len(picked) == 0 {
		return
	}
	for _, it := range picked {
		if !slices.ContainsFunc(f.linked, func(l found) bool { return l.name == it.name }) {
			f.linked = append(f.linked, it)
		}
	}
	f.close()
}

func (f *finder) close() {
	f.open = false
	f.marked = map[int]bool{}
	f.query.set("")
	f.at.set(0)
}

func kindColor(kind string, p render.Palette) vt.Color {
	switch kind {
	case "pr":
		return p.Pink
	case "doc":
		return p.Cyan
	case "question":
		return p.Rose
	case "pane":
		return p.Amber
	case "pipeline":
		return p.Blue
	case "task":
		return p.Emerald
	}
	return p.TextDim
}

func (f *finder) draw(c canvas, p render.Palette) {
	if tooSmall(c, 40, 10, p) {
		return
	}
	f.drawTask(c, p)
	if f.open {
		c.dim(p.Bg, 50)
		f.drawPicker(c, p)
	}
	footer(c, c.h()-1, f.hints(), p)
}

func (f *finder) drawTask(c canvas, p render.Palette) {
	in := c.sub(2, 1, min(c.w()-4, 90), c.h()-2)
	in.bold(0, 0, "Rewrite the hooks guide", p.Text)
	in.right(in.w(), 0, tx("doing", p.Amber))
	y := 2
	for _, l := range wrap("docs/hooks.md still describes the events from before panes could ask questions. Explain the order of events, when a pane needs input, and how a hook can answer.", min(in.w(), 76)) {
		in.text(0, y, l, p.TextDim)
		y++
	}
	y++
	in.bold(0, y, "Linked", p.Text)
	if len(f.linked) == 0 {
		in.text(0, y+1, "Nothing yet. Press enter to find something to link.", p.Muted)
		return
	}
	for i, it := range f.linked {
		in.put(0, y+1+i, 10, it.kind, kindColor(it.kind, p), 0)
		in.put(10, y+1+i, in.w()-10, it.name, p.TextDim, 0)
	}
	y += len(f.linked) + 2
	last := f.linked[len(f.linked)-1]
	in.spans(0, y, in.w(), tx("✓ linked "+last.name, p.Emerald))
}

func (f *finder) drawPicker(c canvas, p render.Palette) {
	ms := f.matches()
	f.at.clamp(len(ms))
	w := min(max(c.w()*4/5, 40), 104)
	h := min(max(c.h()*3/5, 9), 20)
	box := c.sub((c.w()-w)/2, max((c.h()-h)/3, 0), w, h)
	box.fill(p.Surface)
	in := box.frame(p.Border)
	in = in.sub(1, 0, in.w()-2, in.h())
	in.bold(0, 0, "›", p.Focus)
	f.query.draw(in, 2, 0, in.w()-20, "Link to this task", p)
	count := []span{tx(fmt.Sprintf("%d/%d", len(ms), len(f.items)), p.Muted)}
	if n := len(f.marked); n > 0 {
		count = append([]span{tx(fmt.Sprintf("%d marked  ", n), p.Amber)}, count...)
	}
	in.right(in.w(), 0, count...)
	list := in.sub(0, 2, in.w(), in.h()-2)
	if c.w() >= 112 && len(ms) > 0 {
		list = in.sub(0, 2, 54, in.h()-2)
		f.drawPreview(in.sub(58, 2, in.w()-58, in.h()-2), f.items[ms[f.at.at()].index], p)
	}
	if len(ms) == 0 {
		list.text(2, 0, "Nothing matches “"+cut(f.query.value(), 24)+"”.", p.TextDim)
		list.text(2, 1, "Esc clears it. Capitals match exactly; lowercase is loose.", p.Muted)
		return
	}
	from, to := f.at.window(len(ms), list.h())
	for y, m := range ms[from:to] {
		it := f.items[m.index]
		row := list.sub(0, y, list.w(), 1)
		fg := p.TextDim
		if from+y == f.at.at() {
			row.fill(p.FocusBg)
			fg = p.Text
		}
		if f.marked[m.index] {
			row.bold(0, 0, "*", p.Amber)
		}
		row.put(2, 0, 9, it.kind, kindColor(it.kind, p), 0)
		row.spans(12, 0, row.w()-13, marked(it.name, m.hits, fg, p.Accent)...)
	}
}

func (f *finder) drawPreview(c canvas, it found, p render.Palette) {
	c.vline(0, 0, c.h(), '│', p.Border)
	in := c.sub(2, 0, c.w()-2, c.h())
	y := 0
	for _, l := range wrap(it.name, in.w()) {
		in.bold(0, y, l, p.Text)
		y++
	}
	for i, l := range it.text {
		if i == 0 {
			in.put(0, y, in.w(), l, p.Muted, 0)
			continue
		}
		in.spans(0, y+i, in.w(), rich(strings.ReplaceAll(l, "`", ""), p)...)
	}
}
