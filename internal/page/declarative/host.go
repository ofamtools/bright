// Package declarative adapts ofam.dev/o-tui/host to Mabuchii's page.Snapshot,
// page.Intent, page.Effect, domain.Record, and indicator metadata.
package declarative

import (
	"encoding/json"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/host"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/renderer"
	"ofam.dev/o-tui/value"
)

const (
	// Rows is the name that the lines of a page have in its view.
	Rows = host.Rows
	// DefaultHeadingSpaceBefore is the universal blank-line margin above a heading component.
	DefaultHeadingSpaceBefore = host.DefaultHeadingSpaceBefore
	// DefaultHeadingSpaceAfter is the universal blank-line margin below a heading component.
	DefaultHeadingSpaceAfter = host.DefaultHeadingSpaceAfter
	// DefaultHeadingHeight is the default vertical height of a heading (before + line + after).
	DefaultHeadingHeight = host.DefaultHeadingHeight
)

// Arrange makes the presenter of the lines: presenter.NewList, NewTable or NewOutline.
type Arrange = host.Arrange

// Word is a piece of a text that has several colors.
type Word = host.Word

// Text, Toned, Flag, and Words build common field values for declarative rows.
func Text(name, text string) value.Field        { return host.Text(name, text) }
func Flag(name string, on bool) value.Field     { return host.Flag(name, on) }
func Toned(name, text, tone string) value.Field { return host.Toned(name, text, tone) }
func Words(name string, all ...Word) value.Field {
	return host.Words(name, all...)
}

// Line is one row of a page. Its Key tells it from the others and stays the same after an update.
type Line struct {
	Key          string
	Section      string
	Heading      bool
	Height       int
	Under        int
	Pinned       bool
	Above, Below int
	Active       func() int
	Caret        *int
	Record       domain.Record
	Values       func() []value.Field
}

// Reading is what a page has to show.
type Reading struct {
	Values func() []value.Field
	Lines  []Line
	Away   bool
	Pins   int
	Wake   time.Time
}

// Painter draws what Go still draws by itself on a named canvas in the view.
type Painter func(Place)

// Place is the canvas of a Painter. Line is -1 outside the list, and Back is the color behind it.
type Place struct {
	Canvas   page.Canvas
	Snapshot page.Snapshot
	Rect     render.Rect
	Clip     render.Rect
	Line     int
	Focused  bool
	Active   bool
	Back     vt.Color
	Fore     vt.Color
	Attrs    vt.Attr
}

// Spec is what a page hands to its host.
type Spec struct {
	View              []byte
	Arrange           Arrange
	HeadingLines, Gap int
	Sticky            bool
	Outline           presenter.OutlineRules
	MinW, MinH        int
	Chrome            int
	Tall              bool
	Margin            bool
	Stays             bool
	Stamp             func(page.Snapshot) string
	Read              func(page.Snapshot) Reading
	Do                func(page.Intent, page.Snapshot) ([]page.Effect, bool)
	Painters          map[string]Painter
	Moved             func()
	Scope             string
}

// Host is the state of one declarative Mabuchii page, delegating layout, scrolling,
// folding, hit zones, and persistence to ofam.dev/o-tui/host.
type Host struct {
	core     *host.Host
	records  []domain.Record
	hasStamp bool
}

type mabuchiiSnapshot struct {
	snap page.Snapshot
}

func (b mabuchiiSnapshot) ScrollPastEnd() bool {
	return b.snap == nil || b.snap.Flag(domain.ScrollPastEndSetting, true)
}

func wrapSnap(s page.Snapshot) host.Snapshot {
	if s == nil {
		return nil
	}
	return mabuchiiSnapshot{snap: s}
}

func unwrapSnap(s host.Snapshot) page.Snapshot {
	if b, ok := s.(mabuchiiSnapshot); ok {
		return b.snap
	}
	return nil
}

// New compiles the view in spec and returns a Host.
func New(spec Spec) *Host {
	h := &Host{}
	hs := host.Spec{
		View:         spec.View,
		Arrange:      spec.Arrange,
		HeadingLines: spec.HeadingLines,
		Gap:          spec.Gap,
		Sticky:       spec.Sticky,
		Outline:      spec.Outline,
		MinW:         spec.MinW,
		MinH:         spec.MinH,
		Chrome:       spec.Chrome,
		Tall:         spec.Tall,
		Margin:       spec.Margin,
		Stays:        spec.Stays,
		Moved:        spec.Moved,
		Scope:        spec.Scope,
	}
	if spec.Stamp != nil {
		h.hasStamp = true
		hs.Stamp = func(s host.Snapshot) string { return spec.Stamp(unwrapSnap(s)) }
	}
	if spec.Read != nil {
		hs.Read = func(s host.Snapshot) host.Reading {
			r := spec.Read(unwrapSnap(s))
			lines := make([]host.Line, len(r.Lines))
			recs := make([]domain.Record, len(r.Lines))
			for i, l := range r.Lines {
				recs[i] = l.Record
				lines[i] = host.Line{
					Key:     l.Key,
					Section: l.Section,
					Heading: l.Heading,
					Height:  l.Height,
					Under:   l.Under,
					Pinned:  l.Pinned,
					Above:   l.Above,
					Below:   l.Below,
					Active:  l.Active,
					Caret:   l.Caret,
					HitID:   l.Record.ID,
					Values:  l.Values,
				}
			}
			h.records = recs
			return host.Reading{
				Values: r.Values,
				Lines:  lines,
				Away:   r.Away,
				Pins:   r.Pins,
				Wake:   r.Wake,
			}
		}
	}
	if spec.Do != nil {
		hs.Do = func(in host.Intent, s host.Snapshot) ([]host.Effect, bool) {
			effs, handled := spec.Do(fromHostIntent(in), unwrapSnap(s))
			return toHostEffects(effs), handled
		}
	}
	if len(spec.Painters) > 0 {
		hs.Painters = make(map[string]host.Painter, len(spec.Painters))
		for name, fn := range spec.Painters {
			paint := fn
			hs.Painters[name] = func(p host.Place) {
				c, _ := p.Canvas.User.(page.Canvas)
				paint(Place{
					Canvas:   c,
					Snapshot: unwrapSnap(p.Snapshot),
					Rect:     p.Rect,
					Clip:     p.Clip,
					Line:     p.Line,
					Focused:  p.Focused,
					Active:   p.Active,
					Back:     p.Back,
					Fore:     p.Fore,
					Attrs:    p.Attrs,
				})
			}
		}
	}
	h.core = host.New(hs)
	return h
}

func (h *Host) WakeAt() time.Time             { return h.core.WakeAt() }
func (h *Host) Size() (w, hi int)             { return h.core.Size() }
func (h *Host) Refresh(s page.Snapshot)       { h.core.Refresh(wrapSnap(s)) }
func (h *Host) Current() (int, bool)          { return h.core.Current() }
func (h *Host) At() int                       { return h.core.At() }
func (h *Host) Select(row int)                { h.core.Select(row) }
func (h *Host) Listed() []int                 { return h.core.Listed() }
func (h *Host) Open(key string) bool          { return h.core.Open(key) }
func (h *Host) Folded() []string              { return h.core.Folded() }
func (h *Host) SetOpen(key string, open bool) { h.core.SetOpen(key, open) }
func (h *Host) Focus(key string) bool         { return h.core.Focus(key) }
func (h *Host) Show(key, inside string, s page.Snapshot) {
	h.core.Show(key, inside, wrapSnap(s))
}
func (h *Host) Reset()            { h.records = nil; h.core.Reset() }
func (h *Host) ScrollTop(top int) { h.core.ScrollTop(top) }
func (h *Host) Area(canvas string) (value.Rect, bool) {
	return h.core.Area(canvas)
}
func (h *Host) Place(s page.Snapshot) list.Kept {
	return h.core.Place(wrapSnap(s))
}
func (h *Host) Return(to list.Kept, s page.Snapshot) {
	h.core.Return(to, wrapSnap(s))
}
func (h *Host) Keep(s page.Snapshot, own ...value.Field) value.Fields {
	return h.core.Keep(wrapSnap(s), own...)
}
func (h *Host) Resume(raw json.RawMessage, s page.Snapshot) {
	h.core.Resume(raw, wrapSnap(s))
}

func (h *Host) Do(in page.Intent, s page.Snapshot) []page.Effect {
	ws := wrapSnap(s)
	var oldW, oldH int
	_, isSettle := in.(page.Settle)
	if isSettle && h.hasStamp {
		oldW, oldH = h.core.Size()
	}
	out := fromHostEffects(h.core.Do(toHostIntent(in), ws))
	if isSettle && h.hasStamp {
		if newW, newH := h.core.Size(); newW != oldW || newH != oldH {
			h.core.Do(toHostIntent(in), ws)
		}
	}
	return out
}

func (h *Host) Facts(s page.Snapshot) page.Facts {
	ws := wrapSnap(s)
	if h.hasStamp {
		h.core.Refresh(ws)
	}
	hf := h.core.Facts(ws)
	f := page.Facts{
		Cursor: page.Cursor{
			At:          hf.Cursor.At,
			Size:        hf.Cursor.Size,
			Chrome:      hf.Cursor.Chrome,
			RowHeight:   hf.Cursor.RowHeight,
			ViewTop:     hf.Cursor.ViewTop,
			ViewBottom:  hf.Cursor.ViewBottom,
			HasViewport: hf.Cursor.HasViewport,
			InHistory:   hf.Cursor.InHistory,
		},
	}
	if hf.HasFocused {
		f.Focused, f.HasFocused = h.record(hf.Line)
	}
	return f
}

func (h *Host) Draw(c page.Canvas, s page.Snapshot) {
	hc := host.Canvas{
		Screen:  c.Screen.Core(),
		Area:    c.Area,
		Palette: c.Palette,
		Live:    c.Live,
		OnText:  func(t renderer.PlacedText) { tellSign(c.Screen, t) },
		OnMark: func(line int, _ value.Ref, at render.Rect) {
			if rec, ok := h.record(line); ok {
				c.Screen.MarkRecord(rec, at)
			}
		},
		User: c,
	}
	ws := wrapSnap(s)
	if h.hasStamp {
		h.core.Refresh(ws)
	}
	h.core.Draw(hc, ws)
}

// Record is what a line of the last Reading stands for.
func (h *Host) Record(line int) domain.Record {
	rec, _ := h.record(line)
	return rec
}

func (h *Host) record(line int) (domain.Record, bool) {
	if line < 0 || line >= len(h.records) {
		return domain.Record{}, false
	}
	rec := h.records[line]
	return rec, !rec.Ref().IsZero()
}

func tellSign(screen *render.Screen, t renderer.PlacedText) {
	spec, ok := domain.IndicatorSpec{}, false
	if t.Text == render.StarGlyph {
		spec, ok = domain.LookupIndicatorByKey("badge:star")
	} else if len(t.Text) <= 20 {
		spec, ok = domain.LookupExactStatusText(t.Text)
	}
	if ok {
		screen.RecordIndicator(render.RenderedIndicator{
			Key: spec.Key, Label: spec.Label, Glyph: spec.Glyph, ColorToken: spec.ColorToken, Category: spec.Category, Meaning: spec.Meaning,
			BadgeRect: render.Rect{X: t.Rect.X, Y: t.Rect.Y, W: t.Rect.W, H: 1},
		})
	}
}

func toHostIntent(in page.Intent) host.Intent {
	switch in := in.(type) {
	case page.Settle:
		return host.Settle{W: in.W, H: in.H, Covered: in.Covered, Scrolloff: in.Scrolloff}
	case page.Select:
		return host.Select{Index: in.Index}
	case page.Wheel:
		return host.Wheel{Delta: in.Delta, Kind: in.Kind, ID: in.ID, X: in.X, Y: in.Y}
	case page.JumpRoot:
		return host.JumpRoot{Delta: in.Delta}
	case page.Click:
		return host.Click{Kind: in.Kind, ID: in.ID, Index: in.Index, Sub: in.Sub, X: in.X, Y: in.Y, Double: in.Double}
	case page.Command:
		return host.Command{Name: in.Name, N: in.N, Arg: in.Arg}
	default:
		return host.CustomIntent{Value: in}
	}
}

func fromHostIntent(in host.Intent) page.Intent {
	switch in := in.(type) {
	case host.Settle:
		return page.Settle{W: in.W, H: in.H, Covered: in.Covered, Scrolloff: in.Scrolloff}
	case host.Select:
		return page.Select{Index: in.Index}
	case host.Wheel:
		return page.Wheel{Delta: in.Delta, Kind: in.Kind, ID: in.ID, X: in.X, Y: in.Y}
	case host.JumpRoot:
		return page.JumpRoot{Delta: in.Delta}
	case host.Click:
		return page.Click{Kind: in.Kind, ID: in.ID, Index: in.Index, Sub: in.Sub, X: in.X, Y: in.Y, Double: in.Double}
	case host.Command:
		return page.Command{Name: in.Name, N: in.N, Arg: in.Arg}
	case host.CustomIntent:
		pi, _ := in.Value.(page.Intent)
		return pi
	default:
		return nil
	}
}

func toHostEffects(effs []page.Effect) []host.Effect {
	if len(effs) == 0 {
		return nil
	}
	out := make([]host.Effect, len(effs))
	for i, e := range effs {
		out[i] = e
	}
	return out
}

func fromHostEffects(effs []host.Effect) []page.Effect {
	if len(effs) == 0 {
		return nil
	}
	out := make([]page.Effect, len(effs))
	for i, e := range effs {
		if pe, ok := e.(page.Effect); ok {
			out[i] = pe
		}
	}
	return out
}
