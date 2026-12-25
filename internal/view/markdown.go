package view

import (
	"bright/internal/render"
	"bright/internal/vt"
)

// MarkdownLine is one line of a Markdown text laid out for the screen.
type MarkdownLine struct {
	Text string
	FG   vt.Color
	Bold bool
}

// Markdown lays out a text in w columns as the record pages do. Plain text is in fg.
func Markdown(text string, w int, pal render.Palette, fg vt.Color) []MarkdownLine {
	lines := markdown(text, w)
	out := make([]MarkdownLine, len(lines))
	for i, l := range lines {
		out[i] = MarkdownLine{Text: l.text, FG: fg, Bold: l.bold}
		if l.tone != "" {
			out[i].FG = paint(pal, l.tone)
		}
	}
	return out
}
