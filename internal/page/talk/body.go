package talk

import (
	"cmp"
	_ "embed"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"

	"github.com/mattn/go-runewidth"
)

//go:embed view.json
var lineViewSpec []byte

var (
	textField  = declarative.Text
	flagField  = declarative.Flag
	tonedField = declarative.Toned
)

// Line is one line of an exchange. A dim line is not about the chosen topic; bright are the
// letters of a dim line that are.
type Line struct {
	text     string
	fg       vt.Color
	fgTone   string
	attr     vt.Attr
	badge    string // distinct speaker pill drawn before text (e.g. " You ", " Agent ")
	pillTone string
	subBadge string // optional secondary pill (e.g. " start ", " update ", " end ")
	subTone  string
	indent   int // left indentation for prompt/response body lines
	md       *view.MarkdownLine
	dim      bool
	marked   bool
	bright   []bool
	chips    []chip
	hitKind  string // optional interactive HitZone kind (e.g. "accordion")
	hitID    string // optional interactive HitZone ID (e.g. turn ID)
}

type chip struct {
	text, tone string
	bold       bool
}

func (l Line) Marked() bool { return l.marked }

// Hit returns the optional interactive HitZone kind and ID attached to this line.
func (l Line) Hit() (kind, id string) { return l.hitKind, l.hitID }

func (l Line) hasText() bool { return l.text != "" }

func (l Line) withMarkedIndent(indent int) Line {
	l.indent = indent
	l.marked = true
	return l
}

func (l Line) withSubBadge(badge, tone string) Line {
	l.subBadge, l.subTone = badge, tone
	return l
}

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

const bodyIndent = 2

// Body lays out one exchange: who said it, its topics, the prompt as Markdown, and the answer as Markdown.
func Body(ex Exchange, look Look, w int, pal render.Palette) []Line {
	label, tone := "You", "cyan"
	if ex.From() != "" {
		label, tone = "Not you: "+ex.From(), "violet"
	}
	meta := agoText(ex.Turn().CreatedAt, look.Now)
	if look.Where != "" {
		meta += "  ·  in " + look.Where
	}
	_, continued := domain.StripContinuedPrefix(ex.Turn().StringProp("prompt"))
	isChild := continued || strings.TrimSpace(ex.Turn().StringProp(domain.TurnParentIDProp)) != ""
	phase := domain.TurnPhase(ex.Turn())
	phasePill, phaseTone := turnPhaseBadge(phase)
	youLine := Line{badge: " " + label + " ", pillTone: tone, text: meta, fgTone: "muted"}
	if phase == domain.TurnPhaseStart && !isChild {
		youLine = youLine.withSubBadge(phasePill, phaseTone)
	}
	out := []Line{youLine}
	if chips := look.chips(ex.Turn().ID, w); len(chips) > 0 {
		out = append(out, Line{chips: chips})
	}
	out = append(out, Line{})
	if isChild {
		idxMeta := ""
		if n := domain.TurnReplyIndex(ex.Turn()); n > 0 {
			idxMeta = fmt.Sprintf("  ·  update #%d", n)
		}
		out = append(out, Line{
			badge:    " CONTINUED ",
			pillTone: "amber",
			subBadge: phasePill,
			subTone:  phaseTone,
			text:     idxMeta,
			fgTone:   "muted",
		})
	}
	parts, about := look.Topics.About(ex.Turn().ID, look.Chosen)
	about = about && look.Chosen != ""
	text, answer := domain.SaidText(ex.Turn()), strings.TrimSpace(domain.TurnText(ex.Turn(), "response"))
	bodyW := max(12, w-bodyIndent)
	out = append(out, look.said(text, about && !lost(text, answer, parts), parts, bodyW, pal)...)
	out = append(out, Line{})
	status := ex.Turn().StringProp("status")
	agentMeta := ""
	switch marker := domain.CompletedCommand(ex.Turn()); {
	case status == "working" || status == "running":
		agentMeta = "  ·  still working"
	case marker != "":
		agentMeta = "  ·  " + marker
	case answer == "":
		agentMeta = "  ·  no answer recorded"
	}
	agentLine := Line{badge: " Agent ", pillTone: "emerald", text: agentMeta, fgTone: "muted"}
	if phasePill != "" {
		agentLine = agentLine.withSubBadge(phasePill, phaseTone)
	}
	out = append(out, agentLine)
	if earlier := ex.Turn().StringProp(domain.EarlierRepliesProp); earlier != "" {
		out = append(out, Line{text: earlier, fgTone: "muted", indent: bodyIndent})
	}
	if answer != "" {
		out = append(out, Line{})
		out = append(out, look.answered(answer, about, parts, bodyW, pal)...)
	}
	if note := ex.Turn().StringProp(domain.TextNoteProp); note != "" {
		out = append(out, Line{})
		for _, line := range render.Wrap("("+note+")", bodyW) {
			out = append(out, Line{text: line, fgTone: "muted", indent: bodyIndent})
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

func (look Look) chips(turnID string, w int) []chip {
	var out []chip
	for _, link := range look.Topics.Of(turnID) {
		id := link.TopicID
		if look.Within && id == look.Chosen {
			continue
		}
		c := chip{text: look.Topics.Mark(id) + " " + runewidth.Truncate(look.Topics.Title(id), 30, "…"), tone: cmp.Or(look.Topics.colorName(id), "teal")}
		if look.Chosen != "" {
			if c.bold = look.Topics.Within(id, look.Chosen); !c.bold {
				c.tone = "muted"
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
			return append(out[:i], chip{text: "…", tone: "muted"})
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

// said is the text of the owner, rendered with Markdown components when not split by per-word
// topic highlighting. With a chosen topic, only the words about it are bright.
func (look Look) said(text string, about bool, parts []domain.TopicPart, w int, pal render.Palette) []Line {
	spans := spansOf(text, "prompt", parts)
	if !about || len(spans) == 0 {
		var out []Line
		for _, line := range view.Written(look.Style, look.Pills, text, w, pal, pal.Text) {
			out = append(out, Line{text: line.Text, md: &line, marked: about && strings.TrimSpace(line.Text) != "", indent: bodyIndent})
		}
		return out
	}
	var on []bool // for each letter that is no space
	for i, r := range text {
		if !unicode.IsSpace(r) {
			on = append(on, slices.ContainsFunc(spans, func(s span) bool { return i >= s.from && i < s.to }))
		}
	}
	var out []Line
	at := 0
	for _, wrapped := range render.Wrap(text, w) {
		marked, last := false, false
		var bright []bool
		for _, r := range wrapped {
			if !unicode.IsSpace(r) && at < len(on) {
				last = on[at]
				at++
			}
			bright, marked = append(bright, last), marked || last
		}
		out = append(out, Line{text: wrapped, fg: pal.Text, fgTone: "text", dim: true, bright: bright, marked: marked, indent: bodyIndent})
	}
	return out
}

// answered is the answer. Its paragraphs about the chosen topic are bright. When it is not
// known which ones are, all of them stay bright, without a mark.
func (look Look) answered(text string, about bool, parts []domain.TopicPart, w int, pal render.Palette) []Line {
	draw := func(text string, dim, marked bool) []Line {
		var out []Line
		for _, line := range view.Written(look.Style, look.Pills, text, w, pal, pal.Text) {
			out = append(out, Line{text: line.Text, md: &line, dim: dim, marked: marked && strings.TrimSpace(line.Text) != "", indent: bodyIndent})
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

type lineRenderer struct {
	host     *declarative.Host
	line     Line
	bg, mark vt.Color
	pal      render.Palette
}

var linePool = sync.Pool{New: func() any {
	r := &lineRenderer{}
	r.host = declarative.New(declarative.Spec{
		View: lineViewSpec, Arrange: presenter.NewList, Stamp: func(page.Snapshot) string { return "line" },
		Read:     func(page.Snapshot) declarative.Reading { return declarative.Reading{Values: r.values} },
		Painters: map[string]declarative.Painter{"md": r.paintMD, "bright": r.paintBright},
	})
	r.host.Refresh(nil)
	return r
}}

func (r *lineRenderer) draw(scr *render.Screen, x, y, w int, l Line, bg, mark vt.Color, pal render.Palette) {
	r.line, r.bg, r.mark, r.pal = l, bg, mark, pal
	r.host.Draw(page.Canvas{Screen: scr, Area: render.Rect{X: x, Y: y, W: w, H: 1}, Palette: pal, Live: true}, nil)
	r.line = Line{}
}

func (r *lineRenderer) values() []value.Field            { return r.line.fields(r.bg, r.mark, r.pal) }
func (r *lineRenderer) paintMD(at declarative.Place)     { r.line.paintMD(at, r.bg, r.pal) }
func (r *lineRenderer) paintBright(at declarative.Place) { r.line.paintBright(at, r.bg, r.pal) }

// Draw paints the line at x on pal.Bg. The bar of a marked line stands immediately left of its text.
func (l Line) Draw(scr *render.Screen, x, y, w int, mark vt.Color, pal render.Palette) {
	l.DrawOn(scr, x, y, w, pal.Bg, mark, pal)
}

// DrawOn paints the line at x on an explicit background color using talk/view.json
// with canvas hooks for markdown and per-rune topic highlights.
func (l Line) DrawOn(scr *render.Screen, x, y, w int, bg, mark vt.Color, pal render.Palette) {
	if scr == nil || w <= 0 {
		return
	}
	if l.marked && l.indent <= 0 {
		scr.SetCell(x-1, y, vt.Cell{Rune: '▎', FG: mark, BG: bg, Width: 1})
	}
	r := linePool.Get().(*lineRenderer)
	r.draw(scr, x, y, w, l, bg, mark, pal)
	linePool.Put(r)
}

func (l Line) fields(bg, mark vt.Color, pal render.Palette) []value.Field {
	hasBadge, hasChips := l.badge != "", l.badge == "" && l.chips != nil
	isMD := !hasBadge && !hasChips && l.md != nil
	isBright := !hasBadge && !hasChips && !isMD && l.dim
	isPlain := !hasBadge && !hasChips && !isMD && !isBright

	markField := textField("mark", " ")
	if l.marked {
		markField = tonedField("mark", "▎", colorTone(mark, "cyan"))
	}
	var chipWords []declarative.Word
	for i, c := range l.chips {
		if i > 0 {
			chipWords = append(chipWords, declarative.Word{Text: "   ", Cut: true})
		}
		chipWords = append(chipWords, declarative.Word{Text: c.text, Tone: cmp.Or(c.tone, "teal"), Bold: c.bold, Cut: true})
	}
	return []value.Field{
		flagField("bgSurface", bg == pal.Surface && bg != pal.Bg),
		flagField("bgFocus", bg == pal.FocusBg && bg != pal.Bg),
		flagField("bgSurfaceHi", bg == pal.SurfaceHi && bg != pal.Bg),
		flagField("indented", l.indent > 0), {Name: "leadW", Value: value.IntOf(max(0, l.indent-1))}, markField,
		flagField("hasBadge", hasBadge), flagField("pillCyan", l.pillTone == "cyan"),
		flagField("pillViolet", l.pillTone == "violet"), flagField("pillEmerald", l.pillTone == "emerald"),
		flagField("pillAmber", l.pillTone == "amber"), flagField("pillTeal", l.pillTone == "teal"),
		textField("badge", l.badge),
		flagField("hasSubBadge", l.subBadge != ""),
		flagField("subCyan", l.subTone == "cyan"), flagField("subViolet", l.subTone == "violet"),
		flagField("subEmerald", l.subTone == "emerald"), flagField("subAmber", l.subTone == "amber"),
		flagField("subTeal", l.subTone == "teal"), flagField("subMuted", l.subTone == "muted"),
		textField("subBadge", l.subBadge),
		flagField("hasChips", hasChips), declarative.Words("chips", chipWords...),
		flagField("isMD", isMD), flagField("isBright", isBright), flagField("isPlain", isPlain),
		flagField("bold", l.attr&vt.AttrBold != 0), flagField("italic", l.attr&vt.AttrItalic != 0),
		tonedField("text", l.text, cmp.Or(l.fgTone, colorTone(l.fg, "text"))),
	}
}

func (l Line) paintMD(at declarative.Place, bg vt.Color, pal render.Palette) {
	if l.md == nil || at.Rect.W <= 0 {
		return
	}
	l.md.Draw(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, bg, pal)
	if l.dim {
		for i := range at.Rect.W {
			cell := at.Canvas.Screen.CellAt(at.Rect.X+i, at.Rect.Y)
			cell.FG = pal.Muted
			at.Canvas.Screen.SetCell(at.Rect.X+i, at.Rect.Y, cell)
		}
	}
}

func (l Line) paintBright(at declarative.Place, bg vt.Color, pal render.Palette) {
	if at.Rect.W <= 0 {
		return
	}
	x, end := at.Rect.X, at.Rect.X+at.Rect.W
	for i, ch := range []rune(l.text) {
		if x >= end {
			break
		}
		fg := pal.Muted
		if i < len(l.bright) && l.bright[i] {
			fg = l.fg
		}
		x = at.Canvas.Screen.DrawText(x, at.Rect.Y, end-x, string(ch), fg, bg, l.attr)
	}
}

func colorTone(c vt.Color, fallback string) string {
	if c == 0 {
		return fallback
	}
	if hex := value.FormatColor(value.Color(c)); hex != "" {
		return hex
	}
	return fallback
}
