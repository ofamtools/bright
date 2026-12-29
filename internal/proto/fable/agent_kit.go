package fable

import (
	"strings"

	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type seg struct {
	s  string
	fg vt.Color
	a  vt.Attr
}

type row []seg

func (p pen) segs(x, y int, r row) int {
	for _, s := range r {
		x = p.putA(x, y, s.s, s.fg, s.a)
	}
	return x
}

// around draws rows scrolled so row at stays in view.
func (p pen) around(rows []row, at int) {
	top := clamp(at-p.h()/2, 0, max(len(rows)-p.h(), 0))
	for i := 0; i < p.h() && top+i < len(rows); i++ {
		p.segs(0, i, rows[top+i])
	}
}

// tail draws the last rows that fit, scrolled back by off, and returns the clamped off.
func (p pen) tail(rows []row, off int) int {
	off = clamp(off, 0, max(len(rows)-p.h(), 0))
	first := max(len(rows)-p.h()-off, 0)
	for i := 0; i < p.h() && first+i < len(rows); i++ {
		p.segs(0, i, rows[first+i])
	}
	return off
}

var agentLogo = []string{
	"██████╗ ██████╗ ██╗ ██████╗ ██╗  ██╗████████╗",
	"██╔══██╗██╔══██╗██║██╔════╝ ██║  ██║╚══██╔══╝",
	"██████╔╝██████╔╝██║██║  ███╗███████║   ██║",
	"██╔══██╗██╔══██╗██║██║   ██║██╔══██║   ██║",
	"██████╔╝██║  ██║██║╚██████╔╝██║  ██║   ██║",
	"╚═════╝ ╚═╝  ╚═╝╚═╝ ╚═════╝ ╚═╝  ╚═╝   ╚═╝",
}

var (
	agentInputStyles = []string{"block", "bordered", "plain"}
	agentToolModes   = []string{"grouped", "emoji", "minimal", "hidden"}
	agentLoaders     = []string{"spinner", "gradient", "minimal"}
	agentModels      = []string{"fable-5.2", "opus-5.5", "sonnet-5.5", "haiku-5.5", "sol-6.1", "astra-6.3"}
)

func agentBanner(c render.Palette, model string, logo bool, w int) []row {
	var out []row
	if logo && w >= 50 {
		for i, l := range agentLogo {
			out = append(out, row{{"  " + l, mix(c.Cyan, c.Violet, float64(i)/5), bold}})
		}
	} else {
		out = append(out, row{{"  bright agent", c.Text, bold}, {"  v0.4.0", c.Muted, 0}})
	}
	return append(out,
		row{{"  model  ", c.Muted, 0}, {model, c.Cyan, 0}, {"   /model to change", c.Muted, 0}},
		row{})
}

type toolCall struct {
	name, arg string
	ms        int
	out       []string
}

type turn struct {
	ask, reply    string
	calls         []toolCall
	inTok, outTok int
}

func agentTurns() []turn {
	return []turn{
		{ask: "why is pr-318-babysit red?",
			calls: []toolCall{
				{"pipeline.status", "name=pr-318-babysit", 200, []string{"ci watch  failed after 6m52s"}},
				{"shell", "gh pr checks 318", 1400, []string{"lint      fail  1m12s", "test      pass  4m03s", "archtest  pass  0m41s"}},
				{"file_read", "internal/daemon/server.go", 100, []string{"212 lines"}},
				{"grep", "handshakeTimeout", 200, []string{"server.go:88: conn, err := d.dial(handshakeTimeout)"}},
			},
			reply: "Only the optional lint check is red: server.go:88 shadows err inside the retry loop. Tests and archtest pass.\n\nI can push a one-line fix to lane/daemon-mux, or you can merge now since lint is not required.",
			inTok: 18400, outTok: 412},
		{ask: "fix it and rerun the pipeline",
			calls: []toolCall{
				{"file_edit", "internal/daemon/server.go", 100, []string{"- conn, err := d.dial(handshakeTimeout)", "+ conn, dialErr := d.dial(handshakeTimeout)"}},
				{"shell", "go vet ./internal/daemon/...", 2100, []string{"ok"}},
				{"shell", "git push origin lane/daemon-mux", 1800, []string{"a3433a8..4c1e9a2  lane/daemon-mux"}},
				{"pipeline.run", "name=pr-318-babysit", 300, []string{"run 57 started"}},
			},
			reply: "Pushed 4c1e9a2 to lane/daemon-mux and restarted pr-318-babysit. The ci watch stage is running; I will report when the checks settle.",
			inTok: 21900, outTok: 268},
		{ask: "what are the other lanes doing?",
			calls: []toolCall{
				{"lane.list", "status=running", 200, []string{"3 lanes"}},
				{"pane.snapshot", "pane=p-43", 300, []string{"backfill 812/1204 rows"}},
			},
			reply: "Three lanes are running. store-migrate is at 812 of 1,204 rows and should finish in about four minutes. keymap-audit is blocked on an archtest failure in form.go and needs you.",
			inTok: 9700, outTok: 190},
	}
}

// toolVerb groups tools into the actions the grouped display names.
func toolVerb(name string) string {
	switch name {
	case "file_read":
		return "Read"
	case "grep", "glob":
		return "Search"
	case "shell":
		return "Run"
	case "file_edit", "file_write":
		return "Edit"
	}
	return "Bright"
}

func toolColor(c render.Palette, name string) vt.Color {
	switch toolVerb(name) {
	case "Read", "Search":
		return c.Cyan
	case "Run":
		return c.Amber
	case "Edit":
		return c.Emerald
	}
	return c.Violet
}

func secs(ms int) string { return itoa(ms/1000) + "." + itoa(ms%1000/100) + "s" }

// toolView says how a list of calls is shown: done counts finished calls, the
// next one is in flight when busy; open is the call whose output is expanded.
type toolView struct {
	mode  int
	done  int
	busy  bool
	frame int
	open  int
	sel   int
	focus vt.Color
}

func (v toolView) rows(c render.Palette, calls []toolCall) []row {
	shown := min(v.done, len(calls))
	if v.busy && shown < len(calls) {
		shown++
	}
	calls = calls[:shown]
	inFlight := func(i int) bool { return v.busy && i == shown-1 && i >= v.done }
	var out []row
	switch agentToolModes[v.mode] {
	case "hidden":
	case "minimal":
		counts, order, total := map[string]int{}, []string{}, 0
		for i, t := range calls {
			if inFlight(i) {
				continue
			}
			verb := strings.ToLower(toolVerb(t.name))
			if counts[verb] == 0 {
				order = append(order, verb)
			}
			counts[verb]++
			total += t.ms
		}
		if len(order) == 0 {
			break
		}
		parts := make([]string, len(order))
		for i, verb := range order {
			parts[i] = verb + " ×" + itoa(counts[verb])
		}
		out = append(out, row{{"  " + strings.Join(parts, " · "), c.TextDim, 0}, {"  " + secs(total), c.Muted, 0}})
	case "emoji":
		for i, t := range calls {
			mark := v.selMark(i, c)
			out = append(out, row{mark, {"⚡ ", c.Amber, 0}, {t.name, toolColor(c, t.name), 0}, {" " + t.arg, c.TextDim, 0}})
			if inFlight(i) {
				continue
			}
			out = append(out, row{{"  ✓ ", c.Emerald, 0}, {t.name, c.TextDim, 0}, {" (" + secs(t.ms) + ")", c.Muted, 0}})
			out = append(out, v.output(c, i, t, "    ")...)
		}
	default:
		argW := 0
		for _, t := range calls {
			n := sw(t.arg)
			if toolVerb(t.name) == "Bright" {
				n += sw(t.name) + 1
			}
			argW = clamp(n, argW, 44)
		}
		for i, t := range calls {
			verb := toolVerb(t.name)
			if i == 0 || toolVerb(calls[i-1].name) != verb {
				out = append(out, row{{"  " + verb, toolColor(c, t.name), bold}})
			}
			last := i == len(calls)-1 || toolVerb(calls[i+1].name) != verb
			branch, stem := "├─ ", "│  "
			if last {
				branch, stem = "└─ ", "   "
			}
			r := row{v.selMark(i, c), {branch, c.Border, 0}}
			rest := argW
			if verb == "Bright" {
				r = append(r, seg{t.name + " ", c.TextDim, 0})
				rest -= sw(t.name) + 1
			}
			r = append(r, seg{fit(t.arg, max(rest, 1)), c.Text, 0})
			if inFlight(i) {
				r = append(r, seg{"  " + spinner(v.frame), c.Amber, 0})
			} else {
				r = append(r, seg{"  " + secs(t.ms), c.Muted, 0})
			}
			out = append(out, r)
			out = append(out, v.output(c, i, t, "  "+stem)...)
		}
	}
	return out
}

func (v toolView) selMark(i int, c render.Palette) seg {
	if i == v.sel {
		return seg{"› ", v.focus, bold}
	}
	return seg{"  ", c.Muted, 0}
}

func (v toolView) output(c render.Palette, i int, t toolCall, indent string) []row {
	if i != v.open {
		return nil
	}
	var out []row
	for _, l := range t.out {
		fg := c.TextDim
		switch {
		case strings.HasPrefix(l, "+ "):
			fg = c.Emerald
		case strings.HasPrefix(l, "- "), strings.Contains(l, "fail"):
			fg = c.Rose
		}
		out = append(out, row{{indent, c.Border, 0}, {l, fg, 0}})
	}
	return out
}

func proseRows(text string, w int, fg vt.Color) []row {
	var out []row
	for _, l := range wrap(text, w-4) {
		out = append(out, row{{"  " + l, fg, 0}})
	}
	return out
}

func usageRow(c render.Palette, t turn) row {
	return row{{"  " + tokens(t.inTok) + " in · " + tokens(t.outTok) + " out", c.Muted, 0}}
}

// agentInput draws the prompt in one of the three input styles on rows y..y+2.
func agentInput(p pen, y, style int, l *line, active bool, placeholder string) {
	c := p.c()
	prompt, fg := "› ", c.Accent
	if active {
		fg = p.focus()
	}
	q := p
	switch agentInputStyles[style] {
	case "block":
		q = p.panel(0, y, p.w(), 3, c.SurfaceHi)
		q.putA(1, 1, prompt, fg, bold)
		l.draw(q, 3, 1, q.w()-4, c.Text, active, placeholder)
		return
	case "bordered":
		p.rule(0, y, p.w(), c.Border)
		p.rule(0, y+2, p.w(), c.Border)
	default:
		prompt = "> "
	}
	q.putA(1, y+1, prompt, fg, bold)
	l.draw(q, 3, y+1, p.w()-4, c.Text, active, placeholder)
}

// loaderRow draws the loader text in one of the three animation styles.
func loaderRow(c render.Palette, style int, text string, frame int) row {
	switch agentLoaders[style] {
	case "gradient":
		r := row{{"  ", c.Muted, 0}}
		runes := []rune(text)
		for i, ch := range runes {
			d := (i - frame%(len(runes)+6) + len(runes) + 6) % (len(runes) + 6)
			t := 0.0
			if d < 4 {
				t = 1 - float64(d)/4
			}
			r = append(r, seg{string(ch), mix(c.Muted, c.Cyan, t), bold})
		}
		return r
	case "minimal":
		return row{{"  " + text, c.TextDim, 0}, {strings.Repeat("·", frame/3%4), c.TextDim, 0}}
	}
	return row{{"  " + spinner(frame) + " ", c.Cyan, 0}, {text, c.TextDim, 0}}
}
