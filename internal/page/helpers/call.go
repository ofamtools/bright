package helpers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

// allLines is more than any text has.
const allLines = 1 << 20

// textLine is one line of the open call. A title starts a section.
type textLine struct {
	title, note, label, text string
	bad                      bool
}

func section(title, note string, lines ...textLine) []textLine {
	return append([]textLine{{title: title, note: note}}, lines...)
}

func wrapped(text string, w, most int, bad bool) []textLine {
	lines := render.Wrap(text, w)
	cut := len(lines) - most
	if cut > 1 {
		lines = lines[:most]
	}
	var out []textLine
	for _, l := range lines {
		out = append(out, textLine{text: l, bad: bad})
	}
	if cut > 1 {
		out = append(out, textLine{label: fmt.Sprintf("%d more lines: o shows all", cut)})
	}
	return out
}

// readable turns a JSON answer into plain lines, and drops what is no text. All of the texts (o)
// show the answer as it came.
func (p *Page) readable(text string) string {
	if !p.whole {
		text = plainJSON(text)
	}
	text = strings.ReplaceAll(text, "\t", "  ")
	return strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, text)
}

func plainJSON(text string) string {
	inner := strings.TrimSpace(text)
	inner = strings.TrimPrefix(strings.TrimPrefix(inner, "```json"), "```")
	inner = strings.TrimSpace(strings.TrimSuffix(inner, "```"))
	var pretty bytes.Buffer
	if !strings.HasPrefix(inner, "{") || json.Indent(&pretty, []byte(inner), "", " ") != nil {
		return text
	}
	var out []string
	for line := range strings.Lines(pretty.String()) {
		value := strings.TrimSuffix(strings.TrimSpace(line), ",")
		if strings.Trim(value, "{}[]") == "" {
			continue
		}
		start := "- "
		if key, after, ok := strings.Cut(value, `": `); ok && strings.HasPrefix(key, `"`) {
			start, value = strings.TrimPrefix(key, `"`)+": ", after
		}
		var words string
		if json.Unmarshal([]byte(value), &words) == nil {
			value = words
		}
		out = append(out, start+strings.Trim(value, "{}[]"))
	}
	return strings.Join(out, "\n")
}

// noText says why there is no question or answer to read.
func (p *Page) noText() string {
	const setting = "setting “Helpers: Keep Texts for Days”"
	switch {
	case p.call.Kind == domain.AIMessageCheck:
		return "Mabuchii does not keep the text of a message that it checks, nor what the model said about it. It asks only whether the message is dangerous; the answer is hold, flag or fine."
	case p.call.TextState == domain.AITextRemoved:
		return fmt.Sprintf("Removed. Texts are kept for %d days (%s).", p.view.TextDays, setting)
	}
	return "Not kept, because of the " + setting + "."
}

func (p *Page) asked(w, most int) []textLine {
	if p.call.TextState != domain.AITextKept {
		return section("ASKED TO", "", wrapped(p.noText(), w, most, false)...)
	}
	return section("ASKED TO", "", wrapped(p.readable(p.call.Question), w, most, false)...)
}

func (p *Page) answered(w, most int) []textLine {
	c := p.call
	switch c.State {
	case domain.AIRunning:
		text := "Nothing yet. The answer comes in one piece."
		if c.StopAsked {
			text = "Stopping…"
		}
		return section("ANSWER", "", wrapped(text, w, most, false)...)
	case domain.AIStopped:
		return section("STOPPED", "", wrapped("You stopped it. It is not tried again.", w, most, false)...)
	}
	var out []textLine
	if c.Error != "" {
		out = append(section("WHAT WENT WRONG", "", wrapped(c.Error, w, 6, true)...), textLine{})
	}
	switch answer := p.readable(c.AnswerText()); {
	case answer != "":
		out = append(out, section("ANSWER", c.Result, wrapped(answer, w, most, false)...)...)
	case c.Result != "":
		out = append(out, section("RESULT", "", textLine{text: strings.ToUpper(c.Result[:1]) + c.Result[1:]})...)
	}
	return out
}

func (p *Page) limits() []textLine {
	lines := []textLine{{label: "Time", text: short(p.call.Deadline.Sub(p.call.StartedAt)) + ", then Mabuchii stops it"}}
	for _, use := range uses(p.call) {
		lines = append(lines, textLine{label: use[0], text: use[1]})
	}
	return section("LIMITS AND USE", "", lines...)
}

// uses is what a call used, as far as the program told.
func uses(c domain.AICall) (out [][2]string) {
	switch {
	case c.Tokens() > 0:
		out = append(out, [2]string{"Tokens", fmt.Sprintf("%s read, %s written", domain.TokenCount(c.TokensIn), domain.TokenCount(c.TokensOut))})
	case c.State == domain.AIRunning:
		out = append(out, [2]string{"Tokens", "known when it is done"})
	default:
		out = append(out, [2]string{"Tokens", "not told by the program"})
	}
	if price := c.PriceText(); price != "" {
		out = append(out, [2]string{"Price", strings.TrimPrefix(price, "price: ")})
	}
	return out
}

// all is every text of the call in one column.
func (p *Page) all(w int) []textLine {
	var out []textLine
	if p.call.Rules != "" {
		out = append(section("RULES", "", wrapped(p.readable(p.call.Rules), w, allLines, false)...), textLine{})
	}
	out = append(append(out, p.asked(w, allLines)...), textLine{})
	return append(out, p.answered(w, allLines)...)
}

func (p *Page) callLines() int { return max(1, p.h-headLines-3) }

// columns are what the open call shows: one or two columns.
func (p *Page) columns() [][]textLine {
	w := p.w - left - 3
	if p.whole {
		return [][]textLine{p.all(w)}
	}
	if p.w >= 110 {
		half, most := w/2-3, max(4, p.callLines()-2)
		return [][]textLine{p.asked(half, most), append(append(p.answered(half, max(4, most-6)), textLine{}), p.limits()...)}
	}
	most := max(3, (p.callLines()-10)/2)
	one := append(append(p.asked(w, most), textLine{}), p.answered(w, most)...)
	return [][]textLine{append(append(one, textLine{}), p.limits()...)}
}

// lastScroll is how far the texts can go up.
func (p *Page) lastScroll() int {
	if p.open == 0 || p.call.ID != p.open {
		return 0
	}
	longest := 0
	for _, column := range p.columns() {
		longest = max(longest, len(column))
	}
	return max(0, longest-p.callLines())
}

func (p *Page) callHints(s page.Snapshot) string {
	hk := func(cmd, fb string) string { return page.CommandKey(s, "helpers", cmd, 0, fb) }
	parts := make([]string, 0, 5)
	if p.call.State == domain.AIRunning {
		parts = append(parts, page.Hint("stop", hk("stop", "x")))
	}
	if p.lastScroll() > 0 {
		parts = append(parts, page.HintWith(" ", "scroll", page.MotionKey(s, "line", 1, "j"), page.MotionKey(s, "line", -1, "k")))
	}
	wholeLabel := "all of the texts"
	if p.whole {
		wholeLabel = "less"
	}
	parts = append(parts,
		page.Hint(wholeLabel, hk("whole", "o")),
		page.Hint("what it is about", hk("about", "a")),
		page.Hint("back", "esc"),
	)
	return page.JoinHints(parts...)
}

func (p *Page) readCall(s page.Snapshot) declarative.Reading {
	now, waiting := s.Now(), p.call.ID != p.open
	var lines []declarative.Line
	twoCols := false
	if !waiting {
		cols, rows := p.columns(), p.callLines()
		twoCols = len(cols) == 2
		count := rows
		if !twoCols {
			count = min(rows, max(0, len(cols[0])-p.scroll))
		}
		lines = make([]declarative.Line, count)
		for n := range count {
			idx := n + p.scroll
			var l, r textLine
			if idx < len(cols[0]) {
				l = cols[0][idx]
			}
			if twoCols && idx < len(cols[1]) {
				r = cols[1][idx]
			}
			lines[n] = declarative.Line{
				Key: strconv.Itoa(n),
				Values: func() []value.Field {
					out := textLineFields("l", l)
					if twoCols {
						out = append(out, textLineFields("r", r)...)
					}
					return out
				},
			}
		}
	}
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			call := p.call
			out := []value.Field{
				flagField("waiting", waiting), flagField("twoCols", twoCols),
				textField("waitText", strings.TrimSpace("Reading… "+p.err)),
				textField("hints", fit(p.callHints(s), max(0, p.w-6))),
			}
			if waiting {
				return out
			}
			_, col := signOf(call.State)
			about := fmt.Sprintf("For %s. Started by %s, %s.", call.About, call.StartedBy, call.StartedAt.Local().Format("Jan 2 15:04"))
			if call.Most > 0 {
				about += fmt.Sprintf(" Helper %d of %d.", call.Nth, call.Most)
			}
			return append(out, textField("callTitle", call.Title()), textField("callModel", modelOf(call)),
				tonedField("callStatus", howItWent(call, now), col), textField("callAbout", about))
		},
	}
}

func textLineFields(prefix string, l textLine) []value.Field {
	kind := "plain"
	switch {
	case l.title != "":
		kind = "title"
	case l.label != "" && l.text != "":
		kind = "kv"
	case l.label != "":
		kind = "label"
	case l.bad:
		kind = "bad"
	case l.text == "":
		kind = "empty"
	}
	return []value.Field{
		textField(prefix+"Kind", kind), textField(prefix+"Title", l.title),
		textField(prefix+"Note", l.note), textField(prefix+"Label", l.label), textField(prefix+"Text", l.text),
	}
}

func howItWent(c domain.AICall, now time.Time) string {
	took := short(c.Took(now))
	switch c.State {
	case domain.AIRunning:
		return "at work, " + took
	case domain.AIDone:
		return "done in " + took
	case domain.AIStopped:
		return "stopped after " + took
	case domain.AIFailed:
		return "failed after " + took
	}
	return "never finished"
}
