package tasks

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"

	"github.com/mattn/go-runewidth"
)

// piece is a part of a bar: words on one color. A chip has a label that may be a sign of a status.
type piece struct {
	words []declarative.Word
	fill  string
	gap   int // empty cells before it
	label string
	zone  render.HitZone // without its Rect
}

// bar is one line of pieces, such as tabs or a header, that is filled from the left. What finds no room is
// left out.
type bar struct {
	at, end, gap int
	pieces       []piece
	fits         bool // the last piece found room
}

func newBar(w int) *bar { return &bar{end: w} }

// room is what is left of the line.
func (b *bar) room() int { return b.end - b.at }

func (b *bar) skip(n int) *bar {
	n = max(0, n)
	b.at, b.gap = b.at+n, b.gap+n
	return b
}

func (b *bar) put(p piece) *bar {
	w := 0
	for _, word := range p.words {
		w += runewidth.StringWidth(word.Text)
	}
	if b.fits = w > 0 && w <= b.room(); b.fits {
		p.gap = b.gap
		b.pieces, b.at, b.gap = append(b.pieces, p), b.at+w, 0
	}
	return b
}

// words adds one piece. Words that have no room end with "…", and the ones after them are left out.
func (b *bar) words(all ...declarative.Word) *bar {
	var p piece
	left := b.room()
	for _, word := range all {
		if left <= 0 {
			break
		}
		if word.Text = strings.ReplaceAll(word.Text, "\t", " "); runewidth.StringWidth(word.Text) > left {
			word.Text = runewidth.Truncate(word.Text, left, "…")
		}
		left -= runewidth.StringWidth(word.Text)
		p.words = append(p.words, word)
	}
	return b.put(p)
}

func (b *bar) text(text, tone, weight string) *bar {
	return b.words(declarative.Word{Text: text, Tone: tone, Weight: weight})
}

// most is text in w cells at most, and cut is one that has no "…".
func (b *bar) most(w int, text, tone, weight string) *bar {
	if w = min(w, b.room()); w <= 0 {
		text = ""
	} else if runewidth.StringWidth(text) > w {
		text = runewidth.Truncate(text, w, "…")
	}
	return b.text(text, tone, weight)
}

func (b *bar) cut(text, tone, weight string) *bar {
	return b.text(runewidth.Truncate(text, max(0, b.room()), ""), tone, weight)
}

// chip adds a label on a color, or nothing when it does not fit. block has no empty cells around it.
func (b *bar) chip(label, tone, fill string) *bar { return b.block(" "+label+" ", tone, fill) }

func (b *bar) block(text, tone, fill string) *bar {
	return b.put(piece{words: []declarative.Word{{Text: text, Tone: tone, Bold: true}}, fill: fill, label: text})
}

// fill puts the last piece on a color.
func (b *bar) fill(tone string) *bar {
	if b.fits {
		b.pieces[len(b.pieces)-1].fill = tone
	}
	return b
}

// zone makes the last piece something to click on.
func (b *bar) zone(kind, id string, index int) *bar {
	if b.fits {
		b.pieces[len(b.pieces)-1].zone = render.HitZone{Scope: "page", Kind: kind, ID: id, Index: index}
	}
	return b
}

func (b *bar) parts() []piece { return b.pieces }

// used is how much of the line is filled, and to goes on at x.
func (b *bar) used() int     { return b.at }
func (b *bar) to(x int) *bar { return b.skip(x - b.at) }

// drawBar draws line on a color.
func (p *Page) drawBar(c page.Canvas, x, y, w int, ground string, line *bar, s page.Snapshot) {
	pieces := line.parts()
	lines := make([]declarative.Line, len(pieces))
	for i, part := range pieces {
		lines[i] = declarative.Line{Key: strconv.Itoa(i), Values: func() []value.Field {
			return []value.Field{declarative.Words("words", part.words...), declarative.Text("fill", part.fill), number("gap", part.gap)}
		}}
	}
	tell := func(_ string, at declarative.Place) { tellPiece(pieces[at.Line], at) }
	p.sheets["bar"].draw(c, render.Rect{X: x, Y: y, W: w, H: 1}, []value.Field{declarative.Text("ground", ground)}, lines, tell, s)
}

// tellPiece notes where one can click, and the signs of a status that have more than one word.
func tellPiece(p piece, at declarative.Place) {
	if p.zone.Kind != "" {
		p.zone.Rect = at.Rect
		at.Canvas.Screen.AddHit(p.zone)
	}
	if _, plain := domain.LookupExactStatusText(p.label); plain || p.label == "" {
		return
	}
	if spec, ok := domain.LookupIndicatorLabel(p.label); ok {
		at.Canvas.Screen.RecordIndicator(render.RenderedIndicator{
			Key: spec.Key, Label: spec.Label, Glyph: spec.Glyph, ColorToken: spec.ColorToken, Category: spec.Category, Meaning: spec.Meaning, BadgeRect: at.Rect,
		})
	}
}

// colorName is the tone that a view has for the color of a status or a record.
func colorName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	if spec, ok := domain.LookupStatusIndicator(name); ok && name != "" {
		name = spec.ColorToken
	}
	switch name {
	case "yellow":
		return "amber"
	case "green":
		return "emerald"
	case "red":
		return "crimson"
	case "purple", "accent":
		return "violet"
	case "fetched":
		return "cyan"
	case "amber", "orange", "gold", "emerald", "jade", "teal", "lime", "cyan", "sky", "rose", "crimson", "magenta", "orchid", "pink",
		"blue", "indigo", "violet", "plum", "slate", "zinc", "muted":
		return name
	}
	return "dim"
}

// statusChip and prioChip are the tone and the fill of what they are named for.
func statusChip(status string) (tone, fill string) {
	if status == "todo" {
		return "text", "surfaceHi"
	}
	return "bg", colorName(status)
}

func prioChip(prio string) (tone, fill string) {
	if prio == "p0" || prio == "p1" {
		return "bg", colorName(prio)
	}
	return colorName(prio), "surfaceHi"
}
