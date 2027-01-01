package agents

import (
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"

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
	lead      int // the cells of the label before the name
	status    string
	glyph     string
	glyphW    int
	tone      string
	dotCol    vt.Color
	spec      domain.IndicatorSpec
	hasSpec   bool
	attention bool
	activeW   int
	inactiveW int
}

// focusStripMode resolves setting:ui.agents_focus_strip ("dots" | "list" | "off", or bool).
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

// focusStripHeight is the height of the strip, where each row of names takes per lines.
func focusStripHeight(mode string, paneCount, bodyH, per int) int {
	if mode != focusStripModeList {
		return min(per, max(1, bodyH-minPaneBoxHeight))
	}
	room := max(1, bodyH-minPaneBoxHeight)
	return min(min(paneCount, maxListStripRows, max(1, room/per))*per, room)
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
		glyph, tone, dotCol := "○", "muted", pal.Muted
		if hasSpec {
			glyph, tone, dotCol = spec.Glyph, spec.ColorToken, render.ResolveIndicatorColor(spec.ColorToken, pal)
		} else if status != "" {
			glyph, tone, dotCol = "●", statusTone(status), pal.SemanticColor(status)
		}
		if dotCol == pal.Focus || dotCol == pal.FocusBg {
			dotCol, tone = pal.Cyan, "cyan"
		}
		glyphW := max(1, runewidth.StringWidth(glyph))
		name := paneDisplayName(pane)
		label := fmt.Sprintf("%d:%s%s", i+1, domain.WaitingMark(pane.Record), render.Truncate(name, maxNameW))
		labelW := runewidth.StringWidth(label)
		normStatus := strings.ToLower(status)
		items[i] = focusStripItem{
			name: name, label: label, lead: runewidth.StringWidth(label) - runewidth.StringWidth(render.Truncate(name, maxNameW)), status: status, glyph: glyph, glyphW: glyphW, tone: tone, dotCol: dotCol,
			spec: spec, hasSpec: hasSpec,
			attention: normStatus == "needs_input" || normStatus == "failed" || normStatus == "error" || normStatus == "blocked",
			activeW:   1 + glyphW + 1 + labelW + 1, inactiveW: glyphW + 1 + labelW,
		}
	}
	return items
}

func (p *Page) drawFocusDotsStrip(c page.Canvas, r render.Rect, panes []page.Pane, active int, s page.Snapshot) {
	if r.W <= 0 || r.H <= 0 || len(panes) == 0 {
		return
	}
	pal := c.Palette
	stripBG := pal.Bg
	c.Screen.FillRect(r, ' ', pal.Text, stripBG, 0)
	put := func(x, lim int, text string, fg, bg vt.Color, a vt.Attr) int {
		return c.Screen.DrawTruncated(x, r.Y, max(0, lim-x), text, fg, bg, a)
	}

	n := len(panes)
	posText := fmt.Sprintf("+/%d", n)
	if active >= 0 && active < n {
		posText = fmt.Sprintf("%d/%d", active+1, n)
	}
	x, maxX := r.X+1, r.X+r.W
	if r.W >= 48 {
		x = put(x, maxX, "PANES ", pal.Muted, stripBG, vt.AttrBold)
		x = put(x, maxX, posText, pal.Cyan, stripBG, vt.AttrBold)
		x = put(x, maxX, " │ ", pal.Border, stripBG, 0)
	} else if r.W >= 26 {
		x = put(x, maxX, posText, pal.Cyan, stripBG, vt.AttrBold)
		x = put(x, maxX, " │ ", pal.Border, stripBG, 0)
	} else {
		x = put(x, maxX, posText+" ", pal.Cyan, stripBG, vt.AttrBold)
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
	winStart, winEnd := dotsStripWindow(items, active, clamp(active, n), trackW)

	limitX := trackMaxX
	if winStart > 0 {
		x = put(x, limitX, "‹ ", pal.Cyan, stripBG, vt.AttrBold)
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
		itemStartX, dotX, nameX := x, x, 0
		if i == active {
			pillBG, labelFG := pal.SurfaceHi, pal.Cyan
			if terminalsFocused {
				pillBG, labelFG = pal.FocusBg, pal.Focus
			}
			x = put(x, min(x+1, limitX), " ", labelFG, pillBG, 0)
			dotX = x
			x = put(x, limitX, it.glyph, it.dotCol, pillBG, vt.AttrBold)
			x = put(x, min(x+1, limitX), " ", labelFG, pillBG, 0)
			labelMax := limitX - x
			if labelMax > 1 && runewidth.StringWidth(it.label) < labelMax {
				labelMax--
			}
			nameX = x
			if labelMax > 0 {
				x = put(x, x+labelMax, it.label, labelFG, pillBG, vt.AttrBold|vt.AttrUnderline)
			}
			x = put(x, min(x+1, limitX), " ", labelFG, pillBG, 0)
		} else {
			x = put(x, limitX, it.glyph, it.dotCol, stripBG, vt.AttrBold)
			x = put(x, min(x+1, limitX), " ", pal.TextDim, stripBG, 0)
			labelFG := pal.TextDim
			if it.attention {
				labelFG = pal.Text
			}
			nameX = x
			x = put(x, limitX, it.label, labelFG, stripBG, 0)
		}
		// The marks of a pane stand below its own name, as wide as its place in the strip.
		if r.H > 1 && nameX > 0 {
			nameX += it.lead // past the number, where the name starts
			dotstrip.DrawSubagents(c.Screen, nameX, r.Y+1, max(0, x-nameX), panes[i].Record, stripBG, pal, s)
		}
		if it.hasSpec && dotX < x {
			c.Screen.RecordIndicator(render.RenderedIndicator{
				Key: it.spec.Key, Label: it.spec.Label, Glyph: it.glyph,
				ColorToken: it.spec.ColorToken, Category: it.spec.Category, Meaning: it.spec.Meaning,
				BadgeRect: render.Rect{X: dotX, Y: r.Y, W: it.glyphW, H: 1},
				OwnerRect: render.Rect{X: itemStartX, Y: r.Y, W: max(1, x-itemStartX), H: 1},
				OwnerRef:  panes[i].Record.Ref(), OwnerLabel: it.name,
			})
		}
	}
	if hasRightOverflow && trackMaxX-2 >= r.X {
		put(trackMaxX-2, trackMaxX, " ›", pal.Cyan, stripBG, vt.AttrBold)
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

func (p *Page) drawFocusListRect(c page.Canvas, r render.Rect, panes []page.Pane, active int, s page.Snapshot) {
	n := len(panes)
	rows := min(n, r.H/(1+subagentRows(panes, s)))
	if rows <= 0 {
		return
	}
	anchor := clamp(active, n)
	winStart := max(0, anchor-rows/2)
	if winStart+rows > n {
		winStart = max(0, n-rows)
	}
	winEnd := min(n, winStart+rows)
	items := buildFocusStripItems(panes, max(12, r.W), c.Palette)
	terminalsFocused := c.Live && !p.sidebar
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
	hasOver := winStart > 0 || winEnd < n
	p.focusListRows = make([]focusListRow, 0, winEnd-winStart)
	for rowIdx := 0; rowIdx < winEnd-winStart; rowIdx++ {
		i := winStart + rowIdx
		isActive := i == active
		cnt := ""
		if rowIdx == 0 {
			cnt = counter
		}
		p.focusListRows = append(p.focusListRows, focusListRow{
			pane: panes[i], idx: i, item: items[i], starred: s.Starred(panes[i].Record),
			active: isActive, focused: isActive && terminalsFocused, counter: cnt, over: hasOver,
		})
	}
	sub := c
	sub.Area = r
	p.focusListHost.Draw(sub, s)
}

func (p *Page) readFocusList(s page.Snapshot) declarative.Reading {
	lines := make([]declarative.Line, len(p.focusListRows))
	for i, row := range p.focusListRows {
		r := row
		lines[i] = declarative.Line{
			Key: r.pane.Record.ID,
			Values: func() []value.Field {
				taskStr, statusStr := "", ""
				if r.pane.Task != "" {
					taskStr = "  ◆ " + s.TaskTitle(r.pane.Task)
				}
				if r.item.status != "" {
					statusStr = "  " + r.item.status
				}
				return []value.Field{
					flagField("rowFocused", r.focused), flagField("isActive", r.active), flagField("starred", r.starred),
					textField("idx", fmt.Sprintf("%d. ", r.idx+1)), tonedField("glyph", r.item.glyph, r.item.tone),
					textField("name", r.item.name),
					flagField("hasStatus", statusStr != ""), tonedField("status", statusStr, r.item.tone),
					flagField("hasTask", taskStr != ""), textField("task", taskStr),
					flagField("hasSubagents", dotstrip.SubagentRows(r.pane.Record, s) > 0),
					flagField("hasCounter", r.counter != ""), textField("counter", r.counter), flagField("hasOverflow", r.over),
				}
			},
		}
	}
	return declarative.Reading{Lines: lines}
}

func (p *Page) paintFocusListSubagents(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.focusListRows) {
		return
	}
	r := p.focusListRows[at.Line]
	idxW := runewidth.StringWidth(fmt.Sprintf("%d. ", r.idx+1))
	x := at.Rect.X + 4 + idxW + r.item.glyphW + 1
	dotstrip.DrawSubagents(at.Canvas.Screen, x, at.Rect.Y, at.Rect.X+at.Rect.W-x, r.pane.Record, at.Back, at.Canvas.Palette, at.Snapshot)
}

func (p *Page) paintFocusListInd(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.focusListRows) {
		return
	}
	r := p.focusListRows[at.Line]
	if !r.item.hasSpec {
		return
	}
	idxW := runewidth.StringWidth(fmt.Sprintf("%d. ", r.idx+1))
	at.Canvas.Screen.RecordIndicator(render.RenderedIndicator{
		Key: r.item.spec.Key, Label: r.item.spec.Label, Glyph: r.item.glyph,
		ColorToken: r.item.spec.ColorToken, Category: r.item.spec.Category, Meaning: r.item.spec.Meaning,
		BadgeRect: render.Rect{X: at.Rect.X + 4 + idxW, Y: at.Rect.Y, W: r.item.glyphW, H: 1},
		OwnerRect: at.Rect, OwnerRef: r.pane.Record.Ref(), OwnerLabel: r.item.name,
	})
}
