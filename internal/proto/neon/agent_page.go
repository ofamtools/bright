package neon

import (
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

type agentToolCall struct {
	name   string
	arg    string
	result string
	dur    string
	ok     bool
}

type agentTurn struct {
	role      string
	text      string
	reasoning string
	tools     []agentToolCall
	tokensIn  int
	tokensOut int
}

type agentPage struct {
	model       string
	models      []string
	modelIdx    int
	inputStyle  int // 0=block, 1=bordered, 2=plain
	toolDisplay int // 0=grouped, 1=emoji, 2=minimal, 3=hidden
	loaderStyle int // 0=spinner, 1=gradient, 2=minimal
	showBanner  bool
	showReason  bool
	focusInput  bool
	scroll      int
	turns       []agentTurn
	buf         *textedit.Buffer
	working     bool
	workTicks   int
	pendingText string
	lastTick    time.Time
	notice      string
}

func newAgentPage() proto.Component {
	models := []string{
		"anthropic/claude-opus-4.7",
		"google/gemini-4-neon",
		"openai/gpt-5.4-codex",
	}
	return &agentPage{
		model:       models[0],
		models:      models,
		inputStyle:  0,
		toolDisplay: 0,
		loaderStyle: 0,
		showBanner:  false,
		showReason:  false,
		focusInput:  false,
		buf:         textedit.New(""),
		turns: []agentTurn{
			{
				role: "user",
				text: "Check why pane p-14 stalled on @internal/mux/resize.go and summarize PR #418.",
			},
			{
				role:      "assistant",
				reasoning: "Inspect resize lock ordering in mux/resize.go first, then run targeted race test.",
				tools: []agentToolCall{
					{name: "file_read", arg: "internal/mux/resize.go", result: "184 lines read", dur: "0.1s", ok: true},
					{name: "grep", arg: "Resize\\(.*mutex", result: "3 matches in internal/mux/", dur: "0.2s", ok: true},
					{name: "shell", arg: "go test -race ./internal/mux/...", result: "PASS (1.4s)", dur: "1.4s", ok: true},
				},
				text:      "Found a lock inversion between Resize and Snapshot in pane p-14. PR #418 already splits snapshot copying outside the lock; tests are green.",
				tokensIn:  9400,
				tokensOut: 1820,
			},
			{
				role: "user",
				text: "Queue the follow-up task for doc update and check open questions.",
			},
			{
				role:      "assistant",
				reasoning: "Query open questions and draft a follow-up note for docs/panes.md.",
				tools: []agentToolCall{
					{name: "file_read", arg: "docs/panes.md", result: "92 lines read", dur: "0.1s", ok: true},
					{name: "file_edit", arg: "docs/panes.md", result: "+6 -1 lines applied", dur: "0.2s", ok: true},
				},
				text:      "Updated docs/panes.md with the non-blocking snapshot invariant. Two owner questions remain open on Q-19.",
				tokensIn:  4800,
				tokensOut: 1980,
			},
		},
	}
}

func (p *agentPage) Title() string { return "Agent REPL Workspace" }
func (p *agentPage) Blurb() string {
	return "Conversational harness with switchable prompt styles, tool trees, and slash commands."
}
func (p *agentPage) Kind() proto.Kind { return proto.KindPage }

func (p *agentPage) Hints() []proto.Hint {
	if p.focusInput {
		return []proto.Hint{
			{Key: "type", Label: "prompt /cmd @file !sh"},
			{Key: "enter", Label: "send"},
			{Key: "esc", Label: "transcript"},
		}
	}
	return []proto.Hint{
		{Key: "i/tab", Label: "prompt"},
		{Key: "t", Label: "tools:" + agentToolStyleName(p.toolDisplay)},
		{Key: "s", Label: "input:" + agentInputStyleName(p.inputStyle)},
		{Key: "l", Label: "loader:" + agentLoaderStyleName(p.loaderStyle)},
		{Key: "b", Label: "banner"},
		{Key: "r", Label: "reasoning"},
		{Key: "j/k", Label: "scroll"},
	}
}

func (p *agentPage) Handle(k keymap.Key) bool {
	if p.focusInput {
		switch k.Name {
		case "esc":
			p.focusInput = false
			return true
		case "tab", "backtab":
			p.focusInput = false
			return true
		case "enter":
			p.submitPrompt()
			return true
		default:
			return p.buf.HandleReadline(k)
		}
	}

	switch k.Name {
	case "esc":
		if p.notice != "" {
			p.notice = ""
			return true
		}
		return false
	case "tab", "backtab", "i", "/":
		p.focusInput = true
		if k.Name == "/" && p.buf.Len() == 0 {
			p.buf.Set("/")
		}
		return true
	case "t":
		p.toolDisplay = (p.toolDisplay + 1) % 4
		return true
	case "s":
		p.inputStyle = (p.inputStyle + 1) % 3
		return true
	case "l":
		p.loaderStyle = (p.loaderStyle + 1) % 3
		return true
	case "b":
		p.showBanner = !p.showBanner
		return true
	case "r":
		p.showReason = !p.showReason
		return true
	case "m":
		p.modelIdx = (p.modelIdx + 1) % len(p.models)
		p.model = p.models[p.modelIdx]
		p.notice = "Switched model to " + p.model
		return true
	case "j", "down":
		p.scroll++
		return true
	case "k", "up":
		if p.scroll > 0 {
			p.scroll--
		}
		return true
	case "G", "end":
		p.scroll = 999
		return true
	case "g", "home":
		p.scroll = 0
		return true
	}
	return false
}

func (p *agentPage) submitPrompt() {
	raw := strings.TrimSpace(p.buf.String())
	p.buf.Clear()
	if raw == "" {
		return
	}
	p.notice = ""
	if strings.HasPrefix(raw, "/") {
		p.runSlash(raw)
		return
	}
	if cmd, ok := strings.CutPrefix(raw, "!"); ok {
		cmd = strings.TrimSpace(cmd)
		p.turns = append(p.turns, agentTurn{
			role: "user",
			text: "!" + cmd,
		}, agentTurn{
			role: "assistant",
			tools: []agentToolCall{
				{name: "shell", arg: cmd, result: "ok (exit 0)", dur: "0.4s", ok: true},
			},
			text:      "Injected shell output into session context.",
			tokensIn:  320,
			tokensOut: 95,
		})
		p.scroll = 999
		return
	}
	p.turns = append(p.turns, agentTurn{role: "user", text: raw})
	p.working = true
	p.workTicks = 0
	p.pendingText = raw
	p.scroll = 999
}

func (p *agentPage) runSlash(cmd string) {
	fields := strings.Fields(cmd)
	switch fields[0] {
	case "/model":
		p.modelIdx = (p.modelIdx + 1) % len(p.models)
		p.model = p.models[p.modelIdx]
		p.notice = "Model set to " + p.model
	case "/new", "/clear":
		p.turns = nil
		p.scroll = 0
		p.working = false
		p.notice = "Started fresh JSONL session"
	case "/compact":
		if len(p.turns) > 2 {
			p.turns = append([]agentTurn{{
				role:      "system",
				text:      fmt.Sprintf("Compacted %d earlier turns into 410-token summary.", len(p.turns)-1),
				tokensIn:  410,
				tokensOut: 0,
			}}, p.turns[len(p.turns)-1])
		}
		p.notice = "Context compacted (saved ~62% tokens)"
	case "/session":
		inT, outT := p.totalTokens()
		p.notice = fmt.Sprintf("Session: %d turns · %s in · %s out", len(p.turns), fmtTokens(inT), fmtTokens(outT))
	default:
		p.notice = "Commands: /model /compact /session /new /help"
	}
}

func (p *agentPage) Tick(now time.Time) bool {
	if !p.working {
		return false
	}
	if !p.lastTick.IsZero() && now.Sub(p.lastTick) < 120*time.Millisecond {
		return false
	}
	p.lastTick = now
	p.workTicks++
	if p.workTicks >= 12 {
		p.working = false
		arg := "internal/app/prototypes.go"
		if idx := strings.Index(p.pendingText, "@"); idx >= 0 {
			tok := strings.Fields(p.pendingText[idx+1:])
			if len(tok) > 0 {
				arg = tok[0]
			}
		}
		p.turns = append(p.turns, agentTurn{
			role:      "assistant",
			reasoning: "Verified referenced path and checked active task queue.",
			tools: []agentToolCall{
				{name: "file_read", arg: arg, result: "64 lines read", dur: "0.1s", ok: true},
				{name: "glob", arg: "internal/proto/**/*.go", result: "8 files", dur: "0.1s", ok: true},
			},
			text:      "Checked " + arg + ". No blockers found for \"" + truncStr(p.pendingText, 44) + "\".",
			tokensIn:  1650,
			tokensOut: 420,
		})
		p.scroll = 999
	}
	return true
}

func (p *agentPage) totalTokens() (int, int) {
	inT, outT := 0, 0
	for _, t := range p.turns {
		inT += t.tokensIn
		outT += t.tokensOut
	}
	return inT, outT
}

func (p *agentPage) Draw(s *render.Screen, r render.Rect, pal render.Palette, live bool) {
	c := newCanvas(s, r, pal, live)
	c.fill(pal.Bg)
	if c.w() < 10 || c.h() < 5 {
		c.trunc(0, 0, c.w(), "Agent REPL", pal.Text, pal.Bg, vt.AttrBold)
		return
	}

	// Layout: left main transcript+prompt, optional right session rail on wide screens.
	showRail := c.w() >= 92 && c.h() >= 14
	mainW := c.w()
	if showRail {
		mainW = c.w() - 30
	}
	mainC := c.sub(0, 0, mainW, c.h())

	// Top banner
	y := 0
	if p.showBanner && mainC.h() >= 16 && mainC.w() >= 44 {
		logo := []string{
			" ███▄ ▄███▄  BRIGHT AGENT",
			" ███▀████▀█  " + p.model,
			" ▀██  ▀▀ ██  /model · /compact · @file · !sh",
		}
		for i, line := range logo {
			fg := pal.Cyan
			attrs := vt.AttrBold
			if i > 0 {
				fg = pal.TextDim
				attrs = 0
			}
			mainC.trunc(1, y, mainC.w()-2, line, fg, pal.Bg, attrs)
			y++
		}
		mainC.hline(1, y, mainC.w()-2, '─', pal.Border, pal.Bg)
		y++
	} else {
		ruleW := mainC.w() - 2
		mainC.hline(1, y, ruleW, '─', pal.Border, pal.Bg)
		y++
		x := mainC.text(2, y, mainC.w()-4, "Bright Agent", pal.Text, pal.Bg, vt.AttrBold)
		x = mainC.text(x, y, mainC.w()-x, "  v0.4", pal.Muted, pal.Bg, 0)
		if mainC.w() >= 48 {
			x = mainC.text(x, y, mainC.w()-x, "  model ", pal.Muted, pal.Bg, 0)
			mainC.trunc(x, y, mainC.w()-x-1, p.model, pal.Cyan, pal.Bg, 0)
		}
		y++
		if mainC.h() >= 10 {
			mainC.hline(1, y, ruleW, '─', pal.Border, pal.Bg)
			y++
		}
	}

	// Bottom prompt height depends on inputStyle
	promptH := 1
	if p.inputStyle == 1 && mainC.h() >= 10 {
		promptH = 3 // bordered: ─ / prompt / ─
	} else if p.inputStyle == 0 && mainC.h() >= 9 {
		promptH = 2 // block: band + cwd/token meta line
	}
	if mainC.h()-y-promptH < 2 {
		promptH = 1
	}

	streamH := mainC.h() - y - promptH
	streamC := mainC.sub(0, y, mainC.w(), streamH)
	p.drawTranscript(streamC)

	promptC := mainC.sub(0, y+streamH, mainC.w(), promptH)
	p.drawPrompt(promptC)

	if showRail {
		c.vline(mainW, 0, c.h(), '│', pal.Border, pal.Bg)
		railC := c.sub(mainW+1, 0, c.w()-mainW-1, c.h())
		p.drawRail(railC)
	}
}

func (p *agentPage) drawTranscript(c canvas) {
	pal := c.palette()
	type row struct {
		prefix   string
		prefixFG vt.Color
		text     string
		fg       vt.Color
		attrs    vt.Attr
	}
	var rows []row
	textW := max(12, c.w()-6)

	if len(p.turns) == 0 && !p.working {
		rows = append(rows,
			row{prefix: "  ", text: "Fresh JSONL session ready.", fg: pal.Text, attrs: vt.AttrBold},
			row{prefix: "  ", text: "Press i or tab to prompt, or type /help for slash commands.", fg: pal.TextDim},
		)
	}

	for ti, turn := range p.turns {
		if ti > 0 {
			rows = append(rows, row{})
		}
		switch turn.role {
		case "user":
			wrapped := wrapLines(turn.text, textW)
			for i, l := range wrapped {
				pref := "  "
				if i == 0 {
					pref = "› "
				}
				rows = append(rows, row{prefix: pref, prefixFG: pal.Accent, text: l, fg: pal.Text, attrs: vt.AttrBold})
			}
		case "system":
			rows = append(rows, row{prefix: "◆ ", prefixFG: pal.Cyan, text: turn.text, fg: pal.Cyan, attrs: vt.AttrItalic})
		case "assistant":
			if p.showReason && turn.reasoning != "" {
				for i, l := range wrapLines(turn.reasoning, max(10, textW-2)) {
					pref := "  │ "
					if i == 0 {
						pref = "  ╭ "
					}
					rows = append(rows, row{prefix: pref, prefixFG: pal.Muted, text: l, fg: pal.Muted, attrs: vt.AttrItalic})
				}
			}
			if len(turn.tools) > 0 && p.toolDisplay != 3 {
				switch p.toolDisplay {
				case 0: // grouped tree
					rows = append(rows, row{prefix: "  ", text: fmt.Sprintf("Tools (%d)", len(turn.tools)), fg: pal.TextDim, attrs: vt.AttrBold})
					for i, tc := range turn.tools {
						branch := "  ├─ "
						if i == len(turn.tools)-1 {
							branch = "  └─ "
						}
						col := pal.Emerald
						if !tc.ok {
							col = pal.Rose
						}
						line := fmt.Sprintf("%s %s  (%s)", tc.name, tc.arg, tc.result)
						rows = append(rows, row{prefix: branch, prefixFG: col, text: line, fg: pal.TextDim})
					}
				case 1: // emoji
					for _, tc := range turn.tools {
						mark := "✓ "
						col := pal.Emerald
						if !tc.ok {
							mark = "⚡ "
							col = pal.Amber
						}
						line := fmt.Sprintf("%s %s · %s (%s)", tc.name, tc.arg, tc.result, tc.dur)
						rows = append(rows, row{prefix: "  " + mark, prefixFG: col, text: line, fg: pal.TextDim})
					}
				case 2: // minimal aggregated
					names := make([]string, 0, len(turn.tools))
					for _, tc := range turn.tools {
						names = append(names, tc.name)
					}
					rows = append(rows, row{
						prefix:   "  · ",
						prefixFG: pal.Amber,
						text:     fmt.Sprintf("%d tools: %s", len(turn.tools), strings.Join(names, ", ")),
						fg:       pal.Muted,
					})
				}
			}
			for _, l := range wrapLines(turn.text, textW) {
				rows = append(rows, row{prefix: "  ", text: l, fg: pal.Text})
			}
			if turn.tokensIn > 0 {
				meta := fmt.Sprintf("%s in · %s out", fmtTokens(turn.tokensIn), fmtTokens(turn.tokensOut))
				rows = append(rows, row{prefix: "  ", text: meta, fg: pal.Muted, attrs: vt.AttrDim})
			}
		}
	}

	if p.working {
		rows = append(rows, row{})
		rows = append(rows, row{prefix: "  ", text: "__LOADER__"})
	}
	if p.notice != "" {
		rows = append(rows, row{}, row{prefix: "● ", prefixFG: pal.Emerald, text: p.notice, fg: pal.Emerald})
	}

	// Scroll clamping
	maxScroll := max(0, len(rows)-c.h())
	if p.scroll > maxScroll {
		p.scroll = maxScroll
	}
	// Focus indicator on left margin when transcript has keyboard focus
	transcriptFocused := !p.focusInput
	for y := 0; y < c.h(); y++ {
		idx := p.scroll + y
		if transcriptFocused && y == 0 && c.w() >= 4 {
			c.cell(0, y, '▎', c.focusFG(), pal.Bg, vt.AttrBold)
		}
		if idx >= len(rows) {
			continue
		}
		rw := rows[idx]
		if rw.text == "__LOADER__" {
			drawAgentLoader(c, 2, y, c.w()-4, p.loaderStyle, p.workTicks, "Working on "+truncStr(p.pendingText, 24), pal.Bg)
			continue
		}
		x := 1
		if rw.prefix != "" {
			x = c.text(x, y, c.w()-x, rw.prefix, rw.prefixFG, pal.Bg, 0)
		}
		if rw.text != "" {
			c.trunc(x, y, c.w()-x-1, rw.text, rw.fg, pal.Bg, rw.attrs)
		}
	}
}

func (p *agentPage) drawPrompt(c canvas) {
	pal := c.palette()
	inT, outT := p.totalTokens()
	status := fmt.Sprintf("~/proj/bright  ·  %s in / %s out", fmtTokens(inT), fmtTokens(outT))

	switch p.inputStyle {
	case 0: // block: full-width tinted surface band
		bandBG := pal.Surface
		promptFG := pal.Accent
		if p.focusInput {
			bandBG = c.focusBG()
			promptFG = c.focusFG()
		}
		c.fillRect(1, 0, max(1, c.w()-2), 1, ' ', pal.Text, bandBG, 0)
		c.text(2, 0, 3, "› ", promptFG, bandBG, vt.AttrBold)
		drawInputField(c, 4, 0, max(1, c.w()-6), p.buf, "Ask Bright agent, /model, @file, !cmd…", p.focusInput, bandBG)
		if c.h() >= 2 {
			c.trunc(2, 1, c.w()-4, status, pal.Muted, pal.Bg, 0)
		}
	case 1: // bordered: ─ lines above and below
		lineFG := pal.Border
		promptFG := pal.Accent
		if p.focusInput {
			lineFG = c.focusBorder()
			promptFG = c.focusFG()
		}
		if c.h() >= 3 {
			c.hline(1, 0, c.w()-2, '─', lineFG, pal.Bg)
			c.text(2, 1, 3, "› ", promptFG, pal.Bg, vt.AttrBold)
			drawInputField(c, 4, 1, max(1, c.w()-6), p.buf, "Prompt (/compact, /new, !go test)…", p.focusInput, pal.Bg)
			c.hline(1, 2, c.w()-2, '─', lineFG, pal.Bg)
		} else {
			c.text(1, 0, 3, "› ", promptFG, pal.Bg, vt.AttrBold)
			drawInputField(c, 3, 0, max(1, c.w()-4), p.buf, "Prompt…", p.focusInput, pal.Bg)
		}
	default: // plain
		promptFG := pal.Emerald
		if p.focusInput {
			promptFG = c.focusFG()
		}
		c.text(1, 0, 3, "> ", promptFG, pal.Bg, vt.AttrBold)
		drawInputField(c, 3, 0, max(1, c.w()-4), p.buf, "Type a message…", p.focusInput, pal.Bg)
	}
}

func (p *agentPage) drawRail(c canvas) {
	pal := c.palette()
	y := 1
	c.trunc(1, y, c.w()-2, "HARNESS", pal.TextDim, pal.Bg, vt.AttrBold)
	y += 2

	kv := func(k, v string, col vt.Color) {
		if y >= c.h()-1 {
			return
		}
		c.trunc(1, y, 10, k, pal.Muted, pal.Bg, 0)
		c.trunc(11, y, c.w()-12, v, col, pal.Bg, 0)
		y++
	}
	kv("input", agentInputStyleName(p.inputStyle), pal.Cyan)
	kv("tools", agentToolStyleName(p.toolDisplay), pal.Amber)
	kv("loader", agentLoaderStyleName(p.loaderStyle), pal.Violet)
	reasonVal := "off"
	if p.showReason {
		reasonVal = "on"
	}
	kv("reason", reasonVal, pal.TextDim)

	y++
	if y < c.h()-3 {
		inT, outT := p.totalTokens()
		c.trunc(1, y, c.w()-2, "BUDGET", pal.TextDim, pal.Bg, vt.AttrBold)
		y++
		kv("tokens", fmtTokens(inT+outT)+" / 64k", pal.Text)
		ratio := float64(inT+outT) / 64000.0
		if y < c.h()-1 {
			c.drawBar(1, y, max(4, c.w()-3), ratio, pal.Cyan, pal.Border, pal.Bg)
			y += 2
		}
	}

	if y < c.h()-2 {
		c.trunc(1, y, c.w()-2, "SLASH", pal.TextDim, pal.Bg, vt.AttrBold)
		y++
		for _, sc := range []string{"/model", "/compact", "/session", "/new"} {
			if y >= c.h()-1 {
				break
			}
			c.trunc(1, y, c.w()-2, sc, pal.TextDim, pal.Bg, 0)
			y++
		}
	}
}

func drawAgentLoader(c canvas, x, y, w, style, tick int, label string, bg vt.Color) {
	pal := c.palette()
	switch style {
	case 0: // braille spinner
		frames := []rune{'⠋', '⠙', '⠹', '⠸', '⠼', '⠴', '⠦', '⠧', '⠇', '⠏'}
		ch := frames[tick%len(frames)]
		c.cell(x, y, ch, pal.Cyan, bg, vt.AttrBold)
		c.trunc(x+2, y, max(1, w-2), label, pal.TextDim, bg, 0)
	case 1: // gradient shimmer across label text
		runes := []rune(truncStr(label, w))
		n := len(runes)
		if n == 0 {
			return
		}
		cx := x
		peak := tick % (n + 6)
		for i, r := range runes {
			dist := i - peak
			if dist < 0 {
				dist = -dist
			}
			col := pal.Muted
			var attrs vt.Attr
			if dist == 0 {
				col = pal.Cyan
				attrs = vt.AttrBold
			} else if dist <= 2 {
				col = pal.Accent
			} else if dist <= 4 {
				col = pal.TextDim
			}
			rw := runewidth.RuneWidth(r)
			if cx+rw > x+w {
				break
			}
			c.cell(cx, y, r, col, bg, attrs)
			cx += max(1, rw)
		}
	default: // minimal trailing dots
		dots := []string{"·", "··", "···"}[tick%3]
		c.trunc(x, y, w, label+dots, pal.TextDim, bg, vt.AttrDim)
	}
}

func agentInputStyleName(i int) string {
	switch i {
	case 0:
		return "block"
	case 1:
		return "bordered"
	default:
		return "plain"
	}
}

func agentToolStyleName(i int) string {
	switch i {
	case 0:
		return "grouped"
	case 1:
		return "emoji"
	case 2:
		return "minimal"
	default:
		return "hidden"
	}
}

func agentLoaderStyleName(i int) string {
	switch i {
	case 0:
		return "spinner"
	case 1:
		return "gradient"
	default:
		return "minimal"
	}
}

func fmtTokens(n int) string {
	if n >= 1000 {
		return fmt.Sprintf("%.1fk", float64(n)/1000.0)
	}
	return fmt.Sprintf("%d", n)
}
