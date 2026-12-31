package searchbox

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	osearch "ofam.dev/o-tui/searchbox"
)

func toSpans(spans []domain.Span) []osearch.Span {
	if len(spans) == 0 {
		return nil
	}
	out := make([]osearch.Span, len(spans))
	for i, sp := range spans {
		out[i] = osearch.Span{Start: sp.Start, End: sp.End}
	}
	return out
}

// HighlightStyle returns a high-contrast semantic highlight style (fg, bg, attrs)
// that NEVER collides with the exclusive pal.Focus accent color.
func HighlightStyle(fg, bg vt.Color, attrs vt.Attr, pal render.Palette) (vt.Color, vt.Color, vt.Attr) {
	return osearch.HighlightStyle(fg, bg, attrs, pal)
}

// DrawHighlighted draws text truncated to maxWidth cells while highlighting any
// rune positions covered by spans using a non-Focus semantic style.
// When highlight is false or spans is empty, it delegates directly to sc.DrawTruncated.
func DrawHighlighted(
	sc *render.Screen,
	x, y, maxWidth int,
	text string,
	fg, bg vt.Color,
	attrs vt.Attr,
	spans []domain.Span,
	pal render.Palette,
	highlight bool,
) int {
	if sc == nil {
		return x
	}
	return osearch.DrawHighlighted(sc.Core(), x, y, maxWidth, text, fg, bg, attrs, toSpans(spans), pal, highlight)
}

// MarkArea marks what spans finds in each line of an area that is drawn already. It leaves out
// the rectangles in without, such as terminals. A match does not go on over the edge of a box.
func MarkArea(sc *render.Screen, area render.Rect, without []render.Rect, spans func(string) []domain.Span, pal render.Palette) {
	if sc == nil || spans == nil {
		return
	}
	osearch.MarkArea(sc.Core(), area, without, func(line string) []osearch.Span {
		return toSpans(spans(line))
	}, pal)
}

// Matches is how a page finds a text in things that are no records, or in a part of one, by the
// app's filter mode.
func Matches(m domain.FilterMatcher, text, title string, more ...string) bool {
	return osearch.Matches(m, text, title, more...)
}

// Shared matches with the text of the search box that pages without their own share.
func Shared(s page.Snapshot, title string, more ...string) bool {
	return Matches(domain.CompileFilterMode(Mode(s, "*"), s.Search()), s.Search(), title, more...)
}

// FoundRecords are the records that match, as the rows of a page.Finder.
func FoundRecords(recs []domain.Record, match domain.FilterMatcher) []int {
	return osearch.Found(recs, func(rec domain.Record) bool {
		_, ok := match.MatchRecord(rec, "title")
		return ok
	})
}

// MarkMatches gives the cells of a text that is already drawn at x the highlight where spans
// cover it. It is for a text with looks of its own, such as pills. text is what the cells say.
func MarkMatches(sc *render.Screen, x, y, maxWidth int, text string, spans []domain.Span, pal render.Palette) {
	if sc == nil {
		return
	}
	osearch.MarkMatches(sc.Core(), x, y, maxWidth, text, toSpans(spans), pal)
}
