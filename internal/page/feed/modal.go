package feed

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"
)

// Card is the 70%x70% expanded card/pane modal with its independent 3-view cycle
// (Summary / Turns / Live PTY), zoom toggle, and side-shell focus.
type Card struct {
	page       *Page
	ref        domain.Ref
	view       int
	scroll     int
	atEnd      bool
	focusShell bool
	zoom       bool
	leader     bool
}

func cardKeys() []page.Key {
	var keys []page.Key
	add := func(when string, in page.Intent, names ...string) {
		for _, n := range names {
			keys = append(keys, page.Key{Name: n, Mode: "normal", When: when, Intent: in})
		}
	}
	add("leader", page.Command{Name: "copy_mode"}, "[")
	add("", page.Command{Name: "leader"}, "ctrl+a")
	add("", page.Command{Name: "back"}, "esc")
	add("", page.Command{Name: "close"}, "space", "q")
	add("", page.Command{Name: "cycle_view_status"}, "f")
	add("", page.Command{Name: "zoom_status"}, "z")
	add("", page.Command{Name: "summarize"}, "S")
	add("", page.Command{Name: "reply"}, "r")
	add("", page.Command{Name: "star"}, "*")
	add("", page.Command{Name: "tab"}, "tab")
	add("", page.Command{Name: "dot", N: 1}, ".")
	add("", page.Command{Name: "dot", N: -1}, ",")
	add("", page.Command{Name: "right"}, "l", "right")
	add("", page.Command{Name: "left"}, "h", "left")
	add("", page.Command{Name: "down"}, "j", "down", "ctrl+n")
	add("", page.Command{Name: "up"}, "k", "up", "ctrl+p")
	add("", page.Command{Name: "page_down", N: 8}, "ctrl+d", "pgdn")
	add("", page.Command{Name: "page_down", N: 16}, "ctrl+f")
	add("", page.Command{Name: "page_up", N: 8}, "ctrl+u", "pgup")
	add("", page.Command{Name: "page_up", N: 16}, "ctrl+b")
	add("", page.Command{Name: "top"}, "g")
	add("", page.Command{Name: "bottom"}, "G")
	add("", page.Command{Name: "enter"}, "enter")
	add("", page.Command{Name: "attach"}, "i", "a")
	add("", page.Command{Name: "its_view"}, "E")
	add("", page.Command{Name: "replies"}, domain.RepliesKey)
	return keys
}

func (m *Card) Facts(s page.Snapshot) page.Facts {
	rec, ok := m.record(s)
	extra := map[string]string{
		"view":      strconv.Itoa(m.view),
		"viewLabel": modalViewLabel(m.view),
		"ref":       m.ref.String(),
	}
	if m.zoom {
		extra["zoomed"] = "true"
	}
	if m.leader {
		extra["leader"] = "true"
	}
	if ok {
		paneID := cardPaneID(rec)
		primaryShell, _ := m.page.childPanes(paneID, s)
		if m.focusShell && primaryShell != nil {
			extra["pane"] = primaryShell.ID
		} else if paneID != "" {
			extra["pane"] = paneID
		}
	}
	f := page.Facts{Focused: rec, HasFocused: ok, Extra: extra}
	if ok && m.view == viewSummary {
		f.View = view.ShapedID(s, rec.Kind, "open", turnOpenView)
	}
	return f
}

func (m *Card) record(s page.Snapshot) (domain.Record, bool) {
	if !m.ref.IsZero() {
		if rec, ok := s.Current(m.ref); ok {
			return rec, true
		}
	}
	f := m.page.Facts(s)
	return f.Focused, f.HasFocused
}

func cardPaneID(rec domain.Record) string {
	if rec.Kind == "pane" {
		return rec.ID
	}
	return rec.StringProp("paneId")
}

func (m *Card) resetState() {
	if m.ref.ID != "" {
		m.page.setExpanded(m.ref.ID, false)
	}
	m.ref = domain.Ref{}
	m.view = viewSummary
	m.scroll = 0
	m.atEnd = false
	m.focusShell = false
	m.zoom = false
	m.leader = false
}

func markReadEffects(rec domain.Record, base ...page.Effect) []page.Effect {
	if rec.Kind == "turn" && rec.BoolProp("unread") {
		base = append(base, page.Patch{Ref: rec.Ref(), Props: map[string]any{"unread": false}})
	}
	return base
}

func (m *Card) Do(in page.Intent, s page.Snapshot) []page.Effect {
	if show, ok := in.(page.Show); ok {
		rec := show.Record
		m.ref = rec.Ref()
		m.view = m.page.cardViewMode(rec)
		m.scroll = 0
		m.atEnd = false
		m.focusShell = false
		m.zoom = false
		m.leader = false
		m.page.setExpanded(rec.ID, true)
		return markReadEffects(rec, page.Status{Text: "Expanded " + rec.Title() + " (f cycle 3 views · z zoom · * star · space/esc collapse)"})
	}
	if c, ok := in.(page.Command); ok {
		switch {
		case c.Name == "close":
			m.resetState()
			return []page.Effect{page.Close{}}
		case c.Name == "clear_leader":
			m.leader = false
			return nil
		case c.Name == "zoom":
			m.zoom = !m.zoom
			return nil
		case c.Name == "cycle_view":
			m.cycleView()
			return nil
		case strings.HasPrefix(c.Name, "update_turn:"):
			if m.ref.Kind == "turn" {
				m.ref = domain.Ref{Kind: "turn", ID: strings.TrimPrefix(c.Name, "update_turn:")}
			}
			return nil
		}
	}

	rec, ok := m.record(s)
	if !ok {
		m.resetState()
		return []page.Effect{page.Close{}}
	}

	switch in := in.(type) {
	case page.Settle:
		m.settle(in, rec, s)
	case page.Command:
		return m.command(in, rec, s)
	case page.Click:
		switch in.Kind {
		case "term":
			paneID := cardPaneID(rec)
			primaryShell, _ := m.page.childPanes(paneID, s)
			if primaryShell != nil && in.ID == primaryShell.ID {
				m.focusShell = true
			} else if in.ID == paneID {
				m.focusShell = false
			}
		case "view":
			if in.Index >= 0 && in.Index < expandedViewCount {
				m.view = in.Index
				m.scroll = 0
				m.atEnd = false
			}
		}
	case page.Wheel:
		if m.view == viewTurns && in.Delta != 0 {
			m.scroll = max(0, m.scroll+in.Delta)
		}
	}
	return nil
}

func (m *Card) cycleView() int {
	next := (m.view + 1) % expandedViewCount
	m.view = next
	m.scroll = 0
	m.atEnd = false
	return next
}

func (m *Card) settle(in page.Settle, rec domain.Record, s page.Snapshot) {
	if m.view != viewTurns {
		return
	}
	_, dotFocused := s.FocusedDot()
	iw := max(12, in.W-4)
	y := 4
	footerY := in.H - 2
	dotsH := 2
	if dotFocused {
		dotsH = 3
	}
	bodyH := max(3, footerY-y-1)
	mainH := bodyH
	if bodyH > dotsH+3 {
		mainH = (footerY - dotsH) - y - 1
	}
	turns := turnsForCard(rec, s)
	lines := buildConversationLines(turns, iw, render.Palette{}, s)
	avail := max(1, mainH)
	maxScroll := max(0, len(lines)-avail)
	m.scroll = max(0, min(m.scroll, maxScroll))
	m.atEnd = m.scroll >= maxScroll
}

func (m *Card) command(c page.Command, rec domain.Record, s page.Snapshot) []page.Effect {
	paneID := cardPaneID(rec)
	primaryShell, _ := m.page.childPanes(paneID, s)
	targetPane := paneID
	if m.focusShell && primaryShell != nil {
		targetPane = primaryShell.ID
	}

	if c.Name == "copy_mode" {
		m.leader = false
		if paneID != "" {
			return []page.Effect{page.CopyMode{Pane: targetPane, ReturnToCard: true}}
		}
		return nil
	}
	if c.Name == "leader" {
		m.leader = true
		return nil
	}
	m.leader = false

	dot, dotFocused := s.FocusedDot()
	dots, _ := s.Dots(rec)

	switch c.Name {
	case "back":
		if dotFocused {
			return []page.Effect{page.StepDots{}}
		}
		m.resetState()
		return []page.Effect{page.Close{}}
	case "cycle_view_status":
		next := m.cycleView()
		return []page.Effect{page.Status{Text: "Expanded card view -> " + modalViewLabel(next)}}
	case "its_view":
		return []page.Effect{page.Bound{Action: "view.open"}}
	case "replies":
		if rec.Kind == "turn" {
			return []page.Effect{page.Run{Action: "turn.toggle_replies", Args: map[string]any{"id": rec.ID}}}
		}
	case "zoom_status":
		m.zoom = !m.zoom
		return []page.Effect{page.Status{Text: fmt.Sprintf("Expanded card zoom=%v", m.zoom)}}
	case "summarize":
		if rec.Kind == "turn" {
			return []page.Effect{page.Run{Action: "turn.summarize", Args: map[string]any{"id": rec.ID}}}
		}
	case "reply":
		if rec.Kind == "turn" || rec.Kind == "pane" {
			return []page.Effect{page.Reply{Record: rec}}
		}
	case "star":
		return []page.Effect{page.Run{Action: "record.toggle_star", Args: map[string]any{"kind": rec.Kind, "id": rec.ID}}}
	case "tab":
		if m.view == viewPTY && primaryShell != nil {
			m.focusShell = !m.focusShell
		}
	case "dot":
		return []page.Effect{page.StepDots{Delta: c.N}}
	case "right":
		if dotFocused {
			return []page.Effect{page.StepDots{Delta: 1}}
		}
		if rec.Kind == "turn" {
			if nextRec, status, paged := m.page.pageTurn(rec, 1, s); paged {
				m.ref = nextRec.Ref()
				m.scroll = 0
				m.atEnd = false
				return markReadEffects(nextRec, page.Status{Text: status})
			}
		}
	case "left":
		if dotFocused {
			return []page.Effect{page.StepDots{Delta: -1}}
		}
		if rec.Kind == "turn" {
			if nextRec, status, paged := m.page.pageTurn(rec, -1, s); paged {
				m.ref = nextRec.Ref()
				m.scroll = 0
				m.atEnd = false
				return markReadEffects(nextRec, page.Status{Text: status})
			}
		}
	case "down":
		if m.view == viewTurns {
			if m.atEnd && len(dots) > 0 && !dotFocused {
				return []page.Effect{page.StepDots{Delta: 1}}
			}
			m.scroll++
			return nil
		}
		if len(dots) > 0 {
			return []page.Effect{page.StepDots{Delta: 1}}
		}
	case "up":
		if dotFocused {
			return []page.Effect{page.StepDots{}}
		}
		if m.view == viewTurns && m.scroll > 0 {
			m.scroll--
		}
	case "page_down":
		if m.view == viewTurns {
			m.scroll += c.N
		} else if m.view == viewPTY && paneID != "" {
			return []page.Effect{page.ScrollPane{Pane: targetPane, Delta: -1, Full: c.N >= 16}}
		}
	case "page_up":
		if m.view == viewTurns {
			m.scroll = max(0, m.scroll-c.N)
		} else if m.view == viewPTY && paneID != "" {
			return []page.Effect{page.ScrollPane{Pane: targetPane, Delta: 1, Full: c.N >= 16}}
		}
	case "top":
		if m.view == viewTurns {
			m.scroll = 0
		}
	case "bottom":
		if m.view == viewTurns {
			m.scroll = 1 << 20
		}
	case "enter":
		if dotFocused {
			m.resetState()
			return []page.Effect{page.Close{}, page.OpenDot{Ref: dot.Ref, NoHistory: true}}
		}
		if m.view == viewPTY {
			return []page.Effect{page.Attach{Pane: targetPane}}
		}
	case "attach":
		if m.view == viewPTY {
			return []page.Effect{page.Attach{Pane: targetPane}}
		}
	}
	return nil
}

func (m *Card) Draw(c page.Canvas, s page.Snapshot) {
	rec, ok := m.record(s)
	if !ok {
		return
	}
	box, pal := c.Area, c.Palette
	c.Screen.DrawBox(box, pal.Focus, pal.Surface, true)
	for ry := box.Y + 1; ry < box.Y+box.H-1; ry++ {
		c.Screen.SetCell(box.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Surface, Width: 1})
	}

	x := box.X + 2
	iw := max(12, box.W-4)
	maxX := box.X + box.W - 2
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	viewMode := m.view
	status := effectiveCardStatus(rec, s)

	// Header row: Task badge + Pane label + Pane Status + Turn Pager + Star.
	hx := x
	if taskLbl := s.TaskTitle(effectiveTurnTaskID(rec, s)); taskLbl != "" {
		hx = c.Screen.DrawBadge(hx, y, maxX, "◆ "+render.Truncate(taskLbl, 24), pal.Bg, pal.Amber, true) + 1
	}
	title := rec.Title()
	if rec.Kind == "turn" {
		if pt := s.PaneTitle(rec.StringProp("paneId")); pt != "" {
			title = pt
		}
	}
	hx = c.Screen.DrawTruncated(hx, y, max(8, maxX-hx-38), "▸ "+title, pal.Text, pal.Surface, vt.AttrBold) + 1
	hx = c.Screen.DrawBadge(hx, y, maxX, strings.ToUpper(status), pal.Bg, pal.SemanticColor(status), true) + 1
	if rec.Kind == "turn" {
		if pTurns, pOff := m.page.paneTurns(rec, s); len(pTurns) > 1 {
			hx = c.Screen.DrawBadge(hx, y, maxX, fmt.Sprintf("‹%d/%d› h/l", len(pTurns)-pOff, len(pTurns)), pal.Bg, pal.Cyan, true) + 1
		}
	}
	if isTurnOrPaneStarred(rec, s) {
		c.Screen.DrawText(hx, y, 2, "★", pal.Amber, pal.Surface, vt.AttrBold)
	}
	y++

	// View switcher bar.
	vx := x
	for i, lbl := range []string{"1 Answer", "2 Turns", "3 PTY"} {
		startX := vx
		if i == viewMode {
			vx = c.Screen.DrawBadge(vx, y, maxX, lbl, pal.Bg, pal.Accent, true) + 1
		} else {
			vx = c.Screen.DrawBadge(vx, y, maxX, lbl, pal.Muted, pal.SurfaceHi, false) + 1
		}
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: startX, Y: y, W: max(0, vx-startX-1), H: 1},
			Scope: "modal",
			Kind:  "view",
			ID:    lbl,
			Index: i,
		})
	}
	c.Screen.DrawTruncated(vx+1, y, max(0, maxX-vx-1), "f cycle view · * star · space collapse · esc close", pal.Muted, pal.Surface, 0)
	y++
	c.Screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	paneID := cardPaneID(rec)
	primaryShell, extraPanes := m.page.childPanes(paneID, s)
	dot, dotFocused := s.FocusedDot()

	bodyRect := render.Rect{X: x, Y: y, W: iw, H: max(3, footerY-y-1)}
	dotsH := 2
	if dotFocused {
		dotsH = 3
	}
	mainBody := bodyRect
	dotsY := footerY - dotsH
	if bodyRect.H > dotsH+3 {
		mainBody.H = dotsY - bodyRect.Y - 1
	}

	replyRoom := mainBody.H - 3
	mainBody.H -= c.Inset.FullHeight(rec.Ref(), mainBody.W, replyRoom)
	replyY := mainBody.Y + mainBody.H

	switch viewMode {
	case viewSummary:
		rowY := mainBody.Y
		if tags := rec.Tags(); len(tags) > 0 && rowY < mainBody.Y+mainBody.H {
			tx := c.Screen.DrawText(mainBody.X, rowY, 6, "TAGS ", pal.Blue, pal.Surface, vt.AttrBold)
			drawTagChips(c.Screen, tx, rowY, mainBody.X+mainBody.W, tags, pal, s)
			rowY += 2
		}
		c.Screen.DrawText(mainBody.X, rowY, mainBody.W, "LAST EXCHANGE", pal.Blue, pal.Surface, vt.AttrBold)
		rowY++
		for _, sl := range exchangeLines(rec, mainBody.W, s) {
			if rowY >= mainBody.Y+mainBody.H {
				break
			}
			c.Screen.DrawTruncated(mainBody.X, rowY, mainBody.W, sl, pal.Text, pal.Surface, 0)
			rowY++
		}
		if primaryShell != nil && rowY+2 < mainBody.Y+mainBody.H {
			rowY++
			c.Screen.DrawTruncated(mainBody.X, rowY, mainBody.W, "SIDE SHELL: ▸ "+primaryShell.Title()+" ("+cmp.Or(primaryShell.StringProp("runStatus"), "idle")+")", pal.Cyan, pal.Surface, vt.AttrBold)
			if len(extraPanes) > 0 && rowY+1 < mainBody.Y+mainBody.H {
				rowY++
				drawExtraSidePaneDots(c.Screen, render.Rect{X: mainBody.X, Y: rowY - 1, W: mainBody.W, H: 3}, extraPanes, -1, pal)
			}
			rowY++
		}
		replyY = min(replyY, rowY+1)

	case viewTurns:
		turns := turnsForCard(rec, s)
		lines := buildConversationLines(turns, mainBody.W, pal, s)
		avail := max(1, mainBody.H)
		replyY = min(replyY, mainBody.Y+len(lines)+1)
		maxScroll := max(0, len(lines)-avail)
		scroll := max(0, min(m.scroll, maxScroll))
		for row := 0; row < avail && scroll+row < len(lines); row++ {
			ln := lines[scroll+row]
			if ln.isSep && ln.text == "" {
				continue
			}
			c.Screen.DrawTruncated(mainBody.X, mainBody.Y+row, mainBody.W, ln.prefix+ln.text, ln.fg, pal.Surface, ln.attrs)
		}
		c.Screen.DrawScrollBadge(mainBody.X+mainBody.W, mainBody.Y, scroll, min(avail, len(lines)-scroll), len(lines), pal, pal.Surface)

	case viewPTY:
		activePID := paneID
		if m.focusShell && primaryShell != nil {
			activePID = primaryShell.ID
		}
		if primaryShell != nil && mainBody.W >= 60 {
			leftW := (mainBody.W - 2) / 2
			rightW := mainBody.W - leftW - 2
			c.Terminal(page.Terminal{Pane: paneID, Area: render.Rect{X: mainBody.X, Y: mainBody.Y, W: leftW, H: mainBody.H}, Focused: !m.focusShell})
			c.Screen.DrawVLine(mainBody.X+leftW+1, mainBody.Y, mainBody.H, pal.Border, pal.Surface)
			c.Terminal(page.Terminal{Pane: primaryShell.ID, Area: render.Rect{X: mainBody.X + leftW + 2, Y: mainBody.Y, W: rightW, H: mainBody.H}, Focused: m.focusShell})
		} else {
			c.Terminal(page.Terminal{Pane: activePID, Area: mainBody, Focused: true})
		}
	}

	c.Inset.Draw(rec.Ref(), render.Rect{X: mainBody.X, Y: replyY, W: mainBody.W, H: replyRoom})

	if dotsY > y && dotsY < footerY {
		c.Screen.DrawHLine(x, dotsY-1, iw, pal.Border, pal.Surface)
		hdr := "LINKED DOTS / DOCS  (,/. focus · enter open)"
		if dotFocused {
			hdr = "LINKED DOTS · FOCUSED  (h/l or ,/. step · enter open · esc clear)"
		}
		c.Screen.DrawTruncated(x, dotsY, iw, hdr, pal.Blue, pal.Surface, vt.AttrBold)
		dots, opts := s.Dots(rec)
		opts.RowBG, opts.EmptyHint = pal.Surface, "No linked docs/artifacts"
		render.DrawDotStrip(c.Screen, x, dotsY+1, iw, dots, pal, opts)
		if dotFocused && dotsY+2 < footerY {
			render.DrawDotDetail(c.Screen, x, dotsY+2, iw, dot, pal, pal.Surface)
		}
	}

	footer := "r reply · f cycle view (3) · E its view · z zoom · j/k scroll · ,/. focus dots · enter open/attach · * star · space collapse"
	if viewMode == viewPTY {
		sideHint := ""
		if primaryShell != nil {
			sideHint = "tab side shell · "
		}
		leader := domain.DefaultMuxLeader
		if rec, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.MuxLeaderSetting}); ok {
			if v := strings.TrimSpace(rec.StringProp("value")); v != "" {
				leader = v
			}
		}
		footer = "NON-LIVE PTY · " + sideHint + "enter/i/a live attach (" + leader + " z zoom · " + leader + " d detach) · r reply · f cycle view · * star · esc close"
	}
	c.Screen.DrawTruncated(x, footerY, iw, footer, pal.Muted, pal.Surface, 0)
}
