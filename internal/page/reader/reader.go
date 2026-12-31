// Package reader is the window that shows a whole file: Markdown laid out, JSON as an outline,
// CSV as a table and code with colours.
package reader

import (
	"path/filepath"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
	oreader "ofam.dev/o-tui/reader"
	oscreen "ofam.dev/o-tui/screen"
)

// File is what to read. Cut says that the file on the disk goes on after Text.
type File struct {
	Path string
	Text string
	Cut  bool
}

type readingContent struct {
	reading view.Reading
	screen  **render.Screen
}

func (rc readingContent) Format() string { return rc.reading.Format() }
func (rc readingContent) Len() int       { return rc.reading.Len() }
func (rc readingContent) Draw(_ *oscreen.Screen, i, x, y, w int, fg, bg vt.Color, pal oscreen.Palette) {
	if rc.screen != nil && *rc.screen != nil {
		rc.reading.Draw(*rc.screen, i, x, y, w, fg, bg, pal)
	}
}

type Page struct {
	core  *oreader.View
	file  File
	style view.MarkdownStyle
	scr   *render.Screen
}

func newPage(file File) *Page {
	p := &Page{file: file}
	doc := oreader.Document{
		Path:      file.Path,
		Title:     filepath.Base(file.Path),
		Subtitle:  domain.ShortCwd(filepath.Dir(file.Path)),
		Text:      file.Text,
		Truncated: file.Cut,
	}
	p.core = oreader.New(doc, oreader.Options{
		Layout: func(d oreader.Document, width int, plain bool) oreader.Content {
			style := p.style
			if plain {
				style = view.AsWritten
			}
			return readingContent{
				reading: view.Read(filepath.Base(d.Path), d.Text, width, style),
				screen:  &p.scr,
			}
		},
	})
	return p
}

// Spec reads one file. The text is there already, so that drawing reads nothing.
func Spec(file File) page.Spec {
	defs := oreader.DefaultKeys()
	keys := make([]page.Key, len(defs))
	for i, k := range defs {
		keys[i] = page.Key{Name: k.Key, Mode: k.Mode, Intent: page.Command{Name: k.Command}}
	}
	return page.Spec{
		New:  func() page.Page { return newPage(file) },
		Keys: keys,
	}
}

// Facts makes the first line in view the cursor, so that j, k and all other motions scroll.
func (p *Page) Facts(page.Snapshot) page.Facts {
	c := p.core.Cursor()
	return page.Facts{
		Cursor: page.Cursor{At: c.At, Size: c.Size, RowHeight: c.RowHeight},
		Places: []string{p.file.Path},
	}
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Settle:
		if s != nil && !p.core.Chosen() {
			rec, _ := s.Record(domain.Ref{Kind: "setting", ID: "ui.file_reader"})
			p.core.SetPlain(rec.StringProp("value") == "plain")
		}
		style := view.ReadingStyle(s, false)
		styleChanged := style != p.style
		p.style = style
		p.core.Settle(in.W, in.H)
		if styleChanged {
			p.core.ForceRelayout()
		}
	case page.Select:
		p.core.Select(in.Index)
	case page.Command:
		switch ev := p.core.Command(in.Name).(type) {
		case oreader.Close:
			return []page.Effect{page.Close{}}
		case oreader.Action:
			switch ev.Name {
			case "copy_path":
				return []page.Effect{page.Run{Action: "file.copy_path", Args: map[string]any{"path": ev.Path}}}
			case "open":
				return []page.Effect{page.Close{}, page.Run{Action: "file.open_mabuchii", Args: map[string]any{"path": ev.Path}}}
			}
		}
	}
	return nil
}

func (p *Page) Draw(c page.Canvas, _ page.Snapshot) {
	if c.Screen == nil {
		return
	}
	p.scr = c.Screen
	defer func() { p.scr = nil }()
	p.core.Draw(c.Screen.Core(), c.Area, c.Palette)
}
