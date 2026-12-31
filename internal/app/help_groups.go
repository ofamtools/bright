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
	fg          vt.Color
}

type helpDisplayRow struct {
	isHeader bool
	entryIdx int
	header   helpModeHeader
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

func helpRingStyle(ring helpModeRing, pal render.Palette) (cue string, fg vt.Color) {
	switch ring {
	case helpRingFocused:
		return "THIS RECORD", pal.Amber
	case helpRingNoun:
		return "THIS RECORD", pal.Cyan
	case helpRingSubPage:
		return "SUB-PAGE", pal.Violet
	case helpRingPage:
		return "THIS PAGE", pal.Blue
	case helpRingTrait:
		return "TRAIT", pal.Emerald
	case helpRingMajor:
		return "MAJOR", pal.Cyan
	case helpRingGlobal:
		return "GLOBAL", pal.Blue
	default:
		return "OTHER", pal.Muted
	}
}

func (a *App) buildHelpDisplayRows(entries []helpBindingItem, cur int, recHdr recordScopeHeader, pal render.Palette) ([]helpDisplayRow, int) {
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
		cue, fg := helpRingStyle(entries[i].ring, pal)
		recLabel := ""
		if !labeledRec && entries[i].scope == keymap.ScopeNoun && recHdr.line1 != "" {
			labeledRec = true
			recLabel = recHdr.line1
			if recHdr.fg != vt.ColorDefault {
				fg = recHdr.fg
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
				fg:          fg,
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

func (a *App) drawHelpModeHeader(x, w, y int, hdr helpModeHeader, pal render.Palette) {
	if w <= 0 {
		return
	}
	right := fmt.Sprintf("%s · %d", hdr.ringCue, hdr.count)
	rightW := render.StringWidth(right)
	leftW := w
	if rightW+14 <= w {
		leftW = w - rightW - 2
	}

	prefix := "▸ "
	modeTag := ""
	if hdr.modeID != "" {
		modeTag = "  " + hdr.modeID
	}
	modeTagW := render.StringWidth(modeTag)
	titleMax := max(8, leftW-render.StringWidth(prefix)-modeTagW)
	titleStr := render.Truncate(hdr.title, titleMax)

	cx := a.screen.DrawTruncated(x, y, leftW, prefix+titleStr, hdr.fg, pal.Surface, vt.AttrBold)
	if modeTag != "" {
		if rem := x + leftW - cx; rem > 2 {
			cx = a.screen.DrawTruncated(cx, y, rem, modeTag, pal.Violet, pal.Surface, 0)
		}
	}
	if hdr.recordLabel != "" {
		if rem := x + leftW - cx; rem > 6 {
			a.screen.DrawTruncated(cx, y, rem, " · "+hdr.recordLabel, pal.TextDim, pal.Surface, 0)
		}
	}
	if rightW+14 <= w {
		a.screen.DrawTruncated(x+w-rightW, y, rightW, right, pal.Muted, pal.Surface, vt.AttrBold)
	}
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
	rows, curRow := a.buildHelpDisplayRows(entries, cur, recHdr, pal)
	if len(rows) == 0 {
		return
	}
	startRow, _ := a.ui.settleOverlayScroll(curRow, len(rows), maxRows, a.ui.scrolloff())
	if startRow > 0 && startRow == curRow && rows[curRow-1].isHeader {
		startRow--
	}
	x, iw := frame.innerX(), frame.innerW()
	y, rendered := frame.cursorY(), 0
	for i := startRow; i < len(rows) && rendered < maxRows; i++ {
		row := rows[i]
		if row.isHeader {
			a.drawHelpModeHeader(x, iw, y, row.header, pal)
		} else {
			bg := frame.drawRowBG(y, row.entryIdx == cur)
			a.drawHelpBindingRow(entries[row.entryIdx].binding, x+2, iw-2, y, bg, false, pal)
		}
		y++
		rendered++
	}
	frame.drawScrollBadge(startRow, rendered, len(rows))
}
