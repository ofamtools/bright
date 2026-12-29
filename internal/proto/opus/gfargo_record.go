package opus

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// diffRow pairs an old and a new line; either may be missing.
type diffRow struct {
	oldNo int
	newNo int
	old   string
	new   string
}

type hunk struct {
	file    string
	where   string
	rows    []diffRow
	seen    bool
	comment string
}

// diffReview is a pull request read hunk by hunk, unified or side by side.
type diffReview struct {
	hunks    []hunk
	at       int
	split    int // 0 follows the width, 1 forces unified, 2 forces side by side
	text     scroll
	note     input
	noting   bool
	approved bool
	message  string
	bad      bool
}

func newDiffReview() proto.Component {
	return newComponent(proto.KindRecord, "Pull request diff",
		"Review #222 hunk by hunk. Mark each one read, leave a comment, then approve; it goes side by side at 120 columns.",
		&diffReview{note: newInput(""), hunks: []hunk{
			{file: "internal/signals/extractor.go", where: "func (e *Extractor) apply", rows: []diffRow{
				{88, 88, "case \"agent.done\":", "case \"agent.done\":"},
				{89, 0, "	e.setState(pane, StateIdle)", ""},
				{0, 89, "", "	if e.state(pane) != StateNeedsInput {"},
				{0, 90, "", "		e.setState(pane, StateIdle)"},
				{0, 91, "", "	}"},
				{90, 92, "case \"agent.needs_input\":", "case \"agent.needs_input\":"},
				{91, 93, "	e.setState(pane, StateNeedsInput)", "	e.setState(pane, StateNeedsInput)"},
			}},
			{file: "internal/signals/extractor.go", where: "func (e *Extractor) answered", rows: []diffRow{
				{140, 142, "// answered runs when the owner replies.", "// answered runs when the owner replies."},
				{141, 143, "func (e *Extractor) answered(pane int) {", "func (e *Extractor) answered(pane int) {"},
				{142, 144, "	e.setState(pane, StateIdle)", "	e.setState(pane, StateWorking)"},
				{143, 145, "}", "}"},
			}},
			{file: "internal/signals/extractor_test.go", where: "func TestQuestionSurvivesDone", rows: []diffRow{
				{61, 61, "}", "}"},
				{0, 62, "", ""},
				{0, 63, "", "func TestQuestionSurvivesDone(t *testing.T) {"},
				{0, 64, "", "	e := newExtractor(t)"},
				{0, 65, "", "	e.apply(1, \"agent.needs_input\")"},
				{0, 66, "", "	e.apply(1, \"agent.done\")"},
				{0, 67, "", "	if got := e.state(1); got != StateNeedsInput {"},
				{0, 68, "", "		t.Fatalf(\"state = %v, want needs input\", got)"},
				{0, 69, "", "	}"},
				{0, 70, "", "}"},
			}},
			{file: "docs/hooks.md", where: "Event order", rows: []diffRow{
				{24, 24, "Events arrive in order for one pane.", "Events arrive in order for one pane."},
				{25, 25, "`agent.done` always clears the state.", "`agent.done` clears the state unless a question is waiting."},
			}},
		}})
}

func (d *diffReview) read() int {
	n := 0
	for _, h := range d.hunks {
		if h.seen {
			n++
		}
	}
	return n
}

func (d *diffReview) hints() []proto.Hint {
	if d.noting {
		return keys("type", "comment", "enter", "save", "esc", "cancel")
	}
	out := keys("n/N", "hunk", "space", "mark read", "c", "comment", "s", "split or unified")
	if d.approved {
		return append(out, keys("u", "withdraw approval")...)
	}
	return append(out, keys("a", "approve")...)
}

func (d *diffReview) handle(k keymap.Key) bool {
	h := &d.hunks[d.at]
	if d.noting {
		switch k.Name {
		case "esc":
			d.noting = false
		case "enter":
			h.comment = strings.TrimSpace(d.note.value())
			d.noting = false
		default:
			return d.note.handle(k)
		}
		return true
	}
	d.message, d.bad = "", false
	switch k.Name {
	case "n", "]", "tab":
		d.step(1)
	case "N", "[", "backtab":
		d.step(-1)
	case "space":
		h.seen = !h.seen
		if h.seen && d.at < len(d.hunks)-1 {
			d.step(1)
		}
	case "c":
		d.noting = true
		d.note.set(h.comment)
	case "s":
		d.split = (d.split + 1) % 3
		d.message = []string{"follows the width", "always unified", "always side by side"}[d.split]
	case "a":
		if left := len(d.hunks) - d.read(); left > 0 {
			d.message, d.bad = fmt.Sprintf("%d of %d hunks are not marked read", left, len(d.hunks)), true
			return true
		}
		d.approved = true
	case "u":
		d.approved = false
	default:
		return d.text.move(k)
	}
	return true
}

func (d *diffReview) step(by int) {
	d.at = (d.at + by + len(d.hunks)) % len(d.hunks)
	d.text.reset()
}

func (d *diffReview) draw(c canvas, p render.Palette) {
	if tooSmall(c, 44, 12, p) {
		return
	}
	in := c.sub(1, 0, c.w()-2, c.h())
	state, tint := "in review", p.Blue
	if d.approved {
		state, tint = "✓ approved", p.Emerald
	}
	in.right(in.w(), 0, tx(state, tint))
	in.spans(0, 0, in.w()-14, tx("#222  ", p.Pink), bo("Keep a waiting question after the turn ends", p.Text))
	in.spans(0, 1, in.w(), tx("claude, pane 1", p.TextDim), tx("  ⋅  fix/needs-input → main", p.Muted), tx("  ⋅  4 checks passed", p.Muted))

	h := d.hunks[d.at]
	y := 3
	x := 0
	for i, other := range d.hunks {
		mark, fg := fmt.Sprint(i+1), p.TextDim
		if other.seen {
			mark, fg = "✓", p.Emerald
		}
		if i == d.at {
			in.wash(x, y, 3, 1, p.FocusBg)
		}
		in.text(x+1, y, mark, fg)
		x += 4
	}
	in.spans(x+1, y, in.w()-x-1, tx(fmt.Sprintf("%d of %d read", d.read(), len(d.hunks)), p.Muted))
	y += 2
	in.spans(0, y, in.w(), bo(h.file, p.Text), tx("   "+h.where, p.Muted))

	foot := 2
	if d.noting || h.comment != "" {
		foot = 5
	}
	body := in.sub(0, y+2, in.w(), in.h()-y-2-foot)
	side := d.split == 2 || (d.split == 0 && c.w() >= 120)
	if side && c.w() >= 80 {
		d.drawSplit(body, h, p)
	} else {
		d.drawUnified(body, h, p)
	}
	if foot == 5 {
		cy := in.h() - 4
		in.cell(0, cy, '▎', p.Amber, 0)
		in.cell(0, cy+1, '▎', p.Amber, 0)
		in.text(2, cy, "Your comment on this hunk", p.Muted)
		if d.noting {
			d.note.draw(in, 2, cy+1, in.w()-3, "What should change?", p)
		} else {
			in.put(2, cy+1, in.w()-3, h.comment, p.Text, 0)
		}
	}
	if d.message != "" {
		fg := p.TextDim
		if d.bad {
			fg = p.Amber
			d.message = strings.TrimPrefix(d.message, "! ")
			in.spans(0, in.h()-2, in.w(), tx("! ", p.Amber), tx(d.message, fg))
		} else {
			in.text(0, in.h()-2, d.message, fg)
		}
	}
	footer(c, c.h()-1, d.hints(), p)
}

func expand(s string) string { return strings.ReplaceAll(s, "\t", "  ") }

// changed returns the range of b that differs from a, for word highlighting.
func changed(a, b string) (from, to int) {
	ar, br := []rune(a), []rune(b)
	for from < len(ar) && from < len(br) && ar[from] == br[from] {
		from++
	}
	ae, be := len(ar), len(br)
	for ae > from && be > from && ar[ae-1] == br[be-1] {
		ae, be = ae-1, be-1
	}
	return from, be
}

// side writes one half of a diff row: number, sign, text and changed words.
func (d *diffReview) side(c canvas, no int, sign string, text, other string, fg, tint vt.Color, p render.Palette) {
	if no == 0 {
		return
	}
	if sign != " " {
		c.fill(mix(p.Bg, tint, 10))
	}
	c.right(4, 0, tx(fmt.Sprint(no), p.Muted))
	c.text(5, 0, sign, tint)
	text = expand(text)
	if sign == " " || other == "" {
		c.put(7, 0, c.w()-7, text, fg, 0)
		return
	}
	from, to := changed(expand(other), text)
	r := []rune(text)
	x := c.put(7, 0, c.w()-7, string(r[:from]), fg, 0)
	c.wash(x, 0, width(string(r[from:to])), 1, mix(p.Bg, tint, 32))
	x = c.put(x, 0, c.w()-x, string(r[from:to]), p.Text, 0)
	c.put(x, 0, c.w()-x, string(r[to:]), fg, 0)
}

func (d *diffReview) drawUnified(c canvas, h hunk, p render.Palette) {
	type half struct {
		no          int
		sign        string
		text, other string
	}
	var lines []half
	for _, r := range h.rows {
		switch {
		case r.old == r.new && r.oldNo > 0 && r.newNo > 0:
			lines = append(lines, half{r.newNo, " ", r.new, ""})
		default:
			if r.oldNo > 0 {
				lines = append(lines, half{r.oldNo, "-", r.old, r.new})
			}
			if r.newNo > 0 {
				lines = append(lines, half{r.newNo, "+", r.new, r.old})
			}
		}
	}
	from, to := d.text.window(len(lines), c.h())
	for y, l := range lines[from:to] {
		fg, tint := p.TextDim, p.Muted
		if l.sign == "-" {
			tint = p.Rose
		} else if l.sign == "+" {
			fg, tint = p.Text, p.Emerald
		}
		d.side(c.sub(0, y, c.w(), 1), l.no, l.sign, l.text, l.other, fg, tint, p)
	}
}

func (d *diffReview) drawSplit(c canvas, h hunk, p render.Palette) {
	half := (c.w() - 2) / 2
	from, to := d.text.window(len(h.rows), c.h())
	for y, r := range h.rows[from:to] {
		oldSign, newSign := "-", "+"
		if r.old == r.new && r.oldNo > 0 && r.newNo > 0 {
			oldSign, newSign = " ", " "
		}
		newFG := p.Text
		if newSign == " " {
			newFG = p.TextDim
		}
		d.side(c.sub(0, y, half, 1), r.oldNo, oldSign, r.old, r.new, p.TextDim, p.Rose, p)
		d.side(c.sub(half+2, y, half, 1), r.newNo, newSign, r.new, r.old, newFG, p.Emerald, p)
	}
}
