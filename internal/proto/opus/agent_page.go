package opus

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
)

// entry is one thing printed into the conversation.
type entry struct {
	who   string // user, agent, tools, note
	text  string
	calls []call
}

// beat is one step of a scripted agent turn.
type beat struct {
	say string
	run call
}

type slashCommand struct {
	name string
	what string
}

var slashCommands = []slashCommand{
	{"/new", "start a fresh conversation"},
	{"/model", "switch to the next model"},
	{"/display", "change how tool calls are shown"},
	{"/input", "change the prompt style"},
	{"/loader", "change the waiting animation"},
	{"/help", "list what you can type"},
}

var agentModels = []string{"anthropic/claude-opus-5.5", "anthropic/claude-fable-5.2", "openai/gpt-6.1-sol", "google/gemini-4-neon"}

var agentTurns = [][]beat{
	{
		{say: "Checking what still points at the merged worktree before I touch it."},
		{run: call{tool: "read", arg: "internal/scheduler/engine.go", result: "214 lines", ms: 300}},
		{run: call{tool: "read", arg: "internal/store/worktrees.go", result: "98 lines", ms: 200}},
		{run: call{tool: "grep", arg: "\"cleanupAfter\"", result: "6 matches in 3 files", ms: 400}},
		{run: call{tool: "shell", arg: "git worktree remove .worktrees/pr-218", result: "removed", ms: 900}},
		{say: "Done. `pr-218` had no uncommitted files and no running pane, so it was safe to remove. The scheduler still checks both conditions 24 hours after a merge."},
	},
	{
		{run: call{tool: "grep", arg: "\"needs_input\"", result: "11 matches in 5 files", ms: 500}},
		{run: call{tool: "edit", arg: "internal/signals/extractor.go", result: "+12 −3", ms: 700}},
		{run: call{tool: "shell", arg: "go test ./internal/signals/...", result: "ok  1.84s", ms: 1800}},
		{say: "Fixed. A pane that asks a question while its turn is ending now stays `needs_input`; before, the later `agent.done` event overwrote it. The package tests pass."},
	},
	{
		{say: "Three panes are waiting and one pull request can merge."},
		{run: call{tool: "agent", arg: "reviewer on PR #221", result: "started in pane 7", ms: 600}},
		{say: "I started a review of `#221`. Pane 4 needs your answer first: it is blocked on which branch to rebase onto."},
	},
}

type agentSession struct {
	entries  []entry
	prompt   input
	menu     cursor
	display  string
	style    string
	loading  string
	model    int
	in, out  int
	turn     int
	beats    []beat
	shown    int
	wait     int
	asking   bool
	trusted  bool
	frame    int
	clock    clock
	back     int
	history  []string
	recalled int
}

func newAgentSession() proto.Component {
	entries := []entry{
		{who: "user", text: "why did the nightly triage pipeline stop at step 3?"},
		{who: "agent", text: "I'll look at the run and the step definition."},
		{who: "tools", calls: []call{
			{tool: "read", arg: "runs/nightly-triage-0412.json", result: "61 lines", ms: 200, state: callDone},
			{tool: "read", arg: "pipelines/nightly-triage.json", result: "140 lines", ms: 200, state: callDone},
			{tool: "shell", arg: "bright pipeline status nightly-triage", result: "step 3 failed: budget", ms: 1100, state: callFailed},
		}},
		{who: "agent", text: "Step 3 (`label issues`) hit its $0.50 limit after 41 issues; 9 are unlabelled. Raise `maxCost` to $0.75, or split the step so that each run takes 25 issues."},
	}
	a := &agentSession{entries: entries, prompt: newInput(""), display: "grouped", style: "block", loading: "gradient", in: 12400, out: 1830}
	return newComponent(proto.KindPage, "Agent session",
		"A whole agent conversation in one column. Send a message, then approve or refuse the shell command.", a)
}

func (a *agentSession) running() bool { return len(a.beats) > 0 }

func (a *agentSession) matches() []slashCommand {
	var out []slashCommand
	if q := a.prompt.value(); strings.HasPrefix(q, "/") {
		for _, s := range slashCommands {
			if strings.HasPrefix(s.name, q) {
				out = append(out, s)
			}
		}
	}
	return out
}

func (a *agentSession) hints() []proto.Hint {
	switch {
	case a.asking:
		return keys("y", "run it", "a", "always", "n", "decline", "esc", "stop the turn")
	case len(a.matches()) > 0:
		return keys("up/down", "choose", "tab", "complete", "enter", "run", "esc", "clear")
	case a.running():
		return keys("esc", "interrupt", "ctrl+t", "tool display", "pgup/pgdn", "scroll")
	}
	return keys("type", "message", "enter", "send", "/", "commands", "ctrl+t", "tool display", "up", "last message", "pgup/pgdn", "scroll")
}

func (a *agentSession) handle(k keymap.Key) bool {
	switch k.Name {
	case "ctrl+t":
		a.display = next(toolDisplays, a.display)
		return true
	case "pgup":
		a.back += 8
		return true
	case "pgdn":
		a.back = max(a.back-8, 0)
		return true
	}
	if a.asking {
		return a.answer(k)
	}
	if k.Name == "esc" {
		return a.escape()
	}
	if menu := a.matches(); len(menu) > 0 {
		if a.menu.arrows(k, len(menu)) {
			return true
		}
		a.menu.clamp(len(menu))
		switch k.Name {
		case "tab":
			a.prompt.set(menu[a.menu.at()].name)
			return true
		case "enter":
			a.command(menu[a.menu.at()].name)
			return true
		}
	}
	switch k.Name {
	case "up":
		return a.recall(1)
	case "down":
		return a.recall(-1)
	case "enter":
		if a.prompt.empty() || a.running() {
			return true
		}
		a.send(strings.TrimSpace(a.prompt.value()))
		return true
	}
	return a.prompt.handle(k)
}

func (a *agentSession) escape() bool {
	switch {
	case a.running():
		a.stop("interrupted")
	case a.prompt.value() != "":
		a.prompt.set("")
	case a.back > 0:
		a.back = 0
	default:
		return false
	}
	return true
}

func (a *agentSession) recall(step int) bool {
	if len(a.history) == 0 {
		return true
	}
	a.recalled = min(max(a.recalled+step, 0), len(a.history))
	if a.recalled == 0 {
		a.prompt.set("")
	} else {
		a.prompt.set(a.history[len(a.history)-a.recalled])
	}
	return true
}

func (a *agentSession) command(name string) {
	a.prompt.set("")
	a.menu.set(0)
	note := ""
	switch name {
	case "/new":
		a.stop("")
		a.entries, a.in, a.out = nil, 0, 0
		return
	case "/model":
		a.model = (a.model + 1) % len(agentModels)
		note = "model is now " + agentModels[a.model]
	case "/display":
		a.display = next(toolDisplays, a.display)
		note = "tool calls are now " + a.display
	case "/input":
		a.style = next(inputStyles, a.style)
		note = "prompt style is now " + a.style
	case "/loader":
		a.loading = next(loaderStyles, a.loading)
		note = "loader is now " + a.loading
	case "/help":
		note = "type a message and press enter · / for commands · esc stops the agent"
	}
	a.entries = append(a.entries, entry{who: "note", text: note})
}

func (a *agentSession) send(text string) {
	if strings.HasPrefix(text, "/") {
		a.entries = append(a.entries, entry{who: "note", text: "unknown command " + text + " · /help lists them"})
		a.prompt.set("")
		return
	}
	a.history = append(a.history, text)
	a.recalled, a.back = 0, 0
	a.prompt.set("")
	a.entries = append(a.entries, entry{who: "user", text: text})
	a.beats = agentTurns[a.turn%len(agentTurns)]
	a.turn++
	a.shown, a.wait = 0, 14
	a.in += 900 + 40*len(text)
}

func (a *agentSession) stop(note string) {
	if note != "" {
		a.finishCall(callDeclined, "stopped")
		a.entries = append(a.entries, entry{who: "note", text: note})
	}
	a.beats, a.asking, a.shown = nil, false, 0
}

func (a *agentSession) finishCall(s callState, result string) {
	if len(a.entries) == 0 {
		return
	}
	calls := a.entries[len(a.entries)-1].calls
	if n := len(calls); n > 0 && calls[n-1].state == callRunning {
		calls[n-1].state, calls[n-1].result = s, result
	}
}

func (a *agentSession) answer(k keymap.Key) bool {
	switch strings.ToLower(k.Name) {
	case "y", "a":
		a.trusted = a.trusted || k.Name == "a"
		a.asking = false
		a.startCall()
	case "n", "enter":
		a.asking = false
		declined := a.beats[0].run
		declined.state, declined.result = callDeclined, "declined"
		a.addCall(declined)
		a.beats = []beat{{say: "Understood, I left it alone. Nothing was changed."}}
		a.wait = 6
	case "esc":
		a.stop("interrupted")
	}
	return true
}

func (a *agentSession) addCall(c call) {
	if n := len(a.entries); n > 0 && a.entries[n-1].who == "tools" {
		a.entries[n-1].calls = append(a.entries[n-1].calls, c)
		return
	}
	a.entries = append(a.entries, entry{who: "tools", calls: []call{c}})
}

func (a *agentSession) startCall() {
	a.addCall(a.beats[0].run)
	a.wait = a.beats[0].run.ms / 80
	a.shown = 1
}

func (a *agentSession) tick(now time.Time) bool {
	n := a.clock.steps(now, 80*time.Millisecond)
	if n == 0 || !a.running() {
		return false
	}
	for range n {
		a.frame++
		a.advance()
	}
	return true
}

// advance plays one clock step of the scripted turn.
func (a *agentSession) advance() {
	if !a.running() || a.asking {
		return
	}
	if a.wait > 0 {
		a.wait--
		return
	}
	b := a.beats[0]
	if b.say == "" {
		switch {
		case a.shown == 1:
			a.finishCall(callDone, b.run.result)
			a.nextBeat(3)
		case b.run.tool == "shell" && !a.trusted:
			a.asking = true
		default:
			a.startCall()
		}
		return
	}
	if a.shown == 0 {
		a.entries = append(a.entries, entry{who: "agent"})
	}
	runes := []rune(b.say)
	a.shown = min(a.shown+4, len(runes))
	a.out++
	a.entries[len(a.entries)-1].text = string(runes[:a.shown])
	if a.shown == len(runes) {
		a.nextBeat(5)
	}
}

func (a *agentSession) nextBeat(wait int) {
	a.beats, a.shown, a.wait = a.beats[1:], 0, wait
}

func (a *agentSession) draw(c canvas, p render.Palette) {
	menu := a.matches()
	foot := promptHeight(a.style) + 2
	if a.asking {
		foot = 7
	} else if len(menu) > 0 {
		foot += len(menu) + 1
	}
	if c.h() < 12 {
		foot = min(foot, 3)
	}
	lines := a.lines(c.w(), c.h() < 30, p)
	// The prompt follows the conversation down the page until it reaches the bottom.
	top := min(len(lines), c.h()-foot)
	a.drawLog(c.sub(0, 0, c.w(), top), lines, p)
	low := c.sub(0, top, c.w(), foot)
	if a.asking {
		a.drawApproval(low, p)
		return
	}
	y := 0
	if len(menu) > 0 && c.h() >= 12 {
		a.menu.clamp(len(menu))
		for i, s := range menu {
			fg := p.TextDim
			if i == a.menu.at() {
				low.wash(0, i, low.w(), 1, p.FocusBg)
				fg = p.Text
			}
			low.bold(4, i, s.name, fg)
			low.put(16, i, low.w()-18, s.what, p.Muted, 0)
		}
		y = len(menu) + 1
	}
	drawPrompt(low.sub(0, y, low.w(), low.h()-y-2), a.style, a.prompt, "Ask bright to do something, or type /", p)
	status := low.h() - 1
	low.spans(2, status, low.w()-2, tx("~/proj/bright", p.Muted), tx("  ·  ", p.Border), tx(agentModels[a.model], p.Muted))
	if low.w() > 78 {
		low.right(low.w()-2, status, tx(fmt.Sprintf("%s in · %s out", tokens(a.in), tokens(a.out)), p.Muted))
	}
}

func (a *agentSession) drawApproval(c canvas, p render.Palette) {
	c.fill(p.RunningBg)
	c.vline(0, 0, c.h(), '▌', p.Amber)
	c.spans(3, 1, c.w()-4, bo("Run this command?", p.Amber))
	c.spans(3, 3, c.w()-4, tx("$ ", p.Muted), bo(a.beats[0].run.arg, p.Text))
	c.spans(3, 5, c.w()-4, bo("y", p.Focus), tx(" run   ", p.TextDim), bo("a", p.Focus), tx(" always in this session   ", p.TextDim), bo("n", p.Focus), tx(" no", p.TextDim))
}

func (a *agentSession) lines(w int, short bool, p render.Palette) []line {
	out := append([]line{{}}, bannerLines(agentModels[a.model], p)...)
	if short {
		out = append([]line{{}}, out[4:]...)
	}
	for _, e := range a.entries {
		out = append(out, line{})
		switch e.who {
		case "user":
			out = append(out, userLines(e.text, w, p)...)
		case "agent":
			out = append(out, proseLines(e.text, min(w, 92), p)...)
		case "tools":
			if a.display == "hidden" {
				out = out[:len(out)-1]
			}
			out = append(out, callLines(e.calls, a.display, a.frame, p)...)
		default:
			out = append(out, line{indent: 2, spans: []span{tx(e.text, p.Muted)}})
		}
	}
	if a.running() && !a.asking && a.shown == 0 {
		out = append(out, line{}, line{indent: 2, spans: loader(a.loading, "Working", a.frame, p)})
	}
	return append(out, line{})
}

func (a *agentSession) drawLog(c canvas, lines []line, p render.Palette) {
	a.back = min(a.back, max(len(lines)-c.h(), 0))
	from := max(len(lines)-c.h()-a.back, 0)
	for y := range min(c.h(), len(lines)-from) {
		lines[from+y].draw(c, y, p)
	}
	if a.back > 0 && c.h() > 2 {
		c.wash(0, c.h()-1, c.w(), 1, p.Bg)
		c.center(c.h()-1, tx(fmt.Sprintf("↓ %d more lines · pgdn", a.back), p.TextDim))
	}
}
