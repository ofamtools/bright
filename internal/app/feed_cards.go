package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	feedViewSummary        = 0
	feedViewTurns          = 1
	feedViewPTY            = 2
	feedCollapsedViewCount = 2 // Collapsed inline cards: Summary (1/2) & Turns (2/2) only — zero PTY preview!
	feedExpandedViewCount  = 3 // Expanded card modal: Summary (1/3), Turns (2/3), Liveable PTY (3/3).
	feedViewCount          = feedExpandedViewCount

	feedGutterWidth = 6
)

func (a *App) feedLayoutMode() string {
	for _, s := range a.ui.cache.settings {
		if s.ID == "ui.feed_layout" {
			if v := strings.ToLower(strings.TrimSpace(s.StringProp("value"))); v == "stacked" || v == "columns" {
				return v
			}
		}
	}
	return "columns"
}

func (a *App) cardViewKey(rec domain.Record) string {
	if pid := rec.StringProp("paneId"); pid != "" && rec.Kind == "turn" {
		return "pane:" + pid
	}
	return rec.Ref().String()
}

func (a *App) cardViewMode(rec domain.Record) int {
	v := a.ui.feedCardViews[a.cardViewKey(rec)]
	if v < 0 || v >= feedCollapsedViewCount {
		return feedViewSummary
	}
	return v
}

func (a *App) cycleCardView(rec domain.Record) int {
	key := a.cardViewKey(rec)
	next := (a.cardViewMode(rec) + 1) % feedCollapsedViewCount
	a.ui.feedCardViews[key] = next
	a.ui.feedCardScroll[key] = 0
	return next
}

func (a *App) cycleCardModalView() int {
	next := (a.ui.cardModalView + 1) % feedExpandedViewCount
	a.ui.cardModalView = next
	a.ui.cardModalScroll = 0
	a.ui.cardModalAtEnd = false
	return next
}

func cardCollapsedViewLabel(mode int) string {
	switch mode {
	case feedViewTurns:
		return "2/2 Turns"
	default:
		return "1/2 Summary"
	}
}

func cardCollapsedViewShort(mode int) string {
	switch mode {
	case feedViewTurns:
		return "2/2"
	default:
		return "1/2"
	}
}

func cardViewLabel(mode int) string {
	switch mode {
	case feedViewTurns:
		return "2/3 Turns"
	case feedViewPTY:
		return "3/3 PTY"
	default:
		return "1/3 Summary"
	}
}

func cardViewShort(mode int) string {
	switch mode {
	case feedViewTurns:
		return "2/3"
	case feedViewPTY:
		return "3/3"
	default:
		return "1/3"
	}
}

func statusShortCode(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "working", "running", "in_progress":
		return "WRK"
	case "needs_input":
		return "ASK"
	case "answered":
		return "ANS"
	case "done":
		return "OK"
	case "failed":
		return "ERR"
	case "queued":
		return "QUE"
	case "idle":
		return "IDL"
	case "exited":
		return "END"
	default:
		return "···"
	}
}

// feedRowCols computes the 4-zone horizontal layout for Feed rows:
//   - gutter: 6 cols wide on the left (multiline status indicators)
//   - card:   ~40% of total content width (always stays in this column even with no shell)
//   - shell:  ~40% of total content width immediately right of card (for associated side-shell)
//   - extra:  remaining right gap for Dots showing any additional side-panes
type feedRowCols struct {
	gutter render.Rect
	card   render.Rect
	shell  render.Rect
	extra  render.Rect
}

func computeFeedRowCols(x, y, totalW, h int) feedRowCols {
	const gap = 1
	gutterW := feedGutterWidth
	if totalW < 40 {
		gutterW = 4
	}
	cardW := max(20, totalW*40/100)
	if gutterW+gap+cardW > totalW {
		cardW = max(16, totalW-gutterW-gap)
	}
	cardX := x + gutterW + gap
	remX := cardX + cardW + gap
	remW := totalW - (remX - x)

	shellW := 0
	extraX := remX
	extraW := 0
	if remW >= 24 {
		// Reserve a right-side gap (~10 cols) when room permits so extra side-pane dots stay visible.
		reserveExtra := min(14, max(8, remW/5))
		if remW-reserveExtra-gap >= 18 {
			shellW = min(cardW, remW-reserveExtra-gap)
			extraX = remX + shellW + gap
			extraW = totalW - (extraX - x)
		} else {
			shellW = remW
		}
	} else if remW > 0 {
		extraW = remW
	}

	return feedRowCols{
		gutter: render.Rect{X: x, Y: y, W: gutterW, H: h},
		card:   render.Rect{X: cardX, Y: y, W: cardW, H: h},
		shell:  render.Rect{X: remX, Y: y, W: shellW, H: h},
		extra:  render.Rect{X: extraX, Y: y, W: extraW, H: h},
	}
}

// childPanesFor finds all panes whose parentId points to parentPaneID.
// Returns the primary side-shell (preferring harness=="shell") and any remaining side-panes.
func (a *App) childPanesFor(parentPaneID string) (primary *domain.Record, extras []domain.Record) {
	if parentPaneID == "" {
		return nil, nil
	}
	liveByID := map[string]mux.PaneInfo{}
	if a.mux != nil {
		for _, p := range a.mux.List() {
			liveByID[p.ID] = p
		}
	}
	seen := map[string]bool{}
	var kids []domain.Record
	for _, p := range a.ui.cache.savedPanes {
		if p.StringProp("parentId") != parentPaneID || p.BoolProp("archived") {
			continue
		}
		if a.ui.feedLiveOnly && !a.isPaneAliveForFeed(p.ID) {
			continue
		}
		rec := p
		if live, ok := liveByID[p.ID]; ok {
			rec = a.livePaneRecord(live)
			rec.Props["parentId"] = parentPaneID
		}
		seen[rec.ID] = true
		kids = append(kids, rec)
	}
	for _, rel := range a.ui.cache.dotRels {
		if rel.Edge != "parentId" || rel.To.Kind != "pane" || rel.To.ID != parentPaneID || rel.From.Kind != "pane" {
			continue
		}
		if seen[rel.From.ID] {
			continue
		}
		if rec, ok := a.ui.cache.dotRecords[rel.From]; ok && !rec.BoolProp("archived") {
			if a.ui.feedLiveOnly && !a.isPaneAliveForFeed(rec.ID) {
				continue
			}
			seen[rec.ID] = true
			kids = append(kids, rec)
		}
	}
	if len(kids) == 0 {
		return nil, nil
	}
	// Prefer live harness=="shell" first, then any harness=="shell", then live panes, then newest.
	slices.SortStableFunc(kids, func(x, y domain.Record) int {
		rank := func(r domain.Record) int {
			isShell := strings.EqualFold(r.StringProp("harness"), "shell")
			_, isLive := liveByID[r.ID]
			switch {
			case isShell && isLive:
				return 0
			case isShell:
				return 1
			case isLive:
				return 2
			default:
				return 3
			}
		}
		return cmp.Or(
			cmp.Compare(rank(x), rank(y)),
			cmp.Compare(y.UpdatedAt.UnixNano(), x.UpdatedAt.UnixNano()),
			cmp.Compare(x.ID, y.ID),
		)
	})
	first := kids[0]
	return &first, kids[1:]
}

// turnsForCard returns turns belonging to this card's pane (or just this turn) sorted newest-first.
func (a *App) turnsForCard(tr domain.Record) []domain.Record {
	pid := tr.StringProp("paneId")
	if pid == "" {
		return []domain.Record{tr}
	}
	var out []domain.Record
	for _, t := range a.ui.cache.turns {
		if t.StringProp("paneId") == pid {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return []domain.Record{tr}
	}
	slices.SortStableFunc(out, func(x, y domain.Record) int {
		return cmp.Or(
			y.CreatedAt.Compare(x.CreatedAt),
			cmp.Compare(x.ID, y.ID),
		)
	})
	return out
}

// summaryLinesForTurn builds a concise topic summary truncated to at most 3 lines.
func (a *App) summaryLinesForTurn(tr domain.Record, width int) []string {
	src := strings.TrimSpace(tr.StringProp("summary"))
	if src == "" {
		prompt := strings.TrimSpace(tr.StringProp("prompt"))
		resp := strings.TrimSpace(tr.StringProp("response"))
		pid := tr.StringProp("paneId")
		liveRunning := pid != "" && (a.effectiveCardStatus(tr) == "running" || a.effectiveCardStatus(tr) == "working")
		if (resp == "" || liveRunning) && pid != "" && a.mux != nil {
			if tail, err := a.mux.RecentLines(pid, 3); err == nil && len(tail) > 0 {
				resp = strings.Join(tail, "\n")
			}
		}
		if prompt != "" && resp != "" {
			src = prompt + "\n" + resp
		} else if prompt != "" {
			src = prompt
		} else {
			src = resp
		}
	}
	lines := wrapMultiline(src, max(width, 10))
	if len(lines) > 3 {
		lines = append([]string(nil), lines[:3]...)
		lines[2] = truncateTitle(lines[2], max(width-1, 6))
	}
	return lines
}

type turnViewLine struct {
	prefix string
	text   string
	fg     vt.Color
	attrs  vt.Attr
	isSep  bool
}

// buildConversationLines formats newest-first prompt/response turns with unmistakable
// visual styling and whitespace separation between turns.
func (a *App) buildConversationLines(turns []domain.Record, width int, pal render.Palette) []turnViewLine {
	w := max(width, 12)
	var out []turnViewLine
	for ti, t := range turns {
		if ti > 0 {
			out = append(out, turnViewLine{isSep: true})
			out = append(out, turnViewLine{
				text:  strings.Repeat("─", min(w, 48)),
				fg:    pal.Border,
				isSep: true,
			})
			out = append(out, turnViewLine{isSep: true})
		}
		st := strings.ToUpper(cmp.Or(t.StringProp("status"), "turn"))
		ts := ""
		if !t.UpdatedAt.IsZero() {
			ts = t.UpdatedAt.Local().Format("15:04")
		}
		hdr := fmt.Sprintf("● %s  %s", st, ts)
		out = append(out, turnViewLine{text: hdr, fg: pal.SemanticColor(t.StringProp("status")), attrs: vt.AttrBold})

		promptLines := wrapMultiline(strings.TrimSpace(t.StringProp("prompt")), max(w-6, 10))
		if len(promptLines) == 0 {
			promptLines = []string{"(empty prompt)"}
		}
		for pi, pl := range promptLines {
			pref := "      "
			if pi == 0 {
				pref = "[You] "
			}
			out = append(out, turnViewLine{prefix: pref, text: pl, fg: pal.Text, attrs: vt.AttrBold})
		}

		resp := strings.TrimSpace(t.StringProp("response"))
		if resp == "" && ti == 0 {
			if pid := t.StringProp("paneId"); pid != "" && a.mux != nil {
				if tail, err := a.mux.RecentLines(pid, 8); err == nil && len(tail) > 0 {
					resp = strings.Join(tail, "\n")
				}
			}
		}
		if resp != "" {
			out = append(out, turnViewLine{isSep: true})
			for ri, rl := range wrapMultiline(resp, max(w-4, 10)) {
				pref := "    "
				if ri == 0 {
					pref = "  └ "
				}
				out = append(out, turnViewLine{prefix: pref, text: rl, fg: pal.TextDim})
			}
		}
	}
	return out
}

func (a *App) drawFeedGutter(r render.Rect, tr domain.Record, selected bool, viewMode int, pal render.Palette) {
	if r.W < 3 || r.H < 3 {
		return
	}
	bg := pal.Bg
	if selected {
		bg = pal.FocusBg
	}
	a.screen.FillRect(r, ' ', pal.Muted, bg, 0)
	if selected {
		for ry := r.Y; ry < r.Y+r.H; ry++ {
			a.screen.SetCell(r.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
	}

	status := a.effectiveCardStatus(tr)
	stCol := pal.SemanticColor(status)
	dot := "○"
	if tr.BoolProp("unread") || status == "running" || status == "working" || status == "needs_input" {
		dot = "●"
	}
	gx := r.X + 1
	gw := max(1, r.W-1)
	// Row 0: status dot + star glyph
	a.screen.DrawText(gx, r.Y+1, 2, dot, stCol, bg, vt.AttrBold)
	if a.isTurnOrPaneStarred(tr) && gw >= 4 {
		a.screen.DrawText(gx+2, r.Y+1, 2, "★", pal.Amber, bg, vt.AttrBold)
	}
	// Row 1: short status code
	if r.H >= 4 {
		a.screen.DrawTruncated(gx, r.Y+2, gw, statusShortCode(status), stCol, bg, vt.AttrBold)
	}
	// Row 2: collapsed view cycle indicator (1/2, 2/2)
	if r.H >= 5 {
		a.screen.DrawTruncated(gx, r.Y+3, gw, cardCollapsedViewShort(viewMode), pal.Cyan, bg, 0)
	}
	// Row 3: pinned / unread indicator
	if r.H >= 6 {
		if tr.BoolProp("pinned") {
			a.screen.DrawTruncated(gx, r.Y+4, gw, "PIN", pal.Violet, bg, vt.AttrBold)
		} else if tr.BoolProp("unread") {
			a.screen.DrawTruncated(gx, r.Y+4, gw, "NEW", pal.Emerald, bg, 0)
		}
	}
}

func (a *App) measureFeedColumnRow(tr domain.Record, cardInnerW int) (cardH int, dotRows int) {
	dotRows = a.inlineDotRows(tr)
	mode := a.cardViewMode(tr)
	switch mode {
	case feedViewTurns:
		cardH = 9 + dotRows
	default:
		summary := a.summaryLinesForTurn(tr, cardInnerW)
		tagRow := 0
		if len(tr.Tags()) > 0 {
			tagRow = 1
		}
		// top border + header + summary (<=3) + tags + dots + bottom border
		cardH = 3 + max(1, len(summary)) + tagRow + dotRows
		if cardH < 6 {
			cardH = 6
		}
	}
	return cardH, dotRows
}

func (a *App) drawFeedColumnRow(x, y, totalW, cardH, dotRows int, tr domain.Record, selected bool, pal render.Palette) {
	boxH := cardH
	hasDetailRow := dotRows == 2 && selected && a.ui.dots.HasFocus() && tr.Ref() == a.ui.dots.Owner()
	if hasDetailRow && boxH > 5 {
		boxH--
	}
	cols := computeFeedRowCols(x, y, totalW, boxH)
	viewMode := a.cardViewMode(tr)

	// 1. Left Gutter (6 wide, multiline status indicators)
	a.drawFeedGutter(cols.gutter, tr, selected, viewMode, pal)

	// 2. Primary Card:Pane (~40% width, always in this column even if no shell exists)
	cardDotRows := dotRows
	if hasDetailRow {
		cardDotRows = 1
	}
	a.drawFeedPrimaryCard(cols.card, tr, selected, viewMode, cardDotRows, pal)

	// 3. Associated Side-Shell Card + Extra Side-Pane Dots in remaining right gap
	pid := tr.StringProp("paneId")
	primaryShell, extraPanes := a.childPanesFor(pid)
	if primaryShell != nil && cols.shell.W >= 18 {
		a.drawFeedSideShellCard(cols.shell, *primaryShell, pal)
	}
	if len(extraPanes) > 0 && cols.extra.W >= 4 {
		a.drawExtraSidePaneDots(cols.extra, extraPanes, pal)
	}

	// 4. Focused Dot detail spans the full row width below the 40% card so keys never clip.
	if hasDetailRow {
		detailX := cols.card.X
		detailW := max(12, totalW-(detailX-x))
		a.screen.FillRect(render.Rect{X: detailX, Y: y + boxH, W: detailW, H: 1}, ' ', pal.Text, pal.FocusBg, 0)
		a.drawDotDetail(detailX+1, y+boxH, detailW-2, pal.FocusBg, pal)
	}
}

func (a *App) drawFeedPrimaryCard(box render.Rect, tr domain.Record, selected bool, viewMode, dotRows int, pal render.Palette) {
	status := a.effectiveCardStatus(tr)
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
	a.screen.DrawBox(box, border, bg, true)
	if selected {
		for ry := box.Y + 1; ry < box.Y+box.H-1; ry++ {
			a.screen.SetCell(box.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
	}

	ix := box.X + 2
	iw := max(8, box.W-4)
	maxX := box.X + box.W - 2
	hx := ix

	// Header row: Task/Project badge · Pane label · Turn pager (h/l) · Collapsed 2-view pill
	viewHint := "f " + cardCollapsedViewShort(viewMode)
	rightEnd := maxX
	if rightEnd-len(viewHint) > hx {
		rightEnd -= len(viewHint)
		a.screen.DrawText(rightEnd, box.Y+1, len(viewHint), viewHint, pal.Muted, bg, 0)
		rightEnd--
	}
	if pTurns, pOff := a.paneTurnsForFeed(tr); len(pTurns) > 1 {
		pager := fmt.Sprintf("‹%d/%d›", len(pTurns)-pOff, len(pTurns))
		if rightEnd-len(pager) > hx+8 {
			rightEnd -= len(pager)
			a.screen.DrawText(rightEnd, box.Y+1, len(pager), pager, pal.Cyan, bg, vt.AttrBold)
			rightEnd--
		}
	}
	if taskLbl := a.taskTitleByID(a.effectiveTurnTaskID(tr)); taskLbl != "" {
		hx = a.screen.DrawTruncated(hx, box.Y+1, min(iw/2, max(6, rightEnd-hx)), "◆ "+taskLbl, pal.Amber, bg, vt.AttrBold) + 1
	}
	if pTitle := a.paneTitleByID(tr.StringProp("paneId")); pTitle != "" && hx < rightEnd-4 {
		a.screen.DrawTruncated(hx, box.Y+1, max(4, rightEnd-hx), "▸ "+pTitle, pal.Cyan, bg, 0)
	}

	contentTop := box.Y + 2
	contentBottom := box.Y + box.H - 1 - dotRows

	switch viewMode {
	case feedViewTurns:
		turns := a.turnsForCard(tr)
		lines := a.buildConversationLines(turns, iw, pal)
		scroll := a.ui.feedCardScroll[a.cardViewKey(tr)]
		avail := max(1, contentBottom-contentTop)
		if scroll > max(0, len(lines)-avail) {
			scroll = max(0, len(lines)-avail)
		}
		for row := 0; row < avail && scroll+row < len(lines); row++ {
			ln := lines[scroll+row]
			if ln.isSep && ln.text == "" {
				continue
			}
			a.screen.DrawTruncated(ix, contentTop+row, iw, ln.prefix+ln.text, ln.fg, bg, ln.attrs)
		}
	default:
		// View 1: Summary (max 3 lines) + Tags + Artifact Dots
		rowY := contentTop
		for _, sl := range a.summaryLinesForTurn(tr, iw) {
			if rowY >= contentBottom {
				break
			}
			a.screen.DrawTruncated(ix, rowY, iw, sl, pal.Text, bg, 0)
			rowY++
		}
		if tags := tr.Tags(); len(tags) > 0 && rowY < contentBottom {
			a.drawTagChips(ix, rowY, maxX, tags, pal)
		}
	}

	a.drawInlineDots(ix, box.Y+box.H-dotRows-1, iw, dotRows, tr, bg, pal)
}

func (a *App) drawCardPTYBody(inner render.Rect, paneID string, bg vt.Color, pal render.Palette, focused, inOverlay bool, label string) {
	if inner.W < 4 || inner.H < 1 {
		return
	}
	if paneID == "" || a.mux == nil {
		a.screen.DrawTruncated(inner.X, inner.Y, inner.W, "No live PTY attached to this card", pal.Muted, bg, vt.AttrItalic)
		return
	}
	if _, ok := a.mux.Get(paneID); !ok {
		a.screen.DrawTruncated(inner.X, inner.Y, inner.W, "PTY pane "+paneID+" is not running", pal.Muted, bg, vt.AttrItalic)
		return
	}
	activeLayer := (a.ui.overlay == overlayNone && !inOverlay) || (a.ui.overlay == overlayCard && inOverlay)
	effFocused := focused && activeLayer
	live := effFocused && a.ui.majorMode == "terminal" && a.ui.activeTermPaneID == paneID
	headerRect := render.Rect{X: inner.X, Y: inner.Y, W: inner.W, H: 1}
	vtRect := render.Rect{X: inner.X, Y: inner.Y + 1, W: inner.W, H: inner.H - 1}
	if vtRect.H < 1 {
		hint := "NON-LIVE · enter/i/a attach"
		if live {
			hint = "LIVE PTY · ctrl+a d detach"
		}
		a.screen.DrawTruncated(inner.X, inner.Y, inner.W, hint, pal.Amber, bg, vt.AttrBold)
		return
	}
	a.registerTermViewport(termViewport{
		paneID:     paneID,
		rect:       vtRect,
		headerRect: headerRect,
		bg:         bg,
		headerBG:   bg,
		inOverlay:  inOverlay,
		focused:    effFocused,
		live:       live,
		label:      label,
	})
}

func (a *App) drawFeedSideShellCard(box render.Rect, shellRec domain.Record, pal render.Palette) {
	st := cmp.Or(shellRec.StringProp("runStatus"), shellRec.StringProp("status"), "idle")
	a.screen.DrawBox(box, pal.Border, pal.Surface, true)
	ix := box.X + 2
	iw := max(6, box.W-4)
	maxX := box.X + box.W - 2
	hx := a.screen.DrawText(ix, box.Y+1, 2, "▸", pal.SemanticColor(st), pal.Surface, vt.AttrBold)
	hx = a.screen.DrawTruncated(hx, box.Y+1, max(4, maxX-hx-len(st)-3), shellRec.Title(), pal.Cyan, pal.Surface, vt.AttrBold) + 1
	if hx < maxX-2 {
		a.screen.DrawBadge(hx, box.Y+1, maxX, strings.ToUpper(st), pal.Bg, pal.SemanticColor(st), true)
	}
	body := render.Rect{X: ix, Y: box.Y + 2, W: iw, H: max(1, box.H-3)}
	// Collapsed Feed rows NEVER render a live PTY pane preview; show concise shell metadata instead.
	cmdLine := cmp.Or(shellRec.StringProp("command"), "side shell")
	a.screen.DrawTruncated(body.X, body.Y, body.W, cmdLine, pal.Muted, pal.Surface, vt.AttrItalic)
	if body.H >= 2 {
		if cwd := strings.TrimSpace(shellRec.StringProp("cwd")); cwd != "" {
			a.screen.DrawTruncated(body.X, body.Y+1, body.W, cwd, pal.TextDim, pal.Surface, 0)
		} else {
			a.screen.DrawTruncated(body.X, body.Y+1, body.W, "space expand · f PTY", pal.Muted, pal.Surface, 0)
		}
	}
}

func (a *App) drawExtraSidePaneDots(box render.Rect, extras []domain.Record, pal render.Palette) {
	if box.W < 4 || box.H < 3 {
		return
	}
	a.screen.DrawTruncated(box.X, box.Y+1, box.W, fmt.Sprintf("+%d pane", len(extras)), pal.Muted, pal.Bg, 0)
	dots := make([]domain.DotSpec, 0, len(extras))
	for _, p := range extras {
		dots = append(dots, domain.DotSpec{
			Ref:    p.Ref(),
			Kind:   p.Kind,
			Glyph:  "▸",
			Color:  "violet",
			Status: cmp.Or(p.StringProp("runStatus"), p.StringProp("status")),
			Label:  p.Title(),
			Edge:   "parentId",
		})
	}
	opts := render.DotRenderOptions{
		Style:    domain.DotStyleBlocks,
		MaxDots:  max(1, box.W/4),
		FocusIdx: -1,
		RowBG:    pal.Bg,
	}
	render.DrawDotStrip(a.screen, box.X, box.Y+2, box.W, dots, pal, opts)
}

// --- 70% x 70% Reusable Expanded Card / Pane Modal ---

func (a *App) cardModalBox(r render.Rect) render.Rect {
	if a.ui.cardModalZoom {
		return render.Rect{
			X: r.X + 1,
			Y: r.Y,
			W: max(24, r.W-2),
			H: max(12, r.H),
		}
	}
	wPct := max(40, min(95, a.settingInt("ui.expand_modal_width_pct", 70)))
	hPct := max(40, min(95, a.settingInt("ui.expand_modal_height_pct", 70)))
	maxW := max(r.W-4, 24)
	maxH := max(r.H-2, 12)
	w := min(maxW, max(r.W*wPct/100, min(68, maxW)))
	h := min(maxH, max(r.H*hPct/100, min(20, maxH)))
	return render.Rect{
		X: r.X + (r.W-w)/2,
		Y: r.Y + (r.H-h)/2,
		W: w,
		H: h,
	}
}

func (a *App) openCardModal(rec domain.Record) {
	a.ui.overlay = overlayCard
	a.ui.overlayInsert = false
	a.ui.cardModalRef = rec.Ref()
	a.ui.cardModalView = a.cardViewMode(rec)
	a.ui.cardModalScroll = 0
	a.ui.cardModalAtEnd = false
	a.ui.cardModalFocusSh = false
	a.ui.cardModalZoom = false
	a.ui.feedExpanded[rec.ID] = true
	a.setStatus("Expanded "+rec.Title()+" (f cycle 3 views · z zoom · * star · space/esc collapse)", false)
}

func (a *App) closeCardModal() {
	if a.ui.cardModalRef.ID != "" {
		delete(a.ui.feedExpanded, a.ui.cardModalRef.ID)
	}
	a.ui.overlay = overlayNone
	a.ui.overlayInsert = false
	a.ui.cardModalRef = domain.Ref{}
	a.ui.cardModalView = feedViewSummary
	a.ui.cardModalScroll = 0
	a.ui.cardModalAtEnd = false
	a.ui.cardModalFocusSh = false
	a.ui.cardModalZoom = false
}

func (a *App) cardModalRecord() (domain.Record, bool) {
	if a.ui.cardModalRef.IsZero() {
		return a.focusedRecord()
	}
	if a.ui.cardModalRef.Kind == "pane" && a.mux != nil {
		if p, ok := a.mux.Get(a.ui.cardModalRef.ID); ok {
			rec := a.livePaneRecord(p)
			if stored, err := a.store.Get(context.Background(), a.ui.cardModalRef); err == nil {
				for k, v := range stored.Props {
					if _, exists := rec.Props[k]; !exists {
						rec.Props[k] = v
					}
				}
			}
			return rec, true
		}
	}
	if rec, ok := a.ui.cache.dotRecords[a.ui.cardModalRef]; ok {
		return rec, true
	}
	if rec, err := a.store.Get(context.Background(), a.ui.cardModalRef); err == nil {
		return rec, true
	}
	return a.focusedRecord()
}

func (a *App) drawCardModal(r render.Rect, pal render.Palette) {
	rec, ok := a.cardModalRecord()
	if !ok {
		a.closeCardModal()
		return
	}
	box := a.cardModalBox(r)
	a.ui.overlayRect = box
	a.screen.DrawBox(box, pal.Focus, pal.Surface, true)
	for ry := box.Y + 1; ry < box.Y+box.H-1; ry++ {
		a.screen.SetCell(box.X, ry, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Surface, Width: 1})
	}

	x := box.X + 2
	iw := max(12, box.W-4)
	maxX := box.X + box.W - 2
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	viewMode := a.ui.cardModalView
	status := a.effectiveCardStatus(rec)

	// Header row: Task badge + Pane label + Pane Status + Turn Pager + Star
	hx := x
	if taskLbl := a.taskTitleByID(a.effectiveTurnTaskID(rec)); taskLbl != "" {
		hx = a.screen.DrawBadge(hx, y, maxX, "◆ "+truncateTitle(taskLbl, 24), pal.Bg, pal.Amber, true) + 1
	}
	title := rec.Title()
	if rec.Kind == "turn" {
		if pt := a.paneTitleByID(rec.StringProp("paneId")); pt != "" {
			title = pt
		}
	}
	hx = a.screen.DrawTruncated(hx, y, max(8, maxX-hx-38), "▸ "+title, pal.Text, pal.Surface, vt.AttrBold) + 1
	hx = a.screen.DrawBadge(hx, y, maxX, strings.ToUpper(status), pal.Bg, pal.SemanticColor(status), true) + 1
	if rec.Kind == "turn" {
		if pTurns, pOff := a.paneTurnsForFeed(rec); len(pTurns) > 1 {
			hx = a.screen.DrawBadge(hx, y, maxX, fmt.Sprintf("‹%d/%d› h/l", len(pTurns)-pOff, len(pTurns)), pal.Bg, pal.Cyan, true) + 1
		}
	}
	if a.isTurnOrPaneStarred(rec) {
		hx = a.screen.DrawText(hx, y, 2, "★", pal.Amber, pal.Surface, vt.AttrBold) + 1
	}
	y++

	// View switcher bar
	vx := x
	for i, lbl := range []string{"1 Summary", "2 Turns", "3 PTY"} {
		if i == viewMode {
			vx = a.screen.DrawBadge(vx, y, maxX, lbl, pal.Bg, pal.Accent, true) + 1
		} else {
			vx = a.screen.DrawBadge(vx, y, maxX, lbl, pal.Muted, pal.SurfaceHi, false) + 1
		}
	}
	a.screen.DrawTruncated(vx+1, y, max(0, maxX-vx-1), "f cycle view · * star · space collapse · esc close", pal.Muted, pal.Surface, 0)
	y++
	a.screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	// Determine paneId and optional side-shell
	paneID := rec.StringProp("paneId")
	if rec.Kind == "pane" {
		paneID = rec.ID
	}
	primaryShell, extraPanes := a.childPanesFor(paneID)

	bodyRect := render.Rect{X: x, Y: y, W: iw, H: max(3, footerY-y-1)}
	// Reserve bottom strip for linked Dots/Docs so they are always inspectable & focusable
	dotsH := 2
	if a.ui.dots.HasFocus() {
		dotsH = 3
	}
	mainBody := bodyRect
	dotsY := footerY - dotsH
	if bodyRect.H > dotsH+3 {
		mainBody.H = dotsY - bodyRect.Y - 1
	}
	// The body gives up the room for the reply box at once, so a terminal in it is resized
	// only once. replyY is the row below the thread.
	replyRoom := mainBody.H - 3
	inset := a.replyInset(replyInCard, pal)
	mainBody.H -= inset.FullHeight(rec.Ref(), mainBody.W, replyRoom)
	replyY := mainBody.Y + mainBody.H

	switch viewMode {
	case feedViewSummary:
		rowY := mainBody.Y
		if tags := rec.Tags(); len(tags) > 0 && rowY < mainBody.Y+mainBody.H {
			tx := a.screen.DrawText(mainBody.X, rowY, 6, "TAGS ", pal.Blue, pal.Surface, vt.AttrBold)
			a.drawTagChips(tx, rowY, mainBody.X+mainBody.W, tags, pal)
			rowY += 2
		}
		a.screen.DrawText(mainBody.X, rowY, mainBody.W, "TOPIC SUMMARY", pal.Blue, pal.Surface, vt.AttrBold)
		rowY++
		for _, sl := range a.summaryLinesForTurn(rec, mainBody.W) {
			if rowY >= mainBody.Y+mainBody.H {
				break
			}
			a.screen.DrawTruncated(mainBody.X, rowY, mainBody.W, sl, pal.Text, pal.Surface, 0)
			rowY++
		}
		if primaryShell != nil && rowY+2 < mainBody.Y+mainBody.H {
			rowY++
			a.screen.DrawTruncated(mainBody.X, rowY, mainBody.W, "SIDE SHELL: ▸ "+primaryShell.Title()+" ("+cmp.Or(primaryShell.StringProp("runStatus"), "idle")+")", pal.Cyan, pal.Surface, vt.AttrBold)
			if len(extraPanes) > 0 && rowY+1 < mainBody.Y+mainBody.H {
				rowY++
				a.drawExtraSidePaneDots(render.Rect{X: mainBody.X, Y: rowY - 1, W: mainBody.W, H: 3}, extraPanes, pal)
			}
			rowY++
		}
		replyY = min(replyY, rowY+1)

	case feedViewTurns:
		turns := a.turnsForCard(rec)
		lines := a.buildConversationLines(turns, mainBody.W, pal)
		avail := max(1, mainBody.H)
		replyY = min(replyY, mainBody.Y+len(lines)+1)
		maxScroll := max(0, len(lines)-avail)
		if a.ui.cardModalScroll > maxScroll {
			a.ui.cardModalScroll = maxScroll
		}
		if a.ui.cardModalScroll < 0 {
			a.ui.cardModalScroll = 0
		}
		a.ui.cardModalAtEnd = a.ui.cardModalScroll >= maxScroll
		for row := 0; row < avail && a.ui.cardModalScroll+row < len(lines); row++ {
			ln := lines[a.ui.cardModalScroll+row]
			if ln.isSep && ln.text == "" {
				continue
			}
			a.screen.DrawTruncated(mainBody.X, mainBody.Y+row, mainBody.W, ln.prefix+ln.text, ln.fg, pal.Surface, ln.attrs)
		}
		a.drawScrollBadge(mainBody.X+mainBody.W, mainBody.Y, a.ui.cardModalScroll, min(avail, len(lines)-a.ui.cardModalScroll), len(lines), pal, pal.Surface)

	case feedViewPTY:
		activePID := paneID
		if a.ui.cardModalFocusSh && primaryShell != nil {
			activePID = primaryShell.ID
		}
		if primaryShell != nil && mainBody.W >= 60 {
			leftW := (mainBody.W - 2) / 2
			rightW := mainBody.W - leftW - 2
			a.drawCardPTYBody(render.Rect{X: mainBody.X, Y: mainBody.Y, W: leftW, H: mainBody.H}, paneID, pal.Bg, pal, !a.ui.cardModalFocusSh, true, "modal")
			a.screen.DrawVLine(mainBody.X+leftW+1, mainBody.Y, mainBody.H, pal.Border, pal.Surface)
			a.drawCardPTYBody(render.Rect{X: mainBody.X + leftW + 2, Y: mainBody.Y, W: rightW, H: mainBody.H}, primaryShell.ID, pal.Bg, pal, a.ui.cardModalFocusSh, true, "modal")
		} else {
			a.drawCardPTYBody(mainBody, activePID, pal.Bg, pal, true, true, "modal")
		}
	}

	inset.Draw(rec.Ref(), render.Rect{X: mainBody.X, Y: replyY, W: mainBody.W, H: replyRoom})

	// Linked Dots / Docs strip at bottom of modal (focusable with ,/. or scrolling past bottom in Turns view!)
	if dotsY > y && dotsY < footerY {
		a.screen.DrawHLine(x, dotsY-1, iw, pal.Border, pal.Surface)
		hdr := "LINKED DOTS / DOCS  (,/. focus · enter open)"
		if a.ui.dots.HasFocus() {
			hdr = "LINKED DOTS · FOCUSED  (h/l or ,/. step · enter open · esc clear)"
		}
		a.screen.DrawTruncated(x, dotsY, iw, hdr, pal.Blue, pal.Surface, vt.AttrBold)
		a.drawRecordDotStrip(x, dotsY+1, iw, rec, true, pal.Surface, pal, "No linked docs/artifacts")
		if a.ui.dots.HasFocus() && dotsY+2 < footerY {
			a.drawDotDetail(x, dotsY+2, iw, pal.Surface, pal)
		}
	}

	// Footer
	footer := "r reply · f cycle view (3) · z zoom · j/k scroll · ,/. focus dots · enter open/attach · * star · space collapse"
	if viewMode == feedViewPTY {
		sideHint := ""
		if primaryShell != nil {
			sideHint = "tab side shell · "
		}
		footer = "NON-LIVE PTY · " + sideHint + "enter/i/a live attach (ctrl+a z zoom · ctrl+a d detach) · r reply · f cycle view · * star · esc close"
	}
	a.screen.DrawTruncated(x, footerY, iw, footer, pal.Muted, pal.Surface, 0)
}

func (a *App) handleCardModalKey(k keymap.Key) {
	rec, ok := a.cardModalRecord()
	if !ok {
		a.closeCardModal()
		return
	}
	viewMode := a.ui.cardModalView
	paneID := rec.StringProp("paneId")
	if rec.Kind == "pane" {
		paneID = rec.ID
	}
	primaryShell, _ := a.childPanesFor(paneID)

	if a.ui.leaderPending {
		a.ui.leaderPending = false
		if k.Name == "[" && paneID != "" {
			targetPane := paneID
			if a.ui.cardModalFocusSh && primaryShell != nil {
				targetPane = primaryShell.ID
			}
			a.openCopyMode(targetPane, false, true)
			return
		}
	}
	if k.Name == "ctrl+a" {
		a.ui.leaderPending = true
		return
	}

	switch k.Name {
	case "esc":
		if a.ui.dots.HasFocus() {
			a.ui.dots.ClearFocus()
			return
		}
		a.closeCardModal()
		return
	case "space", "q":
		a.closeCardModal()
		return
	case "f":
		next := a.cycleCardModalView()
		a.setStatus("Expanded card view -> "+cardViewLabel(next), false)
		return
	case "z":
		a.ui.cardModalZoom = !a.ui.cardModalZoom
		a.setStatus(fmt.Sprintf("Expanded card zoom=%v", a.ui.cardModalZoom), false)
		return
	case "S":
		if rec.Kind == "turn" {
			a.runAction("turn.summarize", map[string]any{"id": rec.ID})
		}
		return
	case "r":
		if rec.Kind == "turn" || rec.Kind == "pane" {
			a.startReply(rec)
		}
		return
	case "*":
		a.runAction("record.toggle_star", map[string]any{"kind": rec.Kind, "id": rec.ID})
		return
	case "tab":
		if viewMode == feedViewPTY && primaryShell != nil {
			a.ui.cardModalFocusSh = !a.ui.cardModalFocusSh
			return
		}
	case ".", "l", "right":
		if k.Name == "." || a.ui.dots.HasFocus() {
			a.ui.dots.Step(1)
			return
		}
		if rec.Kind == "turn" {
			if nextRec, paged := a.pageFeedCardTurn(rec, 1); paged {
				a.ui.cardModalRef = nextRec.Ref()
				a.ui.cardModalScroll = 0
				a.ui.cardModalAtEnd = false
			}
			return
		}
	case ",", "h", "left":
		if k.Name == "," || a.ui.dots.HasFocus() {
			a.ui.dots.Step(-1)
			return
		}
		if rec.Kind == "turn" {
			if nextRec, paged := a.pageFeedCardTurn(rec, -1); paged {
				a.ui.cardModalRef = nextRec.Ref()
				a.ui.cardModalScroll = 0
				a.ui.cardModalAtEnd = false
			}
			return
		}
	case "j", "down":
		if viewMode == feedViewTurns {
			if a.ui.cardModalAtEnd && a.ui.dots.Count() > 0 && !a.ui.dots.HasFocus() {
				a.ui.dots.Step(1)
				return
			}
			a.ui.cardModalScroll++
			return
		}
		if a.ui.dots.Count() > 0 {
			a.ui.dots.Step(1)
		}
		return
	case "k", "up":
		if a.ui.dots.HasFocus() {
			a.ui.dots.ClearFocus()
			return
		}
		if viewMode == feedViewTurns && a.ui.cardModalScroll > 0 {
			a.ui.cardModalScroll--
		}
		return
	case "ctrl+d", "pgdn", "ctrl+f":
		if viewMode == feedViewTurns {
			step := 8
			if k.Name == "ctrl+f" {
				step = 16
			}
			a.ui.cardModalScroll += step
		} else if viewMode == feedViewPTY && paneID != "" {
			targetPane := paneID
			if a.ui.cardModalFocusSh && primaryShell != nil {
				targetPane = primaryShell.ID
			}
			_, sh := a.screen.Size()
			pageH := max(6, sh*6/10)
			lines := max(1, pageH/2)
			if k.Name == "ctrl+f" {
				lines = max(1, pageH-1)
			}
			a.scrollPaneBy(targetPane, -lines)
		}
		return
	case "ctrl+u", "pgup", "ctrl+b":
		if viewMode == feedViewTurns {
			step := 8
			if k.Name == "ctrl+b" {
				step = 16
			}
			a.ui.cardModalScroll = max(0, a.ui.cardModalScroll-step)
		} else if viewMode == feedViewPTY && paneID != "" {
			targetPane := paneID
			if a.ui.cardModalFocusSh && primaryShell != nil {
				targetPane = primaryShell.ID
			}
			_, sh := a.screen.Size()
			pageH := max(6, sh*6/10)
			lines := max(1, pageH/2)
			if k.Name == "ctrl+b" {
				lines = max(1, pageH-1)
			}
			a.scrollPaneBy(targetPane, lines)
		}
		return
	case "g":
		if viewMode == feedViewTurns {
			a.ui.cardModalScroll = 0
		}
		return
	case "G":
		if viewMode == feedViewTurns {
			a.ui.cardModalScroll = 1 << 20
		}
		return
	case "enter", "i", "a":
		if k.Name == "enter" && a.ui.dots.HasFocus() {
			dot, has := a.ui.dots.Focused()
			if has {
				a.closeCardModal()
				if err := a.openDotTarget(dot.Ref); err != nil {
					a.setStatus(err.Error(), true)
				}
			}
			return
		}
		if viewMode == feedViewPTY {
			targetPID := paneID
			if a.ui.cardModalFocusSh && primaryShell != nil {
				targetPID = primaryShell.ID
			}
			a.attachLivePane(targetPID)
			return
		}
	}
}

func (a *App) attachLivePane(paneID string) {
	if a.mux == nil || paneID == "" {
		a.setStatus("No live pane to attach", true)
		return
	}
	if _, ok := a.mux.Get(paneID); !ok {
		a.setStatus("Pane "+paneID+" is not running", true)
		return
	}
	a.ui.activeTermPaneID = paneID
	a.ui.majorMode = "terminal"
	a.setStatus("Attached live PTY "+a.paneTitleByID(paneID)+" (ctrl+a d to detach)", false)
}
