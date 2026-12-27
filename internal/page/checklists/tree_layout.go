package checklists

import (
	"cmp"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const maxStickyAncestors = 3

type outlineNodeKind uint8

const (
	nodeClassic outlineNodeKind = iota
	nodeH1                      // depth == 0 in outline layout: Markdown H1 (# Title)
	nodeH2                      // depth == 1 with children in outline layout: Markdown H2 (## Title)
	nodeBullet                  // leaf or deeper node in outline layout
)

func settingText(s page.Snapshot, id string) string {
	if s == nil {
		return ""
	}
	rec, ok := s.Record(domain.Ref{Kind: "setting", ID: id})
	if !ok {
		return ""
	}
	return strings.TrimSpace(rec.StringProp("value"))
}

func isOutlineLayout(s page.Snapshot) bool {
	if v := settingText(s, "ui.checklists_tree_layout"); v != "" {
		return strings.EqualFold(v, "outline")
	}
	return strings.EqualFold(settingText(s, "ui.tasks_tree_layout"), "outline")
}

func checklistsRootSpacing(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.checklists_root_spacing", true)
}

func checklistsStickyAncestors(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.checklists_sticky_ancestors", true)
}

func checklistsGutterStylingEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.checklists_gutter_styling", true)
}

func checklistsDoneStrikethroughEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.tasks_done_strikethrough", true)
}

func checklistsFocusPlainTitleEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.tasks_focus_plain_title", true)
}

func readlineVisualLines(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.readline_visual_lines", true)
}

// itemTreeDepth returns the 0-based tree depth of it (0 = root, 1 = direct child, ...).
func itemTreeDepth(it domain.Record, fv itemFoldView) int {
	if ancs := fv.ancestors(it.ID); len(ancs) > 0 {
		return min(7, len(ancs))
	}
	if strings.TrimSpace(it.StringProp("parentId")) != "" {
		if lvl := it.IntProp("level"); lvl >= 1 {
			return min(7, lvl-1)
		}
	}
	return 0
}

func nodeKindFor(depth int, hasChildren, outline bool) outlineNodeKind {
	if !outline {
		return nodeClassic
	}
	if depth <= 0 {
		return nodeH1
	}
	if depth == 1 && hasChildren {
		return nodeH2
	}
	return nodeBullet
}

func outlineIndent(depth int, kind outlineNodeKind, maxIndent int) int {
	if maxIndent <= 0 {
		return 0
	}
	switch kind {
	case nodeH1, nodeH2:
		return 0
	case nodeBullet:
		return min(max(0, depth-1), maxIndent)
	default:
		return min(max(0, depth)*3, maxIndent)
	}
}

func outlineMarkerWidth(kind outlineNodeKind) int {
	if kind == nodeH2 {
		return 3 // "## "
	}
	return 2 // "# ", glyph + space
}

func outlineGapBefore(items []domain.Record, fv itemFoldView, outline, rootSpacing bool, i int) bool {
	if i <= 0 || i >= len(items) {
		return false
	}
	cur := items[i]
	curDepth := itemTreeDepth(cur, fv)
	if !outline {
		return rootSpacing && curDepth == 0
	}
	curKind := nodeKindFor(curDepth, fv.hasChildren(cur.ID), true)
	prev := items[i-1]
	prevKind := nodeKindFor(itemTreeDepth(prev, fv), fv.hasChildren(prev.ID), true)
	if prevKind == nodeH1 || prevKind == nodeH2 {
		return true
	}
	if curKind == nodeH2 {
		return true
	}
	return curKind == nodeH1 && rootSpacing
}

func nonFocusGutterColor(c vt.Color, pal render.Palette) vt.Color {
	if c == vt.ColorDefault || (c != pal.Focus && c != pal.FocusBg) {
		return c
	}
	for _, fb := range []vt.Color{pal.Rose, pal.Amber, pal.Cyan, pal.Blue, pal.Slate, pal.Muted} {
		if fb != vt.ColorDefault && fb != pal.Focus && fb != pal.FocusBg {
			return fb
		}
	}
	return pal.TextDim
}

// itemGutterStyle holds resolved presentation for one checklist item row.
// Methodless pure data DTO; never uses pal.Focus or pal.FocusBg.
type itemGutterStyle struct {
	barRune    rune
	barFG      vt.Color
	barAttr    vt.Attr
	marker     string
	markerFG   vt.Color
	markerAttr vt.Attr
	titleFG    vt.Color
	titleAttr  vt.Attr
}

func resolveItemStyle(kind outlineNodeKind, state string, states []string, starred, selected, editing, strikeDone, focusPlain bool, pal render.Palette) itemGutterStyle {
	glyph, col, isFinal, isFirst := StateVisual(state, states, pal)
	col = nonFocusGutterColor(col, pal)

	out := itemGutterStyle{
		marker:     glyph,
		markerFG:   col,
		markerAttr: vt.AttrBold,
		titleFG:    pal.Text,
		titleAttr:  0,
	}

	// Left-gutter indicator bar (unfocused rows; never '▌' or pal.Focus).
	switch {
	case isFinal:
		out.barRune = '▏'
		out.barFG = pal.Muted
		out.barAttr = vt.AttrDim
	case col == pal.Rose:
		out.barRune = '┃'
		out.barFG = pal.Rose
		out.barAttr = vt.AttrBold
	case !isFirst:
		out.barRune = '▎'
		out.barFG = col
		out.barAttr = vt.AttrBold
	default:
		out.barRune = '▏'
		out.barFG = pal.Slate
	}

	switch kind {
	case nodeH1:
		out.marker = "#"
		out.markerFG = nonFocusGutterColor(pal.Accent, pal)
		out.markerAttr = vt.AttrBold
		out.titleFG = nonFocusGutterColor(pal.Accent, pal)
		out.titleAttr = vt.AttrBold
	case nodeH2:
		out.marker = "##"
		out.markerFG = nonFocusGutterColor(pal.Cyan, pal)
		out.markerAttr = vt.AttrBold
		out.titleFG = pal.Text
		out.titleAttr = vt.AttrBold
	default:
		if isFirst {
			out.markerAttr = 0
		}
		if col == pal.Rose {
			out.titleFG = pal.Rose
			out.titleAttr = vt.AttrBold
		} else if !isFirst && !isFinal {
			out.titleAttr = vt.AttrBold
		}
	}

	if isFinal {
		if kind == nodeH1 || kind == nodeH2 {
			out.markerFG = pal.Muted
		}
		out.titleFG = pal.Muted
		if strikeDone {
			out.titleAttr = vt.AttrItalic | vt.AttrStrike
		} else {
			out.titleAttr = vt.AttrDim
		}
	} else {
		if selected {
			out.titleAttr |= vt.AttrBold
		}
		out.titleFG, out.titleAttr = render.StarredText(starred, out.titleFG, out.titleAttr, pal)
	}

	if selected && !editing && focusPlain {
		out.titleFG = nonFocusGutterColor(pal.Text, pal)
		out.titleAttr = 0
	}

	out.barFG = nonFocusGutterColor(out.barFG, pal)
	out.markerFG = nonFocusGutterColor(out.markerFG, pal)
	out.titleFG = nonFocusGutterColor(out.titleFG, pal)
	return out
}

func ancestorIndices(items []domain.Record, fv itemFoldView, curIdx int) []int {
	if curIdx < 0 || curIdx >= len(items) {
		return nil
	}
	ancIDs := fv.ancestors(items[curIdx].ID)
	if len(ancIDs) == 0 {
		return nil
	}
	want := make(map[string]bool, len(ancIDs))
	for _, id := range ancIDs {
		want[id] = true
	}
	indexByID := make(map[string]int, len(ancIDs))
	for i, it := range items {
		if want[it.ID] {
			indexByID[it.ID] = i
		}
	}
	out := make([]int, 0, len(ancIDs))
	for i := len(ancIDs) - 1; i >= 0; i-- {
		if idx, ok := indexByID[ancIDs[i]]; ok && idx != curIdx {
			out = append(out, idx)
		}
	}
	return out
}

func collectOffscreenAncestors(candidates []int, spans []outlineSpan, winTop, limit int) []int {
	if len(candidates) == 0 || winTop <= 0 || limit <= 0 {
		return nil
	}
	var offscreen []int
	for _, idx := range candidates {
		contentTop := winTop + min(len(offscreen), limit)
		if spans[idx].start < contentTop {
			offscreen = append(offscreen, idx)
		}
	}
	if len(offscreen) > limit {
		offscreen = offscreen[len(offscreen)-limit:]
	}
	return offscreen
}

func stickyReserveCount(items []domain.Record, spans []outlineSpan, fv itemFoldView, curIdx, top, avail int) int {
	if top <= 0 || avail <= 2 {
		return 0
	}
	limit := min(maxStickyAncestors, avail-2)
	return len(collectOffscreenAncestors(ancestorIndices(items, fv, curIdx), spans, top, limit))
}

func computeStickyAncestors(items []domain.Record, spans []outlineSpan, fv itemFoldView, curIdx, winTop, avail int) []int {
	if len(items) == 0 || curIdx < 0 || curIdx >= len(items) || winTop <= 0 || avail <= 2 {
		return nil
	}
	focusScreenY := spans[curIdx].start - winTop
	if focusScreenY <= 0 {
		return nil
	}
	limit := min(maxStickyAncestors, avail-2, focusScreenY)
	return collectOffscreenAncestors(ancestorIndices(items, fv, curIdx), spans, winTop, limit)
}

func stickyCallbacks(items []domain.Record, spans []outlineSpan, fv itemFoldView, curIdx, avail int, enabled bool) (reserve, pinned func(top int) int) {
	if !enabled {
		return nil, nil
	}
	reserve = func(top int) int {
		return stickyReserveCount(items, spans, fv, curIdx, top, avail)
	}
	pinned = func(top int) int {
		return len(computeStickyAncestors(items, spans, fv, curIdx, top, avail))
	}
	return reserve, pinned
}

func drawStickyRow(scr *render.Screen, railX, ry, rowW, maxIndent int, outline, folding bool, anc domain.Record, states []string, fv itemFoldView, bg vt.Color, pal render.Palette) {
	scr.FillRect(render.Rect{X: railX, Y: ry, W: rowW, H: 1}, ' ', pal.TextDim, bg, 0)
	scr.DrawText(railX, ry, 1, "│", nonFocusGutterColor(pal.Cyan, pal), bg, 0)

	starred := anc.BoolProp("starred")
	gx := scr.DrawStarGutter(railX+1, ry, starred, bg, pal)

	depth := itemTreeDepth(anc, fv)
	kind := nodeKindFor(depth, fv.hasChildren(anc.ID), outline)
	indent := outlineIndent(depth, kind, maxIndent)
	foldW := 0
	if folding && fv.hasTree() {
		foldW = 2
	}
	foldX := gx + indent
	glyphX := foldX + foldW
	markerW := outlineMarkerWidth(kind)
	textX := glyphX + markerW

	if folding && fv.hasTree() && fv.hasChildren(anc.ID) {
		scr.DrawText(foldX, ry, 2, "▾", pal.Muted, bg, 0)
	}

	st := resolveItemStyle(kind, EffectiveState(anc, states), states, starred, false, false, false, false, pal)
	titleFG, titleAttr := pal.TextDim, vt.Attr(0)
	if kind == nodeH1 {
		titleFG, titleAttr = st.titleFG, vt.AttrBold
	}
	titleFG, titleAttr = render.StarredText(starred, titleFG, titleAttr, pal)
	scr.DrawText(glyphX, ry, markerW, st.marker, st.markerFG, bg, st.markerAttr)

	endX := railX + rowW - 1
	if endX-textX > 10 {
		scr.DrawText(endX-1, ry, 1, "⇡", pal.Muted, bg, 0)
		endX -= 2
	}
	title := cmp.Or(strings.TrimSpace(anc.StringProp("title")), "(empty item)")
	if availW := endX - textX; availW > 0 {
		scr.DrawTruncated(textX, ry, availW, title, titleFG, bg, titleAttr)
	}
}
