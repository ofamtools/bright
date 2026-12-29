package declarative

import (
	"cmp"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/renderer"
	"ofam.dev/o-tui/value"
	"ofam.dev/o-tui/views"
)

// Painter draws what Go still draws by itself, such as the things of What's new, where the view has a canvas
// with its name.
type Painter func(Place)

// Place is the canvas of a Painter. Line is -1 outside the list, and Back is the color behind it.
type Place struct {
	Canvas   page.Canvas
	Snapshot page.Snapshot
	Rect     render.Rect
	Clip     render.Rect // the part of Rect that shows
	Line     int
	Focused  bool
	Active   bool // it is focused, and the keys go there
	Back     vt.Color
	Fore     vt.Color // and Attrs: as the tone and the weight of the canvas say
	Attrs    vt.Attr
}

// starGlyph is what the template star draws.
const starGlyph = render.StarGlyph

// tellScreen notes what the shell reads from a picture: where one can click, where records stand, and which
// signs of a status are in sight. Then the painters draw.
func (h *Host) tellScreen(c page.Canvas, s page.Snapshot, tree renderer.LayoutTree, height int) {
	for t := range tree.Texts() {
		tellSign(c.Screen, t)
	}
	win, items := h.rows.Window(height)
	scope := cmp.Or(h.spec.Scope, "page")
	last := 0 // boxes come in the order of the rows
	row := func(ref value.Ref) int {
		for i := range items {
			if at := (last + i) % len(items); items[at].Ref() == ref {
				last = at
				return win.First + at
			}
		}
		return win.First
	}
	var pins []int
	var pinned []presenter.ItemPresenter
	if p, ok := h.rows.(presenter.PinnedPresenter); ok {
		pins, pinned = p.Pinned(height)
	}
	for b := range tree.Boxes() {
		at := rectOf(b.Clip)
		ref := b.Scope.Ref
		switch b.Scope.Trait {
		case "":
		case "row":
			c.Screen.AddHit(render.HitZone{Rect: at, Scope: scope, Kind: "row", ID: h.idOf(ref), Index: row(ref)})
		case "section":
			i, _ := h.data.index(ref.ID)
			c.Screen.AddHit(render.HitZone{Rect: at, Scope: scope, Kind: "section", ID: h.data.section(i), Index: row(ref)})
		default:
			if strings.HasSuffix(string(b.Scope.Trait), "_row") { // a row of one of several lists
				n := row(ref)
				if i := slices.IndexFunc(pinned, func(it presenter.ItemPresenter) bool { return it.Ref() == ref }); i >= 0 {
					n = pins[i]
				}
				c.Screen.AddHit(render.HitZone{Rect: at, Scope: scope, Kind: string(b.Scope.Trait), ID: h.idOf(ref), Index: n})
			} else {
				c.Screen.AddHit(render.HitZone{Rect: at, Scope: scope, Kind: string(b.Scope.Trait), ID: ref.ID})
			}
		}
		if b.Has("record") {
			if rec, ok := h.recordOf(ref); ok {
				c.Screen.MarkRecord(rec, at)
			}
		}
	}
	for b := range tree.Boxes() {
		if b.Kind != views.Canvas {
			continue
		}
		at := rectOf(b.Rect)
		if b.Canvas == "scroll" {
			c.Screen.DrawScrollBadge(at.X+at.W, at.Y, win.First, win.Total-win.After-win.First, win.Total, c.Palette, c.Palette.Bg)
			continue
		}
		paint, ok := h.spec.Painters[b.Canvas]
		if !ok {
			continue
		}
		clip := rectOf(b.Clip)
		p := Place{
			Canvas: c, Snapshot: s, Rect: at, Clip: clip, Line: -1, Back: c.Screen.CellAt(clip.X, clip.Y).BG,
			Fore: vt.Color(h.theme.Color(cmp.Or(b.Style.Tone, "text"))), Attrs: vt.Attr(b.Style.Attrs()),
		}
		if i, ok := h.data.index(b.Scope.Ref.ID); ok {
			p.Line, p.Focused = i, value.NodeID(b.Scope.Ref.ID) == h.state.Cursor
			p.Active = p.Focused && !h.reading.Away && !h.resting
		}
		paint(p)
	}
}

func rectOf(r value.Rect) render.Rect { return render.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H} }

// idOf is what the shell knows a line by: the ID of its record.
func (h *Host) idOf(ref value.Ref) string {
	rec, _ := h.recordOf(ref)
	return rec.ID
}

func (l lines) section(i int) string { return l.all[i].Section }

// tellSign notes a text that is a sign of its own, such as a status word or the star.
func tellSign(screen *render.Screen, t renderer.PlacedText) {
	spec, ok := domain.IndicatorSpec{}, false
	if t.Text == starGlyph {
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

// themeOf names the colors of a palette that say what a part is.
func themeOf(pal render.Palette) value.Theme {
	t := value.Theme{ID: "palette " + pal.Name}
	accent := pal.Accent
	if accent == pal.Focus || accent == pal.FocusBg {
		accent = pal.SemanticColor("accent")
	}
	for _, c := range []struct {
		name string
		is   vt.Color
	}{
		{"text", pal.Text}, {"dim", pal.TextDim}, {"bg", pal.Bg}, {"surface", pal.Surface}, {"surfaceHi", pal.SurfaceHi},
		{"border", pal.Border}, {"focus", pal.Focus}, {"focusBg", pal.FocusBg}, {"accent", accent},
	} {
		t.Tokens = append(t.Tokens, value.Token{Name: c.name, Color: value.FormatColor(value.Color(c.is))})
	}
	return t
}

// colorsFor adds the colors that say what something means. They go through SemanticColor, so that nothing but
// the focus ever has the color of the focus.
func (h *Host) colorsFor(tones []string) {
	for _, name := range tones {
		if !slices.ContainsFunc(h.theme.Tokens, func(t value.Token) bool { return t.Name == name }) {
			color := value.FormatColor(value.Color(h.palette.SemanticColor(name)))
			h.theme.Tokens = append(h.theme.Tokens, value.Token{Name: name, Color: color})
		}
	}
}
