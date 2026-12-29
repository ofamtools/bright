package opus

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/proto"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// tooSmall draws the honest floor state and reports whether it was needed.
func tooSmall(c canvas, w, h int, p render.Palette) bool {
	if c.w() >= w && c.h() >= h {
		return false
	}
	fg := p.TextDim
	if c.isOn() {
		fg = p.Text
	}
	c.text(0, 0, "too small", fg)
	c.text(0, 1, fmt.Sprintf("needs %d×%d", w, h), p.Muted)
	return true
}

// pane draws one bordered panel. Focus is carried by border weight first, so it
// survives without colour, and by the focus colour second.
func pane(c canvas, title, note string, focused bool, p render.Palette) canvas {
	if c.w() < 4 || c.h() < 2 {
		return c.sub(0, 0, 0, 0)
	}
	edge, name := p.Border, tx(title, p.TextDim)
	corners, h, v := []rune("┌┐└┘"), '─', '│'
	if focused {
		edge, name = p.Focus, bo(title, p.Text)
		corners, h, v = []rune("┏┓┗┛"), '━', '┃'
	}
	r, b := c.w()-1, c.h()-1
	c.hline(1, 0, r-1, h, edge)
	c.hline(1, b, r-1, h, edge)
	c.vline(0, 1, b-1, v, edge)
	c.vline(r, 1, b-1, v, edge)
	for i, at := range [][2]int{{0, 0}, {r, 0}, {0, b}, {r, b}} {
		c.cell(at[0], at[1], corners[i], edge, 0)
	}
	x := c.spans(2, 0, r-3, tx(" ", edge), name, tx(" ", edge))
	if note != "" && x+width(note)+3 < r {
		c.right(r-1, 0, tx(" "+note+" ", p.Muted))
	}
	return c.sub(2, 1, c.w()-4, c.h()-2)
}

// footer lays hints out as "key action ⋅ key action" and drops them from the
// right, always keeping the last one, until they fit.
func footer(c canvas, y int, hs []proto.Hint, p render.Palette) {
	build := func(hs []proto.Hint) []span {
		var out []span
		for i, h := range hs {
			if i > 0 {
				out = append(out, tx(" ⋅ ", p.Muted))
			}
			key, label := bo(strings.NewReplacer("up/down", "↑↓", "left/right", "←→", "backtab", "shift+tab").Replace(h.Key), p.Accent), tx(" "+h.Label, p.TextDim)
			if !c.isOn() {
				// These keys do nothing until the keyboard is here.
				key.fg, label.fg = p.Muted, p.Muted
			}
			out = append(out, key, label)
		}
		return out
	}
	line := build(hs)
	for len(hs) > 2 && spansWidth(line) > c.w()-2 {
		hs = append(append([]proto.Hint(nil), hs[:len(hs)-2]...), hs[len(hs)-1])
		line = build(hs)
	}
	c.spans(1, y, c.w()-2, line...)
}

func stateColor(state string, p render.Palette) vt.Color {
	switch state {
	case "working", "running", "doing", "draft", "changes", "dirty":
		return p.Amber
	case "needs input", "failed", "failing", "blocked", "ERROR":
		return p.Rose
	case "done", "passed", "passing", "approved", "ready", "clean", "ok":
		return p.Emerald
	case "merged":
		return p.Violet
	case "review", "queued", "in review":
		return p.Blue
	}
	return p.Muted
}

// rich colours one line of detail text by how it starts.
func rich(s string, p render.Palette) []span {
	body := strings.TrimLeft(s, " ")
	switch {
	case strings.HasPrefix(body, "# "):
		return []span{bo(body[2:], p.Text)}
	case strings.HasPrefix(body, "✓"):
		return []span{tx("✓", p.Emerald), tx(strings.TrimPrefix(body, "✓"), p.TextDim)}
	case strings.HasPrefix(body, "✗"):
		return []span{tx(s, p.Rose)}
	case strings.HasPrefix(body, "!"):
		return []span{tx(s, p.Amber)}
	case strings.HasPrefix(body, "$ "):
		return []span{tx("$ ", p.Muted), tx(body[2:], p.Cyan)}
	case strings.HasPrefix(s, "+"):
		return []span{tx(s, p.Emerald)}
	case strings.HasPrefix(s, "-"):
		return []span{tx(s, p.Rose)}
	}
	if name, value, ok := strings.Cut(s, "::"); ok {
		return []span{tx(fmt.Sprintf("%-10s", name), p.Muted), tx(value, p.Text)}
	}
	return []span{tx(s, p.TextDim)}
}

// modal clears a centred box for a dialog and returns its inside.
func modal(c canvas, w, h int, title string, edge vt.Color, p render.Palette) canvas {
	w, h = min(w, c.w()-2), min(h, c.h())
	box := c.sub((c.w()-w)/2, max((c.h()-h)/3, 0), w, h)
	box.fill(p.Surface)
	in := box.frame(edge)
	box.spans(2, 0, w-4, tx(" ", edge), bo(title, p.Text), tx(" ", edge))
	return in.inset(2, 1)
}
