// Package mdcomp renders typed Markdown block components into styled terminal lines,
// reusing Mabuchii's grid column fitting, refpill carrying, and syntax highlighting.
package mdcomp

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	parse "ofam.dev/o-tui/markdown"
)

type (
	BlockKind = parse.BlockKind
	Align     = parse.Align
	Span      = parse.Span
	Block     = parse.Block
	Heading   = parse.Heading
	Table     = parse.Table
	CodeBlock = parse.CodeBlock
	Callout   = parse.Callout
	Checklist = parse.Checklist
	List      = parse.List
)

var (
	Parse       = parse.Parse
	ParseInline = parse.Inline
	PlainText   = parse.PlainText
	Unmarked    = parse.Unmarked
	FirstURL    = parse.FirstURL
)

// Line is one laid-out screen line emitted by a component renderer.
type Line struct {
	Text, Tone, Nav, CheckLabel, LinkURL      string
	Bold, Italic, Raised, Rule, Checked, More bool
	Depth, CheckAt                            int
	Spans                                     []Span
}

// Options configures Markdown component layout.
type Options struct {
	Width, Limit  int
	Tight, Simple bool
	Transform     func(string) string
	Highlight     func(lang, code string, width int) []Line
	FileRender    func(raw string, width int) ([]Line, bool)
}

var (
	headingTones = [...]string{"", "amber", "accent", "cyan"}
	bullets      = [...]string{"•", "◦", "▪"}
	callouts     = map[string][2]string{
		"NOTE": {"cyan", "Note"}, "TIP": {"emerald", "Tip"},
		"IMPORTANT": {"violet", "Important"}, "WARNING": {"amber", "Warning"}, "CAUTION": {"rose", "Caution"},
	}
)

// Render parses md and lays out every block component according to opts.
func Render(md string, opts Options) []Line {
	w := max(opts.Width, 8)
	if opts.Simple {
		return renderSimple(md, w, opts)
	}
	return RenderBlocks(parse.Parse(md), opts)
}

// RenderBlocks lays out parsed Markdown block components into screen lines.
func RenderBlocks(blocks []Block, opts Options) []Line {
	w := max(opts.Width, 8)
	var out []Line
	for _, blk := range blocks {
		if opts.Limit > 0 && len(out) > opts.Limit {
			break
		}
		var lines []Line
		switch b := blk.(type) {
		case parse.Blank:
			if !opts.Tight {
				lines = []Line{{CheckAt: -1}}
			}
		case Heading:
			if b.Level <= 2 && len(out) > 0 && out[len(out)-1].Text != "" && !opts.Tight {
				out = append(out, Line{CheckAt: -1})
			}
			lines = renderHeading(b, w, opts.Transform)
		case Table:
			lines = renderTable(b, w, opts.Transform)
		case CodeBlock:
			lines = renderCodeBlock(b, w, opts)
		case Callout:
			lines = renderCallout(b, w, opts.Transform)
		case parse.Blockquote:
			lines = renderBlockquote(b, w, opts.Transform)
		case Checklist:
			lines = renderChecklist(b, w, opts.Transform)
		case List:
			lines = renderList(b, w, opts.Transform)
		case parse.Divider:
			lines = []Line{{Text: strings.Repeat("─", w), Tone: "border", Rule: true, CheckAt: -1}}
		case parse.FileBlock:
			if opts.FileRender != nil {
				if fl, ok := opts.FileRender(b.Raw, w); ok {
					lines = fl
					break
				}
			}
			lines = renderParagraph(parse.Paragraph{Lines: strings.Split(b.Raw, "\n")}, w, opts.Transform)
		case XMLBlock:
			lines = renderXMLBlock(b, w, opts)
		case parse.Paragraph:
			lines = renderParagraph(b, w, opts.Transform)
		}
		if opts.Tight {
			for _, l := range lines {
				if strings.TrimSpace(l.Text) != "" || l.Rule {
					out = append(out, l)
				}
			}
		} else {
			out = append(out, lines...)
		}
	}
	return out
}

func renderHeading(h Heading, w int, transform func(string) string) []Line {
	tone := ""
	if h.Level >= 1 && h.Level < len(headingTones) {
		tone = headingTones[h.Level]
	}
	lines := wrapStyled(parse.Inline(apply(h.Text, transform)), w, "", "", "", tone, true, false, false, parse.FirstURL(h.Text))
	if len(lines) > 0 {
		lines[0].Nav, lines[0].Depth = strings.TrimSpace(refpill.Unmarked(parse.PlainText(h.Spans))), max(0, h.Level-1)
	}
	return lines
}

func renderCodeBlock(c CodeBlock, w int, opts Options) []Line {
	var out []Line
	if !opts.Tight {
		out = append(out, Line{Text: "── " + cmp.Or(c.Lang, "code") + " ──", Tone: "cyan", Bold: true, Raised: true, CheckAt: -1})
	}
	bodyW := max(8, w-2)
	if opts.Highlight != nil && len(c.Lines) > 0 {
		if hl := opts.Highlight(c.Lang, strings.Join(c.Lines, "\n"), bodyW); len(hl) > 0 {
			for _, l := range hl {
				l.Text, l.Raised, l.CheckAt = "  "+l.Text, true, -1
				if len(l.Spans) > 0 {
					l.Spans = append([]Span{{Text: "  "}}, l.Spans...)
				}
				out = append(out, l)
			}
			return out
		}
	}
	for _, raw := range c.Lines {
		clean := strings.ReplaceAll(strings.TrimRight(raw, " \t"), "\t", "    ")
		wrapped, _, _ := render.WrapCells(clean, 0, bodyW)
		for _, wl := range wrapped {
			out = append(out, Line{Text: "  " + wl, Tone: "emerald", Raised: true, CheckAt: -1})
		}
	}
	return out
}

func renderCallout(c Callout, w int, transform func(string) string) []Line {
	st := callouts[c.CalloutKind]
	tone, title := cmp.Or(st[0], "cyan"), cmp.Or(c.Title, st[1], "Note")
	head := Line{
		Text: "▌ " + title, Tone: tone, Bold: true, Raised: true, CheckAt: -1,
		Spans: []Span{{Text: "▌ ", Look: tone}, {Text: title, Look: tone}},
	}
	return append([]Line{head}, renderBarBlock("▌", tone, "", false, true, c.Lines, w, transform)...)
}

func renderBlockquote(q parse.Blockquote, w int, transform func(string) string) []Line {
	return renderBarBlock("│", "muted", "muted", true, false, q.Lines, w, transform)
}

func renderBarBlock(bar, barTone, textTone string, italic, raised bool, lines []string, w int, transform func(string) string) []Line {
	var out []Line
	for _, raw := range lines {
		if strings.TrimSpace(raw) == "" {
			out = append(out, Line{Text: bar, Tone: barTone, Italic: italic, Raised: raised, Spans: []Span{{Text: bar, Look: barTone}}, CheckAt: -1})
			continue
		}
		out = append(out, wrapStyled(parse.Inline(apply(raw, transform)), w, bar+" ", bar+" ", barTone, textTone, false, italic, raised, parse.FirstURL(raw))...)
	}
	return out
}

func renderChecklist(c Checklist, w int, transform func(string) string) []Line {
	var out []Line
	for _, it := range c.Items {
		glyph, gTone, tTone := "○ ", "muted", ""
		if it.Checked {
			glyph, gTone, tTone = "✓ ", "emerald", "emerald"
		}
		first := strings.Repeat("  ", min(it.Indent, 4)+1) + glyph
		cont := strings.Repeat(" ", render.StringWidth(first))
		lines := wrapStyled(parse.Inline(apply(it.Text, transform)), w, first, cont, gTone, tTone, false, false, false, parse.FirstURL(it.Text))
		for i := range lines {
			lines[i].CheckAt, lines[i].Checked, lines[i].CheckLabel, lines[i].More = it.LineIdx, it.Checked, it.Text, i > 0
		}
		out = append(out, lines...)
	}
	return out
}

func renderList(l List, w int, transform func(string) string) []Line {
	numW := 0
	for _, it := range l.Items {
		if it.Ordered {
			numW = max(numW, len(fmt.Sprintf("%d", it.Number)))
		}
	}
	var out []Line
	for _, it := range l.Items {
		pad := strings.Repeat("  ", min(it.Indent, 4)+1)
		marker := pad + bullets[min(it.Indent, len(bullets)-1)] + " "
		if it.Ordered {
			marker = fmt.Sprintf("%s%*d. ", pad, numW, it.Number)
		}
		cont := strings.Repeat(" ", render.StringWidth(marker))
		lines := wrapStyled(parse.Inline(apply(it.Text, transform)), w, marker, cont, "cyan", "", false, false, false, parse.FirstURL(it.Text))
		for i := range lines {
			lines[i].More = i > 0
		}
		out = append(out, lines...)
	}
	return out
}

func renderParagraph(p parse.Paragraph, w int, transform func(string) string) []Line {
	var out []Line
	for _, raw := range p.Lines {
		indent := min(len(raw)-len(strings.TrimLeft(raw, " ")), w/3)
		pad := strings.Repeat(" ", indent)
		out = append(out, wrapStyled(parse.Inline(apply(raw[indent:], transform)), w, pad, pad, "", "", false, false, false, parse.FirstURL(raw))...)
	}
	return out
}

func wrapStyled(spans []Span, w int, firstPfx, contPfx, pfxTone, tone string, bold, italic, raised bool, linkURL string) []Line {
	wrapped := render.Wrap(parse.PlainText(spans), max(8, w-render.StringWidth(firstPfx)))
	if len(wrapped) == 0 {
		wrapped = []string{""}
	}
	var spread [][]Span
	if pfxTone != "" || slices.ContainsFunc(spans, func(sp Span) bool { return sp.Look != "" }) {
		spread = parse.CarryPills(parse.SpreadSpans(spans, wrapped), refpill.Carry)
	}
	wrapped = refpill.Carry(wrapped)
	out := make([]Line, len(wrapped))
	for i, text := range wrapped {
		pfx := firstPfx
		if i > 0 {
			pfx = contPfx
		}
		lineLink := ""
		if i < len(spread) {
			for _, sp := range spread[i] {
				if sp.Look == "link" && sp.URI != "" {
					lineLink = sp.URI
					break
				}
			}
		} else if i == 0 {
			lineLink = linkURL
		}
		l := Line{Text: pfx + text, Tone: tone, Bold: bold, Italic: italic, Raised: raised, LinkURL: lineLink, CheckAt: -1, More: i > 0}
		if i < len(spread) {
			if pfx != "" {
				l.Spans = append([]Span{{Text: pfx, Look: pfxTone}}, spread[i]...)
			} else {
				l.Spans = spread[i]
			}
		}
		out[i] = l
	}
	return out
}

// renderSimple is the opt-out minimal Markdown mode when ui.markdown_components is false.
func renderSimple(md string, w int, opts Options) []Line {
	var out []Line
	var fence parse.Fence
	for idx, raw := range strings.Split(strings.ReplaceAll(md, "\r\n", "\n"), "\n") {
		if opts.Limit > 0 && len(out) > opts.Limit {
			break
		}
		trim := strings.TrimSpace(raw)
		mark, code := fence.Next(trim)
		if mark {
			continue
		}
		if code {
			wrapped, _, _ := render.WrapCells(strings.ReplaceAll(strings.TrimRight(raw, " \t"), "\t", "    "), 0, w)
			for _, wl := range wrapped {
				out = append(out, Line{Text: wl, Tone: "emerald", CheckAt: -1})
			}
			continue
		}
		if trim == "" {
			if !opts.Tight {
				out = append(out, Line{CheckAt: -1})
			}
			continue
		}
		if item, ok := parse.CheckLine(raw, idx); ok {
			out = append(out, renderChecklist(Checklist{Items: []parse.ChecklistItem{item}}, w, opts.Transform)...)
			continue
		}
		if lvl, text, ok := parse.HeadingLine(trim); ok {
			ls := wrapStyled(parse.Inline(apply(text, opts.Transform)), w, "", "", "", "cyan", true, false, false, parse.FirstURL(text))
			if len(ls) > 0 {
				ls[0].Nav, ls[0].Depth = strings.TrimSpace(text), max(0, lvl-1)
			}
			out = append(out, ls...)
			continue
		}
		tone := ""
		if strings.HasPrefix(trim, ">") {
			tone = "muted"
		}
		out = append(out, wrapStyled(parse.Inline(apply(raw, opts.Transform)), w, "", "", "", tone, false, false, false, parse.FirstURL(raw))...)
	}
	return out
}

func apply(s string, fn func(string) string) string {
	if fn != nil {
		return fn(s)
	}
	return s
}
