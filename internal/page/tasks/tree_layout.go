package tasks

import (
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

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
func outlineIndent(depth int, kind outlineNodeKind, step, maxIndent int) int {
	if maxIndent <= 0 {
		return 0
	}
	switch kind {
	case nodeH1, nodeH2:
		return 0
	case nodeBullet:
		return min(max(0, depth-1), maxIndent)
	default:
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
