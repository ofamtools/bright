// Package commitlist draws a list of commits declaratively via view.json.
package commitlist

import (
	_ "embed"
	"strings"
	"sync"
	"time"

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

// Pen is where a commit is drawn: a line of the screen with its background.
type Pen struct {
	Screen   *render.Screen
	Palette  render.Palette
	BG       vt.Color
	Y        int
	Selected bool
}

// Columns are the columns of a list of commits in w cells.
func Columns(x, w int) list.Columns {
	return list.FitColumns(x, w, []list.Column{
		{ID: "hash", Head: "COMMIT", W: 7}, {ID: "subject", Head: "MESSAGE"},
		{ID: "names", Head: "ON IT", W: 18, Need: 120}, {ID: "author", Head: "AUTHOR", W: 14, Need: 60},
		{ID: "kind", Head: "KIND", W: 9, Need: 96}, {ID: "age", Head: "AGE", W: 4, Right: true},
	})
}

type slot struct {
	host   *declarative.Host
	fields []value.Field
}

var pool = sync.Pool{New: func() any {
	s := &slot{}
	s.host = declarative.New(declarative.Spec{
		View: viewRaw, Arrange: presenter.NewList,
		Read: func(page.Snapshot) declarative.Reading {
			return declarative.Reading{Values: func() []value.Field { return s.fields }}
		},
		Do: func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false },
	})
	return s
}}

func paint(p Pen, cols list.Columns, fields ...value.Field) {
	if len(cols) == 0 || p.Screen == nil {
		return
	}
	x0 := cols[0].X - signWidth
	if w := cols[len(cols)-1].X + cols[len(cols)-1].W - x0; w > 0 {
		pal, s := p.Palette, pool.Get().(*slot)
		pal.Bg, s.fields = p.BG, fields
		s.host.Draw(page.Canvas{Screen: p.Screen, Area: render.Rect{X: x0, Y: p.Y, W: w, H: 1}, Palette: pal, Live: true}, nil)
		s.fields = nil
		pool.Put(s)
	}
}

// Heads draws the names of the columns.
func Heads(p Pen, cols list.Columns) { paint(p, cols, declarative.Flag("isHeads", true)) }

// Draw draws one commit. A new one has its sign before the hash and a bold message.
func Draw(p Pen, cols list.Columns, c domain.Commit, now time.Time) {
	kind, tone, age := "", "dim", domain.AgeSince(c.At, now)
	if c.Merge {
		kind = "merge"
	} else if c.OnlyHere {
		kind, tone = "only here", "orange"
	}
	paint(p, cols, declarative.Text("sign", map[bool]string{true: "●"}[c.New]), declarative.Text("hash", c.Short()),
		declarative.Text("subject", domain.OthersText(c.Subject)), declarative.Flag("bold", p.Selected || c.New),
		declarative.Text("names", strings.Join(c.Names, " ")), declarative.Text("author", domain.OthersText(c.Author)),
		declarative.Toned("kind", kind, tone), declarative.Text("age", strings.Repeat(" ", max(0, 4-len(age)))+age))
}
