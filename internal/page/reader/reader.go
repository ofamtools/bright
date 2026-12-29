// Package reader is the window that shows a whole file: Markdown laid out, JSON as an outline,
// CSV as a table and code with colours.
package reader

import (
	"fmt"
	"path/filepath"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
)

// File is what to read. Cut says that the file on the disk goes on after Text.
type File struct {
	Path string
	Text string
	Cut  bool
}

type Page struct {
	file   File
	lines  view.Reading
	w, h   int
	top    int
	plain  bool
	style  view.MarkdownStyle // what the settings say of a file that is not plain
	chosen bool               // the user switched it here, so the setting no longer counts
}

// Spec reads one file. The text is there already, so that drawing reads nothing.
func Spec(file File) page.Spec {
	return page.Spec{
		New: func() page.Page { return &Page{file: file} },
		Keys: []page.Key{
			key("esc", "close"), key("q", "close"), key("v", "switch"), key("y", "copy_path"),
			key("space", "page_down"), key("o", "record"),
		},
	}
}

func key(name, cmd string) page.Key {
	return page.Key{Name: name, Mode: "normal", Intent: page.Command{Name: cmd}}
}

// rows is how many lines of the file are in view, and last the highest first one.
func (p *Page) rows() int { return max(1, p.h-5) }
func (p *Page) last() int { return max(0, p.lines.Len()-p.rows()) }

// Facts makes the first line in view the cursor, so that j, k and all other motions scroll.
func (p *Page) Facts(page.Snapshot) page.Facts {
	return page.Facts{
		Cursor: page.Cursor{At: p.top, Size: p.last() + 1, RowHeight: 1},
		Places: []string{p.file.Path},
	}
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Settle:
		if !p.chosen {
			p.setPlain(s)
		}
		if style := view.ReadingStyle(s, false); in.W != p.w || style != p.style {
			p.w, p.style = in.W, style
			p.lay()
		}
		p.h = in.H
		p.scrollTo(p.top)
	case page.Select:
		p.scrollTo(in.Index)
	case page.Command:
		switch in.Name {
		case "close":
			return []page.Effect{page.Close{}}
		case "switch":
			p.plain, p.chosen = !p.plain, true
			p.lay()
			p.scrollTo(p.top)
		case "page_down":
			p.scrollTo(p.top + p.rows() - 1)
		case "copy_path":
			return []page.Effect{page.Run{Action: "file.copy_path", Args: map[string]any{"path": p.file.Path}}}
		case "record":
			return []page.Effect{page.Close{}, page.Run{Action: "file.open_bright", Args: map[string]any{"path": p.file.Path}}}
		}
	}
	return nil
}

func (p *Page) setPlain(s page.Snapshot) {
	if s == nil {
		return
	}
	rec, _ := s.Record(domain.Ref{Kind: "setting", ID: "ui.file_reader"})
	if plain := rec.StringProp("value") == "plain"; plain != p.plain {
		p.plain = plain
		p.lay()
	}
}

func (p *Page) lay() {
	if p.w <= 0 {
		return
	}
	style := p.style
	if p.plain {
		style = view.AsWritten
	}
	p.lines = view.Read(filepath.Base(p.file.Path), p.file.Text, p.w-4, style)
}

func (p *Page) scrollTo(top int) { p.top = max(0, min(top, p.last())) }

func (p *Page) Draw(c page.Canvas, _ page.Snapshot) {
	scr, r, pal := c.Screen, c.Area, c.Palette
	scr.DrawBox(r, pal.Focus, pal.Surface, true)
	x, w := r.X+2, r.W-4
	if w < 1 || r.H < 6 {
		return
	}
	how := p.lines.Format()
	if p.plain {
		how += ", as it is"
	}
	at := scr.DrawBadge(x, r.Y+1, x+w, how, pal.Bg, pal.Cyan, true) + 1
	at = scr.DrawTruncated(at, r.Y+1, x+w-at, filepath.Base(p.file.Path), pal.Text, pal.Surface, vt.AttrBold) + 2
	scr.DrawTruncated(at, r.Y+1, x+w-at, domain.ShortCwd(filepath.Dir(p.file.Path)), pal.Muted, pal.Surface, 0)
	for row := 0; row < p.rows() && p.top+row < p.lines.Len(); row++ {
		p.lines.Draw(scr, p.top+row, x, r.Y+3+row, w, pal.Text, pal.Surface, pal)
	}

	foot := r.Y + r.H - 2
	place := fmt.Sprintf("%d–%d of %d", p.top+1, min(p.lines.Len(), p.top+p.rows()), p.lines.Len())
	if p.file.Cut {
		place += ", and the file goes on"
	}
	other := "v as it is"
	if p.plain {
		other = "v laid out"
	}
	placeW := render.StringWidth(place)
	scr.DrawTruncated(x, foot, max(0, w-placeW-2), "j/k scroll · space page · "+other+" · y copy path · o its page · esc close", pal.Muted, pal.Surface, 0)
	if placeW < w {
		scr.DrawText(x+w-placeW, foot, placeW, place, pal.TextDim, pal.Surface, 0)
	}
}
