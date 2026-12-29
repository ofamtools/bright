package app

import (
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// focusedAbout is what the page says of a thing with the focus that is no record.
func (a *App) focusedAbout() *page.About {
	f, ok := a.factsOf(a.ui.currentPage())
	if !ok {
		return nil
	}
	return f.About
}

// drawAbout shows a thing that is no record in the Inspector: its facts, then its keys.
func (c *chrome) drawAbout(r render.Rect, pal render.Palette, about *page.About) {
	const nameW = 11
	y, end := r.Y, r.Y+r.H-1
	line := func(x, w int, text string, col vt.Color, attr vt.Attr) {
		if y < end {
			c.screen.DrawTruncated(x, y, w, text, col, pal.Surface, attr)
		}
	}
	line(r.X, r.W, about.Title, pal.Text, vt.AttrBold)
	y++
	line(r.X, r.W, about.Line, pal.SemanticColor(about.Color), 0)
	y += 2
	for _, fact := range about.Facts {
		line(r.X, nameW-1, fact[0], pal.Muted, 0)
		for _, text := range render.Wrap(fact[1], r.W-nameW) {
			line(r.X+nameW, r.W-nameW, text, pal.Text, 0)
			y++
		}
	}
	if len(about.Keys) == 0 {
		return
	}
	y++
	line(r.X, r.W, "KEYS", pal.Blue, vt.AttrBold)
	y++
	for _, key := range about.Keys {
		line(r.X, 6, key[0], pal.Amber, vt.AttrBold)
		line(r.X+7, r.W-7, key[1], pal.TextDim, 0)
		y++
	}
}
