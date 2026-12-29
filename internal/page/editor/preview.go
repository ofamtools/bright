package editor

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	markdown "ofam.dev/mabuchii/internal/view"
)

// previewLens shows Markdown as Bright shows it everywhere.
type previewLens struct {
	file  *file
	top   int
	style markdown.MarkdownStyle
}

func (t *previewLens) view() view                          { return viewPreview }
func (t *previewLens) open(int) string                     { return "" }
func (t *previewLens) place() int                          { return t.file.editor().Offset(t.file.editor().Cursor()) }
func (t *previewLens) look(style markdown.MarkdownStyle)   { t.style = style }
func (t *previewLens) settle(domain.FilterMatcher)         {}
func (t *previewLens) size(int, int, int, bool)            {}
func (t *previewLens) command(page.Command) []page.Effect  { return nil }
func (t *previewLens) answer(string, string) []page.Effect { return nil }
func (t *previewLens) choose(row int)                      { t.top = max(0, row) }
func (t *previewLens) column(int)                          {}
func (t *previewLens) click(page.Click)                    {}
func (t *previewLens) wheel(delta int)                     { t.choose(t.top + delta*3) }
func (t *previewLens) where() string                       { return t.file.at() }
func (t *previewLens) hint() string                        { return "j/k scroll · tab text" }

func (t *previewLens) facts(out *page.Facts) {
	out.Cursor = page.Cursor{At: t.top, Size: 4*t.file.editor().Lines() + 1, Chrome: chrome, RowHeight: 1}
}

func (t *previewLens) draw(c page.Canvas, r render.Rect, _ string) {
	lines := markdown.Markdown(t.file.text(), max(10, min(r.W-4, 110)), c.Palette, c.Palette.Text, t.style)
	top := min(t.top, max(0, len(lines)-r.H))
	for i := top; i < len(lines) && i-top < r.H; i++ {
		lines[i].Draw(c.Screen, r.X+2, r.Y+i-top, r.W-4, c.Palette.Bg, c.Palette)
	}
	c.Screen.DrawScrollBadge(r.X+r.W, r.Y-1, top, min(r.H, len(lines)-top), len(lines), c.Palette, c.Palette.Bg)
}
