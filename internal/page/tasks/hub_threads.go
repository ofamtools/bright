package tasks

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

const (
	peekEdgeReserve = 3 // 2 cells peeking card edge + 1 cell gap
)

func threadCardsEnabled(s page.Snapshot) bool {
	return !classicHub(s) && s.Flag("ui.tasks_thread_cards", true)
}

// threadCard represents one pane-unique Thread card in Tasks > Threads.
// Turns with a shared non-empty paneId collapse into a single card whose turns are
// sorted newest-first and paged horizontally with h/l; turns without a paneId stay individual.
type threadCard struct {
	rep        domain.Record // currently paged turn (newest by default)
	turns      []domain.Record
	turnIdx    int // offset into newest-first turns (0 = newest)
	paneID     string
	pinned     bool
	unread     bool
	summaryRec domain.Record
	hasSummary bool
}

func threadCardHasLeft(c threadCard) bool {
	return len(c.turns) > 1 && c.turnIdx < len(c.turns)-1
}

func threadCardHasRight(c threadCard) bool {
	return len(c.turns) > 1 && c.turnIdx > 0
}

func threadCardTurnNumber(c threadCard) int {
	return len(c.turns) - c.turnIdx
}

// threadCardLine is one line of a card's text: a line of the turn's view, or a line that
// the page puts between turns.
type threadCardLine struct {
	text   string
	fg     vt.Color
	attr   vt.Attr
	viewed *view.Line
}

type threadCardItem struct {
	card      threadCard
	heading   hubLine
	hasHead   bool
	bodyLines []threadCardLine
	hasTags   bool
	hasLeft   bool
	hasRight  bool
	cardH     int // box height (from ╭ to ╰ inclusive)
	subRows   int // of the line of subagents below the header
	dotRows   int // dotstrip.RecordRows(card.rep, s) drawn directly below ╰───╯
	top       int // virtual start line (including optional heading)
	boxTop    int // virtual top line of the DrawBox
	bottom    int // exclusive virtual end line (boxTop + cardH + dotRows)
}

type threadCardList struct {
	items   []threadCardItem
	rows    []domain.Record
	focus   int
	totalH  int
	insetAt int // virtual Y where reply inset starts (0 when none)
	insetH  int
}

func peekReserves(hasLeft, hasRight bool, w int) (leftRes, rightRes int) {
	if hasLeft && w >= 18 {
		leftRes = peekEdgeReserve
	}
	if hasRight && w-leftRes >= 15 {
		rightRes = peekEdgeReserve
	}
	return leftRes, rightRes
}

func groupThreadCards(turns []domain.Record, memo *hubMemo, paneTurnIdx map[string]int, replyAnchor domain.Ref) []threadCard {
	if len(turns) == 0 {
		return nil
	}
	var order []threadCard
	panePos := map[string]int{}

	for _, tr := range turns {
		pid := strings.TrimSpace(tr.StringProp("paneId"))
		if pid == "" {
			card := threadCard{
				rep:    tr,
				turns:  []domain.Record{tr},
				pinned: tr.BoolProp("pinned"),
				unread: tr.BoolProp("unread"),
			}
			if memo != nil {
				card.summaryRec, card.hasSummary = memo.summaryFor(tr, 1)
			}
			order = append(order, card)
			continue
		}
		if idx, ok := panePos[pid]; ok {
			c := &order[idx]
			c.turns = append(c.turns, tr)
			if tr.BoolProp("pinned") {
				c.pinned = true
			}
			continue
		}
		panePos[pid] = len(order)
		order = append(order, threadCard{
			rep:    tr,
			turns:  []domain.Record{tr},
			paneID: pid,
			pinned: tr.BoolProp("pinned"),
			unread: tr.BoolProp("unread"),
		})
	}

	for i := range order {
		c := &order[i]
		if len(c.turns) > 1 {
			slices.SortFunc(c.turns, func(a, b domain.Record) int {
				return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
			})
		}
		cur := 0
		if c.paneID != "" && len(c.turns) > 1 {
			cur = clamp(paneTurnIdx[c.paneID], len(c.turns))
		}
		if !replyAnchor.IsZero() {
			if ai := slices.IndexFunc(c.turns, func(r domain.Record) bool { return r.Ref() == replyAnchor }); ai >= 0 {
				cur = ai
			}
		}
		c.turnIdx = cur
		c.rep = c.turns[cur]
		c.unread = c.rep.BoolProp("unread")

		if c.paneID != "" && memo != nil {
			if c.turnIdx == 0 {
				c.summaryRec, c.hasSummary = memo.summaryFor(c.rep, len(c.turns))
			} else {
				c.summaryRec, c.hasSummary = memo.summaryForTurn(c.rep.ID)
			}
		}
		// Ensure representative carries aggregated pinned status for hubPage partitioning.
		if c.pinned && !c.rep.BoolProp("pinned") {
			cp := c.rep.Clone()
			if cp.Props == nil {
				cp.Props = map[string]any{}
			}
			cp.Props["pinned"] = true
			c.rep = cp
		}
	}
	return order
}

func threadCardMatches(card threadCard, matcher domain.FilterMatcher, s page.Snapshot) bool {
	if matcher.IsEmpty() {
		return true
	}
	if card.paneID != "" {
		if _, ok := matcher.MatchText(card.paneID); ok {
			return true
		}
		if title := s.PaneTitle(card.paneID); title != "" {
			if _, ok := matcher.MatchText(title); ok {
				return true
			}
		}
	}
	for _, tr := range card.turns {
		if _, ok := matcher.MatchRecord(tr, "prompt"); ok {
			return true
		}
		for _, prop := range []string{"prompt", "response", "title"} {
			if v := strings.TrimSpace(tr.StringProp(prop)); v != "" {
				if _, ok := matcher.MatchText(v); ok {
					return true
				}
			}
		}
	}
	return false
}

func (p *Page) threadCardPage(taskID string, turns []domain.Record, s page.Snapshot) (hubPage, map[domain.Ref]threadCard) {
	result := p.threadPages.read(p.hubStamp(taskID, s), func() threadPage {
		pg, cards := p.groupedThreads(taskID, turns, s)
		return threadPage{open: pg, cards: cards}
	})
	return result.open, result.cards
}

func (p *Page) groupedThreads(taskID string, turns []domain.Record, s page.Snapshot) (hubPage, map[domain.Ref]threadCard) {
	kept := slices.DeleteFunc(slices.Clone(turns), func(rec domain.Record) bool { return !p.passes(taskID, rec) })
	var replyAnchor domain.Ref
	if rep, open := s.Replying(); open {
		replyAnchor = rep
	}
	cards := groupThreadCards(kept, &p.index, p.paneTurnIdx, replyAnchor)
	matcher := p.hubSearchMatcher(s, "turn")
	if !matcher.IsEmpty() {
		cards = slices.DeleteFunc(cards, func(c threadCard) bool { return !threadCardMatches(c, matcher, s) })
	}
	reps := make([]domain.Record, len(cards))
	byRef := make(map[domain.Ref]threadCard, len(cards))
	for i, c := range cards {
		reps[i] = c.rep
		byRef[c.rep.Ref()] = c
	}
	pg := newHubPage(reps, p.pages[p.pageKey(taskID)], pageSize(s), true)
	return pg, byRef
}

func (p *Page) pageFocusedThreadCard(step int, s page.Snapshot) ([]page.Effect, bool) {
	tk, ok := p.hubTask(s)
	if !ok {
		return nil, false
	}
	turns := p.index.of(s)[tk.ID][threadTab-1]
	open, byRef := p.threadCardPage(tk.ID, turns, s)
	rows := open.rows()
	if len(rows) == 0 {
		return nil, false
	}
	rec := rows[clamp(p.hubIdx, len(rows))]
	card, ok := byRef[rec.Ref()]
	if !ok || card.paneID == "" || len(card.turns) <= 1 {
		return nil, false
	}
	next := card.turnIdx
	switch {
	case step < 0:
		if !threadCardHasLeft(card) {
			return nil, false
		}
		next = card.turnIdx + 1
	case step > 0:
		if !threadCardHasRight(card) {
			return nil, false
		}
		next = card.turnIdx - 1
	default:
		return nil, false
	}
	if p.paneTurnIdx == nil {
		p.paneTurnIdx = map[string]int{}
	}
	p.paneTurnIdx[card.paneID] = next
	p.hubAt = card.turns[next].Ref()
	msg := fmt.Sprintf("Turn %d/%d (h/l page)", len(card.turns)-next, len(card.turns))
	return []page.Effect{page.Status{Text: msg}}, true
}

func (p *Page) onPaneReplied(in page.PaneReplied, s page.Snapshot) {
	if p.modal || in.PaneID == "" {
		return
	}
	delete(p.paneTurnIdx, in.PaneID)
	delete(p.turnsBefore, in.PaneID)
	if p.hubAt.IsZero() {
		return
	}
	matched := p.hubAt.Kind == "pane" && p.hubAt.ID == in.PaneID
	if !matched && p.hubAt.Kind == "turn" && s != nil {
		if prev, ok := s.Record(p.hubAt); ok && strings.TrimSpace(prev.StringProp("paneId")) == in.PaneID {
			matched = true
		}
	}
	if !matched {
		return
	}
	if in.TurnID != "" {
		p.hubAt = domain.Ref{Kind: "turn", ID: in.TurnID}
	} else {
		p.hubAt = domain.Ref{}
	}
}

func effectiveThreadStatus(card threadCard, s page.Snapshot) string {
	if card.paneID != "" {
		if lp, ok := livePaneByID(card.paneID, s); ok && lp.BoolProp("alive") {
			if st := lp.StringProp("runStatus"); st != "" {
				return st
			}
		}
	}
	if card.hasSummary {
		if st := strings.TrimSpace(card.summaryRec.StringProp("status")); st == "running" || st == "working" {
			return st
		}
	}
	return cmp.Or(card.rep.StringProp("status"), "idle")
}

// wrapPrefixedLines wraps text into lines where line 0 fits firstW and continuation lines fit restW.
// When maxLines > 0, blank lines are skipped and overflow is ellipsized on the last line.
func wrapPrefixedLines(text string, firstW, restW, maxLines int) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	firstW = max(8, firstW)
	restW = max(8, restW)
	more := false
	if maxLines > 0 {
		if room := 4 * max(firstW, restW) * (maxLines + 1); len(text) > room {
			text, more = strings.ToValidUTF8(text[:room], ""), true
		}
	}
	var out []string
	for _, para := range strings.Split(strings.Trim(text, "\r\n\t "), "\n") {
		para = strings.TrimRight(para, "\r\t ")
		if maxLines > 0 && strings.TrimSpace(para) == "" {
			continue
		}
		var wrapped []string
		if len(out) == 0 {
			wrapped = wrapFirstThenRest(para, firstW, restW)
		} else {
			wrapped = wrapText(para, restW)
		}
		for _, ln := range wrapped {
			if maxLines > 0 && strings.TrimSpace(ln) == "" {
				continue
			}
			out = append(out, ln)
		}
	}
	if maxLines > 0 && len(out) > maxLines {
		out, more = out[:maxLines], true
	}
	if more && len(out) > 0 {
		w := restW
		if len(out) == 1 {
			w = firstW
		}
		last := strings.TrimRight(out[len(out)-1], " ")
		if runewidth.StringWidth(last)+2 > w {
			last = runewidth.Truncate(last, max(1, w-2), "")
			if at := strings.LastIndexByte(last, ' '); at > len(last)/2 {
				last = last[:at]
			}
			last = strings.TrimRight(last, " ")
		}
		out[len(out)-1] = last + " …"
	}
	return out
}

func (p *Page) buildThreadCardList(taskID string, w int, turns []domain.Record, pal render.Palette, s page.Snapshot) (threadCardList, hubPage) {
	open, byRef := p.threadCardPage(taskID, turns, s)
	rows := open.rows()
	focus := clamp(p.hubIdx, len(rows))
	items := make([]threadCardItem, 0, len(rows))
	y := 0
	for i, rec := range rows {
		card, ok := byRef[rec.Ref()]
		if !ok {
			card = threadCard{rep: rec, turns: []domain.Record{rec}, paneID: strings.TrimSpace(rec.StringProp("paneId")), pinned: rec.BoolProp("pinned"), unread: rec.BoolProp("unread")}
		}
		if i > 0 {
			y++ // 1 blank line between cards
		}
		item := threadCardItem{
			card:     card,
			top:      y,
			hasLeft:  threadCardHasLeft(card),
			hasRight: threadCardHasRight(card),
		}
		if head, headed := open.heading(i, pal, s); headed {
			item.heading = head
			item.hasHead = true
			y++
		}
		item.boxTop = y
		leftRes, rightRes := peekReserves(item.hasLeft, item.hasRight, w)
		cardW := max(8, w-leftRes-rightRes)
		iw := max(8, cardW-4)
		expanded := p.expanded[rec.Ref()]
		bodyLines := p.index.cardLines(card, iw, expanded, pal, s)
		item.bodyLines = bodyLines
		item.hasTags = len(rec.Tags()) > 0
		tagRow := 0
		if item.hasTags {
			tagRow = 1
		}
		item.subRows = dotstrip.SubagentRows(card.rep, s)
		item.cardH = 3 + item.subRows + max(1, len(bodyLines)) + tagRow
		item.dotRows = dotstrip.RecordRows(card.rep, s)
		y += item.cardH + item.dotRows
		item.bottom = y
		items = append(items, item)
	}
	return threadCardList{
		items:  items,
		rows:   rows,
		focus:  focus,
		totalH: y,
	}, open
}

func (l threadCardList) withInset(insetH int) threadCardList {
	if insetH <= 0 || len(l.items) == 0 {
		return l
	}
	f := clamp(l.focus, len(l.items))
	l.items = slices.Clone(l.items)
	l.insetAt = l.items[f].bottom
	l.insetH = insetH
	l.items[f].bottom += insetH
	for i := f + 1; i < len(l.items); i++ {
		l.items[i].top += insetH
		l.items[i].boxTop += insetH
		l.items[i].bottom += insetH
	}
	l.totalH += insetH
	return l
}

func (l threadCardList) focused() (domain.Record, bool) {
	if len(l.rows) == 0 {
		return domain.Record{}, false
	}
	return l.rows[clamp(l.focus, len(l.rows))], true
}

func (l threadCardList) scroll(start, avail int) int {
	if len(l.items) == 0 || avail <= 0 {
		return 0
	}
	it := l.items[clamp(l.focus, len(l.items))]
	if l.focus == 0 && it.top <= 1 {
		start = 0
	} else {
		if it.top < start {
			start = it.top
		}
		if it.bottom > start+avail {
			start = min(it.top, it.bottom-avail)
		}
	}
	return max(0, min(start, max(0, l.totalH-avail)))
}

func (l threadCardList) scrollToEnd(start, avail int) int {
	if len(l.items) == 0 || avail <= 0 {
		return 0
	}
	it := l.items[clamp(l.focus, len(l.items))]
	start = max(l.scroll(start, avail), it.bottom-avail)
	return max(0, min(start, max(0, l.totalH-avail)))
}

func (l threadCardList) viewRange(start, avail int) (int, int) {
	if len(l.items) == 0 {
		return 0, 0
	}
	end := start + max(1, avail)
	first, last := -1, -1
	for i, it := range l.items {
		if it.bottom <= start || it.top >= end {
			continue
		}
		if first < 0 {
			first = i
		}
		last = i
	}
	if first < 0 {
		at := clamp(l.focus, len(l.items))
		return at, at
	}
	return first, last
}

func drawCardHighlighted(scr *render.Screen, x, y, maxW int, text string, fg, bg vt.Color, attr vt.Attr, matcher domain.FilterMatcher, pal render.Palette, highlight bool) int {
	if maxW <= 0 {
		return x
	}
	if highlight && !matcher.IsEmpty() {
		if spans := matcher.Spans(text); len(spans) > 0 {
			return searchbox.DrawHighlighted(scr, x, y, maxW, text, fg, bg, attr, spans, pal, true)
		}
	}
	return scr.DrawTruncated(x, y, maxW, text, fg, bg, attr)
}

func (l threadCardList) drawBadge(c page.Canvas, rightX, y, start, drawn int) {
	if drawn < l.totalH {
		c.Screen.DrawScrollBadge(rightX, y, start, drawn, l.totalH, c.Palette, c.Palette.Bg)
	}
}

// drawPeekingEdge paints a 2-cell muted card edge peeking from the left (─╮/ │/─╯)
// or right (╭─/│ /╰─) to signal horizontal turns without using pal.Focus.
func drawPeekingEdge(scr *render.Screen, x int, areaY, start, boxTop, boxH, visTop, visEnd int, leftSide bool, pal render.Palette) {
	fg, bg := pal.Border, pal.Surface
	boxBot := boxTop + boxH - 1
	for vy := visTop; vy < visEnd; vy++ {
		ry := areaY + (vy - start)
		var r0, r1 rune
		switch {
		case leftSide && vy == boxTop:
			r0, r1 = '─', '╮'
		case leftSide && vy == boxBot:
			r0, r1 = '─', '╯'
		case leftSide:
			r0, r1 = ' ', '│'
		case vy == boxTop:
			r0, r1 = '╭', '─'
		case vy == boxBot:
			r0, r1 = '╰', '─'
		default:
			r0, r1 = '│', ' '
		}
		scr.SetCell(x, ry, vt.Cell{Rune: r0, FG: fg, BG: bg, Width: 1})
		scr.SetCell(x+1, ry, vt.Cell{Rune: r1, FG: fg, BG: bg, Width: 1})
	}
}

func (l threadCardList) draw(c page.Canvas, area render.Rect, start int, active bool, emptyMsg string, isExpanded func(domain.Ref) bool, matcher domain.FilterMatcher, highlight bool, s page.Snapshot) int {
	pal := c.Palette
	if len(l.items) == 0 {
		c.Screen.DrawTruncated(area.X, area.Y, area.W, emptyMsg, pal.Muted, pal.Bg, vt.AttrItalic)
		return 0
	}

	viewEnd := start + area.H
	drawn := 0
	for i, it := range l.items {
		if it.bottom <= start {
			continue
		}
		if it.top >= viewEnd {
			break
		}
		if it.hasHead && it.top >= start && it.top < viewEnd {
			drawHubLine(c, it.heading, hubColumns{}, area.X, area.Y+(it.top-start), area.X+area.W, pal.Bg, domain.FilterMatcher{}, false)
		}

		card := it.card
		selected := active && i == l.focus
		status := effectiveThreadStatus(card, s)
		bg := pal.Surface
		border := pal.Border
		if status == "running" || status == "working" || status == "needs_input" {
			bg = pal.RunningBg
			border = pal.Amber
		}
		if selected {
			bg = pal.FocusBg
			border = pal.Focus
		}

		leftRes, rightRes := peekReserves(it.hasLeft, it.hasRight, area.W)
		cardX := area.X + leftRes
		cardW := area.W - leftRes - rightRes

		boxVisTop := max(it.boxTop, start)
		boxVisEnd := min(it.boxTop+it.cardH, viewEnd)
		if boxVisTop < boxVisEnd {
			sy := area.Y + (boxVisTop - start)
			sh := boxVisEnd - boxVisTop
			drawn = max(drawn, boxVisEnd-start)
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: cardX, Y: sy, W: cardW, H: sh},
				Scope: "page",
				Kind:  "hub_row",
				ID:    card.rep.ID,
				Index: i,
			})

			if leftRes > 0 {
				drawPeekingEdge(c.Screen, area.X, area.Y, start, it.boxTop, it.cardH, boxVisTop, boxVisEnd, true, pal)
			}
			if rightRes > 0 {
				drawPeekingEdge(c.Screen, cardX+cardW+1, area.Y, start, it.boxTop, it.cardH, boxVisTop, boxVisEnd, false, pal)
			}

			fullFit := it.boxTop >= start && it.boxTop+it.cardH <= viewEnd && it.cardH >= 3 && cardW >= 6
			if fullFit {
				box := render.Rect{X: cardX, Y: sy, W: cardW, H: it.cardH}
				c.Screen.DrawBox(box, border, bg, true)
			} else {
				c.Screen.FillRect(render.Rect{X: cardX, Y: sy, W: cardW, H: sh}, ' ', pal.Text, bg, 0)
				for vy := boxVisTop; vy < boxVisEnd; vy++ {
					ry := area.Y + (vy - start)
					switch vy {
					case it.boxTop:
						c.Screen.SetCell(cardX, ry, vt.Cell{Rune: '╭', FG: border, BG: bg, Width: 1})
						if cardW > 2 {
							c.Screen.DrawHLine(cardX+1, ry, cardW-2, border, bg)
						}
						if cardW > 1 {
							c.Screen.SetCell(cardX+cardW-1, ry, vt.Cell{Rune: '╮', FG: border, BG: bg, Width: 1})
						}
					case it.boxTop + it.cardH - 1:
						c.Screen.SetCell(cardX, ry, vt.Cell{Rune: '╰', FG: border, BG: bg, Width: 1})
						if cardW > 2 {
							c.Screen.DrawHLine(cardX+1, ry, cardW-2, border, bg)
						}
						if cardW > 1 {
							c.Screen.SetCell(cardX+cardW-1, ry, vt.Cell{Rune: '╯', FG: border, BG: bg, Width: 1})
						}
					default:
						c.Screen.SetCell(cardX, ry, vt.Cell{Rune: '│', FG: border, BG: bg, Width: 1})
						if cardW > 1 {
							c.Screen.SetCell(cardX+cardW-1, ry, vt.Cell{Rune: '│', FG: border, BG: bg, Width: 1})
						}
					}
				}
			}
			if selected {
				for vy := max(it.boxTop+1, start); vy < min(it.boxTop+it.cardH-1, viewEnd); vy++ {
					c.Screen.SetCell(cardX, area.Y+(vy-start), vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
				}
			}

			ix := cardX + 2
			maxX := cardX + cardW - 2

			// Header line inside box (virtual line it.boxTop + 1).
			nameX := ix + 2 // where the line of subagents starts
			hdrVY := it.boxTop + 1
			if hdrVY >= start && hdrVY < viewEnd {
				hy := area.Y + (hdrVY - start)
				hx := ix
				expanded := isExpanded != nil && isExpanded(card.rep.Ref())
				foldGlyph := "▸ "
				if expanded {
					foldGlyph = "▾ "
				}
				hx = c.Screen.DrawText(hx, hy, 2, foldGlyph, pal.Muted, bg, 0)
				dot := "○ "
				if card.unread || status == "running" || status == "working" || status == "needs_input" {
					dot = "● "
				}
				hx = c.Screen.DrawText(hx, hy, 2, dot, pal.SemanticColor(status), bg, vt.AttrBold)
				if s.Starred(card.rep) {
					hx = c.Screen.DrawText(hx, hy, 2, "★ ", pal.Amber, bg, vt.AttrBold)
				}

				rightEnd := maxX
				if len(card.turns) > 1 {
					cnt := fmt.Sprintf("‹%d/%d›", threadCardTurnNumber(card), len(card.turns))
					cw := runewidth.StringWidth(cnt)
					if rightEnd-cw > hx+6 {
						rightEnd -= cw
						c.Screen.DrawText(rightEnd, hy, cw, cnt, pal.Cyan, bg, vt.AttrBold)
						rightEnd--
					}
				}
				if pTitle := threadPaneTitle(cmp.Or(card.paneID, noPane), s); pTitle != "" && hx < rightEnd-4 {
					nameX = hx + 2
					hx = drawCardHighlighted(c.Screen, hx, hy, max(4, min(26, rightEnd-hx)), "▸ "+pTitle, pal.Cyan, bg, vt.AttrBold, matcher, pal, highlight) + 1
				}
				if status != "" && hx < rightEnd-3 {
					stLbl := strings.ToUpper(status)
					hx = c.Screen.DrawBadge(hx, hy, rightEnd, stLbl, pal.Bg, pal.SemanticColor(status), true) + 1
				}
				if card.unread && hx < rightEnd-6 {
					c.Screen.DrawText(hx, hy, min(6, rightEnd-hx), "unread", pal.Amber, bg, vt.AttrBold)
				}
			}

			if vy := it.boxTop + 2; it.subRows > 0 && vy >= start && vy < viewEnd {
				dotstrip.DrawSubagents(c.Screen, nameX, area.Y+(vy-start), maxX-nameX, card.rep, bg, pal, s)
			}

			// Body lines inside box, below the header and its line of subagents.
			bodyTop := it.boxTop + 2 + it.subRows
			for bi, bl := range it.bodyLines {
				vy := bodyTop + bi
				if vy < start || vy >= viewEnd {
					continue
				}
				ry := area.Y + (vy - start)
				if spans := matcher.Spans(bl.text); bl.viewed != nil && (!highlight || matcher.IsEmpty() || len(spans) == 0) {
					bl.viewed.Draw(c.Screen, ix, ry, max(0, maxX-ix), bg, pal)
					continue
				}
				drawCardHighlighted(c.Screen, ix, ry, max(0, maxX-ix), bl.text, bl.fg, bg, bl.attr, matcher, pal, highlight)
			}

			// Optional tags row.
			if it.hasTags {
				tagVY := bodyTop + len(it.bodyLines)
				if tagVY >= start && tagVY < viewEnd {
					drawTagChips(c.Screen, ix, area.Y+(tagVY-start), maxX, card.rep.Tags(), pal, s)
				}
			}
		}

		// Dots directly below this card's ╰───╯ bottom border (for card.rep).
		if it.dotRows > 0 {
			dotVY := it.boxTop + it.cardH
			if dotVY >= start && dotVY < viewEnd {
				visDotRows := min(it.dotRows, viewEnd-dotVY)
				dy := area.Y + (dotVY - start)
				dotstrip.DrawRecord(c.Screen, cardX, dy, cardW, visDotRows, card.rep, pal.Bg, pal, s)
				drawn = max(drawn, (dotVY+visDotRows)-start)
			} else if it.dotRows >= 2 && dotVY+it.dotRows-1 >= start && dotVY+it.dotRows-1 < viewEnd && dotstrip.HoldsFocus(card.rep, s) {
				if dot, ok := s.FocusedDot(); ok {
					render.DrawDotDetail(c.Screen, cardX, area.Y+(dotVY+it.dotRows-1-start), cardW, dot, pal, pal.Bg)
					drawn = max(drawn, (dotVY+it.dotRows)-start)
				}
			}
		}

		// Reply inset directly below the focused card (and its dots, if any).
		if l.insetH > 0 && i == l.focus && l.insetAt >= start && l.insetAt < viewEnd {
			iy := area.Y + (l.insetAt - start)
			c.Inset.Draw(card.rep.Ref(), render.Rect{X: area.X, Y: iy, W: area.W, H: max(1, area.Y+area.H-iy)})
			drawn = max(drawn, min(area.H, l.insetAt+l.insetH-start))
		}
	}
	return drawn
}

func (p *Page) threadCardsEmptyHint(s page.Snapshot) string {
	if q := strings.TrimSpace(p.hubSearchText()); q != "" {
		return fmt.Sprintf("No threads matching /%s — esc clear", q)
	}
	if task, ok := p.hubTask(s); ok && len(p.threadPanes[task.ID]) > 0 {
		return "No threads from these panes — f change panes"
	}
	return "No agent messages yet"
}
