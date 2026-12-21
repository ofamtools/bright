package app

import (
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"
)

// drawFocusPage renders the executive dashboard modeled after e2.png.
func (a *App) drawFocusPage(r render.Rect, pal render.Palette) {
	if r.W < 20 || r.H < 10 {
		return
	}
	padX := r.X + 4
	contentW := r.W - 8
	if contentW > 96 {
		padX = r.X + (r.W-96)/2
		contentW = 96
	}
	y := r.Y + 1

	// Greeting & date
	a.screen.DrawText(padX, y, contentW, greetingForNow(), pal.Text, pal.Bg, vt.AttrBold)
	y++
	sub := fmt.Sprintf("bright · %s · %d tasks · %d live panes", time.Now().Format("Monday, 2 January"), len(a.ui.cache.tasks), len(a.mux.List()))
	a.screen.DrawText(padX, y, contentW, sub, pal.Muted, pal.Bg, vt.AttrItalic)
	y += 2

	items := a.focusItems()
	curIdx := clampIdx(a.ui.focusIdx, len(items))
	lastSection := ""

	for i, it := range items {
		if y >= r.Y+r.H-4 {
			break
		}
		if it.section != lastSection {
			if lastSection != "" {
				y++
			}
			a.screen.DrawText(padX, y, contentW, it.section, pal.Blue, pal.Bg, vt.AttrBold)
			y++
			a.screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
			y++
			lastSection = it.section
		}

		selected := i == curIdx
		rowBG := pal.Bg
		if selected {
			rowBG = pal.SurfaceHi
			a.screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, rowBG, 0)
			a.screen.SetCell(padX-1, y, vt.Cell{Rune: '▎', FG: pal.Focus, BG: rowBG, Width: 1})
		}

		rec := it.record
		switch it.section {
		case "RECENT PROMPTS":
			st := rec.StringProp("status")
			a.screen.DrawText(padX+1, y, 2, "●", pal.SemanticColor(st), rowBG, vt.AttrBold)
			a.screen.DrawText(padX+3, y, 10, rec.StringProp("harness"), pal.Accent, rowBG, 0)
			a.screen.DrawTruncated(padX+15, y, contentW-29, rec.StringProp("prompt"), pal.Text, rowBG, 0)
			a.screen.DrawText(padX+contentW-12, y, 12, st, pal.SemanticColor(st), rowBG, vt.AttrBold)

		case "RECENT TASKS":
			st := rec.StringProp("status")
			fg := pal.Text
			if st == "done" {
				fg = pal.Muted
			}
			a.screen.DrawText(padX+1, y, 2, "◆", pal.SemanticColor(st), rowBG, 0)
			a.screen.DrawTruncated(padX+4, y, contentW-20, rec.Title(), fg, rowBG, 0)
			a.screen.DrawText(padX+contentW-14, y, 14, st, pal.SemanticColor(st), rowBG, 0)

		case "LIVE PANES":
			st := rec.StringProp("runStatus")
			a.screen.DrawText(padX+1, y, 2, "▸", pal.SemanticColor(st), rowBG, vt.AttrBold)
			a.screen.DrawTruncated(padX+4, y, 24, rec.Title(), pal.Text, rowBG, vt.AttrBold)
			a.screen.DrawTruncated(padX+30, y, 24, rec.StringProp("harness")+" · "+rec.StringProp("model"), pal.Muted, rowBG, 0)
			a.screen.DrawText(padX+contentW-14, y, 14, st, pal.SemanticColor(st), rowBG, vt.AttrBold)

		default: // RECENT CONTEXT (pr, slack_message, video, link)
			a.screen.DrawText(padX+1, y, 14, rec.Kind, pal.Cyan, rowBG, vt.AttrBold)
			a.screen.DrawTruncated(padX+16, y, contentW-28, rec.Title(), pal.Text, rowBG, 0)
			a.screen.DrawText(padX+contentW-10, y, 10, rec.StringProp("status"), pal.SemanticColor(rec.StringProp("status")), rowBG, 0)
		}
		y++
	}

	// Quick Jump footer inside Focus page
	if y+3 < r.Y+r.H {
		y++
		a.screen.DrawText(padX, y, contentW, "QUICK JUMP  (g1..g7 · alt+1..7 · [ ])", pal.Blue, pal.Bg, vt.AttrBold)
		y++
		qx := padX
		for _, p := range pageOrder {
			qx = a.screen.DrawText(qx, y, 4, "g"+p.num+" ", pal.Accent, pal.Bg, vt.AttrBold)
			qx = a.screen.DrawText(qx, y, 12, p.label+"  ", pal.TextDim, pal.Bg, 0)
		}
	}
}

// drawFeedPage renders the single-screen multi-agent command center modeled after example.png.
func (a *App) drawFeedPage(r render.Rect, pal render.Palette) {
	if r.W < 30 || r.H < 12 {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	// Header + filter pills
	a.screen.DrawText(padX, y, 12, "Feed", pal.Text, pal.Bg, vt.AttrBold)
	fx := padX + 8
	for _, f := range []string{"all", "unread", "starred", "claude", "codex", "antigravity", "omp"} {
		if f == a.ui.feedFilter {
			fx = a.screen.DrawBadge(fx, y, padX+contentW, f, pal.Bg, pal.Accent, true) + 1
		} else {
			fx = a.screen.DrawText(fx, y, 14, f+"  ", pal.Muted, pal.Bg, 0)
		}
	}
	y += 2

	// Embedded Vim-modal Prompt Composer Box
	compH := 5
	compRect := render.Rect{X: padX, Y: y, W: contentW, H: compH}
	borderCol := pal.Border
	modeBadgeBG := pal.SurfaceHi
	modeBadgeFG := pal.Cyan
	modeLabel := "NORMAL"
	if a.ui.majorMode == "insert" {
		borderCol = pal.Emerald
		modeBadgeBG = pal.Emerald
		modeBadgeFG = pal.Bg
		modeLabel = "INSERT"
	}
	a.screen.DrawBox(compRect, borderCol, pal.Surface, true)
	mx := a.screen.DrawBadge(padX+2, y+1, padX+contentW-2, modeLabel, modeBadgeFG, modeBadgeBG, true) + 1
	compText := a.ui.composerBuf.String()
	if compText == "" {
		a.screen.DrawTruncated(mx, y+1, contentW-16, "compose a prompt — i insert (Readline) · h/l/w/b/0/$ Vim motions", pal.Muted, pal.Surface, vt.AttrItalic)
		if a.ui.majorMode == "insert" {
			a.screen.SetCursor(mx, y+1, true)
		}
	} else {
		a.screen.DrawTruncated(mx, y+1, contentW-16, compText, pal.Text, pal.Surface, 0)
		if a.ui.majorMode == "insert" {
			a.screen.SetCursor(mx+min(a.ui.composerBuf.Cursor(), contentW-17), y+1, true)
		}
	}
	// Target + Profile pills row
	tgt := "New pane"
	if a.ui.composerTgt != "" {
		tgt = a.ui.composerTgt
	}
	px := padX + 2
	px = a.screen.DrawText(px, y+3, 10, "t Target ", pal.Amber, pal.Surface, vt.AttrBold)
	px = a.screen.DrawBadge(px, y+3, padX+contentW-2, tgt, pal.Bg, pal.Cyan, true) + 2
	px = a.screen.DrawText(px, y+3, 11, "m Profile ", pal.Amber, pal.Surface, vt.AttrBold)
	px = a.screen.DrawBadge(px, y+3, padX+contentW-2, a.ui.composerHarn, pal.Bg, pal.Violet, true) + 2
	a.screen.DrawText(px, y+3, contentW-(px-padX)-2, fmt.Sprintf("%d live panes · space/enter expand · E expand all · v open pane", len(a.mux.List())), pal.Muted, pal.Surface, 0)
	y += compH + 1

	// Live multi-agent turn cards with scroll-to-selection & expand/collapse support
	turns := a.filteredTurns()
	curIdx := clampIdx(a.ui.feedIdx, len(turns))
	if len(turns) == 0 {
		a.screen.DrawText(padX, y+1, contentW, "No turns matching filter. Press i to compose a prompt.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	// Keep focused card scrolled into view.
	if curIdx < a.ui.feedScroll {
		a.ui.feedScroll = curIdx
	}
	availH := (r.Y + r.H) - y
	innerW := contentW - 4
	if innerW < 20 {
		innerW = 20
	}

	// Ensure curIdx fits inside availH by advancing feedScroll if needed.
	for a.ui.feedScroll < curIdx {
		used := 0
		for i := a.ui.feedScroll; i <= curIdx; i++ {
			_, _, h := a.measureFeedCard(turns[i], innerW, availH)
			used += h + 1
		}
		if used <= availH {
			break
		}
		a.ui.feedScroll++
	}

	for i := a.ui.feedScroll; i < len(turns); i++ {
		tr := turns[i]
		expanded := a.ui.feedExpanded[tr.ID]
		promptLines, respLines, cardH := a.measureFeedCard(tr, innerW, availH)
		if y+cardH > r.Y+r.H {
			// If this is the focused expanded card, fit it cleanly into remaining height.
			if i == curIdx && r.Y+r.H-y >= 5 {
				cardH = r.Y + r.H - y
				maxResp := cardH - 3 - len(promptLines)
				if maxResp < 1 {
					maxResp = 1
				}
				if len(respLines) > maxResp {
					respLines = respLines[len(respLines)-maxResp:]
				}
			} else {
				break
			}
		}

		status := tr.StringProp("status")
		selected := i == curIdx
		bg := pal.Surface
		border := pal.Border
		if status == "working" {
			bg = pal.RunningBg
			border = pal.Amber
		}
		if selected {
			border = pal.Focus
		}

		a.screen.DrawBox(render.Rect{X: padX, Y: y, W: contentW, H: cardH}, border, bg, true)

		// Card header line
		hx := padX + 2
		dot := "○"
		if tr.BoolProp("unread") || status == "working" {
			dot = "●"
		}
		foldGlyph := "▸"
		if expanded {
			foldGlyph = "▾"
		}
		hx = a.screen.DrawText(hx, y+1, 2, foldGlyph, pal.Muted, bg, 0)
		hx = a.screen.DrawText(hx, y+1, 2, dot, pal.SemanticColor(status), bg, vt.AttrBold)
		hx = a.screen.DrawText(hx, y+1, 14, tr.StringProp("harness")+" · ", pal.Accent, bg, vt.AttrBold)
		hx = a.screen.DrawText(hx, y+1, 12, status+"  ", pal.SemanticColor(status), bg, vt.AttrBold)
		if status == "working" {
			hx = a.screen.DrawBadge(hx, y+1, padX+contentW-2, "● RUNNING", pal.Bg, pal.Amber, true) + 2
		}
		if tid := tr.StringProp("taskId"); tid != "" {
			hx = a.screen.DrawText(hx, y+1, 16, "◆ "+tid+"  ", pal.Muted, bg, 0)
		}
		if pid := tr.StringProp("paneId"); pid != "" {
			hx = a.screen.DrawText(hx, y+1, 18, "▸ "+pid, pal.Cyan, bg, 0)
		}
		hint := "space expand"
		if expanded {
			hint = "space collapse · v live pane"
		}
		if len(hint)+2 < contentW-(hx-padX) {
			a.screen.DrawText(padX+contentW-len(hint)-2, y+1, len(hint), hint, pal.Muted, bg, 0)
		}

		// Prompt lines (single line when collapsed, full wrapped when expanded)
		rowY := y + 2
		for _, pl := range promptLines {
			if rowY >= y+cardH-1 {
				break
			}
			a.screen.DrawTruncated(padX+2, rowY, innerW, pl, pal.Text, bg, vt.AttrBold)
			rowY++
		}

		// Response / live PTY output lines
		for li, line := range respLines {
			if rowY >= y+cardH-1 {
				break
			}
			prefix := "  "
			if li == 0 {
				prefix = "└ "
			}
			a.screen.DrawTruncated(padX+2, rowY, innerW, prefix+line, pal.TextDim, bg, 0)
			rowY++
		}

		y += cardH + 1
	}
}

func (a *App) measureFeedCard(tr domain.Record, innerW, availH int) (promptLines []string, respLines []string, cardH int) {
	expanded := a.ui.feedExpanded[tr.ID]
	maxRespLines := 3
	if expanded {
		maxRespLines = availH - 6
		if maxRespLines < 12 {
			maxRespLines = 12
		}
	}

	prompt := tr.StringProp("prompt")
	if expanded {
		promptLines = wrapText(prompt, innerW)
		if len(promptLines) > 4 {
			promptLines = promptLines[:4]
		}
	} else {
		promptLines = []string{prompt}
	}

	rawLines := splitNonEmpty(tr.StringProp("response"))
	if pid := tr.StringProp("paneId"); pid != "" && a.mux != nil {
		fetchN := maxRespLines
		if fetchN < 3 {
			fetchN = 3
		}
		if liveTail, err := a.mux.RecentLines(pid, fetchN); err == nil && len(liveTail) > 0 {
			rawLines = liveTail
		}
	}

	if expanded {
		for _, l := range rawLines {
			respLines = append(respLines, wrapText(l, innerW-2)...)
		}
		if len(respLines) > maxRespLines {
			respLines = respLines[len(respLines)-maxRespLines:]
		}
	} else {
		if len(rawLines) > 3 {
			more := len(rawLines) - 3
			respLines = append([]string(nil), rawLines[:3]...)
			respLines[2] = fmt.Sprintf("%s  (+%d more lines — space to expand)", respLines[2], more)
		} else {
			respLines = rawLines
		}
	}

	cardH = 3 + len(promptLines) + len(respLines)
	if cardH < 4 {
		cardH = 4
	}
	return promptLines, respLines, cardH
}

func wrapText(s string, width int) []string {
	if width < 8 || len(s) <= width {
		return []string{s}
	}
	var out []string
	words := strings.Fields(s)
	if len(words) == 0 {
		return []string{""}
	}
	cur := words[0]
	for _, w := range words[1:] {
		if len(cur)+1+len(w) <= width {
			cur += " " + w
		} else {
			out = append(out, cur)
			cur = w
		}
	}
	out = append(out, cur)
	return out
}

func greetingForNow() string {
	h := time.Now().Hour()
	switch {
	case h < 12:
		return "Good morning"
	case h < 17:
		return "Good afternoon"
	default:
		return "Good evening"
	}
}

func splitNonEmpty(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	raw := strings.Split(s, "\n")
	var out []string
	for _, line := range raw {
		if strings.TrimSpace(line) != "" {
			out = append(out, strings.TrimSpace(line))
		}
	}
	return out
}
