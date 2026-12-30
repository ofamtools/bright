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
	"ofam.dev/mabuchii/internal/page/form/strip"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func drawCardTitle(sc *render.Screen, r render.Rect, title string, fg, bg vt.Color) {
	if r.W < 6 || title == "" {
		return
	}
	sc.DrawTruncated(r.X+2, r.Y, r.W-4, " "+title+" ", fg, bg, vt.AttrBold)
}

func drawCardRightTag(sc *render.Screen, r render.Rect, tag string, fg, bg vt.Color) {
	if r.W < 18 || tag == "" {
		return
	}
	txt := " " + tag + " "
	tw := render.StringWidth(txt)
	if tw >= r.W/2 {
		return
	}
	sc.DrawTruncated(r.X+r.W-2-tw, r.Y, tw, txt, fg, bg, vt.AttrBold)
}

func drawSessionPills(sc *render.Screen, x, y, w int, sum launchSummary, pal render.Palette) {
	if w < 12 {
		return
	}
	maxX, cx := x+w, x
	drawItem := func(icon, name string, col vt.Color, maxLabel int) {
		if cx >= maxX-4 {
			return
		}
		label := render.Truncate(cmp.Or(strings.TrimSpace(name), "(none)"), maxLabel)
		pillText := icon + " " + label
		if label == "(none)" {
			cx = sc.DrawBadge(cx, y, maxX, pillText, pal.Muted, pal.Surface, false) + 1
			return
		}
		cx = sc.DrawBadge(cx, y, maxX, pillText, pal.Bg, col, true) + 1
	}
	slot := max(10, (w-8)/3)
	drawItem(sum.profIcon, sum.profName, sum.profCol, slot)
	drawItem(sum.projIcon, sum.projName, sum.projCol, slot)
	drawItem(sum.dirIcon, sum.dirName, sum.dirCol, max(12, maxX-cx-4))
}

func drawMessageCard(sc *render.Screen, r render.Rect, sectionTitle, heading, desc string, sum *launchSummary, pal render.Palette) {
	if r.H < 3 || r.W < 8 {
		if r.H > 0 && r.W > 0 {
			sc.DrawTruncated(r.X, r.Y, r.W, heading, pal.Emerald, pal.Surface, vt.AttrBold)
		}
		return
	}
	sc.DrawBox(r, pal.Border, pal.SurfaceHi, true)
	drawCardTitle(sc, r, sectionTitle, pal.Emerald, pal.SurfaceHi)
	ix, iy, iw, ih := r.X+2, r.Y+1, r.W-4, r.H-2
	if ih <= 0 {
		return
	}
	sc.DrawTruncated(ix, iy, iw, heading, pal.Emerald, pal.SurfaceHi, vt.AttrBold)
	row := 1
	if ih >= 5 {
		sc.DrawHLine(ix, iy+1, iw, pal.Border, pal.SurfaceHi)
		row = 2
	}
	for _, line := range render.Wrap(desc, iw) {
		if row >= ih {
			break
		}
		sc.DrawTruncated(ix, iy+row, iw, line, pal.TextDim, pal.SurfaceHi, 0)
		row++
	}
	if sum != nil && ih-row >= 2 {
		divY := iy + ih - 2
		sc.DrawHLine(ix, divY, iw, pal.Border, pal.SurfaceHi)
		drawSessionPills(sc, ix, divY+1, iw, *sum, pal)
	}
}

func pluralize(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func drawPromptPreviewCard(sc *render.Screen, r render.Rect, userPrompt, finalPrompt string, sum *launchSummary, pal render.Palette) {
	if r.H <= 0 || r.W <= 0 {
		return
	}
	if r.H < 3 || r.W < 10 {
		sc.DrawTruncated(r.X, r.Y, r.W, "Prompt Preview: "+finalPrompt, pal.Text, pal.Surface, 0)
		return
	}
	sc.DrawBox(r, pal.Border, pal.SurfaceHi, true)
	ix, iy, iw, ih := r.X+2, r.Y+1, max(8, r.W-4), r.H-2
	lines := wrapPromptLines(finalPrompt, max(8, iw-2))

	drawCardTitle(sc, r, "Prompt Preview", pal.Accent, pal.SurfaceHi)
	if len(lines) > 0 {
		drawCardRightTag(sc, r, fmt.Sprintf("%d %s", len(lines), pluralize(len(lines), "line", "lines")), pal.Muted, pal.SurfaceHi)
	}
	if ih <= 0 {
		return
	}

	badge, badgeCol := "PROMPT", pal.Emerald
	switch {
	case userPrompt == "":
		badge, badgeCol = "AUTO-GENERATED", pal.Cyan
		if iw < 30 {
			badge = "AUTO"
		}
	case finalPrompt != userPrompt:
		badge, badgeCol = "FINAL PROMPT", pal.Emerald
		if iw < 30 {
			badge = "FINAL"
		}
	}
	hx := sc.DrawBadge(ix, iy, ix+iw, badge, pal.Bg, badgeCol, true) + 1
	if sum != nil && hx < ix+iw-14 {
		drawSessionPills(sc, hx, iy, ix+iw-hx, *sum, pal)
	}
	bodyTop, bodyH := iy+1, ih-1
	if bodyH >= 3 {
		sc.DrawHLine(ix, bodyTop, iw, pal.Border, pal.SurfaceHi)
		bodyTop, bodyH = bodyTop+1, bodyH-1
	}
	if bodyH <= 0 {
		return
	}

	clipped := len(lines) > bodyH
	show := len(lines)
	if clipped {
		show = max(1, bodyH-1)
	}
	textW := max(8, iw-2)
	for i := 0; i < show && i < bodyH; i++ {
		sc.SetCell(ix, bodyTop+i, vt.Cell{Rune: '│', FG: badgeCol, BG: pal.SurfaceHi, Width: 1})
		sc.DrawTruncated(ix+2, bodyTop+i, textW, lines[i], pal.Text, pal.SurfaceHi, 0)
	}
	if clipped && bodyH > 1 {
		ry, more := bodyTop+bodyH-1, len(lines)-show
		sc.SetCell(ix, ry, vt.Cell{Rune: '│', FG: pal.Border, BG: pal.SurfaceHi, Width: 1})
		sc.DrawTruncated(ix+2, ry, textW, fmt.Sprintf("… (+%d more %s)", more, pluralize(more, "line", "lines")), pal.Muted, pal.SurfaceHi, vt.AttrItalic)
	}
}

func drawInspectorCard(sc *render.Screen, r render.Rect, sectionTitle, icon, title, badge string, badgeCol vt.Color, rows []detailKV, sum *launchSummary, pal render.Palette) {
	if r.H < 3 || r.W < 10 {
		if r.H > 0 && r.W > 0 {
			sc.DrawTruncated(r.X, r.Y, r.W, icon+" "+title, pal.Text, pal.Surface, vt.AttrBold)
		}
		return
	}
	sc.DrawBox(r, pal.Border, pal.SurfaceHi, true)
	drawCardTitle(sc, r, sectionTitle, pal.Accent, pal.SurfaceHi)

	ix, iy, iw, ih := r.X+2, r.Y+1, r.W-4, r.H-2
	if ih <= 0 {
		return
	}
	cx := sc.DrawTruncated(ix, iy, 2, icon, badgeCol, pal.SurfaceHi, vt.AttrBold)
	badgeReserve := 0
	if badge != "" {
		badgeReserve = render.StringWidth(badge) + 4
	}
	cx = sc.DrawTruncated(cx+1, iy, max(6, iw-badgeReserve-3), title, pal.Text, pal.SurfaceHi, vt.AttrBold) + 1
	if badge != "" && cx < ix+iw-2 {
		sc.DrawBadge(cx, iy, ix+iw, badge, pal.Bg, badgeCol, true)
	}

	curY := iy + 1
	if ih >= 5 {
		sc.DrawHLine(ix, curY, iw, pal.Border, pal.SurfaceHi)
		curY++
	}
	endY := iy + ih
	showSummary := sum != nil && (endY-curY) >= len(rows)+2 && (endY-curY) >= 4
	if showSummary {
		endY -= 2
	}
	availRows := max(0, endY-curY)

	if iw >= 64 && len(rows) >= 4 && availRows >= 2 {
		colW := (iw - 3) / 2
		mid := min(availRows, (len(rows)+1)/2)
		drawKVColumn(sc, ix, curY, colW, availRows, rows[:min(mid, len(rows))], pal)
		if mid < len(rows) {
			sc.DrawVLine(ix+colW+1, curY, min(availRows, len(rows)-mid), pal.Border, pal.SurfaceHi)
			drawKVColumn(sc, ix+colW+3, curY, iw-colW-3, availRows, rows[mid:], pal)
		}
	} else {
		drawKVColumn(sc, ix, curY, iw, availRows, rows, pal)
	}
	if showSummary {
		sc.DrawHLine(ix, endY, iw, pal.Border, pal.SurfaceHi)
		drawSessionPills(sc, ix, endY+1, iw, *sum, pal)
	}
}

func drawKVColumn(sc *render.Screen, x, y, w, maxRows int, rows []detailKV, pal render.Palette) {
	if w < 10 || maxRows <= 0 {
		return
	}
	keyW := min(13, max(9, w/3))
	valX, valW := x+keyW+1, max(6, w-keyW-1)
	for i, kv := range rows {
		if i >= maxRows {
			break
		}
		sc.DrawTruncated(x, y+i, keyW, kv.key, pal.Muted, pal.SurfaceHi, vt.AttrBold)
		fg := kv.col
		if fg.IsDefault() {
			fg = pal.Text
		}
		sc.DrawTruncated(valX, y+i, valW, kv.val, fg, pal.SurfaceHi, 0)
	}
}

func wrapPromptLines(text string, width int) []string {
	width = max(8, width)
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
		for _, seg := range render.Wrap(trimmed, max(8, width-len(indent))) {
			out = append(out, indent+seg)
		}
	}
	return out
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
	rows := []detailKV{{key: "Path", val: shortenHomePath(cand.Path), col: pal.Text}}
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
		usageParts = append(usageParts, fmt.Sprintf("%d %s", cand.UseCount, pluralize(cand.UseCount, "run", "runs")))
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
	out, summary := make([]strip.Glyph, len(cwds)), "(none)"
	if selectedPath != "" {
		summary = shortenHomePath(selectedPath)
	}
	dirCol, glyph := pal.SemanticColor(nounCol), render.DotGlyphRune(nounIcon)
	if !projCol.IsDefault() {
		dirCol = projCol
	}
	for i, c := range cwds {
		col, sel := pal.Muted, c.Path == selectedPath
		if c.InProject {
			col = dirCol
		}
		if sel {
			summary = shortenHomePath(c.Path)
		}
		out[i] = strip.Glyph{ID: c.Path, Rune: glyph, Color: col, Selected: sel}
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
	if rest, ok := strings.CutPrefix(p, home+"/"); ok {
		return "~/" + rest
	}
	return p
}

func formatRelativeAge(now, then time.Time) string {
	if then.IsZero() {
		return ""
	}
	d := max(0, now.Sub(then))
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
