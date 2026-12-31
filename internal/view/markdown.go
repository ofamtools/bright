package view

import (
	"strings"

	"ofam.dev/mabuchii/internal/mdcomp"
	"ofam.dev/mabuchii/internal/mdcomp/parse"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// MarkdownLine is one line of a Markdown text laid out for the screen. Text is without the
// marks of bold, code and pills; Draw gives those parts their look.
type MarkdownLine struct {
	Text string
	FG   vt.Color
	Bold bool
	line textLine
}

// MarkdownPageLine is one laid-out Markdown line with page metadata (headings, checklists,
// links, rules, surface tinting) for custom pages.
type MarkdownPageLine struct {
	Text, Tone, Nav, CheckLabel, LinkURL      string
	Bold, Italic, Raised, Rule, Checked, More bool
	Depth, CheckAt                            int
	Rich                                      RichLine
}

// Markdown lays out a text in w columns as the record pages do. Plain text is in fg.
func Markdown(text string, w int, pal render.Palette, fg vt.Color, style MarkdownStyle) []MarkdownLine {
	return markdownLines(markdown(text, w, style), pal, fg)
}

// Written lays out a text that somebody wrote, with its references and files as pills: as
// Markdown, or as it is. StyleOf gives the style that the settings want.
func Written(style MarkdownStyle, pills refpill.Set, text string, w int, pal render.Palette, fg vt.Color) []MarkdownLine {
	text = pills.Show(text)
	if style != AsWritten {
		return Markdown(text, w, pal, fg, style)
	}
	var lines []textLine
	for _, line := range refpill.Carry(render.Wrap(text, w)) {
		lines = append(lines, textLine{text: line})
	}
	return markdownLines(lines, pal, fg)
}

// MarkdownPage lays out a Markdown document for a page surface using typed block components
// while preserving 0-based checklist line indices, heading anchors, links, and ref pills.
func MarkdownPage(s interface{ Flag(string, bool) bool }, pills refpill.Set, md string, w int) []MarkdownPageLine {
	style := StyleOf(s)
	if style == AsWritten {
		raw := strings.Split(strings.ReplaceAll(pills.Show(md), "\r\n", "\n"), "\n")
		var out []MarkdownPageLine
		for _, line := range raw {
			if strings.TrimSpace(line) == "" {
				out = append(out, MarkdownPageLine{CheckAt: -1})
				continue
			}
			for i, wl := range refpill.Carry(render.Wrap(line, max(8, w))) {
				tl := textLine{text: wl}
				out = append(out, MarkdownPageLine{
					Text: refpill.Unmarked(wl), LinkURL: mdcomp.FirstURL(line), CheckAt: -1, More: i > 0, Rich: RichLine{tl},
				})
			}
		}
		return out
	}
	lines := mdcomp.Render(md, mdcomp.Options{
		Width:      w,
		Simple:     style == Minimal,
		Transform:  pills.Show,
		Highlight:  highlightCode,
		FileRender: fileBlocksIn(style),
	})
	out := make([]MarkdownPageLine, len(lines))
	for i, l := range lines {
		tl := fromMDLine(l)
		out[i] = MarkdownPageLine{
			Text: refpill.Unmarked(l.Text), Tone: l.Tone, Nav: l.Nav, CheckLabel: l.CheckLabel, LinkURL: l.LinkURL,
			Bold: l.Bold, Italic: l.Italic, Raised: l.Raised, Rule: l.Rule, Checked: l.Checked, More: l.More,
			Depth: l.Depth, CheckAt: l.CheckAt, Rich: RichLine{tl},
		}
	}
	return out
}

// MarkdownCheck is a checkbox of a Markdown text: the 0-based line that it is on, and what it says.
type MarkdownCheck struct {
	Line  int
	Label string
	Done  bool
}

// MarkdownChecks lists the checkboxes that MarkdownPage shows of a text.
func MarkdownChecks(md string) []MarkdownCheck {
	var out []MarkdownCheck
	for _, it := range parse.Checks(md) {
		out = append(out, MarkdownCheck{Line: it.LineIdx, Label: it.Text, Done: it.Checked})
	}
	return out
}

func markdownLines(lines []textLine, pal render.Palette, fg vt.Color) []MarkdownLine {
	out := make([]MarkdownLine, len(lines))
	for i, l := range lines {
		out[i] = MarkdownLine{Text: refpill.Unmarked(l.text), FG: fg, Bold: l.bold, line: l}
		if l.tone != "" {
			out[i].FG = paint(pal, l.tone)
		}
	}
	return out
}

// Draw paints the line in w columns, with its bold and code parts and its pills. It returns
// the column after the line.
func (m MarkdownLine) Draw(scr *render.Screen, x, y, w int, bg vt.Color, pal render.Palette) int {
	var attrs vt.Attr
	if m.Bold {
		attrs |= vt.AttrBold
	}
	if m.line.italic {
		attrs |= vt.AttrItalic
	}
	return drawPilled(m.line, scr, x, y, w, refpill.Set{}, refpill.Look{FG: m.FG, BG: bg, Attrs: attrs}, pal)
}

// inlineSpan is a part of one line: plain, "bold", "italic", "code", or "link".
type inlineSpan struct {
	text, look, uri string
}

func inlineSpans(s string) []inlineSpan { return fromMDSpans(mdcomp.ParseInline(s)) }

// Unmarked is a Markdown text without the marks of bold, italic and code, for a preview.
func Unmarked(text string) string { return mdcomp.Unmarked(text) }

func plainText(spans []inlineSpan) string {
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(sp.text)
	}
	return b.String()
}

func fromMDSpans(spans []mdcomp.Span) []inlineSpan {
	if len(spans) == 0 {
		return nil
	}
	out := make([]inlineSpan, len(spans))
	for i, sp := range spans {
		out[i] = inlineSpan{text: sp.Text, look: sp.Look, uri: sp.URI}
	}
	return out
}

func toMDSpans(spans []inlineSpan) []mdcomp.Span {
	if len(spans) == 0 {
		return nil
	}
	out := make([]mdcomp.Span, len(spans))
	for i, sp := range spans {
		out[i] = mdcomp.Span{Text: sp.text, Look: sp.look, URI: sp.uri}
	}
	return out
}

func fromMDLine(l mdcomp.Line) textLine {
	return textLine{text: l.Text, tone: l.Tone, bold: l.Bold, italic: l.Italic, raised: l.Raised, spans: fromMDSpans(l.Spans)}
}

func fromMDLines(lines []mdcomp.Line) []textLine {
	out := make([]textLine, len(lines))
	for i, l := range lines {
		out[i] = fromMDLine(l)
	}
	return out
}

// highlightCode reuses Bright's 23-language syntax highlighter for fenced Markdown code blocks.
func highlightCode(langName, code string, w int) []mdcomp.Line {
	name := strings.ToLower(strings.TrimSpace(langName))
	if mapped, ok := formatNames[name]; ok {
		name = mapped
	}
	lang, ok := languages[name]
	if !ok {
		return nil
	}
	var out []mdcomp.Line
	until, look := "", ""
	for _, raw := range strings.Split(strings.TrimRight(code, "\n"), "\n") {
		clean := strings.ReplaceAll(strings.TrimRight(raw, " \t"), "\t", "    ")
		var spans []inlineSpan
		spans, until, look = lang.colour(clean, until, look)
		for _, row := range wrapSpans(spans, max(8, w)) {
			out = append(out, mdcomp.Line{Text: plainText(row), Spans: toMDSpans(row), CheckAt: -1})
		}
	}
	return out
}

// fileBlocksIn lays out the file blocks of a Markdown text in the style of that text.
func fileBlocksIn(style MarkdownStyle) func(raw string, w int) ([]mdcomp.Line, bool) {
	return func(raw string, w int) ([]mdcomp.Line, bool) {
		lines, ok := readFileBlock(raw, w, style)
		if !ok {
			return nil, false
		}
		out := make([]mdcomp.Line, len(lines))
		for i, l := range lines {
			out[i] = mdcomp.Line{Text: l.text, Tone: l.tone, Bold: l.bold, Italic: l.italic, Raised: l.raised, Spans: toMDSpans(l.spans), CheckAt: -1}
		}
		return out, true
	}
}

// drawLine paints the line: bold parts bold, code parts in the colour of code blocks.
func drawLine(l textLine, scr *render.Screen, x, y, w int, fg, bg vt.Color, attrs vt.Attr, pal render.Palette) {
	drawPilled(l, scr, x, y, w, refpill.Set{}, refpill.Look{FG: fg, BG: bg, Attrs: attrs}, pal)
}

func drawPilled(l textLine, scr *render.Screen, x, y, w int, pills refpill.Set, look refpill.Look, pal render.Palette) int {
	if l.raised && look.BG == pal.Bg && pal.Surface != pal.Bg {
		look.BG = pal.Surface
		scr.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', look.FG, look.BG, 0)
	}
	fg, attrs := look.FG, look.Attrs
	if len(l.spans) == 0 {
		return pills.Draw(scr, x, y, w, l.text, look, pal)
	}
	right := x + w
	for _, sp := range l.spans {
		if x >= right {
			break
		}
		spFG, spAttrs := fg, attrs
		switch sp.look {
		case "bold":
			spAttrs |= vt.AttrBold
		case "italic":
			spAttrs |= vt.AttrItalic
		case "bold-italic":
			spAttrs |= vt.AttrBold | vt.AttrItalic
		case "code":
			spFG = paint(pal, "emerald")
		case "link":
			spFG = paint(pal, "cyan")
			spAttrs |= vt.AttrUnderline
		case "":
		default: // syntax tokens and component accents use semantic tone names
			spFG = paint(pal, sp.look)
		}
		part := look
		part.FG, part.Attrs, part.Cut = spFG, spAttrs, false
		end := pills.Draw(scr, x, y, right-x, sp.text, part, pal)
		if sp.uri != "" && end > x {
			scr.SetLinkRange(x, end, y, vt.Link{URI: sp.uri})
		}
		x = end
	}
	return x
}
