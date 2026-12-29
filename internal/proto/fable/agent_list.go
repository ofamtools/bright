package fable

import (
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
)

type agentSession struct {
	title, model, day string
	msgs, tok, mins   int
	last              [2]string
}

func agentSessions() []agentSession {
	return []agentSession{
		{"why is pr-318-babysit red?", "fable-5.2", "today", 18, 41200, 12, [2]string{"fix it and rerun the pipeline", "Pushed 4c1e9a2 to lane/daemon-mux and restarted pr-318-babysit."}},
		{"backfill lane.project for old rows", "sol-6.1", "today", 6, 12000, 190, [2]string{"dry run first", "Dry run: 1,204 rows would change, 0 conflicts."}},
		{"draft the v0.3.0 handoff notes", "sonnet-5.5", "today", 31, 88400, 340, [2]string{"shorter, and link the PRs", "Cut to 96 lines; #314 and #316 are linked in the header."}},
		{"which keys clash in insert mode?", "astra-6.3", "yesterday", 9, 20100, 1500, [2]string{"only ctrl chords", "ctrl+t is bound twice: readline transpose and new tab."}},
		{"bisect the flaky vt resize test", "opus-5.5", "yesterday", 44, 131700, 1720, [2]string{"try with -race", "Reproduced 3 of 200 runs; the resize races the snapshot copy."}},
		{"remove merged worktrees older than 30m", "haiku-5.5", "yesterday", 4, 6300, 2100, [2]string{"go ahead", "Removed 6 worktrees and freed 1.8 GB."}},
		{"explain the daemon socket handshake", "fable-5.2", "last week", 12, 30500, 8700, [2]string{"what happens on a stale socket?", "The client unlinks it after a failed dial and retries once."}},
		{"design scheduler jitter", "opus-5.5", "last week", 22, 57900, 10200, [2]string{"compare the three options", "10% of the interval spreads load without surprising hourly jobs."}},
	}
}

type agentList struct {
	rows     []agentSession
	sel      sel
	filter   *line
	typing   bool
	open     bool
	confirm  bool
	resumed  string
	newCount int
}

func newAgentList() *agentList {
	return &agentList{rows: agentSessions(), filter: newLine("", 40)}
}

func (a *agentList) visible() []int {
	var out []int
	for i, s := range a.rows {
		if matches(a.filter.text(), s.title, s.model) {
			out = append(out, i)
		}
	}
	return out
}

func (a *agentList) hints() []proto.Hint {
	switch {
	case a.confirm:
		return hints("y", "delete", "n/esc", "keep")
	case a.typing:
		return hints("type", "filter", "enter", "keep filter", "esc", "clear filter")
	case len(a.visible()) == 0:
		h := hints("n", "new session", "/", "filter")
		if !a.filter.empty() {
			h = append(h, hints("esc", "clear filter")...)
		}
		return h
	}
	h := hints("j/k", "move", "enter", "resume", "space", "peek", "/", "filter", "n", "new", "d", "delete")
	if a.open || !a.filter.empty() {
		h = append(h, hints("esc", "back")...)
	}
	return h
}

func (a *agentList) handle(k keymap.Key) bool {
	vis := a.visible()
	if a.confirm {
		a.confirm = false
		if k.Name == "y" && len(vis) > 0 {
			i := vis[a.sel.at()]
			a.rows = append(a.rows[:i], a.rows[i+1:]...)
			a.sel.move(0, len(a.visible()))
			a.open = false
		}
		return true
	}
	if a.typing {
		switch k.Name {
		case "esc":
			a.filter.clear()
			a.typing = false
		case "enter":
			a.typing = false
		case "up", "down":
			a.sel.move(step(k, false), len(vis))
		default:
			if a.filter.handle(k) {
				a.sel.set(0, 1)
				a.open = false
			}
		}
		return true
	}
	if d := step(k, true); d != 0 {
		a.sel.move(d, len(vis))
		a.open = false
		return true
	}
	switch k.Name {
	case "/":
		a.typing = true
	case "n":
		a.newCount++
		a.rows = append([]agentSession{{title: "new session " + itoa(a.newCount), model: "fable-5.2", day: "today"}}, a.rows...)
		a.filter.clear()
		a.sel.set(0, 1)
		a.open = false
	case "esc":
		switch {
		case a.open:
			a.open = false
		case !a.filter.empty():
			a.filter.clear()
		default:
			return false
		}
	case "enter", "space", "right", "d":
		if len(vis) == 0 {
			return true
		}
		switch k.Name {
		case "enter":
			a.resumed = a.rows[vis[a.sel.at()]].title
		case "d":
			a.confirm = true
		default:
			a.open = !a.open
		}
	default:
		return false
	}
	return true
}

func (a *agentList) tick(time.Time) bool { return false }

func (a *agentList) draw(p pen) {
	c := p.c()
	vis := a.visible()
	a.sel.move(0, len(vis))
	x := p.putA(2, 0, "Sessions", c.Text, bold)
	p.put(x, 0, "  "+itoa(len(a.rows))+" saved in .sessions/", c.Muted)

	wide := p.w() >= 78
	meta := 14
	if wide {
		meta = 38
	}
	tw := clamp(p.w()-4-meta, 8, 48)
	var rows []row
	at, day := 0, ""
	for n, i := range vis {
		s := a.rows[i]
		if s.day != day {
			day = s.day
			rows = append(rows, row{}, row{{"  " + day, c.Muted, 0}})
		}
		on := n == a.sel.at()
		r := row{{"  ", c.Muted, 0}, {fit(s.title, tw), c.Text, 0}}
		if on {
			at = len(rows)
			r[0], r[1].a = seg{"› ", p.focus(), bold}, bold
		}
		if s.title == a.resumed {
			r[1].fg = c.Emerald
		}
		if wide {
			r = append(r, seg{"  " + fit(s.model, 11), c.Cyan, 0}, seg{fitR(itoa(s.msgs)+" msgs", 9), c.TextDim, 0})
		}
		r = append(r, seg{fitR(tokens(s.tok), 8), c.TextDim, 0}, seg{fitR(ago(s.mins), 6), c.Muted, 0})
		rows = append(rows, r)
		if on && a.open {
			rows = append(rows,
				row{{"  ├─ ", c.Border, 0}, {"› ", c.Accent, 0}, {s.last[0], c.TextDim, 0}},
				row{{"  └─ ", c.Border, 0}, {s.last[1], c.TextDim, 0}})
		}
		if on && a.confirm {
			rows = append(rows, row{{"     Delete this session? ", c.Amber, 0}, {"[y/N]", c.Text, bold}})
		}
	}
	switch {
	case len(a.rows) == 0:
		rows = append(rows, row{}, row{{"  No saved sessions. Press n to start one.", c.TextDim, 0}})
	case len(vis) == 0:
		rows = append(rows, row{}, row{{"  No sessions match ", c.TextDim, 0}, {"\"" + a.filter.text() + "\"", c.Text, 0}, {".  esc clears the filter.", c.TextDim, 0}})
	}
	p.sub(0, 1, p.w(), p.h()-3).around(rows, at)

	foot := p.sub(0, p.h()-1, p.w(), 1)
	switch {
	case a.typing || !a.filter.empty():
		foot.putA(0, 0, "/ ", c.Accent, bold)
		a.filter.draw(foot, 2, 0, foot.w()-16, c.Text, a.typing, "filter sessions")
		foot.right(max(foot.w()-14, 0), 0, 12, itoa(len(vis))+" found", c.Muted)
	case a.resumed != "":
		x := foot.put(2, 0, "✓ ", c.Emerald)
		foot.put(x, 0, "resumed \""+a.resumed+"\"", c.TextDim)
	}
}
