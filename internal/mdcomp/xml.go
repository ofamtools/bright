package mdcomp

import (
	"strings"

	"ofam.dev/mabuchii/internal/mdcomp/parse"
	"ofam.dev/mabuchii/internal/render"
)

// XMLBlock is a parsed <tag attrs>...</tag> wrapper preserving inner Markdown blocks.
type XMLBlock = parse.XMLBlock

// renderXMLBlock wraps inner Markdown blocks in a distinct orchid/plum/sky theme frame
// with opening and closing markers displaying the tag name and attributes while keeping
// all inner block and inline styling intact.
func renderXMLBlock(x XMLBlock, w int, opts Options) []Line {
	out := []Line{xmlMarkerLine("╭─ ", "‹"+x.Tag+"›", x.Attrs, w, true)}
	if len(x.Blocks) > 0 {
		innerOpts := opts
		innerOpts.Width = max(8, w-2)
		for _, l := range RenderBlocks(x.Blocks, innerOpts) {
			l.Raised = true
			if len(l.Spans) > 0 {
				l.Spans = append([]Span{{Text: "┃ ", Look: "plum"}}, l.Spans...)
			} else if l.Text != "" {
				l.Spans = []Span{{Text: "┃ ", Look: "plum"}, {Text: l.Text, Look: ""}}
			} else {
				l.Spans = []Span{{Text: "┃", Look: "plum"}}
			}
			if l.Text != "" {
				l.Text = "┃ " + l.Text
			} else {
				l.Text = "┃"
			}
			out = append(out, l)
		}
	}
	out = append(out, xmlMarkerLine("╰─ ", "‹/"+x.Tag+"›", x.Attrs, w, false))
	return out
}

func xmlMarkerLine(corner, badge, attrs string, w int, bold bool) Line {
	spans := []Span{
		{Text: corner, Look: "plum"},
		{Text: badge, Look: "orchid"},
	}
	used := render.StringWidth(corner) + render.StringWidth(badge)
	if attrs != "" {
		avail := w - used - 2 // room for leading space and minimal rule
		if avail > 3 {
			shown := attrs
			if render.StringWidth(shown) > avail {
				shown = trimToWidth(shown, avail-1) + "…"
			}
			spans = append(spans, Span{Text: " " + shown, Look: "sky"})
			used += 1 + render.StringWidth(shown)
		}
	}
	if rem := w - used - 1; rem > 0 {
		spans = append(spans, Span{Text: " " + strings.Repeat("─", rem), Look: "plum"})
	}
	return Line{
		Text:    parse.PlainText(spans),
		Tone:    "plum",
		Bold:    bold,
		Raised:  true,
		CheckAt: -1,
		Spans:   spans,
	}
}

func trimToWidth(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	var b strings.Builder
	w := 0
	for _, r := range s {
		rw := render.StringWidth(string(r))
		if w+rw > maxW {
			break
		}
		b.WriteRune(r)
		w += rw
	}
	return b.String()
}
