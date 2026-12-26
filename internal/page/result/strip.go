package result

import (
	"fmt"
	"slices"
	"strings"

	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const allActions = "All actions…"

// strip is the line of actions below the list: the most useful ones, and an entry for all.
type strip struct {
	fits  []page.Fit
	is    string // what fits was read for
	at    int
	focus bool // the actions have the focus, not the rows
	w     int
}

func (t *strip) resize(w int) { t.w = w }
func (t *strip) reset()       { *t = strip{w: t.w} }

// offer reads the actions when they are for something else than before, and stays on the
// same action if it is still there.
func (t *strip) offer(is string, read func() []page.Fit) {
	if is == t.is {
		return
	}
	was := ""
	if t.at < len(t.fits) {
		was = t.fits[t.at].Action
	}
	t.is, t.fits, t.at = is, read(), 0
	if i := slices.IndexFunc(t.fits, func(f page.Fit) bool { return f.Action == was }); i > 0 && i < t.chips() {
		t.at = i
	}
	t.focus = t.focus && len(t.fits) > 0
}

func (t strip) isEmpty() bool     { return len(t.fits) == 0 }
func (t strip) hasFocus() bool    { return t.focus }
func (t strip) all() []page.Fit   { return t.fits }
func (t *strip) setFocus(on bool) { t.focus = on && len(t.fits) > 0 }
func (t *strip) step(n int)       { t.goTo(t.at + n) }
func (t *strip) goTo(i int)       { t.at = max(0, min(i, t.chips())) }
func (t strip) find(id string) (page.Fit, bool) {
	if i := slices.IndexFunc(t.fits, func(f page.Fit) bool { return f.Action == id }); i >= 0 {
		return t.fits[i], true
	}
	return page.Fit{}, false
}

// current is the action in focus, or "" for the entry of all of them.
func (t strip) current() string {
	if t.at < t.chips() {
		return t.fits[t.at].Action
	}
	return ""
}

// chips is how many actions fit on the line, before the entry for all of them.
func (t strip) chips() int {
	room := t.w - runewidth.StringWidth(allActions) - 2
	for i, f := range t.fits {
		if room -= runewidth.StringWidth(f.Label) + 3; room < 0 {
			return i
		}
	}
	return len(t.fits)
}

// sentence says what will happen before it runs.
func (t strip) sentence(target string) string {
	f, ok := t.find(t.current())
	if !ok {
		return fmt.Sprintf("Search all %d actions for %s", len(t.fits), target)
	}
	text := f.Title + ": " + target
	if len(f.Asks) > 0 {
		text += " · asks for " + strings.Join(f.Asks, ", ")
	}
	if f.Confirms {
		text += " · asks before it runs"
	}
	return text
}

func (t strip) draw(c page.Canvas, x, y int, target string) {
	pal, w := c.Palette, t.w
	end := c.Screen.DrawTruncated(x, y, w, "DO WITH "+target+" ", pal.Cyan, pal.Bg, vt.AttrBold)
	c.Screen.DrawHLine(end, y, x+w-end, pal.Border, pal.Bg)
	cx := x
	for i := range t.chips() + 1 {
		label, on := allActions, i == t.at && t.focus && c.Live
		if i < t.chips() {
			label = t.fits[i].Label
		}
		fg, bg := pal.Text, pal.SurfaceHi
		if on {
			fg, bg = pal.Bg, pal.Focus
		}
		next := c.Screen.DrawBadge(cx, y+1, x+w+1, label, fg, bg, on)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: cx, Y: y + 1, W: next - cx, H: 1}, Scope: "page", Kind: "act", Index: i})
		cx = next + 1
	}
	c.Screen.DrawTruncated(x, y+2, w, t.sentence(target), pal.TextDim, pal.Bg, 0)
}
