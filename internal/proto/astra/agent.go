package astra

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/o-edit/textedit"
)

func agentSet() proto.Set {
	return set("create-agent-tui", "Relay", "The prompt stays in reach while grouped tool calls, permission requests and streamed replies unfold above it.", conversation, sessions, toolTrace, composer, permission, stream)
}

func conversation() proto.Component {
	buf := textedit.New("")
	model := 0
	history := []string{"Why is PR 184 still red?", "The replay test timed out after a pane resize."}
	note := "/help    /model    /new"
	frame := 0
	return view{proto.KindPage, "Pair session", "Ask about a check or use /model and /new.", func(c canvas, p palette, w, h int) {
		c.title(2, 1, p.Cyan, "◆  relay")
		c.line(16, 1, p.TextDim, []string{"iris · fast", "atlas · deep"}[model]+"    /    bright    /    pane 07")
		y := 3
		if len(history) == 0 {
			c.line(3, y, p.TextDim, "New session · Ask about a pipeline or pull request.")
		}
		for i := max(0, len(history)-2*max(1, (h-7)/7)); i < len(history); i += 2 {
			c.title(3, y, p.Accent, "You")
			c.line(12, y, p.Text, history[i])
			c.title(5, y+2, p.Amber, "Read")
			c.line(12, y+2, p.TextDim, "checks / replay.log")
			c.line(5, y+3, p.Muted, "└─     pane 07  ·  resize  ·  80 ms budget")
			c.title(3, y+5, p.Cyan, "Relay")
			reply := history[i+1]
			if frame > 0 && i+2 == len(history) {
				reply = reply[:frame]
			}
			c.line(12, y+5, p.Text, reply)
			y += 7
		}
		prompt(c, p, w, h-3, 0, buf)
		c.line(3, h-1, p.TextDim, note)
	}, func() (b bindings) {
		b.input(buf, "ask", nil)
		b.add("enter", "send", func() {
			q := strings.TrimSpace(buf.String())
			switch q {
			case "":
				note = "Write a question first."
				return
			case "/new":
				frame = 0
				history = nil
				note = "Fresh context"
			case "/model":
				model = 1 - model
				note = "Model switched"
			case "/help":
				note = "/new  clear thread     /model  switch model"
			default:
				if strings.HasPrefix(q, "/") {
					note = "Unknown command · try /help"
					return
				}
				history = append(history, q, choose(strings.Contains(strings.ToLower(q), "test"), "TestResizeReplay took 93 ms. The limit is 80 ms.", "Replay missed its budget by 13 ms. Try a focused retry."))
				frame = 1
				note = "Reading replay.log…"
			}
			buf.Clear()
		})
		if buf.Len() > 0 {
			b.add("esc", "clear", buf.Clear)
		}
		return
	}, func() bool {
		if frame == 0 || len(history) == 0 {
			return false
		}
		frame += 3
		if frame >= len(history[len(history)-1]) {
			frame = 0
			note = fmt.Sprintf("%d turns   ·   replay.log in context", len(history)/2)
		}
		return true
	}}
}
func prompt(c canvas, p palette, w, y, style int, buf *buffer) {
	switch style {
	case 0:
		for j := y - 1; j <= y+1; j++ {
			c = c.strip(1, j, w-2, p.SurfaceHi)
		}
	case 1:
		for _, j := range []int{y - 1, y + 1} {
			c.line(1, j, p.Muted, strings.Repeat("─", max(0, w-2)))
		}
	}
	c.title(3, y, p.Focus, choose(style == 2, ">", "›"))
	c.input(6, y, w-9, p.Text, buf, true)
}

func sessions() proto.Component {
	names := []string{"Replay timeout after resize", "Pin review questions", "Retry stale pipeline", "Link notes to task 18", "Recover a detached pane"}
	snippets := []string{"Only the compact terminal fails.", "Two open decisions need an owner.", "Retry starts at the first failed job.", "I attached the design notes.", "The last frame is still available."}
	buf := textedit.New("")
	pos, opened := 0, -1
	return view{proto.KindList, "Resume a thread", "Search session titles and reopen a transcript.", func(c canvas, p palette, w, h int) {
		c.title(2, 1, p.Cyan, "/resume")
		if opened >= 0 {
			c.title(3, 4, p.Accent, "You")
			c.line(12, 4, p.Text, names[opened])
			c.title(3, 7, p.Cyan, "Relay")
			c.line(12, 7, p.Text, snippets[opened])
			c.line(3, 10, p.Focus, "‹  Return to sessions")
			return
		}
		c.input(13, 1, w-16, p.Text, buf, true)
		ids := matches(buf.String(), names)
		if len(ids) == 0 {
			c.line(3, 4, p.Amber, "No sessions found · erase a few letters.")
		}
		for i, id := range ids {
			y := 4 + 3*i
			row := c.pick(2, y, w-4, i == pos)
			row.col(5, y, 8, p.TextDim, []string{"09:42", "09:18", "08:31", "Mon", "Sun"}[id])
			row.col(15, y, w-28, p.Text, names[id])
			row.col(min(w-11, 66), y, 9, p.Cyan, fmt.Sprintf("%2d turns", 12-2*id))
			c.line(15, y+1, p.Muted, snippets[id])
		}
	}, func() (b bindings) {
		if opened >= 0 {
			b.add("esc", "threads", func() { opened = -1 })
			return
		}
		b.input(buf, "filter", func() { pos = 0 })
		ids := matches(buf.String(), names)
		b.move(&pos, len(ids))
		if len(ids) > 0 {
			b.add("enter", "resume", func() { opened = ids[pos] })
		}
		if buf.Len() > 0 {
			b.add("esc", "reset", func() { buf.Clear(); pos = 0 })
		}
		return
	}, nil}
}

func toolTrace() proto.Component {
	mode := 0
	args := false
	return view{proto.KindRecord, "Turn receipt", "Change tool verbosity and inspect the arguments.", func(c canvas, p palette, w, h int) {
		c.title(3, 1, p.Cyan, "Turn 08   /   Find the missing resize event")
		c.line(3, 3, p.Focus, "Display   "+[]string{"grouped", "per call", "minimal", "hidden"}[mode])
		if mode == 2 {
			c.line(4, 6, p.Emerald, "✓  2 reads   1 search    45 ms")
		}
		if mode < 2 {
			for i, t := range []string{"Read", "Read", "Find"} {
				y := 6 + 3*i
				c.title(4, y, choose(mode == 0, p.Amber, p.Emerald), choose(mode == 0, t, "✓ "+t))
				c.col(15, y, w-27, p.Text, []string{"pane.go", "events.go", "Resize"}[i])
				if mode == 1 {
					c.line(min(w-10, 56), y, p.TextDim, []string{"12 ms", "11 ms", "22 ms"}[i])
				}
				c.line(5, y+1, p.TextDim, "└─        "+choose(args, []string{"path=pane.go  offset=12", "path=events.go  limit=60", "pattern=Resize  glob=*.go"}[i], []string{"12 lines · pane state", "60 lines · dispatch loop", "3 matches · no replay handler"}[i]))
			}
		}
		y := choose(mode < 2, 15, 8)
		c.title(3, y, p.Cyan, "Relay")
		c.line(13, y, p.Text, "Replay skips the resize handler.")
		c.line(13, y+2, p.Muted, "1.2k in   ·   204 out")
	}, func() (b bindings) {
		b.add("tab", "display", cycle(&mode, 4))
		if mode < 2 {
			b.add("space", choose(args, "results", "arguments"), toggle(&args))
		}
		return
	}, nil}
}

func composer() proto.Component {
	buf := textedit.New("")
	style := 0
	attach := true
	result := ""
	return view{proto.KindForm, "Draft a turn", "Compare three input styles with the same draft.", func(c canvas, p palette, w, h int) {
		c.title(3, 1, p.Cyan, "New turn")
		c.line(3, 4, p.TextDim, "Context")
		c.line(15, 4, choose(attach, p.Emerald, p.Muted), choose(attach, "✓  @replay.log   2.4 kB", "–  No attachment"))
		c.line(3, 6, p.TextDim, "Prompt")
		c.line(15, 6, p.Text, []string{"Block", "Bordered", "Plain"}[style])
		prompt(c, p, w, min(10, h-3), style, buf)
		c.line(3, min(13, h-1), choose(strings.HasPrefix(result, "✓"), p.Emerald, p.Amber), result)
	}, func() (b bindings) {
		b.input(buf, "draft", func() { result = "" })
		b.add("tab", "style", cycle(&style, 3))
		b.add("ctrl+t", "attachment", toggle(&attach))
		b.add("enter", "send", func() {
			q := strings.TrimSpace(buf.String())
			if q == "" {
				result = "Add instructions before sending."
				return
			}
			result = "✓ Sent " + choose(attach, "with replay.log", "without context") + "  ·  " + q
			buf.Clear()
		})
		if buf.Len() > 0 {
			b.add("esc", "clear", buf.Clear)
		}
		return
	}, nil}
}

func permission() proto.Component {
	answer := ""
	pos := 0
	return view{proto.KindOverlay, "Shell request", "Decide whether the agent can rerun the failed check.", func(c canvas, p palette, w, h int) {
		x, y := max(2, (w-58)/2), max(1, h/2-5)
		c.line(x, y, p.TextDim, "Relay   /   PR 184   /   step 3")
		if answer != "" {
			c.title(x, y+3, p.Text, answer)
			c.line(x, y+5, p.Focus, "›  Ask again")
			return
		}
		c.title(x, y+2, p.Amber, "Run this command in pane 07?")
		c.strip(x, y+4, min(56, w-x), p.SurfaceHi).line(x+2, y+4, p.Text, "$ go test ./internal/pane -run ResizeReplay")
		for i, t := range []string{"Decline", "Run once"} {
			c.pick(x, y+6+i, 18, i == pos).line(x+3, y+6+i, p.Text, t)
		}
	}, func() (b bindings) {
		if answer != "" {
			b.add("enter", "ask again", func() { answer = ""; pos = 0 })
			return
		}
		b.move(&pos, 2)
		b.add("enter", "decide", func() {
			answer = choose(pos == 0, "Declined · no shell output", "✓  TestResizeReplay passed in 71 ms")
		})
		b.add("esc", "cancel", func() { answer = "Cancelled · request closed" })
		return
	}, nil}
}
func stream() proto.Component {
	frame := 0
	paused := false
	dots := false
	const reply = "Replay passed on retry. I attached the log to PR 184."
	end := 30 + len(reply)
	return view{proto.KindFeedback, "Stream monitor", "Freeze the agent between tool output and the final token.", func(c canvas, p palette, w, h int) {
		c.title(3, 1, p.Cyan, "Relay    /    Retry the failing check")
		for i, t := range []string{"Read    replay.log", "Run     TestResizeReplay", "Link    PR 184"} {
			if frame < 10*i {
				break
			}
			y := 4 + i*2
			c.title(4, y, choose(frame >= 10*(i+1), p.Emerald, p.Amber), choose(frame >= 10*(i+1), "✓", "·"))
			c.line(8, y, p.Text, t)
		}
		if frame >= 30 {
			c.line(3, 11, p.Text, reply[:frame-30])
		}
		loader := choose(dots, "Working"+strings.Repeat("·", frame%3+1), string([]rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")[frame%10])+" Working")
		c.line(3, 15, p.Focus, choose(frame == end, "› Replay", choose(paused, "› Resume", "› Pause")))
		c.line(3, 13, choose(frame == end, p.Emerald, p.TextDim), choose(frame == end, "✓ Complete", choose(paused, "Ⅱ Paused", loader)))
	}, func() (b bindings) {
		if frame < end {
			b.add("space", choose(paused, "resume", "pause"), toggle(&paused))
			b.add("tab", "loader", toggle(&dots))
		}
		b.add("r", "replay", func() { frame = 0; paused = false })
		return
	}, func() bool {
		if paused || frame == end {
			return false
		}
		frame++
		return true
	}}
}
