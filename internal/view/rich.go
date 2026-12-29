package view

import (
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// MarkdownSetting shows what people and agents write as Markdown. Off: the text as it is.
const MarkdownSetting = "ui.markdown_text"

// MarkdownComponentsSetting enables typed Markdown block components (tables, code blocks,
// callouts, checklists, lists, dividers, styled headings). Off: minimal plain Markdown layout.
const MarkdownComponentsSetting = "ui.markdown_components"

// MarkdownOn reports whether the setting MarkdownSetting is on.
func MarkdownOn(s interface{ Flag(string, bool) bool }) bool {
	return s == nil || s.Flag(MarkdownSetting, true)
}

// MarkdownComponentsOn reports whether typed Markdown block components are enabled.
func MarkdownComponentsOn(s interface{ Flag(string, bool) bool }) bool {
	return s == nil || s.Flag(MarkdownComponentsSetting, true)
}

// MarkdownStyle is how a text that somebody wrote is laid out.
type MarkdownStyle int

const (
	WithComponents MarkdownStyle = iota // Markdown with typed block components
	Minimal                             // Markdown without them: MarkdownComponentsSetting is off
	AsWritten                           // the text as it is
)

// StyleOf is how the settings want a text that somebody wrote.
func StyleOf(s interface{ Flag(string, bool) bool }) MarkdownStyle {
	return ReadingStyle(s, !MarkdownOn(s))
}

// ReadingStyle is how the settings want the text of a file. plain leaves it as it is.
func ReadingStyle(s interface{ Flag(string, bool) bool }, plain bool) MarkdownStyle {
	switch {
	case plain:
		return AsWritten
	case !MarkdownComponentsOn(s):
		return Minimal
	}
	return WithComponents
}

// RichLine is one line of a text that somebody wrote, laid out for the screen.
type RichLine struct{ line textLine }

// Rich lays out a text that somebody wrote in w columns: as Markdown, with its references and
// attached files as pills. Draw needs the same pills, so that one can be focused and clicked.
func Rich(s interface{ Flag(string, bool) bool }, pills refpill.Set, text string, w int) []RichLine {
	text = pills.Show(text)
	var out []RichLine
	if style := StyleOf(s); style != AsWritten {
		for _, line := range markdown(text, w, style) {
			out = append(out, RichLine{line})
		}
		return out
	}
	for _, line := range refpill.Carry(render.Wrap(text, w)) {
		out = append(out, RichLine{textLine{text: line}})
	}
	return out
}

// Text is what the line says, without its look.
func (l RichLine) Text() string { return l.line.text }

// Draw paints the line in w columns. look is that of its plain text. It returns the column
// after the line.
func (l RichLine) Draw(scr *render.Screen, x, y, w int, pills refpill.Set, look refpill.Look, pal render.Palette) int {
	if l.line.tone != "" {
		look.FG = paint(pal, l.line.tone)
	}
	if l.line.bold {
		look.Attrs |= vt.AttrBold
	}
	if l.line.italic {
		look.Attrs |= vt.AttrItalic
	}
	return drawPilled(l.line, scr, x, y, w, pills, look, pal)
}
