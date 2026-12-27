package asks

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

func (p *Decisions) lines(rec domain.Record, s page.Snapshot) []line {
	return p.text(rec, s, p.side.layout().W, render.DefaultPalette(), 0)
}

// text is everything on the right side: what is asked and by whom, the options, the notes and
// the button. ready is how many answers of the group wait to be sent.
func (p *Decisions) text(rec domain.Record, s page.Snapshot, w int, pal render.Palette, ready int) []line {
	heading := func(text string) []line { return []line{{}, {text: text, fg: pal.Cyan, attr: vt.AttrBold}} }
	answer := p.answerOf(rec)

	about := wrapped(title(rec), w, pal.Text, vt.AttrBold)
	about = append(append(about, line{}), source(rec, s, w, pal)...)
	about = append(about, line{})
	switch details := strings.TrimSpace(rec.StringProp("details")); {
	case domain.AskKind(rec) == domain.AskOffScreen:
		about = append(about, wrapped("This line was read off the terminal. It only looked like a question.", w, pal.Muted, 0)...)
	case details != "":
		about = append(about, markdown(refpill.For(s).Show(details), w, pal)...)
	default:
		about = append(about, line{text: "The agent gave no explanation.", fg: pal.Muted})
	}
	out := inStop(stopText, about)

	opts, suggested := options(rec), strings.TrimSpace(rec.StringProp("recommended"))
	if len(opts) > 0 {
		head := "PICK ONE"
		if rec.BoolProp(domain.SeveralProp) {
			head = "PICK ONE OR MORE"
		}
		out = append(out, heading(head)...)
	}
	for i, opt := range opts {
		out = append(out, inStop(stopOption+strconv.Itoa(i), optionLines(rec, i, slices.Contains(answer.picked, opt), opt == suggested, w, pal))...)
	}
	if suggested != "" && !slices.Contains(opts, suggested) {
		out = append(out, line{})
		out = append(out, wrapped("Suggested: "+suggested, w, pal.Emerald, 0)...)
	}

	out = append(out, heading("YOUR NOTES")...)
	out = append(out, inStop(stopNotes, p.noteLines(rec, answer.notes, len(opts) > 0, w, pal))...)
	return append(out, line{}, p.sendLine(rec, ready, s, pal))
}

func optionLines(rec domain.Record, i int, picked, suggested bool, w int, pal render.Palette) []line {
	marks := [2]string{"( )", "(•)"}
	if rec.BoolProp(domain.SeveralProp) {
		marks = [2]string{"[ ]", "[x]"}
	}
	mark, fg, attr := marks[0], pal.Text, vt.Attr(0)
	if picked {
		mark, fg, attr = marks[1], pal.Focus, vt.AttrBold
	}
	head := fmt.Sprintf("%s %d  ", mark, i+1)
	const tail = "suggested"
	out := wrapped(options(rec)[i], w-len(head), fg, attr)
	for n := range out {
		if n == 0 {
			out[n].text = head + out[n].text
		} else {
			out[n].text = strings.Repeat(" ", len(head)) + out[n].text
		}
	}
	if !suggested {
		return out
	}
	if last := &out[len(out)-1]; runewidth.StringWidth(last.text)+2+len(tail) <= w {
		last.tail, last.tailFG = tail, pal.Emerald
	} else {
		out = append(out, line{text: strings.Repeat(" ", len(head)) + tail, fg: pal.Emerald, attr: vt.AttrBold})
	}
	return out
}

// noteLines is the field for the owner's own words.
func (p *Decisions) noteLines(rec domain.Record, notes string, hasOptions bool, w int, pal render.Palette) []line {
	var out []line
	if p.editing && p.noted.ID == rec.ID {
		text, row, col := render.WrapInput(p.editor.String(), p.editor.Cursor(), max(1, w-1))
		for i, t := range text {
			l := line{text: t, fg: pal.Text, box: true}
			if i == row {
				l.caret = col + 1
			}
			out = append(out, l)
		}
		return out
	}
	if strings.TrimSpace(notes) == "" {
		hint := "a to answer in your own words"
		if hasOptions {
			hint = "a to add a note, or to answer in your own words"
		}
		return []line{{text: hint, fg: pal.Muted, box: true}}
	}
	out = wrapped(notes, w, pal.Text, 0)
	for i := range out {
		out[i].box = true
	}
	return out
}

func (p *Decisions) sendLine(rec domain.Record, ready int, s page.Snapshot, pal render.Palette) line {
	l := line{stop: stopSend, text: "[ Send ]", fg: pal.Muted}
	switch _, mine := p.drafts[rec.ID]; {
	case ready > 1:
		l.text, l.fg, l.attr = fmt.Sprintf("[ Send %d answers ]", ready), pal.Emerald, vt.AttrBold
	case ready == 1 && mine:
		l.fg, l.attr = pal.Emerald, vt.AttrBold
	case ready == 1:
		l.text, l.fg, l.attr = "[ Send 1 answer ]", pal.Emerald, vt.AttrBold
	case !isOpen(rec):
		l.tail, l.tailFG = rec.StringProp("status")+" "+agoText(rec, s), pal.TextDim
	}
	if ready > 0 {
		l.tail, l.tailFG = "ctrl+s", pal.TextDim
	}
	return l
}

func agoText(rec domain.Record, s page.Snapshot) string {
	age := domain.AgeSince(rec.UpdatedAt, s.Now())
	if age == "" || age == "now" {
		return age
	}
	return age + " ago"
}

func (p *Decisions) Draw(c page.Canvas, s page.Snapshot) {
	r, pal, lay := c.Area, c.Palette, p.side.layout()
	if !lay.OK {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "Decisions needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	rows := p.load(s)
	x := c.Screen.DrawText(r.X+3, r.Y+lay.HeadY, r.W-4, "Decisions", pal.Text, pal.Bg, vt.AttrBold) + 2
	for _, v := range views {
		label := v.label
		if v.id == p.view {
			label += fmt.Sprintf(" (%d)", len(rows))
		}
		start := x
		x = c.Screen.DrawFilterChip(x, r.Y+lay.HeadY, r.X+r.W, label, v.id == p.view, pal)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: start, Y: r.Y + lay.HeadY, W: x - start - 1, H: 1}, Scope: "page", Kind: "view", ID: v.id})
	}
	headEnd := p.drawNewSign(c, x+1, s)
	e, ok := p.side.current(rows)
	if !ok {
		c.Screen.DrawTruncated(r.X+3, r.Y+lay.Top, r.W-5, strings.TrimSpace(p.nothing(s)+" "+p.collecting(s)), pal.Muted, pal.Bg, 0)
		c.Screen.DrawTruncated(r.X+3, r.Y+lay.FootY, r.W-5, "f next view", pal.Muted, pal.Bg, 0)
		return
	}
	if !lay.Single || !p.side.reading() {
		p.side.drawList(c, s, rows, s.Now(), func(e entry) look { return p.lookOf(e, s, pal) })
	}
	if !lay.Single || p.side.reading() {
		if !lay.Single {
			page.DrawRightDots(c.Screen, headEnd+2, r.X+r.W-2, r.Y+lay.HeadY, e.rec, pal.Bg, pal, s)
		}
		p.side.drawText(c, p.text(e.rec, s, lay.W, pal, p.draftsIn(e.group, rows)), p.stop)
	}
	foot := p.hint(e.rec)
	if note := p.collecting(s); note != "" {
		foot = note + " · " + foot
	}
	c.Screen.DrawTruncated(r.X+3, r.Y+lay.FootY, r.W-5, foot, pal.Muted, pal.Bg, 0)
}

// collecting says, in the view of what was read off the screen, that nothing new comes in.
func (p *Decisions) collecting(s page.Snapshot) string {
	if p.view != viewOffScreen {
		return ""
	}
	if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.ScreenQuestionsSetting}); ok && rec.BoolProp("value") {
		return ""
	}
	return "Collecting is off (setting: Collect Questions From the Screen)."
}

func (p *Decisions) lookOf(e entry, s page.Snapshot, pal render.Palette) look {
	if _, drafted := p.drafts[e.rec.ID]; drafted {
		return look{mark: "●", color: pal.Focus}
	}
	switch strings.ToLower(e.rec.StringProp("status")) {
	case "answered":
		return look{mark: "✓", color: pal.Emerald, dim: true}
	case "dismissed":
		return look{mark: "×", color: pal.Muted, dim: true}
	}
	if page.NewHere(e.rec, s) {
		return look{mark: "◆", color: newColor(pal), strong: true}
	}
	return look{mark: "?", color: pal.Orange}
}

func (p *Decisions) nothing(s page.Snapshot) string {
	switch {
	case s.Search() != "":
		return "No decision in this view has these words."
	case p.view == viewOpen:
		return "Nothing waits for you."
	case p.view == viewOffScreen:
		return "No line was read off a terminal."
	}
	return "Nothing here yet."
}

func (p *Decisions) hint(rec domain.Record) string {
	rest := " · v pane · t task · f view"
	switch {
	case p.editing:
		return "enter keep the note · shift+enter new line · ctrl+s send"
	case !p.side.reading():
		return "j/k decision · enter answer it · a note" + rest
	case p.stop == stopText:
		return "j/k ctrl+f ctrl+b scroll · enter options · esc list" + rest
	case len(options(rec)) > 0:
		n := min(9, len(options(rec)))
		return fmt.Sprintf("j/k move · enter or 1-%d pick · a note · ctrl+s send · tab next · esc list", n) + rest
	}
	return "a answer · ctrl+s send · tab next · esc list" + rest
}
