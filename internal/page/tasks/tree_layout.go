package tasks

import (
	"cmp"
	"strconv"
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
	nodeBullet                  // leaf or deeper node in outline layout: bulleted item (• Title)
)

func tasksTreeLayout(s page.Snapshot) string {
	if strings.EqualFold(settingText(s, "ui.tasks_tree_layout"), "outline") {
		return "outline"
	}
	return "classic"
}

func isOutlineLayout(s page.Snapshot) bool {
	return tasksTreeLayout(s) == "outline"
}

// tasksRootSpacing reports whether non-first root tasks get at least 1 blank line above them.
// Full outliner and outline layout default to true; classic modal defaults to false unless enabled.
func tasksRootSpacing(s page.Snapshot, modal, outline bool) bool {
	return s.Flag("ui.tasks_root_spacing", outline || !modal)
}

func tasksStickyAncestors(s page.Snapshot) bool {
	return s.Flag("ui.tasks_sticky_ancestors", true)
}

// taskDepth returns the 0-based tree depth of t (0 = root, 1 = direct child, ...).
func taskDepth(t domain.Record, fv taskFoldView) int {
	if fv.onlyRoots() {
		return 0
	}
	if fv.isOpened() {
		return len(fv.ancestors(t.ID))
	}
	if lvl := t.IntProp("level"); lvl >= 1 {
		return lvl - 1
	}
	return len(fv.ancestors(t.ID))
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

// shownDepth is the depth that a row is indented by. The tasks of an opened task start at the
// left edge, under its heading.
func (fv taskFoldView) shownDepth(depth int, kind outlineNodeKind) int {
	if fv.heading != "" && kind == nodeClassic {
		return max(0, depth-1)
	}
	return depth
}

// outlineIndent returns the horizontal indentation in cells for a row in classic or outline mode.
func outlineIndent(depth int, kind outlineNodeKind, modal bool, maxIndent int) int {
	if maxIndent <= 0 {
		return 0
	}
	switch kind {
	case nodeH1, nodeH2:
		return 0
	case nodeBullet:
		return min(max(0, depth-1), maxIndent)
	default:
		step := 3
		if modal {
			step = 2
		}
		return min(max(0, depth)*step, maxIndent)
	}
}

// outlineMarkerWidth returns the cell width of the leading node marker before the title.
func outlineMarkerWidth(kind outlineNodeKind) int {
	if kind == nodeH2 {
		return 3 // "## "
	}
	return 2 // "# ", "• ", or classic task glyph + space
}

// outlineGapBefore reports whether a blank separator line should precede row i (i > 0).
func outlineGapBefore(tasks []domain.Record, fv taskFoldView, outline, rootSpacing bool, i int) bool {
	if i <= 0 || i >= len(tasks) {
		return false
	}
	cur := tasks[i]
	curDepth := taskDepth(cur, fv)
	if !outline {
		return rootSpacing && curDepth == 0
	}
	curKind := nodeKindFor(curDepth, fv.hasChildren(cur.ID), true)
	prev := tasks[i-1]
	prevKind := nodeKindFor(taskDepth(prev, fv), fv.hasChildren(prev.ID), true)

	// H1 and H2 always leave whitespace below them.
	if prevKind == nodeH1 || prevKind == nodeH2 {
		return true
	}
	// H2 always has whitespace above it; H1 has whitespace above it when rootSpacing is on.
	if curKind == nodeH2 {
		return true
	}
	return curKind == nodeH1 && rootSpacing
}

func ancestorIndices(tasks []domain.Record, fv taskFoldView, curIdx int) []int {
	if curIdx < 0 || curIdx >= len(tasks) {
		return nil
	}
	ancIDs := fv.ancestors(tasks[curIdx].ID)
	if len(ancIDs) == 0 {
		return nil
	}
	want := make(map[string]bool, len(ancIDs))
	for _, id := range ancIDs {
		want[id] = true
	}
	indexByID := make(map[string]int, len(ancIDs))
	for i, t := range tasks {
		if want[t.ID] {
			indexByID[t.ID] = i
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

// stickyReserveCount reports how many sticky ancestor lines want to pin at top, used by
// settle to keep the focused row cleanly below pinned headers when scrolling upward.
func stickyReserveCount(tasks []domain.Record, spans []outlineSpan, fv taskFoldView, curIdx, top, avail int) int {
	if top <= 0 || avail <= 2 {
		return 0
	}
	limit := min(maxStickyAncestors, avail-2)
	return len(collectOffscreenAncestors(ancestorIndices(tasks, fv, curIdx), spans, top, limit))
}

// computeStickyAncestors returns the top-down task indices of focused-task ancestors that
// have scrolled above the top edge of the viewport and can pin without overlapping the
// focused row or starving the viewport.
func computeStickyAncestors(tasks []domain.Record, spans []outlineSpan, fv taskFoldView, curIdx, winTop, avail int) []int {
	if len(tasks) == 0 || curIdx < 0 || curIdx >= len(tasks) || winTop <= 0 || avail <= 2 {
		return nil
	}
	focusScreenY := spans[curIdx].start - winTop
	if focusScreenY <= 0 {
		return nil
	}
	limit := min(maxStickyAncestors, avail-2, focusScreenY)
	return collectOffscreenAncestors(ancestorIndices(tasks, fv, curIdx), spans, winTop, limit)
}

func outlineNodeColors(kind outlineNodeKind, status string, starred, selected bool, taskIcon, taskColorName string, pal render.Palette) (marker string, markerFG vt.Color, markerAttr vt.Attr, titleFG vt.Color, titleAttr vt.Attr) {
	switch kind {
	case nodeH1:
		marker = "#"
		markerFG = pal.Accent
		markerAttr = vt.AttrBold
		titleFG = pal.Accent
		titleAttr = vt.AttrBold
		if status == "done" {
			markerFG = pal.Muted
			titleFG = pal.Muted
		} else {
			titleFG, titleAttr = render.StarredText(starred, titleFG, titleAttr, pal)
		}
		return
	case nodeH2:
		marker = "##"
		markerFG = pal.Cyan
		markerAttr = vt.AttrBold
		titleFG = pal.Text
		titleAttr = vt.AttrBold
		if status == "done" {
			markerFG = pal.Muted
			titleFG = pal.Muted
		} else {
			titleFG, titleAttr = render.StarredText(starred, titleFG, titleAttr, pal)
		}
		return
	case nodeBullet:
		marker = "•"
		markerFG = pal.TextDim
		titleFG = pal.Text
		if selected {
			titleAttr = vt.AttrBold
		}
		if status == "done" {
			marker = "✓"
			markerFG = pal.Muted
			titleFG = pal.Muted
		} else {
			if status == "in_progress" {
				marker = "●"
				markerFG = pal.SemanticColor(status)
			}
			titleFG, titleAttr = render.StarredText(starred, titleFG, titleAttr, pal)
		}
		return
	default:
		marker = taskIcon
		markerFG = pal.SemanticColor(taskColorName)
		titleFG = pal.Text
		titleAttr = vt.AttrBold
		if status == "done" {
			marker = "✓"
			markerFG = pal.Muted
			titleFG = pal.Muted
		} else {
			if status == "in_progress" {
				marker = "●"
			}
			titleFG, titleAttr = render.StarredText(starred, titleFG, titleAttr, pal)
		}
		return
	}
}

func drawStickyRow(scr *render.Screen, railX, gutterX, ry, rowW, maxIndent int, modal, outline, folding bool, anc domain.Record, fv taskFoldView, taskIcon, taskColorName string, bg vt.Color, pal render.Palette) {
	// Rail + elevated surface background (never uses pal.Focus / pal.FocusBg).
	scr.FillRect(render.Rect{X: railX, Y: ry, W: rowW, H: 1}, ' ', pal.TextDim, bg, 0)
	scr.DrawText(railX, ry, 1, "│", pal.Cyan, bg, 0)

	starred := anc.BoolProp("starred")
	gx := scr.DrawStarGutter(gutterX, ry, starred, bg, pal)

	depth := taskDepth(anc, fv)
	kind := nodeKindFor(depth, fv.hasChildren(anc.ID), outline)
	indent := outlineIndent(fv.shownDepth(depth, kind), kind, modal, maxIndent)
	foldW := fv.foldWidth(folding)
	foldX := gx + indent
	glyphX := foldX + foldW
	markerW := outlineMarkerWidth(kind)
	textX := glyphX + markerW

	if fv.isHeading(anc.ID) {
		scr.DrawText(foldX, ry, 2, "‹", pal.Muted, bg, 0)
	} else if folding && fv.hasTree() && fv.hasChildren(anc.ID) {
		scr.DrawText(foldX, ry, 2, "▾", pal.Muted, bg, 0)
	}

	status := anc.StringProp("status")
	marker, markerFG, markerAttr, titleFG, titleAttr := outlineNodeColors(kind, status, starred, false, taskIcon, taskColorName, pal)
	if kind == nodeClassic && status != "done" {
		markerFG = pal.Cyan
		titleFG = pal.TextDim
		titleAttr = 0
		titleFG, titleAttr = render.StarredText(starred, titleFG, titleAttr, pal)
	} else if kind == nodeBullet && status != "done" {
		titleFG = pal.TextDim
		titleFG, titleAttr = render.StarredText(starred, titleFG, titleAttr, pal)
	}

	scr.DrawText(glyphX, ry, markerW, marker, markerFG, bg, markerAttr)

	endX := railX + rowW - 1
	if endX-textX > 10 {
		scr.DrawText(endX-1, ry, 1, "⇡", pal.Muted, bg, 0)
		endX -= 2
	}
	title := cmp.Or(anc.StringProp("title"), "(empty task)")
	if availW := endX - textX; availW > 0 {
		scr.DrawTruncated(textX, ry, availW, title, titleFG, bg, titleAttr)
	}
}

const (
	defaultTasksDrawerPct = 42
	minTasksDrawerPct     = 25
	maxTasksDrawerPct     = 70
)

func clampTasksDrawerPct(pct int) int {
	return max(minTasksDrawerPct, min(maxTasksDrawerPct, pct))
}

func tasksDrawerWidthPct(s page.Snapshot) int {
	if s == nil {
		return defaultTasksDrawerPct
	}
	raw := settingText(s, "ui.tasks_drawer_width_pct")
	if raw == "" {
		return defaultTasksDrawerPct
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return defaultTasksDrawerPct
	}
	return clampTasksDrawerPct(n)
}

func tasksSplitWidth(w int, s page.Snapshot) int {
	pct := tasksDrawerWidthPct(s)
	left := w * pct / 100
	if pct >= defaultTasksDrawerPct {
		left = max(36, left)
	} else {
		left = max(24, left)
	}
	if maxLeft := w - 24; maxLeft > 0 && left > maxLeft {
		left = maxLeft
	}
	return max(1, left)
}
