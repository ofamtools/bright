package form

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/composer"
	"ofam.dev/mabuchii/internal/page/form/strip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type detailKV struct {
	key string
	val string
	col vt.Color
}

type launchHint struct {
	key   string
	label string
}

type launchSummary struct {
	profIcon string
	profCol  vt.Color
	profName string
	projIcon string
	projCol  vt.Color
	projName string
	dirIcon  string
	dirCol   vt.Color
	dirName  string
}

// Draw renders the prompt launch dialog using framed web-page-style cards:
// header band with mode & confirm pills, Target & Session card with zero-gap
// noun-icon strips, recessed Prompt Composer panel, side-by-side or full-width
// Live Inspector + Prompt Preview cards, and a crisp keycap footer bar.
func (p *Launch) Draw(c page.Canvas, s page.Snapshot) {
	sc, pal, box := c.Screen, c.Palette, c.Area
	sc.DrawBox(box, pal.Focus, pal.Surface, true)
	if box.W < 10 || box.H < 8 {
		return
	}
	x, iw, y := box.X+2, box.W-4, box.Y+1
	roomy := box.H >= 32

	profs, projs, cwds := p.profiles(s), p.projects(s), p.cwds(s)
	profIcon, profColName := styleFor(s, "profile")
	projIcon, projColName := styleFor(s, "project")
	dirIcon, dirColName := styleFor(s, "dir")

	y = p.drawHeaderBand(sc, x, y, iw, profIcon, profColName, pal)

	pGlyphs, pSummary := buildProfileStrip(profs, p.profileID, p.offLimits, profIcon, profColName, pal)
	projGlyphs, projSummary, selProjCol := buildProjectStrip(projs, p.projectID, projIcon, projColName, pal)
	dirGlyphs, dirSummary := buildCwdStrip(cwds, p.cwd, dirIcon, dirColName, selProjCol, pal)

	summary := launchSummary{
		profIcon: profIcon, profCol: pal.SemanticColor(profColName), profName: pSummary,
		projIcon: projIcon, projCol: selProjCol, projName: projSummary,
		dirIcon: dirIcon, dirCol: pal.SemanticColor(dirColName), dirName: dirSummary,
	}
	if p.offLimits[p.profileID] != "" {
		summary.profCol = pal.Rose
	}

	y += p.drawTargetCard(sc, x, y, iw, pGlyphs, pSummary, projGlyphs, projSummary, dirGlyphs, dirSummary, pal)
	if roomy {
		y++
	}

	footerY := box.Y + box.H - 2
	finalPrompt := p.FinalPrompt(s)
	if p.allowPromptEdit {
		maxComposerLines := max(1, min(6, footerY-y-8))
		y += p.drawPromptComposer(sc, s, x, y, iw, maxComposerLines, finalPrompt != "", pal)
		if roomy && y < footerY-5 {
			y++
		}
	}

	if y < footerY {
		p.drawDetailsArea(sc, s, x, y, iw, max(1, footerY-y), profs, projs, cwds, profIcon, profColName, projIcon, projColName, dirIcon, dirColName, selProjCol, finalPrompt, summary, pal)
	}
	p.drawFooterBar(sc, x, footerY, iw, profs, projs, cwds, pal)
}

func (p *Launch) drawHeaderBand(sc *render.Screen, x, y, iw int, profIcon, profColName string, pal render.Palette) int {
	right, profCol := x+iw, pal.SemanticColor(profColName)

	confirmLabel := "↵Launch"
	confirmW := render.StringWidth(confirmLabel) + 2
	modeLabel, modeFG, modeBG := "NORMAL", pal.Cyan, pal.SurfaceHi
	if p.editingPrompt {
		modeLabel, modeFG, modeBG = "INSERT", pal.Bg, pal.Focus
	}
	modeW := render.StringWidth(modeLabel) + 2
	rightReserve := 0
	if iw >= 46 {
		confirmX := right - confirmW
		sc.SetCell(confirmX, y, vt.Cell{Rune: ' ', FG: pal.Bg, BG: pal.Emerald, Attrs: vt.AttrBold, Width: 1})
		sc.DrawTextHit(confirmX+1, y, confirmW-2, confirmLabel, pal.Bg, pal.Emerald, vt.AttrBold, render.HitZone{
			Scope: "modal", Kind: "launch_confirm", ID: "confirm", Index: 0,
		})
		sc.SetCell(right-1, y, vt.Cell{Rune: ' ', FG: pal.Bg, BG: pal.Emerald, Attrs: vt.AttrBold, Width: 1})
		modeX := confirmX - 1 - modeW
		sc.DrawBadge(modeX, y, confirmX-1, modeLabel, modeFG, modeBG, true)
		rightReserve = right - modeX + 2
	}

	badgeText := profIcon + " LAUNCH"
	badgeW := render.StringWidth(badgeText) + 2
	titleMax := max(8, iw-rightReserve-badgeW-3)
	cx := sc.DrawTruncated(x, y, 2, profIcon, profCol, pal.Surface, vt.AttrBold)
	cx = sc.DrawTruncated(cx+1, y, titleMax, p.title, pal.Text, pal.Surface, vt.AttrBold) + 1
	if cx+badgeW <= right-rightReserve {
		sc.DrawBadge(cx, y, right-rightReserve, badgeText, pal.Bg, profCol, true)
	}
	y++

	subText := cmp.Or(p.subtitle, "Choose agent profile, project & directory, then launch")
	if p.editingPrompt {
		subText = "Composing prompt — save draft or send straight to a new agent pane"
	}
	sc.DrawTruncated(x, y, iw, subText, pal.Muted, pal.Surface, 0)
	return y + 1
}

func (p *Launch) drawTargetCard(
	sc *render.Screen,
	x, y, iw int,
	pGlyphs []strip.Glyph, pSummary string,
	projGlyphs []strip.Glyph, projSummary string,
	dirGlyphs []strip.Glyph, dirSummary string,
	pal render.Palette,
) int {
	cardH := 5
	cardRect := render.Rect{X: x, Y: y, W: iw, H: cardH}
	sc.DrawBox(cardRect, pal.Border, pal.SurfaceHi, true)
	drawCardTitle(sc, cardRect, "TARGET & SESSION", pal.Accent, pal.SurfaceHi)

	ready := 0
	if p.profileID != "" {
		ready++
	}
	if p.projectID != "" && !p.projectCleared {
		ready++
	}
	if p.cwd != "" {
		ready++
	}
	statusText, statusCol := fmt.Sprintf("%d/3 ready", ready), pal.Emerald
	if ready < 3 {
		statusCol = pal.Amber
	}
	if p.offLimits[p.profileID] != "" {
		statusText, statusCol = "OFF-LIMITS", pal.Rose
	}
	drawCardRightTag(sc, cardRect, statusText, statusCol, pal.SurfaceHi)

	innerX, innerW := x+2, max(8, iw-4)
	labelW, stripAvail := launchStripColumns(innerW)
	drawRow := func(offset, idx int, label, hitKind string, glyphs []strip.Glyph, cursor int, summary string) {
		strip.Row{
			X: innerX, Y: y + 1 + offset, W: innerW,
			LabelW: labelW, StripW: stripAvail,
			Label: label, Summary: summary, HitKind: hitKind,
			Glyphs: glyphs, Cursor: cursor,
			Active: !p.editingPrompt && p.rowIdx == idx, BG: pal.SurfaceHi,
		}.Draw(sc, pal)
	}
	drawRow(0, launchRowProfile, "Profile", "launch_profile", pGlyphs, p.profileCur, pSummary)
	drawRow(1, launchRowProject, "Project", "launch_project", projGlyphs, p.projectCur, projSummary)
	drawRow(2, launchRowCwd, "Directory", "launch_cwd", dirGlyphs, p.cwdCur, dirSummary)
	return cardH
}

func launchStripColumns(innerW int) (label, value int) {
	label = min(12, max(9, innerW/6))
	return label, max(8, innerW-label-1)
}

func promptBoxWidth(iw int) int { return max(iw-4, 8) }

func (p *Launch) promptNeed() string {
	if p.promptRequired {
		return "required"
	}
	return "optional"
}

func (p *Launch) onAddSlot(profs, projs []domain.Record, cwds []domain.CwdCandidate) bool {
	switch p.rowIdx {
	case launchRowProfile:
		return p.profileCur >= len(profs)
	case launchRowProject:
		return p.projectCur >= len(projs)
	case launchRowCwd:
		return p.cwdCur >= len(cwds)
	}
	return false
}

// drawPromptComposer draws the bordered, recessed Prompt Composer input panel
// and returns the total rows it occupies (including top and bottom borders).
func (p *Launch) drawPromptComposer(sc *render.Screen, s page.Snapshot, x, y, iw, most int, hasAutoPrompt bool, pal render.Palette) int {
	pills := composer.PillsFor(s)
	edW, rawText := promptBoxWidth(iw), p.promptBuf.String()
	trimmed := strings.TrimSpace(rawText)
	activeRow := p.rowIdx == launchRowPrompt || p.editingPrompt

	var wrapped []composer.RichLine
	var curRow, curCol int
	rows := 1
	if p.editingPrompt {
		wrapped, curRow, curCol = composer.WrapRichInput(rawText, p.promptBuf.Cursor(), edW, pills)
		rows = max(1, min(most, len(wrapped)))
	} else if trimmed != "" {
		wrapped, _, _ = composer.WrapRichInput(rawText, 0, edW, pills)
		rows = max(1, min(min(2, most), len(wrapped)))
	}

	boxH := rows + 2
	rect := render.Rect{X: x, Y: y, W: iw, H: boxH}
	borderCol, titleCol := pal.Border, pal.Accent
	if activeRow {
		borderCol, titleCol = pal.Focus, pal.Focus
	}
	sc.DrawCardBoxHit(rect, borderCol, pal.Bg, true, render.HitZone{
		Scope: "modal", Kind: "launch_prompt", ID: "prompt", Index: launchRowPrompt,
	})
	drawCardTitle(sc, rect, "✎ PROMPT", titleCol, pal.Bg)

	needTag, tagCol := p.promptNeed(), pal.Muted
	if p.promptRequired && trimmed == "" {
		tagCol = pal.Amber
	}
	if p.editingPrompt {
		needTag, tagCol = fmt.Sprintf("EDITING · %d chars", len([]rune(rawText))), pal.Focus
	} else if trimmed != "" {
		needTag, tagCol = fmt.Sprintf("%d chars", len([]rune(trimmed))), pal.Cyan
	}
	drawCardRightTag(sc, rect, needTag, tagCol, pal.Bg)

	if activeRow {
		for row := range rows {
			sc.SetCell(x+1, y+1+row, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
		}
	}

	innerX := x + 2
	if p.editingPrompt {
		top := max(0, curRow-rows+1)
		for row := 0; row < rows && top+row < len(wrapped); row++ {
			composer.DrawRichLine(sc, innerX, y+1+row, edW, wrapped[top+row], pal.Text, pal.Bg, 0, pal)
		}
		sc.SetCursor(innerX+min(curCol, max(edW-1, 0)), y+1+curRow-top, true)
		return boxH
	}
	if trimmed == "" {
		enterK := cmp.Or(launchKeyFor("normal", "activate"), "enter")
		editK := cmp.Or(launchKeyFor("normal", "edit_prompt"), "i")
		placeholder := fmt.Sprintf("Compose an initial prompt… (%s or %s to type)", enterK, editK)
		if hasAutoPrompt {
			placeholder += " · auto-generated preview below"
		}
		sc.DrawTruncated(innerX, y+1, edW, placeholder, pal.Muted, pal.Bg, vt.AttrItalic)
		return boxH
	}
	if rows == 1 {
		composer.DrawCompactRichLine(sc, innerX, y+1, edW, trimmed, pal.Text, pal.Muted, pal.Bg, 0, pal, pills)
		return boxH
	}
	for row := 0; row < rows && row < len(wrapped); row++ {
		if row == rows-1 && len(wrapped) > rows {
			composer.DrawCompactRichOverflow(sc, innerX, y+1+row, edW, wrapped[row], len(wrapped)-rows, pal.Text, pal.Muted, pal.Bg, 0, pal)
			continue
		}
		composer.DrawRichLine(sc, innerX, y+1+row, edW, wrapped[row], pal.Text, pal.Bg, 0, pal)
	}
	return boxH
}

func (p *Launch) drawDetailsArea(
	sc *render.Screen,
	s page.Snapshot,
	x, y, w, h int,
	profs, projs []domain.Record,
	cwds []domain.CwdCandidate,
	profIcon, profColName, projIcon, projColName, dirIcon, dirColName string,
	selProjCol vt.Color,
	finalPrompt string,
	summary launchSummary,
	pal render.Palette,
) {
	if h <= 0 || w <= 0 {
		return
	}
	userPrompt := strings.TrimSpace(p.promptBuf.String())
	if p.rowIdx == launchRowPrompt {
		if finalPrompt == "" {
			enterK := cmp.Or(launchKeyFor("normal", "activate"), "enter")
			editK := cmp.Or(launchKeyFor("normal", "edit_prompt"), "i")
			sendK := cmp.Or(launchKeyFor("normal", "confirm"), "send")
			desc := fmt.Sprintf("Press %s or %s to type an initial prompt, or press %s to launch an interactive session right away.", enterK, editK, sendK)
			if p.promptRequired {
				desc = fmt.Sprintf("Press %s or %s to compose the prompt before sending.", enterK, editK)
			}
			drawMessageCard(sc, render.Rect{X: x, Y: y, W: w, H: h}, "SESSION OVERVIEW", "Initial Prompt ("+p.promptNeed()+")", desc, &summary, pal)
			return
		}
		drawPromptPreviewCard(sc, render.Rect{X: x, Y: y, W: w, H: h}, userPrompt, finalPrompt, &summary, pal)
		return
	}

	drawInspector := func(rect render.Rect, withSummary bool) {
		var sumPtr *launchSummary
		if withSummary {
			sumPtr = &summary
		}
		switch p.rowIdx {
		case launchRowProfile:
			if p.profileCur >= len(profs) {
				drawMessageCard(sc, rect, "CREATE PROFILE", "+ New Agent Profile", "Press Enter to open the form and configure a new agent profile (harness, model, effort, permissions, extra args, icon, color).", sumPtr, pal)
				return
			}
			rec := profs[p.profileCur]
			icon := string(render.DotGlyphRune(cmp.Or(rec.StringProp("icon"), profIcon)))
			col := pal.SemanticColor(cmp.Or(rec.StringProp("color"), profColName))
			badge, badgeCol := cmp.Or(rec.StringProp("harness"), "profile"), col
			if p.offLimits[rec.ID] != "" {
				badge, badgeCol = "OFF-LIMITS", pal.Rose
			}
			drawInspectorCard(sc, rect, "PROFILE", icon, rec.Title(), badge, badgeCol, profileDetailRows(rec, s, p.offLimits[rec.ID], pal), sumPtr, pal)

		case launchRowProject:
			if p.projectCur >= len(projs) {
				drawMessageCard(sc, rect, "CREATE PROJECT", "+ New Project", "Press Enter to open the form and configure a new project (title, icon, color, default cwd, theme, description).", sumPtr, pal)
				return
			}
			rec := projs[p.projectCur]
			icon := string(render.DotGlyphRune(cmp.Or(rec.StringProp("icon"), projIcon)))
			col := pal.SemanticColor(cmp.Or(rec.StringProp("color"), projColName))
			drawInspectorCard(sc, rect, "PROJECT", icon, rec.Title(), cmp.Or(rec.StringProp("status"), "active"), col, projectDetailRows(rec, s, pal), sumPtr, pal)

		case launchRowCwd:
			if p.cwdCur >= len(cwds) {
				desc := "Press Enter to configure a new working directory path."
				if p.projectID != "" {
					desc = "Press Enter to configure a new working directory path and add it to the selected project."
				}
				drawMessageCard(sc, rect, "ADD DIRECTORY", "+ Add Working Directory (cwd)", desc, sumPtr, pal)
				return
			}
			cand := cwds[p.cwdCur]
			badge, badgeCol := "DIR", pal.SemanticColor(dirColName)
			if cand.InProject {
				badge, badgeCol = "PROJECT", selProjCol
			}
			if p.cwdCur == 0 && !cand.LastUsed.IsZero() {
				badge += " · RECENT"
			} else if cand.UseCount > 0 {
				badge += fmt.Sprintf(" · %d×", cand.UseCount)
			}
			drawInspectorCard(sc, rect, "DIRECTORY", string(render.DotGlyphRune(dirIcon)), cand.Title, badge, badgeCol, cwdDetailRows(cand, s, pal), sumPtr, pal)
		}
	}

	if finalPrompt == "" {
		drawInspector(render.Rect{X: x, Y: y, W: w, H: h}, true)
		return
	}
	if w >= 76 && h >= 5 {
		leftW := max(36, w*44/100)
		drawInspector(render.Rect{X: x, Y: y, W: leftW, H: h}, false)
		drawPromptPreviewCard(sc, render.Rect{X: x + leftW + 1, Y: y, W: w - leftW - 1, H: h}, userPrompt, finalPrompt, nil, pal)
		return
	}
	if h < 8 {
		drawInspector(render.Rect{X: x, Y: y, W: w, H: h}, false)
		return
	}
	topH := max(4, min(h-4, h/2))
	drawInspector(render.Rect{X: x, Y: y, W: w, H: topH}, false)
	drawPromptPreviewCard(sc, render.Rect{X: x, Y: y + topH, W: w, H: h - topH}, userPrompt, finalPrompt, nil, pal)
}

func (p *Launch) drawFooterBar(sc *render.Screen, x, y, iw int, profs, projs []domain.Record, cwds []domain.CwdCandidate, pal render.Palette) {
	sc.FillRect(render.Rect{X: x, Y: y, W: iw, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	if p.errMsg != "" {
		sc.DrawTruncated(x, y, iw, "⚠ "+p.errMsg, pal.Rose, pal.Surface, vt.AttrBold)
		return
	}
	enterK := cmp.Or(launchKeyFor("normal", "activate"), "enter")
	sendK := cmp.Or(page.CompactKey(launchKeyFor("normal", "confirm")), "send")
	addK := cmp.Or(launchKeyFor("normal", "add_current"), "+")
	escK := cmp.Or(launchKeyFor("normal", "close"), "esc")
	var hints []launchHint
	switch {
	case p.editingPrompt:
		hints = []launchHint{
			{cmp.Or(launchKeyFor("insert", "save_edit"), "enter"), "save"},
			{"shift+enter", "newline"},
			{cmp.Or(page.CompactKey(launchKeyFor("insert", "save_and_confirm")), "send"), "launch"},
			{cmp.Or(launchKeyFor("insert", "stop_edit"), "esc"), "back"},
		}
	case p.onAddSlot(profs, projs, cwds):
		hints = []launchHint{{enterK, "create"}, {"h/l", "icon"}, {"j/k", "row"}, {sendK, "launch"}, {escK, "cancel"}}
	case p.rowIdx == launchRowProject:
		hints = []launchHint{{enterK, "launch"}, {"h/l", "project"}, {"x", "clear"}, {addK, "new"}, {escK, "cancel"}}
	case p.rowIdx == launchRowPrompt:
		hints = []launchHint{{enterK, "compose"}, {"j/k", "row"}, {sendK, "launch"}, {escK, "cancel"}}
	default:
		hints = []launchHint{{enterK, "launch"}, {"h/l", "icon"}, {"j/k", "row"}, {addK, "new"}, {sendK, "send"}, {escK, "cancel"}}
	}
	cx, maxX := x, x+iw
	for _, h := range hints {
		if h.key == "" || cx >= maxX-2 {
			break
		}
		if cx+render.StringWidth(h.key)+3+render.StringWidth(h.label) > maxX && cx > x {
			break
		}
		cx = sc.DrawBadge(cx, y, maxX, h.key, pal.Text, pal.SurfaceHi, true) + 1
		if cx < maxX {
			cx = sc.DrawTruncated(cx, y, maxX-cx, h.label, pal.Muted, pal.Surface, 0) + 2
		}
	}
}
