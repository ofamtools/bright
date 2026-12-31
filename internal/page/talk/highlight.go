package talk

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
)

// Highlighted lays out a text as Topics shows a prompt with a chosen topic: only the words of the
// part are bright, and their lines have a mark. Without a part that is found in it, found is false
// and the text is laid out as any other.
func Highlighted(text string, part *domain.TopicPart, style view.MarkdownStyle, w int, pal render.Palette) (lines []Line, found bool) {
	var parts []domain.TopicPart
	if part != nil {
		in := *part
		in.In = "prompt" // where said looks, whichever text this is
		parts = append(parts, in)
	}
	found = len(spansOf(text, "prompt", parts)) > 0
	return Look{Style: style}.said(text, found, parts, max(1, w-bodyIndent), pal), found
}
