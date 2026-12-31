package app

import (
	"cmp"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/sectionhead"
)

// helpModeRing orders mode groups in exact ContextChain precedence order:
// focused live/dot -> active noun minor modes -> sub-page minor modes ->
// page minor mode -> trait minor modes -> active major mode -> global -> other major modes.
type helpModeRing uint8

const (
	helpRingFocused helpModeRing = iota
	helpRingNoun
	helpRingSubPage
	helpRingPage
	helpRingTrait
	helpRingMajor
	helpRingGlobal
	helpRingOther
)

type helpModeHeader struct {
	modeID      string
	title       string
	ringCue     string
	recordLabel string
	count       int
	tone        string
}

type helpDisplayRow struct {
	isHeader bool
	entryIdx int
	header   helpModeHeader
}

type helpPlacedRow struct {
	row    helpDisplayRow
	header sectionhead.Header
	startY int
	height int
}

type helpModeGroupKey struct {
	ring helpModeRing
	mode string
}

type helpModeGroup struct {
	key  helpModeGroupKey
	rows []helpBindingItem
}

func classifyHelpBinding(b keymap.Binding, baseFacts domain.Facts, other bool) (helpModeRing, string, keymap.Scope) {
	major := cmp.Or(strings.TrimSpace(baseFacts.MajorMode), "normal")
	mode := strings.TrimSpace(b.Mode)
	if mode == "" {
		mode = major
	}
	if other {
		return helpRingOther, mode, keymap.ScopeOther
	}
	sc := keymap.BindingScope(b)
	switch {
	case mode == "minor.pane.live":
		return helpRingFocused, mode, keymap.ScopeNoun
	case keymap.IsSubPageMinorMode(mode):
		return helpRingSubPage, mode, keymap.ScopePage
	case keymap.IsPageMinorMode(mode):
		return helpRingPage, mode, keymap.ScopePage
	case keymap.IsTraitMinorMode(mode):
		return helpRingTrait, mode, keymap.ScopePage
	case strings.HasPrefix(mode, "minor."):
		return helpRingNoun, mode, keymap.ScopeNoun
	case sc == keymap.ScopeNoun:
		return helpRingFocused, "dot", keymap.ScopeNoun
	case sc == keymap.ScopePage:
		if baseFacts.Page != "" {
			return helpRingPage, "minor.page." + baseFacts.Page, keymap.ScopePage
		}
		return helpRingPage, mode, keymap.ScopePage
	case mode == "global":
		return helpRingGlobal, "global", keymap.ScopeGlobal
	case mode == major:
		return helpRingMajor, mode, keymap.ScopeGlobal
	default:
		return helpRingOther, mode, keymap.ScopeOther
	}
}

func (a *App) modePriorities() map[string]int {
	modes := a.ui.listOf("mode")
	out := make(map[string]int, len(modes))
	for _, m := range modes {
		out[m.ID] = m.IntProp("priority")
	}
	return out
}

func groupHelpEntriesByMode(items []helpBindingItem, activeMinors []string, priorities map[string]int) []helpBindingItem {
	minorRank := make(map[string]int, len(activeMinors))
	for i, m := range activeMinors {
		if _, ok := minorRank[m]; !ok {
			minorRank[m] = i
		}
	}

	byKey := make(map[helpModeGroupKey]int)
	var groups []helpModeGroup
	for _, it := range items {
		k := helpModeGroupKey{ring: it.ring, mode: it.mode}
		idx, ok := byKey[k]
		if !ok {
			idx = len(groups)
			byKey[k] = idx
			groups = append(groups, helpModeGroup{key: k})
		}
		groups[idx].rows = append(groups[idx].rows, it)
	}

	sort.SliceStable(groups, func(i, j int) bool {
		gi, gj := groups[i].key, groups[j].key
		if gi.ring != gj.ring {
			return gi.ring < gj.ring
		}
		ri, oki := minorRank[gi.mode]
		rj, okj := minorRank[gj.mode]
		if oki != okj {
			return oki
		}
		if oki && ri != rj {
			return ri < rj
		}
		if pi, pj := priorities[gi.mode], priorities[gj.mode]; pi != pj {
			return pi > pj
		}
		return gi.mode < gj.mode
	})

	out := make([]helpBindingItem, 0, len(items))
	for i := range groups {
		sortHelpGroup(groups[i].rows, false)
		out = append(out, groups[i].rows...)
	}
	return out
}

func (a *App) helpModeTitle(modeID string) string {
	for _, m := range a.ui.listOf("mode") {
		if m.ID == modeID {
			if title := strings.TrimSpace(m.StringProp("title")); title != "" {
				return title
			}
		}
	}
	return formatHelpModeTitle(modeID)
}

func formatHelpModeTitle(modeID string) string {
	switch modeID {
	case "", "normal":
		return "Normal Mode"
	case "global":
		return "Global"
	case "insert":
		return "Insert Mode"
	case "picker":
		return "Picker Mode"
	case "terminal":
		return "Terminal Mode"
	case "search":
		return "Search Mode"
	case "dot":
		return "Focused Dot"
	}
	if rest, ok := strings.CutPrefix(modeID, "minor.trait."); ok {
		return titleWords(rest) + " Trait Mode"
	}
	if rest, ok := strings.CutPrefix(modeID, "minor.page."); ok {
		if pg, reg, hasSub := strings.Cut(rest, "."); hasSub {
			return titleWords(pg) + " " + titleWords(reg) + " Mode"
		}
		return titleWords(rest) + " Page Mode"
	}
	if rest, ok := strings.CutPrefix(modeID, "minor."); ok {
		return titleWords(rest) + " Mode"
	}
	return titleWords(modeID) + " Mode"
}

func titleWords(raw string) string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '_' || r == '-' || r == '.' || unicode.IsSpace(r)
	})
	for i, p := range parts {
		if p == "" {
			continue
		}
		runes := []rune(p)
		runes[0] = unicode.ToUpper(runes[0])
		parts[i] = string(runes)
	}
	return strings.Join(parts, " ")
}

func (u *uiState) sectionHeaderVariant() sectionhead.Variant {
	return sectionhead.ParseVariant(u.settingString(domain.SectionHeaderStyleSetting, string(sectionhead.VariantRoomy)))
}

func helpRingStyle(ring helpModeRing) (cue, tone string) {
	switch ring {
	case helpRingFocused:
		return "THIS RECORD", "amber"
	case helpRingNoun:
		return "THIS RECORD", "cyan"
	case helpRingSubPage:
		return "SUB-PAGE", "violet"
	case helpRingPage:
		return "THIS PAGE", "blue"
	case helpRingTrait:
		return "TRAIT", "emerald"
	case helpRingMajor:
		return "MAJOR", "cyan"
	case helpRingGlobal:
		return "GLOBAL", "blue"
	default:
		return "OTHER", "muted"
	}
}

func (a *App) buildHelpDisplayRows(entries []helpBindingItem, cur int, recHdr recordScopeHeader) ([]helpDisplayRow, int) {
	if len(entries) == 0 {
		return nil, 0
	}
	rows := make([]helpDisplayRow, 0, len(entries)+8)
	curRow := 0
	labeledRec := false
	for i := 0; i < len(entries); {
		j := i + 1
		for j < len(entries) && entries[j].ring == entries[i].ring && entries[j].mode == entries[i].mode {
			j++
		}
		cue, tone := helpRingStyle(entries[i].ring)
		recLabel := ""
		if !labeledRec && entries[i].scope == keymap.ScopeNoun && recHdr.line1 != "" {
			labeledRec = true
			recLabel = recHdr.line1
			if recHdr.tone != "" {
				tone = recHdr.tone
			}
		}
		rows = append(rows, helpDisplayRow{
			isHeader: true,
			entryIdx: i,
			header: helpModeHeader{
				modeID:      entries[i].mode,
				title:       a.helpModeTitle(entries[i].mode),
				ringCue:     cue,
				recordLabel: recLabel,
				count:       j - i,
				tone:        tone,
			},
		})
		for k := i; k < j; k++ {
			if k == cur {
				curRow = len(rows)
			}
			rows = append(rows, helpDisplayRow{entryIdx: k})
		}
		i = j
	}
	return rows, curRow
}

func helpModeSectionHeader(hdr helpModeHeader, variant sectionhead.Variant, omitTop bool, pal render.Palette) sectionhead.Header {
	sub := hdr.modeID
	if hdr.recordLabel != "" {
		if sub != "" {
			sub += " · " + hdr.recordLabel
		} else {
			sub = hdr.recordLabel
		}
	}
	subTone := "muted"
	if hdr.modeID != "" {
		subTone = "violet"
	}
	return sectionhead.Header{
		Glyph:        "▸",
		Title:        hdr.title,
		Subtitle:     sub,
		Right:        fmt.Sprintf("%s · %d", hdr.ringCue, hdr.count),
		Variant:      variant,
		Tone:         hdr.tone,
		SubtitleTone: subTone,
		RightTone:    "muted",
		BG:           pal.Surface,
		OmitTop:      omitTop,
	}
}

func layoutHelpDisplayRows(rows []helpDisplayRow, variant sectionhead.Variant, pal render.Palette) ([]helpPlacedRow, int) {
	placed := make([]helpPlacedRow, len(rows))
	y := 0
	for i, row := range rows {
		h := 1
		var hdr sectionhead.Header
		if row.isHeader {
			hdr = helpModeSectionHeader(row.header, variant, i == 0, pal)
			h = sectionhead.Height(hdr)
		}
		placed[i] = helpPlacedRow{row: row, header: hdr, startY: y, height: h}
		y += h
	}
	return placed, y
}

func (a *App) settleOverlaySectionScroll(curLine, hdrTop int, hasHdr bool, totalLines, maxRows int) int {
	if totalLines <= 0 || maxRows <= 0 {
		a.ui.scrollOverlay(0)
		return 0
	}
	startLine, _ := a.ui.settleOverlayScroll(curLine, totalLines, maxRows, a.ui.scrolloff())
	if hasHdr && startLine > hdrTop && curLine-hdrTop+1 <= maxRows {
		startLine = hdrTop
		a.ui.scrollOverlay(startLine)
	}
	return startLine
}

func (a *App) settleHelpByModeScroll(placed []helpPlacedRow, curRow, totalLines, maxRows int) int {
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

func (a *App) drawSectionHeaderClipped(x, w, y, maxH, skip int, hdr sectionhead.Header, pal render.Palette) int {
	if maxH <= 0 || w <= 0 {
		return 0
	}
	padTop, padBottom, _ := sectionhead.Metrics(hdr)
	totalH := padTop + 1 + padBottom
	if skip >= totalH {
		return 0
	}
	avail := min(maxH, totalH-skip)
	if skip > padTop {
		a.screen.FillRect(render.Rect{X: x, Y: y, W: w, H: avail}, ' ', pal.Muted, pal.Surface, 0)
		return avail
	}
	if skip > 0 {
		remTop := padTop - skip
		if remTop == 0 {
			hdr.OmitTop = true
		} else {
			hdr.PadTop = remTop
		}
	}
	endY := sectionhead.Draw(a.screen.Core(), pal, render.Rect{X: x, Y: y, W: w, H: avail}, hdr)
	return endY - y
}

func (a *App) drawHelpBindingRow(b keymap.Binding, rowX, rowW, y int, bg vt.Color, showModeTag bool, pal render.Palette) {
	keyW := 10
	actW := min(24, max(16, rowW/3))
	lblW := max(rowW-keyW-actW-2, 8)
	a.screen.DrawTruncated(rowX, y, keyW-1, b.Key, pal.Amber, bg, vt.AttrBold)
	a.screen.DrawTruncated(rowX+keyW, y, actW, b.Action, pal.Cyan, bg, 0)
	label := a.bindingLabel(b)
	if showModeTag {
		label = fmt.Sprintf("[%s] %s", b.Mode, label)
	}
	a.screen.DrawTruncated(rowX+keyW+actW+1, y, lblW, label, pal.TextDim, bg, 0)
}

func (a *App) drawHelpByModeRows(frame *ModalFrame, entries []helpBindingItem, cur, maxRows int, recHdr recordScopeHeader, pal render.Palette) {
	rows, curRow := a.buildHelpDisplayRows(entries, cur, recHdr)
	if len(rows) == 0 || maxRows <= 0 {
		return
	}
	placed, totalLines := layoutHelpDisplayRows(rows, a.ui.sectionHeaderVariant(), pal)
	startLine := a.settleHelpByModeScroll(placed, curRow, totalLines, maxRows)
	x, iw := frame.innerX(), frame.innerW()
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
		a.drawHelpBindingRow(entries[p.row.entryIdx].binding, x+2, iw-2, y, bg, false, pal)
		y++
		rendered++
	}
	frame.drawScrollBadge(startLine, rendered, totalLines)
}

func (a *App) helpMotionTarget(facts domain.Facts, boxH int) motionTarget {
	idx := a.ui.overlayCursor()
	entries := a.helpEntries(facts)
	n := len(entries)
	maxRows := overlayVisibleRows(boxH, n, 3)
	if n == 0 {
		return motionTarget{index: idx, size: 0, rows: max(1, maxRows), cols: 1}
	}
	cur := clampIdx(*idx, n)
	rows, curRow := a.buildHelpDisplayRows(entries, cur, recordScopeHeader{})
	placed, totalLines := layoutHelpDisplayRows(rows, a.ui.sectionHeaderVariant(), render.Palette{})
	startLine := a.settleHelpByModeScroll(placed, curRow, totalLines, maxRows)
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
