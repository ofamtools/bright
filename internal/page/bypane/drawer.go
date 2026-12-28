package bypane

import (
	"bright/internal/page"
	"bright/internal/page/declarative"
	"bright/internal/render"
	"bright/internal/tui/value"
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

func (p *Page) readDrawer(page.Snapshot) declarative.Reading {
	lay := p.layout()
	return declarative.Reading{Values: func() []value.Field {
		label := "▾ TERMINAL · " + p.det.pane().title
		if !p.det.pane().open {
			label += " (closed)"
		}
		zoom := "[z]"
		if p.drawerZoom {
			zoom = "[▾]"
		}
		return []value.Field{
			declarative.Text("paneID", p.paneID),
			declarative.Flag("termFocused", p.side == sideTerminal),
			declarative.Flag("paneOpen", p.det.pane().open),
			declarative.Text("drawerLabel", label),
			declarative.Text("zoomLabel", zoom),
			declarative.Flag("showClose", lay.w > 15),
			declarative.Flag("showZoom", lay.w > 22),
		}
	}}
}

func (p *Page) drawTerm(at declarative.Place) {
	if !p.det.known() || !p.det.pane().open || at.Canvas.Terminal == nil || at.Rect.H <= 0 || at.Rect.W <= 0 {
		return
	}
	var hdrRect render.Rect
	right := at.Rect.X + at.Rect.W - 9
	if right-at.Rect.X >= 36 {
		statusW := min(30, (right-at.Rect.X)/2)
		hdrRect = render.Rect{X: right - statusW, Y: at.Rect.Y - 1, W: statusW, H: 1}
	}
	at.Canvas.Terminal(page.Terminal{
		Pane:    p.paneID,
		Area:    at.Rect,
		Header:  hdrRect,
		Focused: p.side == sideTerminal && at.Canvas.Live,
	})
}
