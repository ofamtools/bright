package sandbox

import (
	"fmt"
	"strings"

	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// fits reports whether the available area is large enough to render the Sandbox cleanly.
func fits(w, h int) bool { return w >= 32 && h >= 12 }

// inspectorHeight chooses the Live Key Inspector card height based on viewport height.
func inspectorHeight(h int) int {
	if h >= 24 {
		return 10
	}
	if h >= 18 {
		return 8
	}
	return 7
}

// chromeHeight returns the number of lines above and below the scrollable history rows.
// Layout: 1 top margin + 1 header + 1 gap + inspectorH + 1 gap + 1 section header + 1 divider + 1 bottom margin.
func chromeHeight(h int) int {
	return inspectorHeight(h) + 7
}

// Draw renders the Live Key Inspector panel and scrollable keypress history.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if !fits(r.W, r.H) {
		return
	}
	padX := r.X + 3
	contentW := max(20, r.W-6)

	// 1. Header bar: Capture / Browse pill + count + contextual hint.
	y := r.Y + 1
	hx := padX
	if p.capturing {
		if p.escPending {
			hx = c.Screen.DrawBadge(hx, y, padX+contentW, "● CAPTURE · press esc again or ctrl+g to browse", pal.Bg, pal.Amber, true) + 2
		} else {
			hx = c.Screen.DrawBadge(hx, y, padX+contentW, "● CAPTURE", pal.Bg, pal.Emerald, true) + 2
		}
	} else {
		hx = c.Screen.DrawBadge(hx, y, padX+contentW, "◆ BROWSE", pal.Bg, pal.Accent, true) + 2
	}
	countLabel := fmt.Sprintf("%d/%d keys", len(p.history), maxHistory)
	hx = c.Screen.DrawText(hx, y, max(0, padX+contentW-hx), countLabel, pal.Muted, pal.Bg, 0) + 2

	hint := "j/k/gg/G navigate · enter bind · i/c capture · x clear"
	if p.capturing {
		hint = "Press ANY key to inspect · esc esc or ctrl+g to browse"
	}
	if hintX := padX + contentW - len(hint); hintX > hx {
		c.Screen.DrawText(hintX, y, len(hint), hint, pal.Muted, pal.Bg, 0)
	}

	// 2. Live Key Inspector card.
	inspY := y + 2
	inspH := inspectorHeight(r.H)
	inspRect := render.Rect{X: padX, Y: inspY, W: contentW, H: inspH}
	p.drawInspector(c, s, inspRect)

	// 3. Keypress History section header & column labels.
	histHeaderY := inspY + inspH + 1
	if histHeaderY+2 >= r.Y+r.H {
		return
	}
	p.drawHistory(c, s, padX, histHeaderY, contentW, r.Y+r.H-1)
}

func (p *Page) drawInspector(c page.Canvas, s page.Snapshot, box render.Rect) {
	pal := c.Palette
	borderFG := pal.Border
	if p.capturing {
		borderFG = pal.Cyan
	}
	c.Screen.DrawBox(box, borderFG, pal.Surface, true)

	title := " Live Key Inspector "
	if !p.capturing && len(p.history) > 0 {
		title = " Live Key Inspector (selected history entry) "
	}
	c.Screen.DrawTruncated(box.X+2, box.Y, max(4, box.W-4), title, pal.Cyan, pal.Surface, vt.AttrBold)

	inX := box.X + 2
	inW := max(8, box.W-4)
	rowY := box.Y + 1

	ent, ok := p.selectedEntry()
	if !ok {
		c.Screen.DrawTruncated(inX, rowY+1, inW, "Waiting for keypress… press F13–F20, insert, ctrl+shift+o, alt+enter, or any chord.", pal.TextDim, pal.Surface, 0)
		c.Screen.DrawTruncated(inX, rowY+2, inW, "Raw hex, escaped sequence, rune/mouse metadata, and matching bindings appear live here.", pal.Muted, pal.Surface, 0)
		if box.H >= 8 {
			c.Screen.DrawTruncated(inX, rowY+4, inW, "Tip: press esc twice (or ctrl+g) to browse history, then Enter to attach Mode & Action.", pal.Cyan, pal.Surface, 0)
		}
		return
	}

	ev := ent.event()
	const labelW = 10
	valX := inX + labelW
	valW := max(8, inW-labelW)

	// Line 1: Decoded Key Name (bold Cyan) + Timestamp.
	c.Screen.DrawText(inX, rowY, labelW, "Key", pal.Muted, pal.Surface, 0)
	ts := ent.atTime().Format("15:04:05.000")
	keyW := valW
	if valW > len(ts)+4 {
		keyW = valW - len(ts) - 2
		c.Screen.DrawText(inX+inW-len(ts), rowY, len(ts), ts, pal.Muted, pal.Surface, 0)
	}
	c.Screen.DrawTruncated(valX, rowY, keyW, ev.Name, pal.Cyan, pal.Surface, vt.AttrBold)
	rowY++

	// Line 2: Raw Bytes (Hex + Escaped).
	c.Screen.DrawText(inX, rowY, labelW, "Raw Bytes", pal.Muted, pal.Surface, 0)
	hexStr := FormatHex(ev.Raw)
	escStr := FormatEscaped(ev.Raw)
	if hexStr == "" {
		c.Screen.DrawTruncated(valX, rowY, valW, "— (synthetic key without raw bytes)", pal.Muted, pal.Surface, 0)
	} else {
		x := c.Screen.DrawTruncated(valX, rowY, valW, hexStr, pal.Text, pal.Surface, vt.AttrBold)
		if escStr != "" && x+5 < inX+inW {
			x = c.Screen.DrawText(x, rowY, inX+inW-x, "  ·  ", pal.Muted, pal.Surface, 0)
			c.Screen.DrawTruncated(x, rowY, inX+inW-x, escStr, pal.Amber, pal.Surface, 0)
		}
	}
	rowY++

	// Line 3: Rune & Mouse metadata.
	c.Screen.DrawText(inX, rowY, labelW, "Details", pal.Muted, pal.Surface, 0)
	runeStr := FormatRune(ev.Rune)
	mouseStr := FormatMouse(ev)
	switch {
	case runeStr != "" && mouseStr != "":
		x := c.Screen.DrawTruncated(valX, rowY, valW, "Rune "+runeStr, pal.Emerald, pal.Surface, 0)
		if x+5 < inX+inW {
			x = c.Screen.DrawText(x, rowY, inX+inW-x, "  ·  ", pal.Muted, pal.Surface, 0)
			c.Screen.DrawTruncated(x, rowY, inX+inW-x, "Mouse "+mouseStr, pal.Violet, pal.Surface, 0)
		}
	case runeStr != "":
		c.Screen.DrawTruncated(valX, rowY, valW, "Rune "+runeStr, pal.Emerald, pal.Surface, 0)
	case mouseStr != "":
		c.Screen.DrawTruncated(valX, rowY, valW, "Mouse "+mouseStr, pal.Violet, pal.Surface, 0)
	default:
		c.Screen.DrawTruncated(valX, rowY, valW, "Special / non-printable key sequence", pal.TextDim, pal.Surface, 0)
	}
	rowY++

	// Line 4+: Current Matching Bindings from s.Records("binding").
	matches := matchingBindings(s, ev.Name)
	c.Screen.DrawText(inX, rowY, labelW, "Bindings", pal.Muted, pal.Surface, 0)
	if len(matches) == 0 {
		c.Screen.DrawTruncated(valX, rowY, valW, fmt.Sprintf("None match %q · press esc esc (or ctrl+g) then Enter to bind", ev.Name), pal.Muted, pal.Surface, 0)
		return
	}

	availRows := (box.Y + box.H - 1) - rowY
	if availRows <= 0 {
		return
	}
	showCount := len(matches)
	overflow := 0
	if showCount > availRows {
		if availRows == 1 {
			showCount = 1
			overflow = len(matches) - 1
		} else {
			showCount = availRows - 1
			overflow = len(matches) - showCount
		}
	}
	for i := 0; i < showCount; i++ {
		m := matches[i]
		drawX := valX
		drawW := valW
		if i > 0 {
			c.Screen.DrawText(inX, rowY, labelW, "", pal.Muted, pal.Surface, 0)
		}
		p.drawBindingLine(c, drawX, rowY, drawW, m, pal.Surface)
		rowY++
	}
	if overflow > 0 && rowY < box.Y+box.H-1 {
		c.Screen.DrawTruncated(valX, rowY, valW, fmt.Sprintf("+%d more matching binding(s)", overflow), pal.Muted, pal.Surface, 0)
	}
}

func (p *Page) drawBindingLine(c page.Canvas, x, y, maxW int, m bindingMatch, bg vt.Color) {
	pal := c.Palette
	limit := x + maxW
	cx := x

	enText, enFG := "[ON]", pal.Emerald
	if !m.Enabled {
		enText, enFG = "[OFF]", pal.Rose
	}
	cx = c.Screen.DrawText(cx, y, max(0, limit-cx), enText+" ", enFG, bg, vt.AttrBold)

	modeFG := pal.Accent
	if strings.HasPrefix(m.Mode, "minor.") {
		modeFG = pal.Amber
	}
	cx = c.Screen.DrawTruncated(cx, y, max(0, limit-cx), m.Mode, modeFG, bg, vt.AttrBold)
	cx = c.Screen.DrawText(cx, y, max(0, limit-cx), " -> ", pal.Muted, bg, 0)
	cx = c.Screen.DrawTruncated(cx, y, max(0, limit-cx), m.Action, pal.Text, bg, vt.AttrBold)

	if !m.Exact && cx+4 < limit {
		cx = c.Screen.DrawTruncated(cx, y, max(0, limit-cx), "  (chord: "+m.Key+")", pal.Blue, bg, 0)
	}
	if m.When != "" && cx+8 < limit {
		cx = c.Screen.DrawText(cx, y, max(0, limit-cx), "  when: ", pal.Muted, bg, 0)
		c.Screen.DrawTruncated(cx, y, max(0, limit-cx), m.When, pal.TextDim, bg, 0)
	}
}

func (p *Page) drawHistory(c page.Canvas, s page.Snapshot, padX, headerY, contentW, maxY int) {
	pal := c.Palette
	timeColW := 10
	keyColW := 18
	hexColW := 22
	if contentW < 64 {
		keyColW = 14
		hexColW = 16
	}

	c.Screen.DrawText(padX+render.StarGutterWidth, headerY, timeColW, "TIME", pal.Muted, pal.Bg, vt.AttrBold)
	c.Screen.DrawText(padX+render.StarGutterWidth+timeColW, headerY, keyColW, "KEY", pal.Cyan, pal.Bg, vt.AttrBold)
	c.Screen.DrawText(padX+render.StarGutterWidth+timeColW+keyColW, headerY, hexColW, "RAW HEX", pal.Muted, pal.Bg, vt.AttrBold)
	bindX := padX + render.StarGutterWidth + timeColW + keyColW + hexColW
	if bindW := padX + contentW - bindX; bindW > 6 {
		c.Screen.DrawText(bindX, headerY, bindW, "CURRENT BINDING", pal.Muted, pal.Bg, vt.AttrBold)
	}

	divY := headerY + 1
	c.Screen.DrawHLine(padX, divY, contentW, pal.Border, pal.Bg)

	listY := divY + 1
	listH := max(1, maxY-listY)
	c.Screen.AddHit(render.HitZone{
		Rect:  render.Rect{X: padX, Y: listY, W: contentW, H: listH},
		Scope: "page", Kind: "region", ID: "history",
	})

	if len(p.history) == 0 {
		c.Screen.DrawTruncated(padX+render.StarGutterWidth, listY, contentW-render.StarGutterWidth, "No keypresses recorded yet.", pal.Muted, pal.Bg, 0)
		return
	}

	// Cache matching bindings per unique key name for this frame so drawing is O(bindings + visible rows).
	bindCache := map[string][]bindingMatch{}
	getMatches := func(name string) []bindingMatch {
		if m, ok := bindCache[name]; ok {
			return m
		}
		m := matchingBindings(s, name)
		bindCache[name] = m
		return m
	}

	cur, start, rendered := p.rows.At(len(p.history)), p.rows.Top(), 0
	y := listY
	for i := start; i < len(p.history); i++ {
		if y >= maxY {
			break
		}
		ent := p.history[i]
		ev := ent.event()
		rendered++

		focusedRow := c.Live && !p.capturing && i == cur
		latestRow := c.Live && p.capturing && i == 0
		bg := pal.Bg
		if focusedRow {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		} else if latestRow {
			bg = pal.Surface
			c.Screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.SetCell(padX-1, y, vt.Cell{Rune: '●', FG: pal.Emerald, BG: bg, Width: 1})
		}

		gx := c.Screen.DrawStarGutter(padX, y, false, bg, pal)
		c.Screen.DrawTruncated(gx, y, timeColW-1, ent.atTime().Format("15:04:05"), pal.Muted, bg, 0)
		c.Screen.DrawTruncated(gx+timeColW, y, keyColW-1, ev.Name, pal.Cyan, bg, vt.AttrBold)

		hexStr := FormatHex(ev.Raw)
		if hexStr == "" {
			hexStr = "—"
		}
		c.Screen.DrawTruncated(gx+timeColW+keyColW, y, hexColW-1, hexStr, pal.TextDim, bg, 0)

		if bindW := padX + contentW - (gx + timeColW + keyColW + hexColW); bindW > 4 {
			badgeText, badgeFG := summarizeBindingBadge(getMatches(ev.Name), pal)
			c.Screen.DrawTruncated(gx+timeColW+keyColW+hexColW, y, bindW, badgeText, badgeFG, bg, 0)
		}

		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1},
			Scope: "page", Kind: "row", ID: ev.Name, Index: i,
		})
		y++
	}

	c.Screen.DrawScrollBadge(padX+contentW, headerY, start, rendered, len(p.history), pal, pal.Bg)
}

func summarizeBindingBadge(matches []bindingMatch, pal render.Palette) (string, vt.Color) {
	if len(matches) == 0 {
		return "unbound", pal.Muted
	}
	first := matches[0]
	if !first.Exact {
		return fmt.Sprintf("chord prefix (%d)", len(matches)), pal.Blue
	}
	fg := pal.Emerald
	prefix := ""
	if !first.Enabled {
		fg = pal.Rose
		prefix = "[OFF] "
	} else if strings.HasPrefix(first.Mode, "minor.") {
		fg = pal.Amber
	}
	text := fmt.Sprintf("%s%s -> %s", prefix, first.Mode, first.Action)
	if len(matches) > 1 {
		text += fmt.Sprintf(" (+%d)", len(matches)-1)
	}
	return text, fg
}
