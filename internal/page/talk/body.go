package talk

import (
	"slices"
	"strings"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// Line is one line of an exchange. A dim line is not about the chosen topic; bright are the
// letters of a dim line that are.
type Line struct {
	text   string
	fg     vt.Color
	attr   vt.Attr
	md     *view.MarkdownLine // a line of the answer
	dim    bool
	marked bool
	bright []bool
	chips  []chip
}

type chip struct {
	text string
	fg   vt.Color
	bold bool
}

func (l Line) Marked() bool { return l.marked }

// Look is how to show an exchange: its topics, the chosen one, and where it was said.
type Look struct {
	Topics Topics
	Chosen string // a topic: its parts are bright and the rest is dim
	Within bool   // it stands below the name of the chosen topic, which it then does not repeat
	Where  string
	Now    time.Time
	Pills  refpill.Set        // shows the references and files in the answer
	Style  view.MarkdownStyle // how the answer is laid out
}

// Body lays out one exchange: who said it, its topics, the text, and the answer as Markdown.
func Body(ex Exchange, look Look, w int, pal render.Palette) []Line {
	who, col := "You", pal.Cyan
	if ex.From() != "" {
		who, col = "Not you: "+ex.From(), pal.Violet
	}
	who += agoText(ex.Turn().CreatedAt, look.Now)
	if look.Where != "" {
		who += "  ·  in " + look.Where
	}
	out := []Line{{text: who, fg: col, attr: vt.AttrBold}}
	if chips := look.chips(ex.Turn().ID, w, pal); len(chips) > 0 {
		out = append(out, Line{chips: chips})
	}
	parts, about := look.Topics.About(ex.Turn().ID, look.Chosen)
	about = about && look.Chosen != ""
	text, answer := domain.SaidText(ex.Turn()), strings.TrimSpace(domain.TurnText(ex.Turn(), "response"))
	out = append(out, said(text, about && !lost(text, answer, parts), parts, w, pal)...)
	out = append(out, Line{})
	status := ex.Turn().StringProp("status")
	head := "Agent"
	switch {
	case status == "working" || status == "running":
		head += "  ·  still working"
	case answer == "":
		head += "  ·  no answer recorded"
	}
	out = append(out, Line{text: head, fg: pal.Emerald, attr: vt.AttrBold})
	if earlier := ex.Turn().StringProp(domain.EarlierRepliesProp); earlier != "" {
		out = append(out, Line{text: earlier, fg: pal.Muted})
	}
	if answer != "" {
		out = append(out, look.answered(answer, about, parts, w, pal)...)
	}
	if note := ex.Turn().StringProp(domain.TextNoteProp); note != "" {
		out = append(out, Line{})
		for _, line := range render.Wrap("("+note+")", w) {
			out = append(out, Line{text: line, fg: pal.Muted})
		}
	}
	return out
}

// Laid keeps what Body made of each exchange, until it is about another load, look or width.
type Laid struct {
	of    laidFor
	lines map[string][]Line
}

type laidFor struct {
	load, w       int
	chosen, where string
	within        bool
	pal           render.Palette
}

// Body is Body, once for each exchange. load changes with the records, the topics and the names.
func (l *Laid) Body(ex Exchange, look Look, load, w int, pal render.Palette) []Line {
	if of := (laidFor{load, w, look.Chosen, look.Where, look.Within, pal}); l.lines == nil || of != l.of {
		l.of, l.lines = of, map[string][]Line{}
	}
	key := ex.Turn().ID + agoText(ex.Turn().CreatedAt, look.Now)
	if _, ok := l.lines[key]; !ok {
		l.lines[key] = Body(ex, look, w, pal)
	}
	return l.lines[key]
}

func (look Look) chips(turnID string, w int, pal render.Palette) []chip {
	var out []chip
	for _, link := range look.Topics.Of(turnID) {
		id := link.TopicID
		if look.Within && id == look.Chosen {
			continue
		}
		c := chip{text: look.Topics.Mark(id) + " " + runewidth.Truncate(look.Topics.Title(id), 30, "…"), fg: look.Topics.Color(id, pal)}
		if look.Chosen != "" {
			if c.bold = look.Topics.Within(id, look.Chosen); !c.bold {
				c.fg = pal.Muted
			}
		}
		out = append(out, c)
	}
	for used, i := 0, 0; i < len(out); i++ {
		room := w
		if i < len(out)-1 {
			room -= 4 // for the sign that there are more
		}
		if used += runewidth.StringWidth(out[i].text) + 3; used-3 > room && i > 0 {
			return append(out[:i], chip{text: "…", fg: pal.Muted})
		}
	}
	return out
}

// span is text[from:to].
type span struct{ from, to int }

func spansOf(text, in string, parts []domain.TopicPart) []span {
	var out []span
	for _, part := range parts {
		if part.In != in {
			continue
		}
		if from, to, ok := part.Find(text); ok {
			out = append(out, span{from, to})
		}
	}
	slices.SortFunc(out, func(a, b span) int { return a.from - b.from })
	return out
}

// lost reports whether the parts say nothing about the owner's text: those in it are not
// found any more, or there are only parts of the answer and none of them is found.
func lost(text, answer string, parts []domain.TopicPart) bool {
	if slices.ContainsFunc(parts, func(p domain.TopicPart) bool { return p.In == "prompt" }) {
		return len(spansOf(text, "prompt", parts)) == 0
	}
	return len(parts) > 0 && len(spansOf(answer, "response", parts)) == 0
}

// said is the text of the owner. With a chosen topic, only the words about it are bright.
func said(text string, about bool, parts []domain.TopicPart, w int, pal render.Palette) []Line {
	spans := spansOf(text, "prompt", parts)
	whole := !about || len(spans) == 0
	var on []bool // for each letter that is no space
	for i, r := range text {
		if !unicode.IsSpace(r) {
			on = append(on, slices.ContainsFunc(spans, func(s span) bool { return i >= s.from && i < s.to }))
		}
	}
	var out []Line
	at := 0
	for _, wrapped := range render.Wrap(text, w) {
		marked := about && whole && wrapped != ""
		var bright []bool
		if !whole {
			last := false
			for _, r := range wrapped {
				if !unicode.IsSpace(r) && at < len(on) {
					last = on[at]
					at++
				}
				bright = append(bright, last)
				marked = marked || last
			}
		}
		out = append(out, Line{text: wrapped, fg: pal.Text, dim: !whole, bright: bright, marked: marked})
	}
	return out
}

// answered is the answer. Its paragraphs about the chosen topic are bright. When it is not
// known which ones are, all of them stay bright, without a mark.
func (look Look) answered(text string, about bool, parts []domain.TopicPart, w int, pal render.Palette) []Line {
	draw := func(text string, dim, marked bool) []Line {
		var out []Line
		for _, line := range view.Written(look.Style, look.Pills, text, w, pal, pal.Text) {
			out = append(out, Line{text: line.Text, md: &line, dim: dim, marked: marked && strings.TrimSpace(line.Text) != ""})
		}
		return out
	}
	spans := paragraphs(text, spansOf(text, "response", parts))
	if !about || len(spans) == 0 {
		return draw(text, false, about && len(parts) == 0)
	}
	var out []Line
	add := func(text string, marked bool) {
		if text = strings.Trim(text, "\n"); strings.TrimSpace(text) == "" {
			return
		}
		if len(out) > 0 {
			out = append(out, Line{})
		}
		out = append(out, draw(text, !marked, marked)...)
	}
	at := 0
	for _, s := range spans {
		add(text[at:s.from], false)
		add(text[s.from:s.to], true)
		at = s.to
	}
	add(text[at:], false)
	return out
}

// paragraphs widens spans to whole paragraphs and joins those that touch. It gives none when
// one would cut a code block in two.
func paragraphs(text string, spans []span) []span {
	var out []span
	for _, s := range spans {
		if i := strings.LastIndex(text[:s.from], "\n\n"); i >= 0 {
			s.from = i + 2
		} else {
			s.from = 0
		}
		if i := strings.Index(text[s.to:], "\n\n"); i >= 0 {
			s.to += i
		} else {
			s.to = len(text)
		}
		if n := len(out); n > 0 && s.from <= out[n-1].to+2 {
			out[n-1].to = max(out[n-1].to, s.to)
			continue
		}
		out = append(out, s)
	}
	for _, s := range out {
		if strings.Count(text[:s.from], "```")%2 != 0 || strings.Count(text[s.from:s.to], "```")%2 != 0 {
			return nil
		}
	}
	return out
}

// Draw paints the line at x. The bar of a marked line stands left of it.
func (l Line) Draw(scr *render.Screen, x, y, w int, mark vt.Color, pal render.Palette) {
	if l.marked {
		scr.SetCell(x-1, y, vt.Cell{Rune: '▎', FG: mark, BG: pal.Bg, Width: 1})
	}
	switch {
	case l.chips != nil:
		at := x
		for _, c := range l.chips {
			attr := vt.Attr(0)
			if c.bold {
				attr = vt.AttrBold
			}
			at = scr.DrawText(at, y, x+w-at, c.text, c.fg, pal.Bg, attr) + 3
		}
	case l.md != nil:
		l.md.Draw(scr, x, y, w, pal.Bg, pal)
		if l.dim {
			for i := range w {
				cell := scr.CellAt(x+i, y)
				cell.FG = pal.Muted
				scr.SetCell(x+i, y, cell)
			}
		}
	case l.dim:
		at := x
		for i, r := range []rune(l.text) {
			fg := pal.Muted
			if l.bright[i] {
				fg = l.fg
			}
			at = scr.DrawText(at, y, x+w-at, string(r), fg, pal.Bg, l.attr)
		}
	default:
		scr.DrawText(x, y, w, l.text, l.fg, pal.Bg, l.attr)
	}
}
