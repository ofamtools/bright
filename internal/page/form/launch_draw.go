package form

import (
	"cmp"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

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

// Draw renders the prompt launch dialog: header, horizontal zero-gap noun-icon strips
// with trailing `+` for Profile, Project, and Directory (plus optional Prompt row),
// live details area below for the focused icon, and footer hints.
func (p *Launch) Draw(c page.Canvas, s page.Snapshot) {
	sc, pal, box := c.Screen, c.Palette, c.Area
	sc.DrawBox(box, pal.Focus, pal.Surface, true)
	x, iw, y := box.X+2, box.W-4, box.Y+1

	profIcon, profColName := styleFor(s, "profile")
	hx := sc.DrawTruncated(x, y, max(8, iw-14), p.title, pal.Accent, pal.Surface, vt.AttrBold) + 1
	sc.DrawBadge(hx, y, x+iw, profIcon+" LAUNCH", pal.Bg, pal.SemanticColor(profColName), true)
	y++

	subText := p.subtitle
	if subText == "" {
		subText = "h/l icon · j/k row · enter launch / + new · esc cancel"
	}
	if p.editingPrompt {
		subText = "INSERT prompt · enter save · ctrl+s launch · esc back to strips"
	}
	sc.DrawTruncated(x, y, iw, subText, pal.Muted, pal.Surface, 0)
	y++
	sc.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	profs := p.profiles(s)
	projs := p.projects(s)
	cwds := p.cwds(s)

	labelW, stripAvail := launchColumns(box.W)
	stripX := x + labelW + 1

	row := func(idx int, label, hitKind string, glyphs []strip.Glyph, cursor int, summary string) {
		strip.Row{X: x, Y: y, W: iw, LabelW: labelW, StripW: stripAvail, Label: label, Summary: summary, HitKind: hitKind,
			Glyphs: glyphs, Cursor: cursor, Active: !p.editingPrompt && p.rowIdx == idx}.Draw(sc, pal)
	}

	// Row 0: Profile horizontal noun icons (no spaces), then a space and `+`
	pGlyphs, pSummary := buildProfileStrip(profs, p.profileID, p.offLimits, profIcon, profColName, pal)
	row(launchRowProfile, "Profile", "launch_profile", pGlyphs, p.profileCur, pSummary)
	y++

	// Row 1: Project horizontal noun icons (no spaces), then a space and `+`
	projIcon, projColName := styleFor(s, "project")
	projGlyphs, projSummary, selProjCol := buildProjectStrip(projs, p.projectID, projIcon, projColName, pal)
	row(launchRowProject, "Project", "launch_project", projGlyphs, p.projectCur, projSummary)
	y++

	// Row 2: Directory (cwd) horizontal noun icons (no spaces), then a space and `+`
	dirIcon, dirColName := styleFor(s, "dir")
	dirGlyphs, dirSummary := buildCwdStrip(cwds, p.cwd, dirIcon, dirColName, selProjCol, pal)
	row(launchRowCwd, "Directory", "launch_cwd", dirGlyphs, p.cwdCur, dirSummary)
	y++

	// Optional Row 3: Prompt text
	finalPrompt := p.FinalPrompt(s)
	if p.allowPromptEdit {
		most := max(1, min(maxInlineRows, box.Y+box.H-2-y-3)) // some of the details stay in view
		y += p.drawPromptRow(sc, s, x, y, iw, labelW, stripX, stripAvail, most, finalPrompt != "", pal)
	}

	// Details area below the strips — displays live details for whichever icon has cursor focus,
	// plus a persistent Prompt Preview section whenever a final prompt will be sent.
	footerY := box.Y + box.H - 2
	if y < footerY-1 {
		sc.DrawHLine(x, y, iw, pal.Border, pal.Surface)
		y++
		detailH := max(1, footerY-y)
		p.drawDetailsArea(sc, s, x, y, iw, detailH, profs, projs, cwds, profIcon, profColName, projIcon, projColName, dirIcon, dirColName, selProjCol, finalPrompt, pal)
	}

	// Footer
	foot, fg := "enter launch · h/l move icon · j/k switch row · + new · esc cancel", pal.Muted
	if p.editingPrompt {
		foot = "INSERT · enter save prompt · shift+enter newline · ctrl+s launch · esc back"
	} else if p.onAddSlot(profs, projs, cwds) {
		foot = "enter open create form · h/l move icon · j/k switch row · ctrl+s launch · esc cancel"
	} else if p.rowIdx == launchRowProject {
		foot = "enter launch · h/l project · x clear project · + new · esc cancel"
	}
	if p.errMsg != "" {
		foot, fg = p.errMsg, pal.Rose
	}
	sc.FillRect(render.Rect{X: x, Y: footerY, W: iw, H: 1}, ' ', fg, pal.Surface, 0)
	sc.DrawTruncated(x, footerY, iw, foot, fg, pal.Surface, 0)
}

// launchColumns is how wide the labels are in a box, and what stands next to them.
func launchColumns(boxW int) (label, value int) {
	iw := boxW - 4
	label = min(13, max(10, iw/5))
	return label, max(8, iw-label-1)
}

func promptWidth(valueW int) int { return max(valueW-2, 4) }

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

// drawPromptRow draws the prompt on one line, and on more while it is written, most at the most.
// It returns how many.
func (p *Launch) drawPromptRow(sc *render.Screen, s page.Snapshot, x, y, iw, labelW, valX, valW, most int, hasAutoPrompt bool, pal render.Palette) int {
	pills := composer.PillsFor(s)
	edW, rows := promptWidth(valW), 1
	var wrapped []composer.RichLine
	var curRow, curCol int
	if p.editingPrompt {
		wrapped, curRow, curCol = composer.WrapRichInput(p.promptBuf.String(), p.promptBuf.Cursor(), edW, pills)
		rows = max(1, min(most, len(wrapped)))
	}
	activeRow := p.rowIdx == launchRowPrompt
	rowBG := pal.Surface
	if activeRow {
		rowBG = pal.FocusBg
	}
	sc.FillRect(render.Rect{X: x - 1, Y: y, W: iw + 2, H: rows}, ' ', pal.Text, rowBG, 0)
	sc.AddHit(render.HitZone{
		Rect:  render.Rect{X: x - 1, Y: y, W: iw + 2, H: rows},
		Scope: "modal",
		Kind:  "launch_prompt",
		ID:    "prompt",
		Index: launchRowPrompt,
	})
	if activeRow {
		for row := range rows {
			sc.SetCell(x-1, y+row, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
		}
	}
	lblFG := pal.TextDim
	if activeRow {
		lblFG = pal.Text
	}
	sc.DrawTruncated(x+1, y, labelW-1, "Prompt", lblFG, rowBG, vt.AttrBold)

	if p.editingPrompt {
		sc.FillRect(render.Rect{X: valX, Y: y, W: valW, H: rows}, ' ', pal.Text, pal.Bg, 0)
		top := max(0, curRow-rows+1)
		for row := 0; row < rows && top+row < len(wrapped); row++ {
			composer.DrawRichLine(sc, valX+1, y+row, edW, wrapped[top+row], pal.Amber, pal.Bg, vt.AttrBold, pal)
		}
		sc.SetCursor(valX+1+min(curCol, max(edW-1, 0)), y+curRow-top, true)
		return rows
	}
	txt := strings.TrimSpace(p.promptBuf.String())
	if txt == "" {
		placeholder := "— (" + p.promptNeed() + " — enter/i to type)"
		if hasAutoPrompt {
			placeholder += " · auto-generated below"
		}
		sc.DrawTruncated(valX, y, valW, placeholder, pal.Muted, rowBG, vt.AttrItalic)
		return rows
	}
	composer.DrawCompactRichLine(sc, valX, y, valW, txt, pal.Text, pal.Muted, rowBG, 0, pal, pills)
	return rows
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
	pal render.Palette,
) {
	if h <= 0 {
		return
	}
	userPrompt := strings.TrimSpace(p.promptBuf.String())
	if p.rowIdx == launchRowPrompt {
		if finalPrompt == "" {
			desc := "Press Enter or i to type an initial prompt, or press ctrl+s to launch an interactive session."
			if p.promptRequired {
				desc = "Press Enter or i to type what to send."
			}
			drawAddDetails(sc, x, y, w, h, "Initial Prompt ("+p.promptNeed()+")", desc, pal)
			return
		}
		drawPromptPreview(sc, x, y, w, h, userPrompt, finalPrompt, pal)
		return
	}

	detailCap := h
	if finalPrompt != "" && h >= 5 {
		detailCap = max(2, h-3)
		if h >= 8 {
			detailCap = min(detailCap, max(6, h/2))
		}
	}

	var used int
	switch p.rowIdx {
	case launchRowProfile:
		if p.profileCur >= len(profs) {
			used = drawAddDetails(sc, x, y, w, detailCap, "+ New Agent Profile", "Press Enter to open the form and configure a new agent profile (harness, model, effort, permissions, extra args, icon, color).", pal)
		} else {
			rec := profs[p.profileCur]
			icon := string(render.DotGlyphRune(cmp.Or(rec.StringProp("icon"), profIcon)))
			col := pal.SemanticColor(cmp.Or(rec.StringProp("color"), profColName))
			badge := cmp.Or(rec.StringProp("harness"), "profile")
			badgeCol := col
			if p.offLimits[rec.ID] != "" {
				badge = "OFF-LIMITS"
				badgeCol = pal.Rose
			}
			rows := profileDetailRows(rec, s, p.offLimits[rec.ID], pal)
			used = drawDetailPanel(sc, x, y, w, detailCap, icon, rec.Title(), badge, badgeCol, rows, pal)
		}

	case launchRowProject:
		if p.projectCur >= len(projs) {
			used = drawAddDetails(sc, x, y, w, detailCap, "+ New Project", "Press Enter to open the form and configure a new project (title, icon, color, default cwd, theme, description).", pal)
		} else {
			rec := projs[p.projectCur]
			icon := string(render.DotGlyphRune(cmp.Or(rec.StringProp("icon"), projIcon)))
			col := pal.SemanticColor(cmp.Or(rec.StringProp("color"), projColName))
			status := cmp.Or(rec.StringProp("status"), "active")
			rows := projectDetailRows(rec, s, pal)
			used = drawDetailPanel(sc, x, y, w, detailCap, icon, rec.Title(), status, col, rows, pal)
		}

	case launchRowCwd:
		if p.cwdCur >= len(cwds) {
			desc := "Press Enter to configure a new working directory path."
			if p.projectID != "" {
				desc = "Press Enter to configure a new working directory path and add it to the selected project."
			}
			used = drawAddDetails(sc, x, y, w, detailCap, "+ Add Working Directory (cwd)", desc, pal)
		} else {
			cand := cwds[p.cwdCur]
			icon := string(render.DotGlyphRune(dirIcon))
			badge := "DIR"
			badgeCol := pal.SemanticColor(dirColName)
			if cand.InProject {
				badge = "PROJECT"
				badgeCol = selProjCol
			}
			if p.cwdCur == 0 && !cand.LastUsed.IsZero() {
				badge += " · RECENT"
			} else if cand.UseCount > 0 {
				badge += fmt.Sprintf(" · %d×", cand.UseCount)
			}
			rows := cwdDetailRows(cand, s, pal)
			used = drawDetailPanel(sc, x, y, w, detailCap, icon, cand.Title, badge, badgeCol, rows, pal)
		}
	}

	if finalPrompt != "" {
		if rem := h - used; rem >= 3 {
			sc.DrawHLine(x, y+used, w, pal.Border, pal.Surface)
			drawPromptPreview(sc, x, y+used+1, w, rem-1, userPrompt, finalPrompt, pal)
		}
	}
}

func drawPromptPreview(sc *render.Screen, x, y, w, h int, userPrompt, finalPrompt string, pal render.Palette) {
	if h <= 0 || w <= 0 {
		return
	}
	bodyW := max(8, w-2)
	lines := wrapPromptLines(finalPrompt, bodyW)

	cx := sc.DrawTruncated(x, y, max(8, w-18), "Prompt Preview", pal.Accent, pal.Surface, vt.AttrBold) + 1
	var badge string
	var badgeCol vt.Color
	switch {
	case userPrompt == "":
		badge, badgeCol = "AUTO-GENERATED", pal.Cyan
		if w < 44 {
			badge = "AUTO"
		}
	case finalPrompt != userPrompt:
		badge, badgeCol = "FINAL PROMPT", pal.Emerald
		if w < 44 {
			badge = "FINAL"
		}
	}
	if badge != "" && cx < x+w-2 {
		cx = sc.DrawBadge(cx, y, x+w, badge, pal.Bg, badgeCol, true) + 1
	}
	if len(lines) > 0 && cx < x+w-4 {
		unit := "lines"
		if len(lines) == 1 {
			unit = "line"
		}
		sc.DrawTruncated(cx, y, x+w-cx, fmt.Sprintf("(%d %s)", len(lines), unit), pal.Muted, pal.Surface, 0)
	}

	bodyH := h - 1
	if bodyH <= 0 {
		return
	}
	clipped := len(lines) > bodyH
	show := len(lines)
	if clipped {
		show = max(1, bodyH-1)
	}
	for i := 0; i < show && i < bodyH; i++ {
		ry := y + 1 + i
		sc.SetCell(x, ry, vt.Cell{Rune: '│', FG: pal.Border, BG: pal.Surface, Width: 1})
		sc.DrawTruncated(x+2, ry, bodyW, lines[i], pal.Text, pal.Surface, 0)
	}
	if clipped && bodyH > 1 {
		ry := y + h - 1
		more := len(lines) - show
		unit := "lines"
		if more == 1 {
			unit = "line"
		}
		sc.SetCell(x, ry, vt.Cell{Rune: '│', FG: pal.Border, BG: pal.Surface, Width: 1})
		sc.DrawTruncated(x+2, ry, bodyW, fmt.Sprintf("… (+%d more %s)", more, unit), pal.Muted, pal.Surface, vt.AttrItalic)
	}
}

func wrapPromptLines(text string, width int) []string {
	if width < 8 {
		width = 8
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" {
		return nil
	}
	var out []string
	for _, raw := range strings.Split(text, "\n") {
		if strings.TrimSpace(raw) == "" {
			out = append(out, "")
			continue
		}
		trimmed := strings.TrimLeft(raw, " \t")
		indent := strings.ReplaceAll(raw[:len(raw)-len(trimmed)], "\t", "  ")
		if len(indent) > width/3 {
			indent = indent[:width/3]
		}
		innerW := max(8, width-len(indent))
		for _, seg := range render.Wrap(trimmed, innerW) {
			out = append(out, indent+seg)
		}
	}
	return out
}

func drawAddDetails(sc *render.Screen, x, y, w, h int, heading, desc string, pal render.Palette) int {
	if h <= 0 {
		return 0
	}
	sc.DrawTruncated(x, y, w, heading, pal.Emerald, pal.Surface, vt.AttrBold)
	if h <= 1 {
		return 1
	}
	lines := render.Wrap(desc, w)
	drawn := 1
	for i := 0; i < len(lines) && i+1 < h; i++ {
		sc.DrawTruncated(x, y+1+i, w, lines[i], pal.TextDim, pal.Surface, 0)
		drawn++
	}
	return drawn
}

func drawDetailPanel(sc *render.Screen, x, y, w, h int, icon, title, badge string, badgeCol vt.Color, rows []detailKV, pal render.Palette) int {
	if h <= 0 {
		return 0
	}
	cx := sc.DrawText(x, y, 2, icon+" ", badgeCol, pal.Surface, vt.AttrBold)
	titleW := max(6, w-len([]rune(badge))-6)
	cx = sc.DrawTruncated(cx, y, titleW, title, pal.Text, pal.Surface, vt.AttrBold) + 1
	if badge != "" && cx < x+w-2 {
		sc.DrawBadge(cx, y, x+w, badge, pal.Bg, badgeCol, true)
	}
	keyW := min(14, max(10, w/4))
	valX := x + keyW + 1
	valW := max(8, x+w-valX)
	drawn := 1
	for i, kv := range rows {
		ry := y + 1 + i
		if ry >= y+h {
			break
		}
		sc.DrawTruncated(x, ry, keyW, kv.key, pal.Muted, pal.Surface, vt.AttrBold)
		fg := kv.col
		if fg.IsDefault() {
			fg = pal.Text
		}
		sc.DrawTruncated(valX, ry, valW, kv.val, fg, pal.Surface, 0)
		drawn++
	}
	return drawn
}

func profileDetailRows(rec domain.Record, s page.Snapshot, offLimitReason string, pal render.Palette) []detailKV {
	var rows []detailKV
	if offLimitReason != "" {
		rows = append(rows, detailKV{key: "Warning", val: offLimitReason, col: pal.Rose})
	}
	add := func(key, val string, col vt.Color) {
		if val = strings.TrimSpace(val); val != "" {
			rows = append(rows, detailKV{key: key, val: val, col: col})
		}
	}
	if h := strings.TrimSpace(rec.StringProp("harness")); h != "" {
		add("Harness", refLabel(s, "harness", h), pal.Cyan)
	}
	add("Model", rec.StringProp("model"), pal.Text)
	add("Effort", rec.StringProp("effort"), pal.Amber)
	add("Permissions", rec.StringProp("permissionMode"), pal.Emerald)
	add("Extra args", rec.StringProp("extraArgs"), pal.TextDim)
	add("Default cwd", shortenHomePath(strings.TrimSpace(rec.StringProp("cwd"))), pal.TextDim)
	// Include any extra user-defined properties on the profile (Complete Transparency).
	known := map[string]bool{
		"title": true, "harness": true, "model": true, "effort": true,
		"permissionMode": true, "extraArgs": true, "cwd": true,
		"icon": true, "color": true, "tags": true, "archived": true,
	}
	var extras []string
	for k := range rec.Props {
		if !known[k] {
			extras = append(extras, k)
		}
	}
	sort.Strings(extras)
	for _, k := range extras {
		add(domain.HumanName(k), Summary(rec.Props[k]), pal.TextDim)
	}
	return rows
}

func projectDetailRows(rec domain.Record, s page.Snapshot, pal render.Palette) []detailKV {
	var rows []detailKV
	if cwd := strings.TrimSpace(rec.StringProp("cwd")); cwd != "" {
		rows = append(rows, detailKV{key: "Default cwd", val: shortenHomePath(cwd), col: pal.Cyan})
	}
	if dirs := domain.Strings(rec.Props["dirs"]); len(dirs) > 0 {
		short := make([]string, 0, min(3, len(dirs)))
		for i := 0; i < len(dirs) && i < 3; i++ {
			short = append(short, shortenHomePath(dirs[i]))
		}
		val := fmt.Sprintf("%d dir(s): %s", len(dirs), strings.Join(short, ", "))
		if len(dirs) > 3 {
			val += fmt.Sprintf(" (+%d more)", len(dirs)-3)
		}
		rows = append(rows, detailKV{key: "Directories", val: val, col: pal.Text})
	}
	if th := strings.TrimSpace(rec.StringProp("themeId")); th != "" {
		rows = append(rows, detailKV{key: "Theme", val: refLabel(s, "theme", th), col: pal.Violet})
	}
	if desc := strings.TrimSpace(rec.StringProp("description")); desc != "" {
		rows = append(rows, detailKV{key: "Description", val: desc, col: pal.TextDim})
	}
	if len(rows) == 0 {
		rows = append(rows, detailKV{key: "Status", val: cmp.Or(rec.StringProp("status"), "active"), col: pal.Emerald})
	}
	return rows
}

func cwdDetailRows(cand domain.CwdCandidate, s page.Snapshot, pal render.Palette) []detailKV {
	rows := []detailKV{
		{key: "Path", val: shortenHomePath(cand.Path), col: pal.Text},
	}
	if len(cand.ProjectIDs) > 0 {
		names := make([]string, 0, len(cand.ProjectIDs))
		for _, pid := range cand.ProjectIDs {
			names = append(names, refLabel(s, "project", pid))
		}
		col := pal.Cyan
		if !cand.InProject {
			col = pal.TextDim
		}
		rows = append(rows, detailKV{key: "Project", val: strings.Join(names, ", "), col: col})
	}
	var usageParts []string
	if cand.UseCount > 0 {
		word := "runs"
		if cand.UseCount == 1 {
			word = "run"
		}
		usageParts = append(usageParts, fmt.Sprintf("%d %s", cand.UseCount, word))
	}
	if !cand.LastUsed.IsZero() {
		now := time.Now()
		if s != nil {
			now = s.Now()
		}
		usageParts = append(usageParts, "last used "+formatRelativeAge(now, cand.LastUsed))
	}
	if cand.IsProjectDefault {
		usageParts = append(usageParts, "project default")
	}
	if len(usageParts) > 0 {
		rows = append(rows, detailKV{key: "Usage", val: strings.Join(usageParts, " · "), col: pal.Amber})
	}
	if cand.Description != "" {
		rows = append(rows, detailKV{key: "Description", val: cand.Description, col: pal.TextDim})
	}
	return rows
}

func buildProfileStrip(profs []domain.Record, selectedID string, offLimits map[string]string, nounIcon, nounCol string, pal render.Palette) ([]strip.Glyph, string) {
	out, summary, _ := buildProjectStrip(profs, selectedID, nounIcon, nounCol, pal)
	for i := range out {
		if offLimits[profs[i].ID] != "" {
			out[i].Color = pal.Rose
		}
	}
	return out, summary
}

func buildProjectStrip(projs []domain.Record, selectedID, nounIcon, nounCol string, pal render.Palette) ([]strip.Glyph, string, vt.Color) {
	out, summary, selCol := make([]strip.Glyph, len(projs)), "(none)", pal.SemanticColor(nounCol)
	for i, rec := range projs {
		g := strip.Glyph{
			ID: rec.ID, Rune: render.DotGlyphRune(cmp.Or(rec.StringProp("icon"), nounIcon)),
			Color: pal.SemanticColor(cmp.Or(rec.StringProp("color"), nounCol)), Selected: rec.ID == selectedID,
		}
		if g.Selected {
			summary, selCol = rec.Title(), g.Color
		}
		out[i] = g
	}
	return out, summary, selCol
}

func buildCwdStrip(cwds []domain.CwdCandidate, selectedPath, nounIcon, nounCol string, projCol vt.Color, pal render.Palette) ([]strip.Glyph, string) {
	out := make([]strip.Glyph, len(cwds))
	summary := "(none)"
	if selectedPath != "" {
		summary = shortenHomePath(selectedPath)
	}
	dirCol := pal.SemanticColor(nounCol)
	if !projCol.IsDefault() {
		dirCol = projCol
	}
	glyph := render.DotGlyphRune(nounIcon)
	for i, c := range cwds {
		col := pal.Muted
		if c.InProject {
			col = dirCol
		}
		sel := c.Path == selectedPath
		if sel {
			summary = shortenHomePath(c.Path)
		}
		out[i] = strip.Glyph{
			ID:       c.Path,
			Rune:     glyph,
			Color:    col,
			Selected: sel,
		}
	}
	return out, summary
}

func shortenHomePath(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if strings.HasPrefix(p, home+"/") {
		return "~" + p[len(home):]
	}
	return p
}

func formatRelativeAge(now, then time.Time) string {
	if then.IsZero() {
		return ""
	}
	d := now.Sub(then)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
