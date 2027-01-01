package feed

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/page/talk"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

// Card is the 70%x70% expanded card/pane modal with its independent 3-view cycle
// (Summary / Turns / Live PTY), zoom toggle, and side-shell focus.
type Card struct {
	previews          page.Previews[previewKey, modalPreview]
	host              *declarative.Host
	page              *Page
	ref               domain.Ref
	history           []domain.Record
	turnPane          string
	turnVersion       int64
	view              int
	scroll            int
	atEnd             bool
	focusShell        bool
	zoom              bool
	leader            bool
	lastW             int
	accordionSet      bool
	accordionOn       bool
	accordionExpanded map[string]bool
}

func newCard(p *Page) *Card {
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	m := &Card{page: p}
	m.host = declarative.New(declarative.Spec{
		View: viewParts["modal"], Arrange: presenter.NewList,
		Read: m.readModal, Do: noop,
		Painters: map[string]declarative.Painter{
			"view_hits":  m.paintViewHits,
			"subagents":  m.paintSubagents,
			"modal_body": m.paintModalBody,
		},
	})
	return m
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
	add("", page.Command{Name: "attach"}, "i", "a")
	add("", page.Command{Name: "its_view"}, "E")
	add("", page.Command{Name: "replies"}, domain.RepliesKey)
	return keys
}

func (m *Card) viewCount(rec domain.Record, s page.Snapshot) int {
	if skipClosedPaneView(s) && isClosedPane(rec, s) {
		return 1
	}
	return expandedViewCount
}

func (m *Card) effectiveView(rec domain.Record, s page.Snapshot) int {
	if m.viewCount(rec, s) <= 1 {
		return viewSummary
	}
	return m.view
}

func (m *Card) Facts(s page.Snapshot) page.Facts {
	rec, ok := m.record(s)
	count := expandedViewCount
	curView := m.view
	if ok {
		count = m.viewCount(rec, s)
		curView = m.effectiveView(rec, s)
	}
	extra := map[string]string{
		"view":      strconv.Itoa(curView),
		"viewCount": strconv.Itoa(count),
		"viewLabel": modalViewLabelCount(curView, count),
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
	f := page.Facts{Focused: rec, HasFocused: ok, Guards: map[string]string{"cardModal": "true"}, Extra: extra}
	if ok && curView == viewSummary {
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
	m.turnPane, m.history = "", nil
	m.view = viewSummary
	m.scroll = 0
	m.atEnd = false
	m.focusShell = false
	m.zoom = false
	m.leader = false
	m.accordionSet = false
	m.accordionOn = false
	m.accordionExpanded = nil
}

func markReadEffects(rec domain.Record, base ...page.Effect) []page.Effect {
	if rec.Kind == "turn" && rec.BoolProp("unread") {
		base = append(base, page.Patch{Ref: rec.Ref(), Props: map[string]any{"unread": false}})
	}
	return base
}

func (m *Card) Do(in page.Intent, s page.Snapshot) []page.Effect {
	if replied, ok := in.(page.PaneReplied); ok {
		m.advanceToLatestTurn(replied, s)
		return nil
	}
	if show, ok := in.(page.Show); ok {
		rec := show.Record
		m.refreshTurns(rec, s)
		if rec.Kind == "pane" && len(m.history) > 0 {
			rec = m.history[0]
		}
		m.ref = rec.Ref()
		m.view = m.page.cardViewMode(rec, s)
		m.scroll = 0
		m.atEnd = false
		m.focusShell = false
		m.zoom = false
		m.leader = false
		m.accordionSet = false
		m.accordionOn = false
		m.accordionExpanded = nil
		m.page.setExpanded(rec.ID, true)
		cycleHint := ""
		if m.viewCount(rec, s) > 1 {
			cycleHint = page.Hint("cycle 3 views", page.ActionKeyIn(s, "turn.cycle_view", "minor.turn", "f"))
		}
		details := page.JoinHints(
			cycleHint,
			page.Hint("zoom", page.ActionKeyIn(s, "pane.zoom", "minor.pane", "z")),
			page.Hint("star", page.ActionKey(s, "record.toggle_star", "*")),
			page.Hint("collapse", "space", "esc"),
		)
		msg := "Expanded " + rec.Title()
		if details != "" {
			msg += " (" + details + ")"
		}
		return markReadEffects(rec, page.Status{Text: msg})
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
			count := expandedViewCount
			if rec, ok := m.record(s); ok {
				count = m.viewCount(rec, s)
			}
			m.cycleView(count)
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
		m.refreshTurns(rec, s)
		m.previews.Swap()
		m.settle(in, rec, s)
	case page.Command:
		m.refreshTurns(rec, s)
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
			if in.Index >= 0 && in.Index < m.viewCount(rec, s) {
				m.view = in.Index
				m.scroll = 0
				m.atEnd = false
			}
		case "accordion_toggle":
			m.toggleAccordion(s)
		case "accordion":
			m.toggleAccordionTurn(in.ID)
		}
	case page.Wheel:
		curView := m.effectiveView(rec, s)
		if (curView == viewTurns || curView == viewSummary) && in.Delta != 0 {
			m.scroll = max(0, m.scroll+in.Delta)
		}
	}
	return nil
}

func (m *Card) advanceToLatestTurn(in page.PaneReplied, s page.Snapshot) {
	if in.PaneID == "" || m.ref.IsZero() {
		return
	}
	rec, ok := m.record(s)
	if !ok || cardPaneID(rec) != in.PaneID {
		return
	}
	m.turnPane = ""
	m.refreshTurns(rec, s)
	var nextRef domain.Ref
	if in.TurnID != "" {
		nextRef = domain.Ref{Kind: "turn", ID: in.TurnID}
	} else if len(m.history) > 0 {
		nextRef = m.history[0].Ref()
	}
	if nextRef.IsZero() || nextRef == m.ref {
		return
	}
	if m.ref.ID != "" {
		m.page.setExpanded(m.ref.ID, false)
	}
	m.ref = nextRef
	m.page.setExpanded(nextRef.ID, true)
	m.scroll = 0
	m.atEnd = false
}

func (m *Card) cycleView(count int) int {
	if count <= 1 {
		m.view = viewSummary
		m.scroll = 0
		m.atEnd = false
		return viewSummary
	}
	next := (m.view + 1) % count
	m.view = next
	m.scroll = 0
	m.atEnd = false
	return next
}

func summaryTalkLines(rec domain.Record, width int, pal render.Palette, s page.Snapshot) []talk.Line {
	if shown, ok := s.Record(rec.Ref()); ok && rec.Kind == "turn" {
		rec = shown
	}
	ex := talk.LoadSenders(s).Exchange(s, rec)
	look := talk.Look{
		Topics: talk.LoadTopics(s),
		Now:    time.Now(),
		Pills:  refpill.For(s),
		Style:  view.StyleOf(s),
	}
	return talk.Body(ex, look, max(width, 12), pal)
}

func (m *Card) settle(in page.Settle, rec domain.Record, s page.Snapshot) {
	curView := m.effectiveView(rec, s)
	if curView != viewTurns && curView != viewSummary {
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
	if curView == viewSummary && len(rec.Tags()) > 0 {
		mainH = max(1, mainH-2)
	}
	pal := render.Palette{}
	if colors, ok := s.(interface{ ProjectionPalette() render.Palette }); ok {
		pal = colors.ProjectionPalette()
	}
	body, ready := m.body(rec, iw, pal, s)
	if !ready {
		return
	}
	lineCount := body.size()
	avail := max(1, mainH)
	maxScroll := max(0, lineCount-avail)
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
	curView := m.effectiveView(rec, s)

	switch c.Name {
	case "back":
		if dotFocused {
			return []page.Effect{page.DotMotion(0)}
		}
		m.resetState()
		return []page.Effect{page.Close{}}
	case "cycle_view_status":
		count := m.viewCount(rec, s)
		next := m.cycleView(count)
		return []page.Effect{page.Status{Text: "Expanded card view -> " + modalViewLabelCount(next, count)}}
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
		if curView == viewPTY && primaryShell != nil {
			m.focusShell = !m.focusShell
		}
	case "dot":
		return []page.Effect{page.DotMotion(c.N)}
	case "right", "left":
		step := 1
		if c.Name == "left" {
			step = -1
		}
		if dotFocused {
			return []page.Effect{page.DotMotion(step)}
		}
		if rec.Kind == "turn" {
			if nextRec, status, paged := m.page.pageTurn(rec, step, m.history, s); paged {
				m.ref = nextRec.Ref()
				m.scroll = 0
				m.atEnd = false
				return markReadEffects(nextRec, page.Status{Text: status})
			}
		}
	case "down":
		if (curView == viewTurns || curView == viewSummary) && (!m.atEnd || dotFocused || len(dots) == 0) {
			m.scroll++
		} else if len(dots) > 0 {
			return []page.Effect{page.DotMotion(1)}
		}
	case "up":
		if dotFocused {
			return []page.Effect{page.DotMotion(0)}
		}
		if (curView == viewTurns || curView == viewSummary) && m.scroll > 0 {
			m.scroll--
		}
	case "page_down":
		if curView == viewTurns || curView == viewSummary {
			m.scroll += c.N
		} else if curView == viewPTY && paneID != "" {
			return []page.Effect{page.ScrollPane{Pane: targetPane, Delta: -1, Full: c.N >= 16}}
		}
	case "page_up":
		if curView == viewTurns || curView == viewSummary {
			m.scroll = max(0, m.scroll-c.N)
		} else if curView == viewPTY && paneID != "" {
			return []page.Effect{page.ScrollPane{Pane: targetPane, Delta: 1, Full: c.N >= 16}}
		}
	case "top":
		if curView == viewTurns || curView == viewSummary {
			m.scroll = 0
		}
	case "bottom":
		if curView == viewTurns || curView == viewSummary {
			m.scroll = 1 << 20
		}
	case "activate":
		if dotFocused {
			m.resetState()
			return []page.Effect{page.Close{}, page.OpenDot{Ref: dot.Ref, NoHistory: true}}
		}
		if curView == viewPTY {
			return []page.Effect{page.Attach{Pane: targetPane}}
		}
	case "attach":
		if curView == viewPTY {
			return []page.Effect{page.Attach{Pane: targetPane}}
		}
	}
	return nil
}

func (m *Card) Draw(c page.Canvas, s page.Snapshot) {
	if _, ok := m.record(s); !ok {
		return
	}
	m.lastW = c.Area.W
	m.host.Draw(c, s)
	m.previews.Finish(s)
}

func (m *Card) readModal(s page.Snapshot) declarative.Reading {
	return declarative.Reading{Values: func() []value.Field { return m.modalValues(s) }}
}

func (m *Card) modalValues(s page.Snapshot) []value.Field {
	rec, ok := m.record(s)
	if !ok {
		return nil
	}
	iw, status, hx := max(12, m.lastW-4), effectiveCardStatus(rec, s), 0
	badge := func(lbl string) string {
		if pill := " " + lbl + " "; hx+runewidth.StringWidth(pill) <= iw {
			hx += runewidth.StringWidth(pill) + 1
			return pill
		}
		return ""
	}
	var taskPill, pagerPill string
	if taskLbl := s.TaskTitle(effectiveTurnTaskID(rec, s)); taskLbl != "" {
		taskPill = badge("◆ " + render.Truncate(taskLbl, 24))
	}
	title := rec.Title()
	if rec.Kind == "turn" {
		title = cmp.Or(s.PaneTitle(rec.StringProp("paneId")), title)
	}
	nameX := hx + 2 // the column of the name, behind "▸ "
	titleStr := render.Truncate("▸ "+title, max(8, iw-hx-38))
	hx += runewidth.StringWidth(titleStr) + 1
	statusPill := badge(strings.ToUpper(status))
	if rec.Kind == "turn" && len(m.history) > 1 {
		if off := turnOffset(m.history, rec); off >= 0 {
			pagerPill = badge(fmt.Sprintf("‹%d/%d› h/l", len(m.history)-off, len(m.history)))
		}
	}
	statusTone := "dim"
	if spec, ok := domain.LookupStatusIndicator(strings.ToLower(strings.TrimSpace(status))); ok {
		statusTone = strings.ToLower(strings.TrimSpace(spec.ColorToken))
	}
	count := m.viewCount(rec, s)
	curView := m.effectiveView(rec, s)
	vx := 0
	fitView := func(lbl string) bool {
		if w := runewidth.StringWidth(" " + lbl + " "); vx+w <= iw {
			vx += w + 1
			return true
		}
		return false
	}
	v0Show := fitView("1 Answer")
	v1Show := count > 1 && fitView("2 Turns")
	v2Show := count > 2 && fitView("3 PTY")
	accordionOn := m.accordionActive(s)
	accLabel := accordionPillLabel(accordionOn)
	showAccordion := false
	if curView == viewSummary && len(m.turnChain(rec, s)) > 1 {
		if w := runewidth.StringWidth(accLabel); vx+w <= iw {
			vx += w + 1
			showAccordion = true
		}
	}
	cycleK := page.ActionKeyIn(s, "turn.cycle_view", "minor.turn", "f")
	starHint := page.Hint("star", page.ActionKey(s, "record.toggle_star", "*"))
	replyHint := page.Hint("reply", page.ActionKeyIn(s, "turn.reply", "minor.turn", "r"))
	viewHint := ""
	if iw-vx-1 > 0 {
		cyclePart := ""
		if count > 1 {
			cyclePart = page.Hint("cycle view", cycleK)
		}
		if vh := page.JoinHints(cyclePart, starHint, page.Hint("collapse", "space"), page.Hint("close", "esc")); vh != "" {
			viewHint = " " + vh
		}
	}
	cycleFooter := ""
	if count > 1 {
		cycleFooter = page.Hint("cycle view (3)", cycleK)
	}
	dotKeys := page.JoinKeys("/", page.ActionKey(s, "dot.prev", ","), page.ActionKey(s, "dot.next", "."))
	footer := page.JoinHints(
		replyHint,
		cycleFooter,
		page.Hint("its view", "E"),
		page.Hint("zoom", page.ActionKeyIn(s, "pane.zoom", "minor.pane", "z")),
		page.Hint("scroll", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
		page.Hint("focus dots", dotKeys),
		page.Hint("open/attach", "enter"),
		starHint,
		page.Hint("collapse", "space"),
	)
	if curView == viewPTY {
		primaryShell, _ := m.page.childPanes(cardPaneID(rec), s)
		sideHint := ""
		if primaryShell != nil {
			sideHint = page.Hint("side shell", "tab")
		}
		leader := cmp.Or(page.MuxLeader(s), domain.DefaultMuxLeader)
		if srec, ok := s.Record(domain.Ref{Kind: "setting", ID: domain.MuxLeaderSetting}); ok {
			leader = cmp.Or(strings.TrimSpace(srec.StringProp("value")), leader)
		}
		muxSub := page.JoinHints(page.Hint("zoom", leader+" z"), page.Hint("detach", leader+" d"))
		attach := page.Hint("live attach ("+muxSub+")", "enter", "i", "a")
		footer = page.JoinHints("NON-LIVE PTY", sideHint, attach, replyHint, page.Hint("cycle view", cycleK), starHint, page.Hint("close", "esc"))
	}
	return []value.Field{
		declarative.Text("taskPill", taskPill), declarative.Text("title", titleStr),
		declarative.Text("statusPill", statusPill), declarative.Text("statusTone", statusTone),
		declarative.Text("pagerPill", pagerPill), declarative.Flag("starred", isTurnOrPaneStarred(rec, s)),
		declarative.Flag("hasSubagents", dotstrip.SubagentRows(rec, s) > 0), value.Field{Name: "nameX", Value: value.IntOf(nameX)},
		declarative.Flag("v0Show", v0Show), declarative.Flag("v0", curView == 0),
		declarative.Flag("v1Show", v1Show), declarative.Flag("v1", curView == 1),
		declarative.Flag("v2Show", v2Show), declarative.Flag("v2", curView == 2),
		declarative.Flag("showAccordion", showAccordion),
		declarative.Flag("accordionOn", accordionOn),
		declarative.Text("accordionLabel", accLabel),
		declarative.Text("viewHint", viewHint), declarative.Text("footer", footer),
	}
}

// paintSubagents puts the marks of the pane below its name in the title line.
func (m *Card) paintSubagents(at declarative.Place) {
	if rec, ok := m.record(at.Snapshot); ok {
		dotstrip.DrawSubagents(at.Canvas.Screen, at.Rect.X, at.Rect.Y, at.Rect.W, rec, at.Canvas.Palette.Surface, at.Canvas.Palette, at.Snapshot)
	}
}

func (m *Card) paintViewHits(at declarative.Place) {
	count := expandedViewCount
	rec, ok := m.record(at.Snapshot)
	if ok {
		count = m.viewCount(rec, at.Snapshot)
	}
	vx, maxX := at.Rect.X, at.Rect.X+at.Rect.W
	for i, lbl := range []string{"1 Answer", "2 Turns", "3 PTY"} {
		if i >= count {
			break
		}
		w := runewidth.StringWidth(" " + lbl + " ")
		if vx+w > maxX {
			continue
		}
		at.Canvas.Screen.AddHit(render.HitZone{
			Rect: render.Rect{X: vx, Y: at.Rect.Y, W: w, H: 1}, Scope: "modal", Kind: "view", ID: lbl, Index: i,
		})
		vx += w + 1
	}
	if ok && m.effectiveView(rec, at.Snapshot) == viewSummary && len(m.turnChain(rec, at.Snapshot)) > 1 {
		accLabel := accordionPillLabel(m.accordionActive(at.Snapshot))
		w := runewidth.StringWidth(accLabel)
		if vx+w <= maxX {
			at.Canvas.Screen.AddHit(render.HitZone{
				Rect: render.Rect{X: vx, Y: at.Rect.Y, W: w, H: 1}, Scope: "modal", Kind: "accordion_toggle", ID: rec.ID,
			})
		}
	}
}

func (m *Card) paintModalBody(at declarative.Place) {
	rec, ok := m.record(at.Snapshot)
	if !ok {
		return
	}
	c, s, pal := at.Canvas, at.Snapshot, at.Canvas.Palette
	x, y, iw := at.Rect.X, at.Rect.Y, at.Rect.W
	footerY := at.Rect.Y + at.Rect.H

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

	switch m.effectiveView(rec, s) {
	case viewSummary:
		rowY := mainBody.Y
		if tags := rec.Tags(); len(tags) > 0 && rowY < mainBody.Y+mainBody.H {
			tx := c.Screen.DrawTruncated(mainBody.X, rowY, 6, "TAGS ", pal.Blue, pal.Surface, vt.AttrBold)
			drawTagChips(c.Screen, tx, rowY, mainBody.X+mainBody.W, tags, pal, s)
			rowY += 2
		}
		avail := max(1, mainBody.Y+mainBody.H-rowY)
		body, _ := m.body(rec, mainBody.W, pal, s)
		if lines := body.summary(); rec.Kind == "turn" || len(lines) > 0 {
			scroll := max(0, min(m.scroll, max(0, len(lines)-avail)))
			shown := min(avail, len(lines)-scroll)
			for row := 0; row < shown; row++ {
				line := lines[scroll+row]
				line.DrawOn(c.Screen, mainBody.X, rowY+row, mainBody.W, pal.Surface, pal.Blue, pal)
				if kind, id := line.Hit(); kind != "" {
					c.Screen.AddHit(render.HitZone{
						Rect: render.Rect{X: mainBody.X, Y: rowY + row, W: mainBody.W, H: 1}, Scope: "modal", Kind: kind, ID: id,
					})
				}
			}
			c.Screen.DrawScrollBadge(mainBody.X+mainBody.W, rowY, scroll, shown, len(lines), pal, pal.Surface)
			rowY += shown
		} else {
			plain := body.exchange()
			scroll := max(0, min(m.scroll, max(0, len(plain)-avail)))
			shown := min(avail, len(plain)-scroll)
			for row := 0; row < shown; row++ {
				plain[scroll+row].draw(c.Screen, mainBody.X, rowY+row, mainBody.W, pal.Surface, pal)
			}
			rowY += shown
		}
		if primaryShell != nil && rowY+2 < mainBody.Y+mainBody.H {
			rowY++
			c.Screen.DrawTruncated(mainBody.X, rowY, mainBody.W, "SIDE SHELL: ▸ "+primaryShell.Title()+" ("+cmp.Or(primaryShell.StringProp("runStatus"), "idle")+")", pal.Cyan, pal.Surface, vt.AttrBold)
			if len(extraPanes) > 0 && rowY+1 < mainBody.Y+mainBody.H {
				rowY++
				drawExtraSidePaneDots(c.Screen, render.Rect{X: mainBody.X, Y: rowY - 1, W: mainBody.W, H: 3}, extraPanes, -1, pal, s)
			}
			rowY++
		}
		replyY = min(replyY, rowY+1)

	case viewTurns:
		body, _ := m.body(rec, mainBody.W, pal, s)
		lines := body.conversation()
		avail := max(1, mainBody.H)
		replyY = min(replyY, mainBody.Y+len(lines)+1)
		scroll := max(0, min(m.scroll, max(0, len(lines)-avail)))
		for row := 0; row < avail && scroll+row < len(lines); row++ {
			lines[scroll+row].draw(c.Screen, mainBody.X, mainBody.Y+row, mainBody.W, pal.Surface, pal)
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
			if c.Terminal != nil {
				c.Terminal(page.Terminal{Pane: paneID, Area: render.Rect{X: mainBody.X, Y: mainBody.Y, W: leftW, H: mainBody.H}, Focused: !m.focusShell})
			}
			c.Screen.DrawVLine(mainBody.X+leftW+1, mainBody.Y, mainBody.H, pal.Border, pal.Surface)
			if c.Terminal != nil {
				c.Terminal(page.Terminal{Pane: primaryShell.ID, Area: render.Rect{X: mainBody.X + leftW + 2, Y: mainBody.Y, W: rightW, H: mainBody.H}, Focused: m.focusShell})
			}
		} else if c.Terminal != nil {
			c.Terminal(page.Terminal{Pane: activePID, Area: mainBody, Focused: true})
		}
	}

	c.Inset.Draw(rec.Ref(), render.Rect{X: mainBody.X, Y: replyY, W: mainBody.W, H: replyRoom})

	if dotsY > y && dotsY < footerY {
		c.Screen.DrawHLine(x, dotsY-1, iw, pal.Border, pal.Surface)
		dotKeys := page.JoinKeys("/", page.ActionKey(s, "dot.prev", ","), page.ActionKey(s, "dot.next", "."))
		hdr := "LINKED DOTS / DOCS  (" + page.JoinHints(page.Hint("focus", dotKeys), page.Hint("open", "enter")) + ")"
		if dotFocused {
			stepKeys := page.JoinKeys(" or ", page.JoinKeys("/", page.MotionKey(s, "column", -1, "h"), page.MotionKey(s, "column", 1, "l")), dotKeys)
			hdr = "LINKED DOTS · FOCUSED  (" + page.JoinHints(page.Hint("step", stepKeys), page.Hint("open", "enter"), page.Hint("clear", "esc")) + ")"
		}
		c.Screen.DrawTruncated(x, dotsY, iw, hdr, pal.Blue, pal.Surface, vt.AttrBold)
		dots, opts := s.Dots(rec)
		opts.RowBG, opts.EmptyHint = pal.Surface, "No linked docs/artifacts"
		render.DrawDotStrip(c.Screen, x, dotsY+1, iw, dots, pal, opts)
		if dotFocused && dotsY+2 < footerY {
			render.DrawDotDetail(c.Screen, x, dotsY+2, iw, dot, pal, pal.Surface)
		}
	}
}

// paneTailLines is how much of its terminal a pane without turns shows in place of an answer.
const paneTailLines = 24

func titledLines(title string, text []string, pal render.Palette) []turnViewLine {
	out := []turnViewLine{{text: title, fg: pal.Blue, attrs: vt.AttrBold}}
	for _, l := range text {
		out = append(out, turnViewLine{text: l, fg: pal.Text})
	}
	return out
}

func noTurnsLines(rec domain.Record, pal render.Palette, closed bool) []turnViewLine {
	text := "No turns yet"
	if !closed && cardPaneID(rec) != "" {
		text += " — switch to 3 PTY to view terminal"
	}
	return []turnViewLine{{text: text, fg: pal.TextDim}}
}

type modalPreview struct {
	talkLines     []talk.Line
	exchangeLines []turnViewLine
	turns         []turnViewLine
}

func (v modalPreview) size() int                    { return len(v.talkLines) + len(v.exchangeLines) + len(v.turns) }
func (v modalPreview) summary() []talk.Line         { return v.talkLines }
func (v modalPreview) exchange() []turnViewLine     { return v.exchangeLines }
func (v modalPreview) conversation() []turnViewLine { return v.turns }

func (m *Card) body(rec domain.Record, width int, pal render.Palette, s page.Snapshot) (modalPreview, bool) {
	closed := skipClosedPaneView(s) && isClosedPane(rec, s)
	conversation := m.effectiveView(rec, s) == viewTurns
	key := previewKey{
		ref: rec.Ref(), width: width, pal: pal, conversation: conversation,
		accordion: m.accordionActive(s), expanded: expandedAccordionKey(m.accordionExpanded),
	}
	format := func(frozen page.Snapshot) modalPreview {
		if conversation {
			turns := turnsForCard(rec, frozen)
			if len(turns) == 0 {
				return modalPreview{turns: noTurnsLines(rec, pal, closed)}
			}
			return modalPreview{turns: buildConversationLines(turns, width, pal, frozen)}
		}
		switch rec.Kind {
		case "turn":
			return modalPreview{talkLines: m.summaryLines(rec, width, pal, frozen)}
		case "pane":
			if turns := turnsForCard(rec, frozen); len(turns) > 0 {
				return modalPreview{talkLines: m.summaryLines(turns[0], width, pal, frozen)}
			}
			tail := frozen.RecentLines(rec.ID, paneTailLines)
			if len(tail) == 0 {
				return modalPreview{exchangeLines: noTurnsLines(rec, pal, closed)}
			}
			return modalPreview{exchangeLines: titledLines("RECENT TERMINAL", tail, pal)}
		}
		return modalPreview{exchangeLines: titledLines("LAST EXCHANGE", exchangeLines(rec, width, frozen), pal)}
	}
	if _, ok := page.Background(s); !ok {
		return format(s), true
	}
	return m.previews.Read(s, key, page.Version(s), tailEpoch(s, rec), format)
}
