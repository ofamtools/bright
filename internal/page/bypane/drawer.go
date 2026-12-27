package bypane

import (
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	sideTerminal   = "terminal"
	minDrawerRows  = 5
	minContentRows = 7
)

// ToggleDrawer toggles the live terminal drawer on the By pane page.
func ToggleDrawer() page.Command { return page.Command{Name: "toggle_drawer"} }

// Zoom toggles full-height zoom for the By pane terminal drawer.
func Zoom() page.Command { return page.Command{Name: "drawer_zoom"} }

func (p *Page) drawerVisible() bool {
	return p.drawerOpen && p.drawerAllowed && p.det.known()
}

func (p *Page) closeDrawer() {
	p.drawerOpen = false
	p.drawerZoom = false
	if p.side == sideTerminal {
		if p.prevSide == sideContent && p.det.known() {
			p.side = sideContent
		} else {
			p.side = sidePanes
		}
	}
}

func (p *Page) toggleDrawer() []page.Effect {
	if !p.drawerAllowed {
		return []page.Effect{page.Status{Text: "Terminal drawer is disabled (setting: ui.by_pane_terminal_drawer)"}}
	}
	if !p.det.known() {
		return []page.Effect{page.Status{Text: "Select a pane first", IsErr: true}}
	}
	if p.drawerOpen {
		p.closeDrawer()
		return []page.Effect{page.Status{Text: "Closed terminal drawer"}}
	}
	if p.side != sideTerminal {
		p.prevSide = p.side
	}
	p.drawerOpen = true
	p.side = sideTerminal
	if !p.det.pane().open {
		return []page.Effect{page.Status{Text: "Terminal drawer open (this pane is closed · v closes)"}}
	}
	return []page.Effect{page.Status{Text: "Terminal drawer open · enter/i attach · z zoom · v close · esc panes"}}
}

func (p *Page) toggleDrawerZoom() []page.Effect {
	if !p.drawerVisible() {
		return nil
	}
	p.drawerZoom = !p.drawerZoom
	if p.drawerZoom {
		p.side = sideTerminal
		return []page.Effect{page.Status{Text: "Terminal drawer zoomed (z split · v close)"}}
	}
	return []page.Effect{page.Status{Text: "Terminal drawer split (z zoom · v close)"}}
}

func (p *Page) attachDrawer() []page.Effect {
	if !p.det.known() {
		return nil
	}
	if !p.det.pane().open {
		return []page.Effect{page.Status{Text: "This pane is closed — no live terminal to attach", IsErr: true}}
	}
	return []page.Effect{page.Attach{Pane: p.paneID, OnAgents: false}}
}

func (p *Page) placeDrawer(lay *layout) {
	if !p.drawerVisible() {
		return
	}
	avail := lay.footY - 3
	if avail < minDrawerRows {
		return
	}
	lay.termOpen = true
	if p.drawerZoom || avail < minDrawerRows+minContentRows {
		lay.termFull = true
		lay.termY = 2
		lay.termH = lay.footY - 2
		return
	}
	drawerH := max(minDrawerRows+2, avail*55/100)
	if avail-drawerH < minContentRows {
		drawerH = max(minDrawerRows, avail-minContentRows)
	}
	lay.termY = lay.footY - drawerH
	lay.termH = drawerH
}

func (p *Page) drawDrawer(c page.Canvas, lay layout) {
	if !lay.termOpen || lay.termH < 2 || !p.det.known() {
		return
	}
	r, pal := c.Area, c.Palette
	x, w := r.X+lay.x, lay.w
	hy := r.Y + lay.termY
	focused := p.side == sideTerminal && c.Live

	hdrBG := pal.Surface
	titleFG := pal.Cyan
	if focused {
		hdrBG = pal.FocusBg
		titleFG = pal.Text
	}
	c.Screen.FillRect(render.Rect{X: x, Y: hy, W: w, H: 1}, ' ', pal.Text, hdrBG, 0)
	if focused {
		c.Screen.SetCell(x-2, hy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
		for i := 1; i < lay.termH; i++ {
			c.Screen.SetCell(x-2, hy+i, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
		}
	}
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: hy, W: w, H: 1}, Scope: "page", Kind: "drawer", ID: p.paneID})

	// Close & zoom controls at the right edge of the header.
	right := x + w
	closeLabel := "[×]"
	closeW := runewidth.StringWidth(closeLabel)
	if right-closeW > x+12 {
		c.Screen.DrawText(right-closeW, hy, closeW, closeLabel, pal.Muted, hdrBG, 0)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: right - closeW, Y: hy, W: closeW, H: 1}, Scope: "page", Kind: "drawer_close", ID: p.paneID})
		right -= closeW + 1
	}
	zoomLabel := "[z]"
	if p.drawerZoom {
		zoomLabel = "[▾]"
	}
	zoomW := runewidth.StringWidth(zoomLabel)
	if right-zoomW > x+16 {
		c.Screen.DrawText(right-zoomW, hy, zoomW, zoomLabel, pal.Muted, hdrBG, 0)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: right - zoomW, Y: hy, W: zoomW, H: 1}, Scope: "page", Kind: "drawer_zoom", ID: p.paneID})
		right -= zoomW + 2
	}

	// Reserve a right-side strip for the shell's truthful LIVE / NON-LIVE / COPY MODE header.
	var hdrRect render.Rect
	if p.det.pane().open && right-x >= 36 {
		statusW := min(30, (right-x)/2)
		hdrRect = render.Rect{X: right - statusW, Y: hy, W: statusW, H: 1}
		right -= statusW + 2
	}

	label := "▾ TERMINAL · " + p.det.pane().title
	if !p.det.pane().open {
		label += " (closed)"
	}
	c.Screen.DrawTruncated(x+1, hy, max(0, right-(x+1)), label, titleFG, hdrBG, vt.AttrBold)

	bodyRect := render.Rect{X: x, Y: hy + 1, W: w, H: lay.termH - 1}
	if bodyRect.H <= 0 || bodyRect.W <= 0 {
		return
	}
	if !p.det.pane().open {
		c.Screen.FillRect(bodyRect, ' ', pal.Muted, pal.Bg, 0)
		c.Screen.DrawTruncated(bodyRect.X+1, bodyRect.Y+1, max(0, bodyRect.W-2), "This pane is closed — no live terminal running. Select an open pane or press v to close.", pal.Muted, pal.Bg, vt.AttrItalic)
		c.Screen.AddHit(render.HitZone{Rect: bodyRect, Scope: "page", Kind: "drawer", ID: p.paneID})
		return
	}
	if c.Terminal != nil {
		c.Terminal(page.Terminal{
			Pane:    p.paneID,
			Area:    bodyRect,
			Header:  hdrRect,
			Focused: focused,
		})
	}
}
