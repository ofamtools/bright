package app

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/sectionhead"
)

type actionScopeHeader struct {
	scope    keymap.Scope
	title    string
	subtitle string
	cue      string
	count    int
	tone     string
}

type actionDisplayRow struct {
	isHeader bool
	entryIdx int
	header   actionScopeHeader
}

type actionPlacedRow struct {
	row    actionDisplayRow
	header sectionhead.Header
	startY int
	height int
}

func (a *App) actionsShowScopes(curOverlay overlayKind) bool {
	return a.ui.settingBool("ui.actions_group_by_scope", true) &&
		(curOverlay == overlayActions || a.ui.settingBool("ui.palette_contextual", false))
}

func relatedScopeSubtitle(run []overlayActionItem) string {
	seen := make(map[string]bool, len(run))
	var nouns []string
	for _, e := range run {
		noun := strings.TrimSpace(e.spec.Noun)
		if noun == "" {
			noun = keymap.ActionPrefix(e.spec.ID)
		}
		if noun != "" && !seen[noun] {
			seen[noun] = true
			nouns = append(nouns, noun)
		}
	}
	if len(nouns) == 0 {
		return "parent records"
	}
	return strings.Join(nouns, " · ")
}

func actionScopeMeta(scope keymap.Scope, run []overlayActionItem, facts domain.Facts, recHdr recordScopeHeader) actionScopeHeader {
	count := len(run)
	switch scope {
	case keymap.ScopeNoun:
		return actionScopeHeader{
			scope:    scope,
			title:    cmp.Or(recHdr.line1, "Focused Record"),
			subtitle: recHdr.line2,
			cue:      "THIS RECORD",
			count:    count,
			tone:     cmp.Or(recHdr.tone, "amber"),
		}
	case keymap.ScopeRelated:
		return actionScopeHeader{
			scope:    scope,
			title:    "Related",
			subtitle: relatedScopeSubtitle(run),
			cue:      "RELATED",
			count:    count,
			tone:     "violet",
		}
	case keymap.ScopePage:
		return actionScopeHeader{
			scope:    scope,
			title:    cmp.Or(titleWords(facts.Page), "This Page"),
			subtitle: facts.Page,
			cue:      "THIS PAGE",
			count:    count,
			tone:     "blue",
		}
	case keymap.ScopeGlobal:
		return actionScopeHeader{
			scope:    scope,
			title:    "Global",
			subtitle: "anywhere",
			cue:      "GLOBAL",
			count:    count,
			tone:     "emerald",
		}
	default:
		return actionScopeHeader{
			scope:    scope,
			title:    "Other",
			subtitle: "catalog",
			cue:      "OTHER",
			count:    count,
			tone:     "muted",
		}
	}
}

func buildActionDisplayRows(entries []overlayActionItem, cur int, facts domain.Facts, recHdr recordScopeHeader) ([]actionDisplayRow, int) {
	if len(entries) == 0 {
		return nil, 0
	}
	rows := make([]actionDisplayRow, 0, len(entries)+5)
	curRow := 0
	for i := 0; i < len(entries); {
		j := i + 1
		for j < len(entries) && entries[j].scope == entries[i].scope {
			j++
		}
		rows = append(rows, actionDisplayRow{
			isHeader: true,
			entryIdx: i,
			header:   actionScopeMeta(entries[i].scope, entries[i:j], facts, recHdr),
		})
		for k := i; k < j; k++ {
			if k == cur {
				curRow = len(rows)
			}
			rows = append(rows, actionDisplayRow{entryIdx: k})
		}
		i = j
	}
	return rows, curRow
}

func actionScopeSectionHeader(hdr actionScopeHeader, variant sectionhead.Variant, pal render.Palette) sectionhead.Header {
	return sectionhead.Header{
		Glyph:        "▸",
		Title:        hdr.title,
		Subtitle:     hdr.subtitle,
		Right:        fmt.Sprintf("%s · %d", hdr.cue, hdr.count),
		Variant:      variant,
		Tone:         hdr.tone,
		SubtitleTone: "muted",
		RightTone:    "muted",
		BG:           pal.Surface,
	}
}

func layoutActionDisplayRows(rows []actionDisplayRow, variant sectionhead.Variant, pal render.Palette) ([]actionPlacedRow, int) {
	placed := make([]actionPlacedRow, len(rows))
	y := 0
	for i, row := range rows {
		h := 1
		var hdr sectionhead.Header
		if row.isHeader {
			hdr = actionScopeSectionHeader(row.header, variant, pal)
			h = sectionhead.Height(hdr)
		}
		placed[i] = actionPlacedRow{row: row, header: hdr, startY: y, height: h}
		y += h
	}
	return placed, y
}

func (a *App) settleActionsGroupedScroll(placed []actionPlacedRow, curRow, totalLines, maxRows int) int {
	if len(placed) == 0 || maxRows <= 0 {
		a.ui.scrollOverlay(0)
		return 0
	}
	hasHdr, hdrTop := false, 0
	if curRow > 0 && placed[curRow-1].row.isHeader {
		hasHdr = true
		hdrTop = placed[curRow-1].startY
	}
	return a.settleOverlaySectionScroll(placed[curRow].startY, hdrTop, hasHdr, totalLines, maxRows)
}

func (a *App) drawActionRow(entry overlayActionItem, rowX, rowW, y int, bg vt.Color, keysFirst, compactKey bool, match domain.FilterMatcher, pal render.Palette) {
	sp := entry.spec
	keyW := 12
	if compactKey {
		keyW = 10
	}
	idW := min(26, max(16, rowW/4))
	if rowW < keyW+idW+10 {
		keyW = min(keyW, max(6, rowW/4))
		idW = min(idW, max(8, rowW/3))
	}
	titleW := max(1, rowW-idW-keyW-2)
	if keysFirst {
		a.screen.DrawTruncated(rowX, y, keyW-1, entry.key, pal.Amber, bg, vt.AttrBold)
		a.chrome.drawFound(rowX+keyW, y, titleW, sp.Title, pal.Text, bg, 0, match, pal)
		a.chrome.drawFound(rowX+rowW-idW, y, idW, sp.ID, pal.Muted, bg, 0, match, pal)
	} else {
		a.chrome.drawFound(rowX, y, idW, sp.ID, pal.Cyan, bg, vt.AttrBold, match, pal)
		a.chrome.drawFound(rowX+idW+1, y, titleW, sp.Title, pal.Text, bg, 0, match, pal)
		a.screen.DrawTruncated(rowX+rowW-keyW, y, keyW, entry.key, pal.Amber, bg, 0)
	}
}

func (a *App) drawActionsGroupedRows(frame *ModalFrame, entries []overlayActionItem, cur, maxRows int, facts domain.Facts, recHdr recordScopeHeader, keysFirst bool, match domain.FilterMatcher, pal render.Palette) {
	rows, curRow := buildActionDisplayRows(entries, cur, facts, recHdr)
	if len(rows) == 0 || maxRows <= 0 {
		a.ui.scrollOverlay(0)
		return
	}
	placed, totalLines := layoutActionDisplayRows(rows, a.ui.sectionHeaderVariant(), pal)
	startLine := a.settleActionsGroupedScroll(placed, curRow, totalLines, maxRows)
	x, iw := frame.innerX(), frame.innerW()
	rowX, rowW := x+2, max(1, iw-4)
	y, rendered := frame.cursorY(), 0
	for _, p := range placed {
		if rendered >= maxRows {
			break
		}
		if p.startY+p.height <= startLine {
			continue
		}
		rem := maxRows - rendered
		if p.row.isHeader {
			skip := max(0, startLine-p.startY)
			n := a.drawSectionHeaderClipped(x, iw, y, rem, skip, p.header, pal)
			y += n
			rendered += n
			continue
		}
		bg := frame.drawRowBG(y, p.row.entryIdx == cur)
		a.drawActionRow(entries[p.row.entryIdx], rowX, rowW, y, bg, keysFirst, true, match, pal)
		y++
		rendered++
	}
	frame.drawScrollBadge(startLine, rendered, totalLines)
}

func (a *App) actionsMotionTarget(facts domain.Facts, boxH int) motionTarget {
	idx := a.ui.overlayCursor()
	entries := a.overlayActionItems(facts)
	n := len(entries)
	maxRows := overlayVisibleRows(boxH, n, 4)
	if n == 0 {
		return motionTarget{index: idx, size: 0, rows: max(1, maxRows), cols: 1}
	}
	cur := clampIdx(*idx, n)
	rows, curRow := buildActionDisplayRows(entries, cur, facts, recordScopeHeader{})
	placed, totalLines := layoutActionDisplayRows(rows, a.ui.sectionHeaderVariant(), render.Palette{})
	startLine := a.settleActionsGroupedScroll(placed, curRow, totalLines, maxRows)
	endLine := startLine + maxRows
	vTop, vBot := cur, cur
	found := false
	for _, p := range placed {
		if p.row.isHeader {
			continue
		}
		if p.startY >= startLine && p.startY < endLine {
			if !found {
				vTop = p.row.entryIdx
				found = true
			}
			vBot = p.row.entryIdx
		}
	}
	return motionTarget{
		index: idx, size: n, rows: max(1, maxRows), cols: 1,
		viewTop: vTop, viewBottom: vBot, hasViewport: true,
	}
}
