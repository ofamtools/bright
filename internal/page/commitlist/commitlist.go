// Package commitlist draws a list of commits, whatever it comes from: a pull request on GitHub,
// or the graph of a repo. It takes a domain.CommitList and nothing else, so every page shows
// commits the same way. The page that uses it owns the cursor and the scrolling.
package commitlist

import (
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// signWidth is the place of the sign for new before the hash.
const signWidth = 2

// Pen is where a commit is drawn: a line of the screen with its background.
type Pen struct {
	Screen   *render.Screen
	Palette  render.Palette
	BG       vt.Color
	Y        int
	Selected bool
}

// Columns are the columns of a list of commits in w cells. x is where the hashes start; the
// sign for new is before it.
func Columns(x, w int) list.Columns {
	return list.FitColumns(x, w, []list.Column{
		{ID: "hash", Head: "COMMIT", W: 7},
		{ID: "subject", Head: "MESSAGE"},
		{ID: "names", Head: "ON IT", W: 18, Need: 120},
		{ID: "author", Head: "AUTHOR", W: 14, Need: 60},
		{ID: "kind", Head: "KIND", W: 9, Need: 96},
		{ID: "age", Head: "AGE", W: 4, Right: true},
	})
}

// Heads draws the names of the columns.
func Heads(p Pen, cols list.Columns) {
	for _, col := range cols {
		p.cell(col, col.Head, p.Palette.Muted, 0)
	}
}

func (p Pen) cell(col list.Column, text string, fg vt.Color, attr vt.Attr) {
	if col.W <= 0 || text == "" {
		return
	}
	x := col.X
	if col.Right {
		x += max(0, col.W-runewidth.StringWidth(text))
	}
	p.Screen.DrawTruncated(x, p.Y, col.X+col.W-x, text, fg, p.BG, attr)
}

// Draw draws one commit. A new one has its sign before the hash and a bold message.
func Draw(p Pen, cols list.Columns, c domain.Commit, now time.Time) {
	pal := p.Palette
	attr := vt.Attr(0)
	if p.Selected || c.New {
		attr = vt.AttrBold
	}
	if c.New {
		p.Screen.DrawText(cols.Of("hash").X-signWidth, p.Y, 1, "●", pal.Orange, p.BG, vt.AttrBold)
	}
	p.cell(cols.Of("hash"), c.Short(), pal.Cyan, 0)
	p.cell(cols.Of("subject"), domain.OthersText(c.Subject), pal.Text, attr)
	p.cell(cols.Of("names"), strings.Join(c.Names, " "), pal.Violet, 0)
	p.cell(cols.Of("author"), domain.OthersText(c.Author), pal.TextDim, 0)
	switch {
	case c.Merge:
		p.cell(cols.Of("kind"), "merge", pal.TextDim, 0)
	case c.OnlyHere:
		p.cell(cols.Of("kind"), "only here", pal.Orange, 0)
	}
	p.cell(cols.Of("age"), domain.AgeSince(c.At, now), pal.TextDim, 0)
}
