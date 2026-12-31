package filelist

import (
	_ "embed"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const signWidth = 2

var text, toned, flag, words = declarative.Text, declarative.Toned, declarative.Flag, declarative.Words

// Pen is where a file is drawn: a line of the screen with its background.
type Pen struct {
	Screen   *render.Screen
	Palette  render.Palette
	BG       vt.Color
	Y        int
	Selected bool
}

// Columns are the columns of a list of files in w cells.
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
		{ID: "file", Head: "FILE"}, {ID: "change", Head: "CHANGE", W: 8, Need: 88},
		{ID: "added", Head: "ADDED", W: 6, Right: true}, {ID: "removed", Head: "GONE", W: 5, Right: true},
		{ID: "staged", Head: "STAGED", W: 6, Need: 96}, {ID: "who", Head: "CHANGED BY", W: who, Need: 76},
		{ID: "here", Head: "ONLY HERE", W: 12, Need: 56}, {ID: "age", Head: "AGE", W: 4, Right: true},
	})
}

type viewSlot struct {
	host      *declarative.Host
	fields    []value.Field
	diffPaint declarative.Painter
}

var hostPool = sync.Pool{New: func() any {
	s := &viewSlot{}
	s.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList,
		Read: func(page.Snapshot) declarative.Reading {
			return declarative.Reading{Values: func() []value.Field { return s.fields }}
		},
		Do: func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
		Painters: map[string]declarative.Painter{"diff_lines": func(at declarative.Place) {
			if s.diffPaint != nil {
				s.diffPaint(at)
			}
		}},
	})
	return s
}}

func drawView(scr *render.Screen, area render.Rect, pal render.Palette, bg vt.Color, onDiff declarative.Painter, fields ...value.Field) {
	if scr == nil || area.W <= 0 || area.H <= 0 {
		return
	}
	s := hostPool.Get().(*viewSlot)
	pal.Bg, s.fields, s.diffPaint = bg, fields, onDiff
	s.host.Draw(page.Canvas{Screen: scr, Area: area, Palette: pal, Live: true}, nil)
	s.fields, s.diffPaint = nil, nil
	hostPool.Put(s)
}

func spanOf(cols list.Columns, y int) (render.Rect, bool) {
	if len(cols) == 0 {
		return render.Rect{}, false
	}
	x0 := cols[0].X - signWidth
	w := cols[len(cols)-1].X + cols[len(cols)-1].W - x0
	return render.Rect{X: x0, Y: y, W: w, H: 1}, w > 0
}

// Heads draws the names of the columns.
func Heads(p Pen, cols list.Columns) {
	if area, ok := spanOf(cols, p.Y); ok {
		drawView(p.Screen, area, p.Palette, p.BG, nil, text("part", "heads"), flag("narrow", cols.Of("age").W == 0))
	}
}

// Draw draws one file. Its sign is before the first column.
func Draw(p Pen, cols list.Columns, f domain.ChangedFile, now time.Time) {
	area, ok := spanOf(cols, p.Y)
	if !ok {
		return
	}
	tone, room := letterTone(f.Letter), cols.Of("file").W
	if len(f.Also) > 0 {
		room -= 2
	}
	fileWords := []declarative.Word{{Text: EndOf(f.Path, max(1, room)), Tone: "text", Bold: p.Selected}}
	if len(f.Also) > 0 {
		fileWords = append(fileWords, declarative.Word{Text: " ⚠", Tone: "orange", Cut: true})
	}
	added, removed := toned("added", rightPad(signed("+", f.Added), 6), "emerald"), rightPad(signed("−", f.Removed), 5)
	if f.Uncounted != "" {
		why := f.Uncounted
		if len(why) > 6 {
			why = "?"
		}
		added, removed = toned("added", rightPad(why, 6), "muted"), ""
	}
	staged := f.Staged
	if f.Staged != "" && cols.Of("staged").W == 1 {
		staged = "s"
	}
	drawView(p.Screen, area, p.Palette, p.BG, nil,
		text("part", "row"), flag("narrow", cols.Of("age").W == 0), toned("sign", f.Sign(), tone),
		words("file", fileWords...), flag("bold", p.Selected), toned("change", f.Word(), tone), added,
		text("removed", removed), text("staged", staged), toned("who", f.By.Short(), whoTone(f.By)),
		toned("here", f.OnlyHere(), map[bool]string{true: "orange", false: "dim"}[f.IsNew()]),
		text("age", rightPad(domain.AgeSince(f.ChangedAt, now), 4)),
	)
}

func signed(sign string, n int) string {
	if n == 0 {
		return ""
	}
	return sign + strconv.Itoa(n)
}

func letterTone(letter string) string {
	switch letter {
	case domain.LetterNew, domain.LetterAdded:
		return "emerald"
	case domain.LetterDeleted, domain.LetterConflict:
		return "rose"
	}
	return "amber"
}

func whoTone(by domain.ChangedBy) string {
	switch by.Sureness {
	case domain.WhoSeveral:
		return "yellow"
	case domain.WhoLikely:
		return "dim"
	}
	return "muted"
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

func rightPad(s string, w int) string {
	return strings.Repeat(" ", max(0, w-runewidth.StringWidth(s))) + s
}

// Place is the part of a page that a list gets.
type Place struct{ X, Y, W, H, Gutter int }

// Draw draws the rows. own draws a line of the page, and above the lines over a row.
func (l *List) Draw(c page.Canvas, at Place, rows []Row, cols list.Columns, now time.Time, above func(r Row, y int, first bool), own func(r Row, p Pen)) (drawn int) {
	pal, cur, y, bottom := c.Palette, l.cursor.At(len(rows)), at.Y, at.Y+at.H
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: at.X - at.Gutter, Y: at.Y, W: at.W + at.Gutter, H: at.H}, Scope: "page", Kind: "region", ID: "list"})
	for i := l.cursor.Top(); i < len(rows); i++ {
		r, first := rows[i], i == l.cursor.Top()
		if y+r.lines(first) > bottom {
			break
		}
		if r.Lead() > 0 && above != nil {
			above(r, y, first)
		}
		y += r.lines(first) - 1
		p, area := Pen{Screen: c.Screen, Palette: pal, BG: pal.Bg, Y: y, Selected: i == cur && c.Live}, render.Rect{X: at.X - at.Gutter, Y: y, W: at.W + at.Gutter + 1, H: 1}
		if p.Selected {
			p.BG = pal.FocusBg
			drawView(c.Screen, area, pal, pal.Bg, nil, text("part", "list_row"))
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
