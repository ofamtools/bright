package tasks

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

func threadCardsEnabled(s page.Snapshot) bool {
	return !classicHub(s) && s.Flag("ui.tasks_thread_cards", false)
}

// threadCard represents one pane-unique Thread card in Tasks > Threads.
// Turns with a shared non-empty paneId collapse into a single card carrying the
// newest turn as its representative record; turns without a paneId stay individual.
type threadCard struct {
	rep        domain.Record // representative (newest) turn for pagination & focus
	turns      []domain.Record
	paneID     string
	pinned     bool
	unread     bool
	summaryRec domain.Record
	hasSummary bool
}

type threadCardLine struct {
	prefix string
	text   string
	fg     vt.Color
	attr   vt.Attr
}

type threadCardItem struct {
	card      threadCard
	heading   hubLine
	hasHead   bool
	bodyLines []threadCardLine
	hasTags   bool
	cardH     int
	top       int // virtual start line (including optional heading)
	boxTop    int // virtual top line of the DrawBox
	bottom    int // exclusive virtual end line
}

type threadCardList struct {
	items   []threadCardItem
	rows    []domain.Record
	focus   int
	totalH  int
	insetAt int // virtual Y where reply inset starts (0 when none)
	insetH  int
}

func groupThreadCards(turns []domain.Record, memo *hubMemo, anchor domain.Ref, s page.Snapshot) []threadCard {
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
			// Keep newest turn as representative unless an anchored turn (focused/replying) is in this pane.
			if c.rep.Ref() != anchor && (tr.Ref() == anchor || tr.CreatedAt.After(c.rep.CreatedAt) || (tr.CreatedAt.Equal(c.rep.CreatedAt) && tr.ID > c.rep.ID) || c.rep.ID == "") {
				c.rep = tr
			}
			if tr.BoolProp("pinned") {
				c.pinned = true
			}
			if tr.BoolProp("unread") {
				c.unread = true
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
		if c.paneID != "" && memo != nil {
			c.summaryRec, c.hasSummary = memo.summaryFor(c.rep, len(c.turns))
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
	if card.hasSummary {
		if _, ok := matcher.MatchRecord(card.summaryRec, "headline"); ok {
			return true
		}
		for _, prop := range []string{"headline", "summary", "outline", "nextStep", "body", "title"} {
			if v := strings.TrimSpace(card.summaryRec.StringProp(prop)); v != "" {
				if _, ok := matcher.MatchText(v); ok {
					return true
				}
			}
		}
		for _, b := range domain.RecordStringSlice(card.summaryRec.Props["bullets"]) {
			if _, ok := matcher.MatchText(b); ok {
				return true
			}
		}
	}
	for _, tr := range card.turns {
		if _, ok := matcher.MatchRecord(tr, "prompt"); ok {
			return true
		}
		for _, prop := range []string{"headline", "summary", "prompt", "response", "title"} {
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
	kept := slices.DeleteFunc(slices.Clone(turns), func(rec domain.Record) bool { return !p.passes(taskID, rec) })
	anchor := p.hubAt
	if rep, open := s.Replying(); open {
		anchor = rep
	}
	cards := groupThreadCards(kept, &p.index, anchor, s)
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

// threadCardSummaryLines builds the primary card body lines, preferring real thread
// summarization output (summary_report -> turn headline/summary -> prompt/response/live tail).
func threadCardSummaryLines(card threadCard, iw int, expanded bool, pal render.Palette, s page.Snapshot) ([]threadCardLine, bool) {
	iw = max(8, iw)
	var lines []threadCardLine
	fromSummary := false

	appendWrapped := func(prefix, text string, fg vt.Color, attr vt.Attr, maxLines int) {
		text = strings.TrimSpace(text)
		if text == "" {
			return
		}
		pw := runewidth.StringWidth(prefix)
		wrapW := max(8, iw-pw)
		wrapped := wrapText(text, wrapW)
		if maxLines > 0 && len(wrapped) > maxLines {
			wrapped = previewText(text, wrapW, maxLines)
		}
		pad := strings.Repeat(" ", pw)
		for i, wl := range wrapped {
			if strings.TrimSpace(wl) == "" {
				continue
			}
			pr := pad
			if i == 0 {
				pr = prefix
			}
			lines = append(lines, threadCardLine{prefix: pr, text: wl, fg: fg, attr: attr})
		}
	}

	if card.hasSummary {
		rep := card.summaryRec
		headline := strings.TrimSpace(rep.StringProp("headline"))
		summary := strings.TrimSpace(rep.StringProp("summary"))
		bullets := domain.RecordStringSlice(rep.Props["bullets"])
		outline := strings.TrimSpace(rep.StringProp("outline"))
		nextStep := strings.TrimSpace(rep.StringProp("nextStep"))
		body := strings.TrimSpace(rep.StringProp("body"))

		if headline != "" || summary != "" || len(bullets) > 0 || outline != "" || body != "" {
			fromSummary = true
			if headline != "" && headline != summary {
				limit := 1
				if expanded {
					limit = 0
				}
				appendWrapped("", headline, pal.Text, vt.AttrBold, limit)
			}
			switch {
			case summary != "":
				limit := 2
				if headline == "" {
					limit = 3
				}
				if expanded {
					limit = 0
				}
				fg := pal.TextDim
				if headline == "" {
					fg = pal.Text
				}
				appendWrapped("", summary, fg, 0, limit)
			case len(bullets) > 0:
				for bi, b := range bullets {
					if !expanded && bi >= 2 {
						break
					}
					appendWrapped("• ", b, pal.TextDim, 0, 1)
				}
			case outline != "":
				limit := 2
				if expanded {
					limit = 0
				}
				appendWrapped("", outline, pal.TextDim, 0, limit)
			case body != "":
				limit := 2
				if expanded {
					limit = 0
				}
				appendWrapped("", firstSummaryBodySnippet(body), pal.TextDim, 0, limit)
			}
			if expanded && len(bullets) > 0 && summary != "" {
				for _, b := range bullets {
					appendWrapped("• ", b, pal.TextDim, 0, 0)
				}
			}
			if nextStep != "" && (expanded || len(lines) < 3) {
				limit := 1
				if expanded {
					limit = 0
				}
				appendWrapped("→ ", nextStep, pal.Cyan, 0, limit)
			}
		}
	}

	if !fromSummary {
		headline := strings.TrimSpace(card.rep.StringProp("headline"))
		summary := strings.TrimSpace(card.rep.StringProp("summary"))
		if headline != "" || summary != "" {
			fromSummary = true
			if headline != "" && headline != summary {
				limit := 1
				if expanded {
					limit = 0
				}
				appendWrapped("", headline, pal.Text, vt.AttrBold, limit)
			}
			if summary != "" {
				limit := 3 - len(lines)
				if expanded {
					limit = 0
				}
				fg := pal.TextDim
				if headline == "" {
					fg = pal.Text
				}
				appendWrapped("", summary, fg, 0, max(0, limit))
			}
		}
	}

	if expanded {
		if len(lines) > 0 {
			lines = append(lines, threadCardLine{text: strings.Repeat("─", min(iw, 36)), fg: pal.Border})
		}
		for ti, tr := range slices.Backward(card.turns) {
			if ti < len(card.turns)-1 {
				lines = append(lines, threadCardLine{text: strings.Repeat("·", min(iw, 24)), fg: pal.Border})
			}
			if pr := strings.TrimSpace(tr.StringProp("prompt")); pr != "" {
				appendWrapped("[You] ", pr, pal.Text, vt.AttrBold, 0)
			}
			resp := strings.TrimSpace(tr.StringProp("response"))
			if resp == "" && ti == len(card.turns)-1 && card.paneID != "" {
				if tail := s.RecentLines(card.paneID, 6); len(tail) > 0 {
					resp = strings.Join(tail, "\n")
				}
			}
			if resp != "" {
				appendWrapped("  └ ", resp, pal.TextDim, 0, 0)
			}
		}
	} else if !fromSummary {
		prompt := strings.TrimSpace(card.rep.StringProp("prompt"))
		resp := strings.TrimSpace(card.rep.StringProp("response"))
		st := effectiveThreadStatus(card, s)
		if (resp == "" || st == "running" || st == "working") && card.paneID != "" {
			if tail := s.RecentLines(card.paneID, 2); len(tail) > 0 {
				resp = strings.Join(tail, "\n")
			}
		}
		if prompt != "" {
			appendWrapped("", prompt, pal.Text, vt.AttrBold, 1)
		}
		if resp != "" {
			limit := 2
			if prompt == "" {
				limit = 3
			}
			appendWrapped("└ ", resp, pal.TextDim, 0, limit)
		}
	}

	if len(lines) == 0 {
		lines = []threadCardLine{{text: cmp.Or(card.rep.Title(), "(empty thread)"), fg: pal.Muted, attr: vt.AttrItalic}}
	}
	if !expanded && len(lines) > 3 {
		lines = lines[:3]
	}
	return lines, fromSummary
}

func firstSummaryBodySnippet(body string) string {
	var kept []string
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "# ") {
			continue
		}
		kept = append(kept, line)
		if len(kept) >= 3 {
			break
		}
	}
	return strings.Join(kept, "\n")
}

func (p *Page) buildThreadCardList(taskID string, w int, turns []domain.Record, pal render.Palette, s page.Snapshot) (threadCardList, hubPage) {
	open, byRef := p.threadCardPage(taskID, turns, s)
	rows := open.rows()
	focus := clamp(p.hubIdx, len(rows))
	iw := max(8, w-4)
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
		item := threadCardItem{card: card, top: y}
		if head, headed := open.heading(i, pal, s); headed {
			item.heading = head
			item.hasHead = true
			y++
		}
		item.boxTop = y
		expanded := p.expanded[rec.Ref()]
		bodyLines, _ := threadCardSummaryLines(card, iw, expanded, pal, s)
		item.bodyLines = bodyLines
		item.hasTags = len(rec.Tags()) > 0
		tagRow := 0
		if item.hasTags {
			tagRow = 1
		}
		item.cardH = 3 + max(1, len(bodyLines)) + tagRow
		y += item.cardH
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

		boxVisTop := max(it.boxTop, start)
		boxVisEnd := min(it.boxTop+it.cardH, viewEnd)
		if boxVisTop < boxVisEnd {
			sy := area.Y + (boxVisTop - start)
			sh := boxVisEnd - boxVisTop
			drawn = max(drawn, (boxVisEnd - start))
			fullFit := it.boxTop >= start && it.boxTop+it.cardH <= viewEnd && it.cardH >= 3 && area.W >= 6
			if fullFit {
				box := render.Rect{X: area.X, Y: sy, W: area.W, H: it.cardH}
				c.Screen.DrawBox(box, border, bg, true)
			} else {
				c.Screen.FillRect(render.Rect{X: area.X, Y: sy, W: area.W, H: sh}, ' ', pal.Text, bg, 0)
				for vy := boxVisTop; vy < boxVisEnd; vy++ {
					ry := area.Y + (vy - start)
					switch vy {
					case it.boxTop:
						c.Screen.SetCell(area.X, ry, vt.Cell{Rune: '╭', FG: border, BG: bg, Width: 1})
						if area.W > 2 {
							c.Screen.DrawHLine(area.X+1, ry, area.W-2, border, bg)
						}
						if area.W > 1 {
							c.Screen.SetCell(area.X+area.W-1, ry, vt.Cell{Rune: '╮', FG: border, BG: bg, Width: 1})
						}
					case it.boxTop + it.cardH - 1:
						c.Screen.SetCell(area.X, ry, vt.Cell{Rune: '╰', FG: border, BG: bg, Width: 1})
						if area.W > 2 {
							c.Screen.DrawHLine(area.X+1, ry, area.W-2, border, bg)
						}
						if area.W > 1 {
							c.Screen.SetCell(area.X+area.W-1, ry, vt.Cell{Rune: '╯', FG: border, BG: bg, Width: 1})
						}
					default:
						c.Screen.SetCell(area.X, ry, vt.Cell{Rune: '│', FG: border, BG: bg, Width: 1})
						if area.W > 1 {
							c.Screen.SetCell(area.X+area.W-1, ry, vt.Cell{Rune: '│', FG: border, BG: bg, Width: 1})
						}
					}
				}
			}
			if selected {
				for vy := max(it.boxTop+1, start); vy < min(it.boxTop+it.cardH-1, viewEnd); vy++ {
					c.Screen.SetCell(area.X, area.Y+(vy-start), vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
				}
			}

			ix := area.X + 2
			maxX := area.X + area.W - 2

			// Header line inside box (virtual line it.boxTop + 1).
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
					cnt := fmt.Sprintf("‹%d turns›", len(card.turns))
					cw := runewidth.StringWidth(cnt)
					if rightEnd-cw > hx+8 {
						rightEnd -= cw
						c.Screen.DrawText(rightEnd, hy, cw, cnt, pal.Cyan, bg, vt.AttrBold)
						rightEnd--
					}
				}
				if card.hasSummary {
					badge := "SUM"
					if rightEnd-len(badge)-1 > hx+8 {
						rightEnd -= len(badge)
						c.Screen.DrawText(rightEnd, hy, len(badge), badge, pal.Emerald, bg, vt.AttrBold)
						rightEnd--
					}
				}
				if pTitle := threadPaneTitle(cmp.Or(card.paneID, noPane), s); pTitle != "" && hx < rightEnd-4 {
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

			// Body lines inside box (virtual lines it.boxTop + 2 ..).
			for bi, bl := range it.bodyLines {
				vy := it.boxTop + 2 + bi
				if vy < start || vy >= viewEnd {
					continue
				}
				ry := area.Y + (vy - start)
				tx := ix
				if bl.prefix != "" {
					tx = c.Screen.DrawTruncated(tx, ry, max(0, maxX-tx), bl.prefix, pal.Muted, bg, 0)
				}
				drawCardHighlighted(c.Screen, tx, ry, max(0, maxX-tx), bl.text, bl.fg, bg, bl.attr, matcher, pal, highlight)
			}

			// Optional tags row.
			if it.hasTags {
				tagVY := it.boxTop + 2 + len(it.bodyLines)
				if tagVY >= start && tagVY < viewEnd {
					drawTagChips(c.Screen, ix, area.Y+(tagVY-start), maxX, card.rep.Tags(), pal, s)
				}
			}
		}

		// Reply inset directly below the focused card.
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
