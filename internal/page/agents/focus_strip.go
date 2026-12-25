package agents

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	settingFocusStrip  = "ui.agents_focus_strip"
	focusStripModeDots = "dots"
	focusStripModeList = "list"
	focusStripModeOff  = "off"
	maxListStripRows   = 4
	minPaneBoxHeight   = 5 // top border + header + >=2 terminal rows + bottom border
	dotsItemGap        = 2
)

// focusStripItem is the pure visual projection of one pane inside the focus strip.
type focusStripItem struct {
	name      string
	label     string
	status    string
	glyph     string
	glyphW    int
	dotCol    vt.Color
	spec      domain.IndicatorSpec
	hasSpec   bool
	attention bool
	activeW   int
	inactiveW int
}

// focusStripMode resolves setting:ui.agents_focus_strip ("dots" | "list" | "off", or bool).
// When the snapshot carries store settings (real app / seeded store), missing setting defaults
// to "dots" unless explicitly opted out via Flag; bare layout-only stubs with zero settings
// stay "off" unless opted in via Flag.
func focusStripMode(s page.Snapshot) string {
	if s == nil {
		return focusStripModeOff
	}
	hasSettings := false
	for rec := range s.Records("setting") {
		hasSettings = true
		if rec.ID != settingFocusStrip {
			continue
		}
		if raw, ok := rec.Props["value"]; ok && raw != nil {
			return parseFocusStripValue(raw)
		}
		return focusStripModeDots
	}
	if hasSettings {
		if !s.Flag(settingFocusStrip, true) {
			return focusStripModeOff
		}
		return focusStripModeDots
	}
	if s.Flag(settingFocusStrip, false) {
		return focusStripModeDots
	}
	return focusStripModeOff
}

func parseFocusStripValue(raw any) string {
	switch v := raw.(type) {
	case bool:
		if v {
			return focusStripModeDots
		}
		return focusStripModeOff
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "off", "false", "0", "no", "none":
			return focusStripModeOff
		case "list", "full", "expanded":
			return focusStripModeList
		case "dots", "dot", "compact", "true", "1", "yes", "on", "":
			return focusStripModeDots
		default:
			return focusStripModeDots
		}
	default:
		if domain.Truthy(v) {
			return focusStripModeDots
		}
		return focusStripModeOff
	}
}

func (p *Page) shouldDrawFocusStrip(mode, layout string, paneCount, bodyH int) bool {
	if mode == focusStripModeOff || paneCount <= 0 || bodyH < minPaneBoxHeight+1 {
		return false
	}
	return layout == "focus" || p.zoomed || paneCount > 1
}

func focusStripHeight(mode string, paneCount, bodyH int) int {
	if mode != focusStripModeList {
		return 1
	}
	avail := max(1, bodyH-minPaneBoxHeight)
	return min(paneCount, maxListStripRows, avail)
}

func paneDisplayName(pane page.Pane) string {
	if t := title(pane); t != "" {
		return t
	}
	if id := strings.TrimSpace(pane.Record.ID); id != "" {
		return id
	}
	return "pane"
}

func buildFocusStripItems(panes []page.Pane, maxNameW int, pal render.Palette) []focusStripItem {
	items := make([]focusStripItem, len(panes))
	for i, pane := range panes {
		status := strings.TrimSpace(pane.Record.StringProp("runStatus"))
		spec, hasSpec := domain.LookupStatusIndicator(status)
		glyph := "○"
		dotCol := pal.Muted
		if hasSpec {
			glyph = spec.Glyph
			dotCol = render.ResolveIndicatorColor(spec.ColorToken, pal)
		} else if status != "" {
			glyph = "●"
			dotCol = pal.SemanticColor(status)
		}
		if dotCol == pal.Focus || dotCol == pal.FocusBg {
			dotCol = pal.Cyan
		}
		glyphW := max(1, runewidth.StringWidth(glyph))
		name := paneDisplayName(pane)
		shortName := render.Truncate(name, maxNameW)
		label := fmt.Sprintf("%d:%s%s", i+1, domain.WaitingMark(pane.Record), shortName)
		labelW := runewidth.StringWidth(label)
		normStatus := strings.ToLower(status)
		attention := normStatus == "needs_input" || normStatus == "failed" || normStatus == "error" || normStatus == "blocked"
		items[i] = focusStripItem{
			name:      name,
			label:     label,
			status:    status,
			glyph:     glyph,
			glyphW:    glyphW,
			dotCol:    dotCol,
			spec:      spec,
			hasSpec:   hasSpec,
			attention: attention,
			activeW:   1 + glyphW + 1 + labelW + 1,
			inactiveW: glyphW + 1 + labelW,
		}
	}
	return items
}

func (p *Page) drawFocusStrip(c page.Canvas, r render.Rect, panes []page.Pane, active int, mode string, s page.Snapshot) {
	if r.W <= 0 || r.H <= 0 || len(panes) == 0 {
		return
	}
	if mode == focusStripModeList {
		p.drawFocusListStrip(c, r, panes, active, s)
		return
	}
	p.drawFocusDotsStrip(c, r, panes, active)
}

func (p *Page) drawFocusDotsStrip(c page.Canvas, r render.Rect, panes []page.Pane, active int) {
	pal := c.Palette
	stripBG := pal.Bg
	c.Screen.FillRect(r, ' ', pal.Text, stripBG, 0)

	n := len(panes)
	posText := fmt.Sprintf("+/%d", n)
	if active >= 0 && active < n {
		posText = fmt.Sprintf("%d/%d", active+1, n)
	}

	x := r.X + 1
	maxX := r.X + r.W
	if r.W >= 48 {
		x = c.Screen.DrawText(x, r.Y, maxX-x, "PANES ", pal.Muted, stripBG, vt.AttrBold)
		x = c.Screen.DrawText(x, r.Y, maxX-x, posText, pal.Cyan, stripBG, vt.AttrBold)
		x = c.Screen.DrawText(x, r.Y, maxX-x, " │ ", pal.Border, stripBG, 0)
	} else if r.W >= 26 {
		x = c.Screen.DrawText(x, r.Y, maxX-x, posText, pal.Cyan, stripBG, vt.AttrBold)
		x = c.Screen.DrawText(x, r.Y, maxX-x, " │ ", pal.Border, stripBG, 0)
	} else {
		x = c.Screen.DrawText(x, r.Y, maxX-x, posText+" ", pal.Cyan, stripBG, vt.AttrBold)
	}

	trackMaxX := maxX - 1
	if r.W < 28 {
		trackMaxX = maxX
	}
	trackW := trackMaxX - x
	if trackW < 4 {
		return
	}

	maxNameW := 14
	if trackW < 45 {
		maxNameW = 8
	} else if n >= 6 && trackW < 90 {
		maxNameW = 10
	}
	items := buildFocusStripItems(panes, maxNameW, pal)
	anchor := clamp(active, n)
	winStart, winEnd := dotsStripWindow(items, active, anchor, trackW)

	limitX := trackMaxX
	if winStart > 0 {
		x = c.Screen.DrawText(x, r.Y, limitX-x, "‹ ", pal.Cyan, stripBG, vt.AttrBold)
	}
	hasRightOverflow := winEnd < n-1
	if hasRightOverflow {
		limitX -= 2
	}

	terminalsFocused := c.Live && !p.sidebar
	for i := winStart; i <= winEnd && x < limitX; i++ {
		if i > winStart {
			if x+dotsItemGap >= limitX {
				break
			}
			x += dotsItemGap
		}
		it := items[i]
		isActive := i == active
		itemStartX := x
		dotX := x

		if isActive {
			pillBG := pal.SurfaceHi
			labelFG := pal.Cyan
			if terminalsFocused {
				pillBG = pal.FocusBg
				labelFG = pal.Focus
			}
			if x < limitX {
				x = c.Screen.DrawText(x, r.Y, 1, " ", labelFG, pillBG, 0)
			}
			dotX = x
			if x < limitX {
				x = c.Screen.DrawText(x, r.Y, limitX-x, it.glyph, it.dotCol, pillBG, vt.AttrBold)
			}
			if x < limitX {
				x = c.Screen.DrawText(x, r.Y, 1, " ", labelFG, pillBG, 0)
			}
			labelMax := limitX - x
			if labelMax > 1 {
				// Leave 1 cell for trailing pill pad when the full label fits.
				if runewidth.StringWidth(it.label) < labelMax {
					labelMax--
				}
			}
			if labelMax > 0 && x < limitX {
				x = c.Screen.DrawTruncated(x, r.Y, labelMax, it.label, labelFG, pillBG, vt.AttrBold|vt.AttrUnderline)
			}
			if x < limitX {
				x = c.Screen.DrawText(x, r.Y, 1, " ", labelFG, pillBG, 0)
			}
		} else {
			x = c.Screen.DrawText(x, r.Y, limitX-x, it.glyph, it.dotCol, stripBG, vt.AttrBold)
			if x < limitX {
				x = c.Screen.DrawText(x, r.Y, 1, " ", pal.TextDim, stripBG, 0)
			}
			labelFG := pal.TextDim
			if it.attention {
				labelFG = pal.Text
			}
			if x < limitX {
				x = c.Screen.DrawTruncated(x, r.Y, limitX-x, it.label, labelFG, stripBG, 0)
			}
		}

		if it.hasSpec && dotX < x {
			c.Screen.RecordIndicator(render.RenderedIndicator{
				Key:        it.spec.Key,
				Label:      it.spec.Label,
				Glyph:      it.glyph,
				ColorToken: it.spec.ColorToken,
				Category:   it.spec.Category,
				Meaning:    it.spec.Meaning,
				BadgeRect:  render.Rect{X: dotX, Y: r.Y, W: it.glyphW, H: 1},
				OwnerRect:  render.Rect{X: itemStartX, Y: r.Y, W: max(1, x-itemStartX), H: 1},
				OwnerRef:   panes[i].Record.Ref(),
				OwnerLabel: it.name,
			})
		}
	}

	if hasRightOverflow && trackMaxX-2 >= r.X {
		c.Screen.DrawText(trackMaxX-2, r.Y, 2, " ›", pal.Cyan, stripBG, vt.AttrBold)
	}
}

func dotsStripWindow(items []focusStripItem, active, anchor, trackW int) (start, end int) {
	n := len(items)
	if n == 0 {
		return 0, -1
	}
	itemW := func(i int) int {
		if i == active {
			return items[i].activeW
		}
		return items[i].inactiveW
	}
	fits := func(lo, hi int) bool {
		need := 0
		for i := lo; i <= hi; i++ {
			if i > lo {
				need += dotsItemGap
			}
			need += itemW(i)
		}
		if lo > 0 {
			need += 2
		}
		if hi < n-1 {
			need += 2
		}
		return need <= trackW
	}

	start, end = anchor, anchor
	for {
		grew := false
		if end+1 < n && fits(start, end+1) {
			end++
			grew = true
		}
		if start-1 >= 0 && fits(start-1, end) {
			start--
			grew = true
		}
		if !grew {
			break
		}
	}
	return start, end
}

func (p *Page) drawFocusListStrip(c page.Canvas, r render.Rect, panes []page.Pane, active int, s page.Snapshot) {
	pal := c.Palette
	n := len(panes)
	rows := min(n, r.H)
	if rows <= 0 {
		return
	}
	anchor := clamp(active, n)
	winStart := max(0, anchor-rows/2)
	if winStart+rows > n {
		winStart = max(0, n-rows)
	}
	winEnd := min(n, winStart+rows)

	items := buildFocusStripItems(panes, max(12, r.W), pal)
	terminalsFocused := c.Live && !p.sidebar

	for rowIdx := 0; rowIdx < winEnd-winStart; rowIdx++ {
		i := winStart + rowIdx
		y := r.Y + rowIdx
		pane := panes[i]
		it := items[i]
		isActive := i == active
		focused := isActive && terminalsFocused
		starred := s.Starred(pane.Record)

		bg := pal.Bg
		switch {
		case focused:
			bg = pal.FocusBg
		case isActive:
			bg = pal.SurfaceHi
		case starred:
			bg = pal.SurfaceHi
		}
		c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, bg, 0)

		if focused {
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		} else if isActive {
			c.Screen.SetCell(r.X, y, vt.Cell{Rune: '▎', FG: pal.Cyan, BG: bg, Width: 1})
		}

		rightLimit := r.X + r.W - 1
		if rowIdx == 0 {
			counter := fmt.Sprintf("+/%d", n)
			if active >= 0 && active < n {
				counter = fmt.Sprintf("%d/%d", active+1, n)
			}
			if winStart > 0 {
				counter += " ↑"
			}
			if winEnd < n {
				counter += " ↓"
			}
			counterW := runewidth.StringWidth(counter)
			if rightLimit-counterW > r.X+12 {
				col := pal.Muted
				if winStart > 0 || winEnd < n {
					col = pal.Cyan
				}
				c.Screen.DrawText(rightLimit-counterW, y, counterW, counter, col, bg, vt.AttrBold)
				rightLimit -= counterW + 2
			}
		}

		x := c.Screen.DrawStarGutter(r.X+2, y, starred, bg, pal)
		idxCol, idxAttr := pal.Muted, vt.Attr(0)
		if focused {
			idxCol, idxAttr = pal.Focus, vt.AttrBold
		} else if isActive {
			idxCol, idxAttr = pal.Cyan, vt.AttrBold
		}
		x = c.Screen.DrawText(x, y, rightLimit-x, fmt.Sprintf("%d. ", i+1), idxCol, bg, idxAttr)

		dotX := x
		if x < rightLimit {
			x = c.Screen.DrawText(x, y, rightLimit-x, it.glyph, it.dotCol, bg, vt.AttrBold)
			if x < rightLimit {
				x = c.Screen.DrawText(x, y, 1, " ", pal.Text, bg, 0)
			}
		}
		if it.hasSpec && dotX < rightLimit {
			c.Screen.RecordIndicator(render.RenderedIndicator{
				Key:        it.spec.Key,
				Label:      it.spec.Label,
				Glyph:      it.glyph,
				ColorToken: it.spec.ColorToken,
				Category:   it.spec.Category,
				Meaning:    it.spec.Meaning,
				BadgeRect:  render.Rect{X: dotX, Y: y, W: it.glyphW, H: 1},
				OwnerRect:  render.Rect{X: r.X, Y: y, W: r.W, H: 1},
				OwnerRef:   pane.Record.Ref(),
				OwnerLabel: it.name,
			})
		}

		nameFG, nameAttr := render.StarredText(starred, pal.Text, 0, pal)
		if focused {
			nameFG, nameAttr = pal.Focus, vt.AttrBold
		} else if isActive {
			nameFG, nameAttr = pal.Cyan, vt.AttrBold
		}

		statusStr := ""
		if it.status != "" {
			statusStr = "  " + it.status
		}
		taskStr := ""
		if pane.Task != "" {
			taskStr = "  ◆ " + s.TaskTitle(pane.Task)
		}

		avail := rightLimit - x
		if avail <= 0 {
			continue
		}
		nameW := runewidth.StringWidth(it.name)
		statusW := runewidth.StringWidth(statusStr)
		// Keep full pane name dominant while preserving status and task when width allows.
		nameCap := avail
		if statusW > 0 && avail > statusW+10 {
			nameCap = min(nameW, avail-statusW)
		}
		x = c.Screen.DrawTruncated(x, y, nameCap, it.name, nameFG, bg, nameAttr)

		if statusStr != "" && x+statusW <= rightLimit {
			x = c.Screen.DrawText(x, y, rightLimit-x, statusStr, it.dotCol, bg, 0)
		}
		if taskStr != "" && rightLimit-x >= 6 {
			c.Screen.DrawTruncated(x, y, rightLimit-x, taskStr, pal.Amber, bg, 0)
		}
	}
}
