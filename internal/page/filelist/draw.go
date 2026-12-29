package filelist

import (
	"strconv"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

const signWidth = 2

// Pen is where a file is drawn: a line of the screen with its background.
type Pen struct {
	Screen   *render.Screen
	Palette  render.Palette
	BG       vt.Color
	Y        int
	Selected bool
}

// Columns are the columns of a list of files in w cells. A narrow one keeps what a list beside a
// diff needs. x is where the names start; the sign is before it.
func Columns(x, w int, narrow bool) list.Columns {
	if narrow {
		staged := list.Column{ID: "staged", W: 1}
		if w >= 58 {
			staged.W = 6
		}
		return list.FitColumns(x, w, []list.Column{{ID: "file"}, {ID: "added", W: 6, Right: true}, {ID: "removed", W: 5, Right: true}, staged})
	}
	who := 16
	if w >= 140 {
		who = 26
	} else if w >= 110 {
		who = 21
	}
	return list.FitColumns(x, w, []list.Column{
		{ID: "file", Head: "FILE"},
		{ID: "change", Head: "CHANGE", W: 8, Need: 88},
		{ID: "added", Head: "ADDED", W: 6, Right: true},
		{ID: "removed", Head: "GONE", W: 5, Right: true},
		{ID: "staged", Head: "STAGED", W: 6, Need: 96},
		{ID: "who", Head: "CHANGED BY", W: who, Need: 76},
		{ID: "here", Head: "ONLY HERE", W: 12, Need: 56},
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

// Draw draws one file. Its sign is before the first column.
func Draw(p Pen, cols list.Columns, f domain.ChangedFile, now time.Time) {
	pal := p.Palette
	tone := letterColor(pal, f.Letter)
	name := cols.Of("file")
	p.Screen.DrawText(name.X-signWidth, p.Y, 1, f.Sign(), tone, p.BG, vt.AttrBold)
	attr := vt.Attr(0)
	if p.Selected {
		attr = vt.AttrBold
	}
	room := name.W
	if len(f.Also) > 0 {
		room -= 2
	}
	x := p.Screen.DrawText(name.X, p.Y, room, EndOf(f.Path, room), pal.Text, p.BG, attr)
	if len(f.Also) > 0 {
		p.Screen.DrawText(x+1, p.Y, 1, "⚠", pal.Orange, p.BG, 0)
	}
	p.cell(cols.Of("change"), f.Word(), tone, 0)
	if f.Uncounted != "" {
		p.cell(cols.Of("added"), short(f.Uncounted), pal.Muted, 0)
	} else {
		p.cell(cols.Of("added"), signed("+", f.Added), pal.Emerald, 0)
		p.cell(cols.Of("removed"), signed("−", f.Removed), pal.Rose, 0)
	}
	if staged := cols.Of("staged"); f.Staged != "" && staged.W == 1 {
		p.cell(staged, "s", pal.Teal, 0)
	} else {
		p.cell(staged, f.Staged, pal.Teal, 0)
	}
	p.cell(cols.Of("who"), f.By.Short(), WhoColor(pal, f.By), 0)
	here := pal.TextDim
	if f.IsNew() {
		here = pal.Orange
	}
	p.cell(cols.Of("here"), f.OnlyHere(), here, 0)
	p.cell(cols.Of("age"), domain.AgeSince(f.ChangedAt, now), pal.TextDim, 0)
}

// short is a reason that fits where the number of lines would be.
func short(why string) string {
	if len(why) > 6 {
		return "?"
	}
	return why
}

func signed(sign string, n int) string {
	if n == 0 {
		return ""
	}
	return sign + strconv.Itoa(n)
}

func letterColor(pal render.Palette, letter string) vt.Color {
	switch letter {
	case domain.LetterNew, domain.LetterAdded:
		return pal.Emerald
	case domain.LetterDeleted, domain.LetterConflict:
		return pal.Rose
	}
	return pal.Amber
}

// WhoColor is quiet for a guess, and yellow where one of several did it.
func WhoColor(pal render.Palette, by domain.ChangedBy) vt.Color {
	switch by.Sureness {
	case domain.WhoSeveral:
		return pal.SemanticColor("yellow")
	case domain.WhoLikely:
		return pal.TextDim
	}
	return pal.Muted
}

// EndOf shortens a path at its front, so that the name of the file stays.
func EndOf(path string, w int) string {
	if runewidth.StringWidth(path) <= w {
		return path
	}
	return runewidth.TruncateLeft(path, runewidth.StringWidth(path)-w+1, "…")
}

// Place is the part of a page that a list gets. X and W are for the columns; the cursor line is
// wider by the gutter before them.
type Place struct{ X, Y, W, H, Gutter int }

// Draw draws the rows. own draws a line of the page, and above the lines over a row.
func (l *List) Draw(c page.Canvas, at Place, rows []Row, cols list.Columns, now time.Time, above func(r Row, y int, first bool), own func(r Row, p Pen)) (drawn int) {
	pal, cur := c.Palette, l.cursor.At(len(rows))
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: at.X - at.Gutter, Y: at.Y, W: at.W + at.Gutter, H: at.H}, Scope: "page", Kind: "region", ID: "list"})
	y, bottom := at.Y, at.Y+at.H
	for i := l.cursor.Top(); i < len(rows); i++ {
		r, first := rows[i], i == l.cursor.Top()
		if y+r.lines(first) > bottom {
			break
		}
		if r.Lead() > 0 && above != nil {
			above(r, y, first)
		}
		y += r.lines(first) - 1
		p := Pen{Screen: c.Screen, Palette: pal, BG: pal.Bg, Y: y, Selected: i == cur && c.Live}
		area := render.Rect{X: at.X - at.Gutter, Y: y, W: at.W + at.Gutter + 1, H: 1}
		if p.Selected {
			p.BG = pal.FocusBg
			c.Screen.FillRect(area, ' ', pal.Text, p.BG, 0)
			c.Screen.SetCell(area.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: p.BG, Width: 1})
		}
		c.Screen.AddHit(render.HitZone{Rect: area, Scope: "page", Kind: "row", ID: r.name(), Index: i})
		if f, ok := r.File(); ok {
			Draw(p, cols, f, now)
		} else if own != nil {
			own(r, p)
		}
		y++
		drawn++
	}
	return drawn
}

// Top is the first row in sight.
func (l *List) Top() int { return l.cursor.Top() }
