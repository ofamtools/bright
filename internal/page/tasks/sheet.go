package tasks

import (
	"embed"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

// sheet draws one of the views in views/. It keeps nothing between two pictures but the compiled view: the
// page says each time what stands on it, and paints the canvases that the view names.
type sheet struct {
	host    *declarative.Host
	reading declarative.Reading
	paint   func(canvas string, at declarative.Place)
}

//go:embed views/*.json
var views embed.FS

// canvases are what Go paints on each sheet.
var canvases = map[string][]string{
	"bar":     {"zone"},
	"outline": {"bar", "marker", "title", "today", "text", "badges", "tags", "cells", "strip", "dots", "hit"},
	"dock":    {"head", "row", "subagents"},
	"modal":   {"head", "list"},
	"head":    {"text"},
	"hub":     {"line"},
}

func newSheets() map[string]*sheet {
	out := map[string]*sheet{}
	for name := range canvases {
		out[name] = newSheet(name)
	}
	return out
}

func newSheet(name string) *sheet {
	view, err := views.ReadFile("views/" + name + ".json")
	if err != nil {
		panic(err.Error())
	}
	x := &sheet{}
	painters := map[string]declarative.Painter{}
	for _, name := range canvases[name] {
		painters[name] = func(at declarative.Place) { x.paint(name, at) }
	}
	x.host = declarative.New(declarative.Spec{
		View: view, Arrange: presenter.NewOutline, Painters: painters,
		Read: func(page.Snapshot) declarative.Reading { return x.reading },
	})
	return x
}

func (x *sheet) draw(c page.Canvas, area render.Rect, values []value.Field, lines []declarative.Line, paint func(string, declarative.Place), s page.Snapshot) {
	if area.W <= 0 || area.H <= 0 {
		return
	}
	x.reading = declarative.Reading{Values: func() []value.Field { return values }, Lines: lines}
	x.paint = paint
	c.Area, c.Live = area, true // the page itself says what is lit
	x.host.Reset()
	x.host.Draw(c, s)
}

func number(name string, n int) value.Field { return value.Field{Name: name, Value: value.IntOf(n)} }
