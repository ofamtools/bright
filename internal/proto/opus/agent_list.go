package opus

import (
	"fmt"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

type toolTurn struct {
	ask   string
	when  string
	calls []call
}

type toolRow struct {
	turn int
	call int // -1 is the turn itself
}

// toolLog lists every tool call of a session at four densities.
type toolLog struct {
	turns   []toolTurn
	display string
	at      cursor
	closed  map[int]bool
	open    map[toolRow]bool
	failed  bool
	search  input
	typing  bool
}

func newToolLog() proto.Component {
	turns := []toolTurn{
		{"remove worktrees whose pull request merged", "14:02", []call{
			{tool: "shell", arg: "git worktree list --porcelain", result: "9 worktrees", ms: 210, state: callDone, output: []string{"worktree ~/proj/bright/.worktrees/pr-214", "worktree ~/proj/bright/.worktrees/pr-218", "worktree ~/proj/bright/.worktrees/pr-221", "… 6 more"}},
			{tool: "read", arg: "internal/store/worktrees.go", result: "98 lines", ms: 40, state: callDone, output: []string{"func (s *Store) MergedWorktrees(olderThan time.Duration) ([]Worktree, error) {", "	rows, err := s.db.Query(mergedWorktreesSQL, olderThan.Seconds())"}},
			{tool: "read", arg: "internal/scheduler/engine.go", result: "214 lines", ms: 40, state: callDone, output: []string{"// Engine runs due schedules once per minute."}},
			{tool: "shell", arg: "git worktree remove .worktrees/pr-214", result: "exit 128", ms: 180, state: callFailed, output: []string{"fatal: '.worktrees/pr-214' contains modified or untracked files,", "use --force to delete it"}},
			{tool: "shell", arg: "git worktree remove .worktrees/pr-218", result: "removed", ms: 940, state: callDone, output: []string{"(no output)"}},
		}},
		{"stop losing needs_input when the turn ends", "14:19", []call{
			{tool: "grep", arg: "\"needs_input\" in internal/", result: "11 matches", ms: 320, state: callDone, output: []string{"internal/signals/extractor.go:88", "internal/mux/mux.go:412", "internal/app/state.go:140", "… 8 more"}},
			{tool: "read", arg: "internal/signals/extractor.go", result: "302 lines", ms: 50, state: callDone, output: []string{"case \"agent.done\":", "	e.setState(pane, StateIdle)"}},
			{tool: "edit", arg: "internal/signals/extractor.go", result: "+12 −3", ms: 610, state: callDone, output: []string{"-	e.setState(pane, StateIdle)", "+	if e.state(pane) != StateNeedsInput {", "+		e.setState(pane, StateIdle)", "+	}"}},
			{tool: "shell", arg: "go test ./internal/signals/...", result: "ok 1.84s", ms: 4200, state: callDone, output: []string{"ok  	bright/internal/signals	1.840s"}},
		}},
		{"open a pull request and have it reviewed", "14:41", []call{
			{tool: "shell", arg: "git push -u origin fix/needs-input", result: "pushed", ms: 2300, state: callDone, output: []string{"branch 'fix/needs-input' set up to track 'origin/fix/needs-input'"}},
			{tool: "web", arg: "github.com/bright/pull/new", result: "#222", ms: 1400, state: callDone, output: []string{"Created pull request #222"}},
			{tool: "agent", arg: "reviewer on #222", result: "pane 7", ms: 800, state: callDone, output: []string{"claude started in pane 7, task Review #222"}},
			{tool: "shell", arg: "gh pr checks 222 --watch", result: "declined", ms: 0, state: callDeclined, output: []string{"You declined this command."}},
		}},
	}
	return newComponent(proto.KindList, "Tool calls",
		"Every tool call of a session as a tree. Press tab to see the same calls at four levels of detail.",
		&toolLog{turns: turns, display: "grouped", closed: map[int]bool{}, open: map[toolRow]bool{{0, 3}: true}, search: newInput("")})
}

func (l *toolLog) filtering() bool { return l.failed || !l.search.empty() }

func (l *toolLog) shows(c call) bool {
	return (!l.failed || c.state == callFailed || c.state == callDeclined) && contains(l.search.value(), toolLabels[c.tool], c.arg, c.result)
}

func (l *toolLog) rows() []toolRow {
	var out []toolRow
	for t, turn := range l.turns {
		var calls []toolRow
		for i, c := range turn.calls {
			if l.shows(c) {
				calls = append(calls, toolRow{t, i})
			}
		}
		if len(calls) == 0 && l.filtering() {
			continue
		}
		out = append(out, toolRow{t, -1})
		if !l.closed[t] && (l.display == "grouped" || l.display == "emoji") {
			out = append(out, calls...)
		}
	}
	return out
}

func (l *toolLog) hints() []proto.Hint {
	if l.typing {
		return keys("type", "filter", "enter", "keep", "esc", "clear")
	}
	out := keys("j/k", "move", "tab", "detail level", "x", "failed only", "/", "filter")
	rows := l.rows()
	if len(rows) == 0 {
		return append(out, keys("esc", "clear filter")...)
	}
	if l.at.clamp(len(rows)); rows[l.at.at()].call >= 0 {
		out = append(out, keys("enter", "output", "h", "to turn")...)
	} else if l.display == "grouped" || l.display == "emoji" {
		out = append(out, keys("enter", "fold")...)
	}
	return out
}

func (l *toolLog) handle(k keymap.Key) bool {
	rows := l.rows()
	if l.typing {
		switch k.Name {
		case "esc":
			l.search.set("")
			l.typing = false
		case "enter":
			l.typing = false
		default:
			return l.at.arrows(k, len(rows)) || l.search.handle(k)
		}
		return true
	}
	if l.at.move(k, len(rows)) {
		return true
	}
	switch k.Name {
	case "tab":
		l.keep(func() { l.display = next(toolDisplays, l.display) })
	case "x":
		l.keep(func() { l.failed = !l.failed })
	case "/":
		l.typing = true
	case "esc":
		if !l.filtering() {
			return false
		}
		l.keep(func() { l.failed = false; l.search.set("") })
	case "enter", "space", "l", "h", "left", "right":
		if len(rows) == 0 {
			return false
		}
		l.fold(rows[l.at.at()], k.Name)
	default:
		return false
	}
	return true
}

// keep applies a change that alters the rows and stays on the same call, or its turn.
func (l *toolLog) keep(change func()) {
	rows := l.rows()
	if len(rows) == 0 {
		change()
		return
	}
	l.at.clamp(len(rows))
	was := rows[l.at.at()]
	change()
	for i, r := range l.rows() {
		if r == was || r == (toolRow{was.turn, -1}) {
			l.at.set(i)
		}
	}
}

func (l *toolLog) fold(r toolRow, key string) {
	back := key == "h" || key == "left"
	if r.call >= 0 {
		if back && !l.open[r] {
			l.keep(func() { l.closed[r.turn] = false })
			for i, other := range l.rows() {
				if other == (toolRow{r.turn, -1}) {
					l.at.set(i)
				}
			}
			return
		}
		l.open[r] = !l.open[r] && !back
		return
	}
	l.closed[r.turn] = back || (!l.closed[r.turn] && key != "l" && key != "right")
}

func (l *toolLog) draw(c canvas, p render.Palette) {
	c = column(c)
	total, bad := 0, 0
	for _, t := range l.turns {
		for _, call := range t.calls {
			total++
			if call.state == callFailed {
				bad++
			}
		}
	}
	c.spans(0, 1, c.w(), bo("Tool calls", p.Text), tx(fmt.Sprintf("   %d in %d turns", total, len(l.turns)), p.Muted), tx(fmt.Sprintf("   %d failed", bad), p.Rose))
	if c.w() > 74 {
		x := c.w() - 34
		for _, d := range toolDisplays {
			fg, attr := p.Muted, boldIf(false)
			if d == l.display {
				fg, attr = p.Accent, underline|bold
			}
			x = c.put(x, 1, 10, d, fg, attr) + 2
		}
	}
	y := 3
	if l.typing || !l.search.empty() {
		c.put(0, y, 2, "/", p.Accent, bold)
		if l.typing {
			l.search.draw(c, 2, y, c.w()-2, "tool, file or result", p)
		} else {
			c.text(2, y, l.search.value(), p.TextDim)
		}
		y += 2
	}
	l.drawRows(c.sub(0, y, c.w(), c.h()-y), p)
}

func (l *toolLog) drawRows(c canvas, p render.Palette) {
	rows := l.rows()
	if len(rows) == 0 {
		c.text(0, 1, "No tool call matches.", p.TextDim)
		c.text(0, 2, "Press esc to show all of them.", p.Muted)
		return
	}
	l.at.clamp(len(rows))
	type drawn struct {
		row  toolRow
		at   int
		text string
		gap  bool
	}
	var lines []drawn
	focus := 0
	for i, r := range rows {
		if r.call < 0 && i > 0 {
			lines = append(lines, drawn{gap: true})
		}
		if i == l.at.at() {
			focus = len(lines)
		}
		lines = append(lines, drawn{row: r, at: i})
		if r.call >= 0 && l.open[r] {
			for _, o := range l.turns[r.turn].calls[r.call].output {
				lines = append(lines, drawn{row: r, at: -1, text: o})
			}
		}
	}
	from, to := l.at.windowAt(focus, len(lines), c.h())
	for y, d := range lines[from:to] {
		row := c.sub(0, y, c.w(), 1)
		switch {
		case d.gap:
		case d.at < 0:
			fg := p.Muted
			switch d.text[:1] {
			case "+":
				fg = p.Emerald
			case "-":
				fg = p.Rose
			}
			row.spans(6, 0, c.w()-6, tx("│  ", p.Border), tx(d.text, fg))
		default:
			if d.at == l.at.at() {
				row.fill(p.FocusBg)
				row.cell(0, 0, '▌', p.Focus, 0)
			}
			l.drawRow(row, d.row, p)
		}
	}
}

func (l *toolLog) drawRow(c canvas, r toolRow, p render.Palette) {
	turn := l.turns[r.turn]
	if r.call < 0 {
		x := c.right(c.w()-1, 0, tx(turn.when, p.Muted))
		room := x - 4
		if l.display == "minimal" && c.w() > 70 {
			sum := callSummary(turn.calls, 0, p)
			x = c.w() - 8 - 47
			c.spans(x, 0, 46, sum...)
			room = x - 4
		}
		mark := "› "
		if l.closed[r.turn] {
			mark = "▸ "
		}
		c.spans(2, 0, room, bo(mark, p.Emerald), bo(turn.ask, p.Text))
		return
	}
	k := turn.calls[r.call]
	c.right(c.w()-1, 0, tx(seconds(k.ms), p.Muted))
	resultX := max(c.w()-28, c.w()/2)
	fg := p.TextDim
	if k.state == callFailed {
		fg = p.Rose
	}
	c.put(resultX, 0, c.w()-resultX-8, k.result, fg, 0)
	c.spans(4, 0, 2, callMark(k, 0, p))
	if l.display == "emoji" {
		c.spans(6, 0, resultX-8, tx(k.tool+" ", p.Muted), tx(k.arg, p.TextDim))
		return
	}
	c.put(6, 0, 7, toolLabels[k.tool], toolColor(k.tool, p), 0)
	c.put(14, 0, resultX-16, k.arg, p.Text, 0)
}
