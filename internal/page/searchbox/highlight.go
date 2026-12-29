package searchbox

import (
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// HighlightStyle returns a high-contrast semantic highlight style (fg, bg, attrs)
// that NEVER collides with the exclusive pal.Focus accent color.
func HighlightStyle(fg, bg vt.Color, attrs vt.Attr, pal render.Palette) (vt.Color, vt.Color, vt.Attr) {
	hlFG := pal.Amber
	if hlFG == pal.Focus || hlFG.IsDefault() {
		for _, cand := range []vt.Color{pal.Cyan, pal.Emerald, pal.Text} {
			if cand != pal.Focus && !cand.IsDefault() {
				hlFG = cand
				break
			}
		}
	}
	hlBG := bg
	if bg != pal.FocusBg && !pal.RunningBg.IsDefault() && pal.RunningBg != pal.Focus && pal.RunningBg != pal.FocusBg {
		hlBG = pal.RunningBg
	}
	return hlFG, hlBG, attrs | vt.AttrBold | vt.AttrUnderline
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
	if maxWidth <= 0 {
		return x
	}
	if !highlight || len(spans) == 0 {
		return sc.DrawTruncated(x, y, maxWidth, text, fg, bg, attrs)
	}
	sw, sh := sc.Size()
	if y < 0 || y >= sh {
		return x
	}
	limit := min(x+maxWidth, sw)
	if limit <= x {
		return x
	}
	needsEllipsis := runewidth.StringWidth(text) > maxWidth
	if needsEllipsis && maxWidth == 1 {
		return sc.DrawText(x, y, 1, "…", fg, bg, attrs)
	}
	drawLimit := limit
	if needsEllipsis {
		drawLimit = min(x+maxWidth-1, sw)
	}

	hlFG, hlBG, hlAttrs := HighlightStyle(fg, bg, attrs, pal)
	cx := x
	runeIdx := 0
	for _, r := range text {
		if r == '\n' || r == '\r' {
			break
		}
		if r == '\t' {
			r = ' '
		}
		rw := runewidth.RuneWidth(r)
		if rw <= 0 {
			runeIdx++
			continue
		}
		if cx+rw > drawLimit {
			break
		}
		cfg, cbg, cattr := fg, bg, attrs
		if domain.SpanContains(spans, runeIdx) {
			cfg, cbg, cattr = hlFG, hlBG, hlAttrs
		}
		if cx >= 0 {
			sc.SetCell(cx, y, vt.Cell{Rune: r, FG: cfg, BG: cbg, Attrs: cattr, Width: uint8(rw)})
			if rw == 2 && cx+1 < drawLimit {
				sc.SetCell(cx+1, y, vt.Cell{Rune: 0, FG: cfg, BG: cbg, Attrs: cattr, Width: 0})
			}
		}
		cx += rw
		runeIdx++
	}
	if needsEllipsis && cx < limit {
		sc.SetCell(cx, y, vt.Cell{Rune: '…', FG: fg, BG: bg, Attrs: attrs, Width: 1})
		cx++
	}
	return cx
}

// MarkArea marks what spans finds in each line of an area that is drawn already. It leaves out
// the rectangles in without, such as terminals. A match does not go on over the edge of a box.
func MarkArea(sc *render.Screen, area render.Rect, without []render.Rect, spans func(string) []domain.Span, pal render.Palette) {
	skip := func(x, y int) bool {
		for _, r := range without {
			if x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H {
				return true
			}
		}
		return false
	}
	w, h := sc.Size()
	for y := max(0, area.Y); y < min(h, area.Y+area.H); y++ {
		var line []rune
		var at []int // the column of each rune
		for x := max(0, area.X); x < min(w, area.X+area.W); x++ {
			cell := sc.CellAt(x, y)
			switch {
			case skip(x, y):
				line, at = append(line, '\n'), append(at, x)
			case cell.Rune != 0:
				line, at = append(line, cell.Rune), append(at, x)
			case cell.Width != 0:
				line, at = append(line, ' '), append(at, x)
			}
		}
		for _, sp := range spans(string(line)) {
			for i := sp.Start; i < min(sp.End, len(at)); i++ {
				if skip(at[i], y) {
					continue
				}
				for x := at[i]; x < at[i]+max(1, int(sc.CellAt(at[i], y).Width)); x++ {
					cell := sc.CellAt(x, y)
					cell.FG, cell.BG, cell.Attrs = HighlightStyle(cell.FG, cell.BG, cell.Attrs, pal)
					sc.SetCell(x, y, cell)
				}
			}
		}
	}
}

// Matches is how a page finds a text in things that are no records, or in a part of one, by the
// app's filter mode. A fuzzy text has to fit the title; in the rest its words have to stand as
// they were typed, because a long text has every letter in some order.
func Matches(m domain.FilterMatcher, text, title string, more ...string) bool {
	if m.IsEmpty() {
		return true
	}
	if _, ok := m.MatchText(title); ok {
		return true
	}
	all := title + "\n" + strings.Join(more, "\n")
	if !m.Fuzzy() {
		// Each text also by itself, because an exact match has to be all of it.
		return slices.ContainsFunc(append([]string{all}, more...), func(one string) bool {
			_, ok := m.MatchText(one)
			return ok
		})
	}
	all = strings.ToLower(all)
	for _, word := range strings.Fields(strings.ToLower(text)) {
		if !strings.Contains(all, word) {
			return false
		}
	}
	return true
}

// Shared matches with the text of the search box that pages without their own share.
func Shared(s page.Snapshot, title string, more ...string) bool {
	return Matches(domain.CompileFilterMode(Mode(s, "*"), s.Search()), s.Search(), title, more...)
}

// FoundRecords are the records that match, as the rows of a page.Finder.
func FoundRecords(recs []domain.Record, match domain.FilterMatcher) []int {
	var rows []int
	for i, rec := range recs {
		if _, ok := match.MatchRecord(rec, "title"); ok {
			rows = append(rows, i)
		}
	}
	return rows
}

// MarkMatches gives the cells of a text that is already drawn at x the highlight where spans
// cover it. It is for a text with looks of its own, such as pills. text is what the cells say.
func MarkMatches(sc *render.Screen, x, y, maxWidth int, text string, spans []domain.Span, pal render.Palette) {
	if len(spans) == 0 {
		return
	}
	at, limit, i := x, x+maxWidth, 0
	for _, r := range text {
		w := runewidth.RuneWidth(r)
		if at+w > limit {
			return
		}
		if domain.SpanContains(spans, i) {
			for col := at; col < at+w; col++ {
				cell := sc.CellAt(col, y)
				cell.FG, cell.BG, cell.Attrs = HighlightStyle(cell.FG, cell.BG, cell.Attrs, pal)
				sc.SetCell(col, y, cell)
			}
		}
		at += w
		i++
	}
}
