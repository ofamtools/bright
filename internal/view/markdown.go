package view

import (
	"regexp"
	"strings"
	"unicode"

	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/vt"
)

// MarkdownLine is one line of a Markdown text laid out for the screen. Text is without the
// marks of bold, code and pills; Draw gives those parts their look.
type MarkdownLine struct {
	Text string
	FG   vt.Color
	Bold bool
	line textLine
}

// Markdown lays out a text in w columns as the record pages do. Plain text is in fg.
func Markdown(text string, w int, pal render.Palette, fg vt.Color) []MarkdownLine {
	return markdownLines(markdown(text, w), pal, fg)
}

// Written lays out a text that somebody wrote, with its references and files as pills: as
// Markdown, or with asMarkdown off (see MarkdownOn) as it is.
func Written(asMarkdown bool, pills refpill.Set, text string, w int, pal render.Palette, fg vt.Color) []MarkdownLine {
	text = pills.Show(text)
	if asMarkdown {
		return Markdown(text, w, pal, fg)
	}
	var lines []textLine
	for _, line := range refpill.Carry(render.Wrap(text, w)) {
		lines = append(lines, textLine{text: line})
	}
	return markdownLines(lines, pal, fg)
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
		attrs = vt.AttrBold
	}
	return drawPilled(m.line, scr, x, y, w, refpill.Set{}, refpill.Look{FG: m.FG, BG: bg, Attrs: attrs}, pal)
}

// inlineSpan is a part of one line: plain, "bold", "italic", "code", or "link".
type inlineSpan struct {
	text, look, uri string
}

var inlineMark = regexp.MustCompile(
	"\\*\\*([^*\n]+)\\*\\*" +
		"|`([^`\n]+)`" +
		"|\\[([^\\]\n]+)\\]\\(((?:https?|file)://[^\\s)]+)\\)" +
		"|((?:https?|file)://[^\\s<>()\\[\\]\"'`|]+)" +
		"|\\*([^\\s*](?:[^*\n]*[^\\s*])?)\\*",
)

func letterAt(s string, i int) bool {
	return i >= 0 && i < len(s) && (s[i] == '_' || unicode.IsLetter(rune(s[i])) || unicode.IsDigit(rune(s[i])))
}

// inlineSpans splits a line at its **bold**, *italic*, `code`, [label](url), and bare URL parts.
func inlineSpans(s string) []inlineSpan {
	var out []inlineSpan
	pos := 0
	for _, m := range inlineMark.FindAllStringSubmatchIndex(s, -1) {
		if m[12] >= 0 && (letterAt(s, m[0]-1) || letterAt(s, m[1])) {
			continue // a sum like 2*3*4, not a mark
		}
		if m[0] > pos {
			out = append(out, inlineSpan{text: s[pos:m[0]]})
		}
		switch {
		case m[2] >= 0:
			out = append(out, inlineSpan{text: s[m[2]:m[3]], look: "bold"})
		case m[4] >= 0:
			out = append(out, inlineSpan{text: s[m[4]:m[5]], look: "code"})
		case m[6] >= 0:
			out = append(out, inlineSpan{text: s[m[6]:m[7]], look: "link", uri: s[m[8]:m[9]]})
		case m[10] >= 0:
			raw := s[m[10]:m[11]]
			url := strings.TrimRight(raw, ".,;:!?*_")
			out = append(out, inlineSpan{text: url, look: "link", uri: url})
			if tail := raw[len(url):]; tail != "" {
				out = append(out, inlineSpan{text: tail})
			}
		case m[12] >= 0:
			out = append(out, inlineSpan{text: s[m[12]:m[13]], look: "italic"})
		}
		pos = m[1]
	}
	if pos < len(s) {
		out = append(out, inlineSpan{text: s[pos:]})
	}
	return out
}

// Unmarked is a Markdown text without the marks of bold, italic and code, for a preview.
func Unmarked(text string) string { return plainText(inlineSpans(text)) }

func plainText(spans []inlineSpan) string {
	var b strings.Builder
	for _, sp := range spans {
		b.WriteString(sp.text)
	}
	return b.String()
}

// spreadSpans gives each wrapped line the spans of its own letters. Wrapping only drops or
// adds spaces, so the letters of the lines follow those of the spans in order.
func spreadSpans(spans []inlineSpan, lines []string) [][]inlineSpan {
	type tag struct{ look, uri string }
	var src []rune
	var tags []tag
	for _, sp := range spans {
		for _, r := range sp.text {
			src, tags = append(src, r), append(tags, tag{sp.look, sp.uri})
		}
	}
	out := make([][]inlineSpan, len(lines))
	at := 0
	for i, line := range lines {
		for _, r := range line {
			var t tag
			if unicode.IsSpace(r) {
				if at < len(src) && unicode.IsSpace(src[at]) {
					t = tags[at] // a space inside a part keeps its look
				}
				for at < len(src) && unicode.IsSpace(src[at]) {
					at++
				}
			} else {
				for at < len(src) && src[at] != r {
					at++
				}
				if at < len(src) {
					t = tags[at]
					at++
				}
			}
			if n := len(out[i]); n > 0 && out[i][n-1].look == t.look && out[i][n-1].uri == t.uri {
				out[i][n-1].text += string(r)
			} else {
				out[i] = append(out[i], inlineSpan{text: string(r), look: t.look, uri: t.uri})
			}
		}
	}
	return out
}

// carryPills goes on with a pill on the next line when it is wrapped, as refpill.Carry does for
// lines without spans.
func carryPills(lines [][]inlineSpan) [][]inlineSpan {
	var texts []string
	for _, spans := range lines {
		for _, sp := range spans {
			texts = append(texts, sp.text)
		}
	}
	texts = refpill.Carry(texts)
	for _, spans := range lines {
		for i := range spans {
			spans[i].text, texts = texts[0], texts[1:]
		}
	}
	return lines
}

// drawLine paints the line: bold parts bold, code parts in the colour of code blocks.
func drawLine(l textLine, scr *render.Screen, x, y, w int, fg, bg vt.Color, attrs vt.Attr, pal render.Palette) {
	drawPilled(l, scr, x, y, w, refpill.Set{}, refpill.Look{FG: fg, BG: bg, Attrs: attrs}, pal)
}

func drawPilled(l textLine, scr *render.Screen, x, y, w int, pills refpill.Set, look refpill.Look, pal render.Palette) int {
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
		case "code":
			spFG = paint(pal, "emerald")
		case "link":
			spFG = paint(pal, "cyan")
			spAttrs |= vt.AttrUnderline
		case "":
		default: // the parts of a file have the name of their colour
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

// tables lays out each Markdown table in lines as columns: no pipes, no rule under the
// head, every column as wide as its widest value. Lines inside a code block are kept.
// Only the rows of a table have spans, and of their looks only the links are kept.
func tables(lines []string) []textLine {
	out := make([]textLine, 0, len(lines))
	code := false
	for i := 0; i < len(lines); i++ {
		trim := strings.TrimSpace(lines[i])
		if strings.HasPrefix(trim, "```") {
			code = !code
		}
		if code || !strings.HasPrefix(trim, "|") {
			out = append(out, textLine{text: lines[i]})
			continue
		}
		var rows [][][]inlineSpan
		var widths []int
		head := -1
		for ; i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|"); i++ {
			body := strings.Trim(strings.TrimSpace(lines[i]), "|")
			if strings.Trim(body, "-:| ") == "" {
				head = len(rows) - 1 // the rule: what is above it is the head
				continue
			}
			var cells [][]inlineSpan
			for c, cell := range strings.Split(body, "|") {
				cells = append(cells, inlineSpans(strings.TrimSpace(cell)))
				if c == len(widths) {
					widths = append(widths, 0)
				}
				widths[c] = max(widths[c], render.StringWidth(plainText(cells[c])))
			}
			rows = append(rows, cells)
		}
		i--
		for r, cells := range rows {
			row := textLine{bold: r == head}
			for c, cell := range cells {
				for _, sp := range cell {
					if sp.uri == "" {
						sp.look = ""
					}
					row.spans = append(row.spans, sp)
				}
				if c < len(cells)-1 {
					gap := widths[c] - render.StringWidth(plainText(cell)) + 2
					row.spans = append(row.spans, inlineSpan{text: strings.Repeat(" ", gap)})
				}
			}
			row.text = plainText(row.spans)
			out = append(out, row)
		}
	}
	return out
}
