package bypane

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

const sideTerminal, minDrawerRows, minContentRows = "terminal", 5, 7

// ToggleDrawer toggles the live terminal drawer on the By pane page.
func ToggleDrawer() page.Command { return page.Command{Name: "toggle_drawer"} }

// Zoom toggles full-height zoom for the By pane terminal drawer.
func Zoom() page.Command { return page.Command{Name: "drawer_zoom"} }

func (p *Page) drawerVisible() bool { return p.drawerOpen && p.drawerAllowed && p.det.known() }

func (p *Page) closeDrawer() {
	p.drawerOpen, p.drawerZoom = false, false
	if p.side == sideTerminal {
		p.side = map[bool]string{true: sideContent, false: sidePanes}[p.prevSide == sideContent && p.det.known()]
	}
}

func (p *Page) toggleDrawer(s page.Snapshot) []page.Effect {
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
	zoomKey := page.CommandKey(s, "by_pane", "drawer_zoom", 0, "z")
	closeKey := page.CommandKey(s, "by_pane", "toggle_drawer", 0, "v")
	attachKey := page.CommandKey(s, "by_pane", "drawer_attach", 0, "i")
	status := page.JoinHints(
		"Terminal drawer open",
		page.Hint("attach", "enter", attachKey),
		page.Hint("zoom", zoomKey),
		page.Hint("close", closeKey),
		page.Hint("panes", "esc"),
	)
	if !p.det.pane().open {
		status = "Terminal drawer open (" + page.JoinHints("this pane is closed", page.Hint("closes", closeKey)) + ")"
	}
	effs := []page.Effect{page.Status{Text: status}}
	if s != nil && s.Flag(domain.LivePaneAutoReadSetting, true) {
		effs = append(effs, page.PaneReadEffects(s, p.paneID)...)
	}
	return effs
}

func (p *Page) toggleDrawerZoom(s page.Snapshot) []page.Effect {
	if !p.drawerVisible() {
		return nil
	}
	p.drawerZoom = !p.drawerZoom
	zoomKey := page.CommandKey(s, "by_pane", "drawer_zoom", 0, "z")
	closeKey := page.CommandKey(s, "by_pane", "toggle_drawer", 0, "v")
	if p.drawerZoom {
		p.side = sideTerminal
		return []page.Effect{page.Status{Text: "Terminal drawer zoomed (" + page.JoinHints(page.Hint("split", zoomKey), page.Hint("close", closeKey)) + ")"}}
	}
	return []page.Effect{page.Status{Text: "Terminal drawer split (" + page.JoinHints(page.Hint("zoom", zoomKey), page.Hint("close", closeKey)) + ")"}}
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
		lay.termFull, lay.termY, lay.termH = true, 2, lay.footY-2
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
			text("paneID", p.paneID), flag("termFocused", p.side == sideTerminal), flag("paneOpen", p.det.pane().open),
			text("drawerLabel", label), text("zoomLabel", zoom), flag("showClose", lay.w > 15), flag("showZoom", lay.w > 22),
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
