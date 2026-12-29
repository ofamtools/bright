package tasks

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// tasksGutterStylingEnabled reports whether status/priority left-gutter and row
// styling is active on the Tasks outliner (opt-out via `ui.tasks_gutter_styling`).
func tasksGutterStylingEnabled(s page.Snapshot) bool {
	return s.Flag("ui.tasks_gutter_styling", true)
}

// tasksKeepSpacersEnabled reports whether blank spacer lines created via Enter
// in the tree editor are preserved (opt-out via `ui.tasks_keep_spacers`).
func tasksKeepSpacersEnabled(s page.Snapshot) bool {
	return s.Flag("ui.tasks_keep_spacers", true)
}

// isBlankSpacerTask reports whether t is an intentionally empty blank spacer row.
func isBlankSpacerTask(t domain.Record) bool {
	return t.BoolProp("spacer") || (strings.TrimSpace(t.StringProp("title")) == "" && strings.TrimSpace(t.StringProp("body")) == "")
}

// taskGutterStyle holds the pure resolved presentation for one task row's left
// gutter bar, node glyph, and title styling. It never uses pal.Focus or pal.FocusBg.
type taskGutterStyle struct {
	barRune    rune
	barFG      vt.Color
	barAttr    vt.Attr
	marker     string
	markerFG   vt.Color
	markerAttr vt.Attr
	titleFG    vt.Color
	titleAttr  vt.Attr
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

// resolveTaskGutterStyle computes distinct status + priority styling for a task
// row while keeping pal.Focus / pal.FocusBg strictly exclusive to keyboard focus
// and preserving heading markers (H1/H2) and sticky ancestor rails ('│').
func resolveTaskGutterStyle(kind outlineNodeKind, status, priority string, starred, selected bool, taskIcon, taskColorName string, pal render.Palette) taskGutterStyle {
	marker, markerFG, markerAttr, titleFG, titleAttr := outlineNodeColors(kind, status, starred, selected, taskIcon, taskColorName, pal)

	st := strings.ToLower(strings.TrimSpace(status))
	prio := strings.ToLower(strings.TrimSpace(priority))

	out := taskGutterStyle{
		marker:     marker,
		markerFG:   markerFG,
		markerAttr: markerAttr,
		titleFG:    titleFG,
		titleAttr:  titleAttr,
	}

	// 1. Left-gutter indicator bar (drawn at r.X on unfocused rows; never '│' or '▌').
	switch {
	case st == "done" || st == "cancelled" || st == "canceled":
		out.barRune = '▏'
		out.barFG = pal.Muted
		out.barAttr = vt.AttrDim
	case st == "blocked":
		out.barRune = '┃'
		out.barFG = pal.Rose
		out.barAttr = vt.AttrBold
	case prio == "p0":
		out.barRune = '┃'
		out.barFG = pal.Crimson
		out.barAttr = vt.AttrBold
	case st == "review":
		out.barRune = '▎'
		out.barFG = pal.Cyan
		out.barAttr = vt.AttrBold
	case st == "in_progress":
		out.barRune = '▎'
		out.barFG = pal.Blue
		out.barAttr = vt.AttrBold
	case prio == "p1":
		out.barRune = '▎'
		out.barFG = pal.Amber
		out.barAttr = vt.AttrBold
	case prio == "p2":
		out.barRune = '▏'
		out.barFG = pal.Slate
	case prio == "p3":
		out.barRune = '▏'
		out.barFG = pal.Muted
		out.barAttr = vt.AttrDim
	}

	// 2. Status + priority glyph and title styling.
	isHeading := kind == nodeH1 || kind == nodeH2
	switch st {
	case "done":
		if !isHeading {
			out.marker = "✓"
		}
		out.markerFG = pal.Muted
		out.markerAttr = vt.AttrDim
		out.titleFG = pal.Muted
		out.titleAttr = vt.AttrDim
	case "cancelled", "canceled":
		if !isHeading {
			out.marker = "⊘"
		}
		out.markerFG = pal.Zinc
		out.markerAttr = vt.AttrDim
		out.titleFG = pal.Muted
		out.titleAttr = vt.AttrDim
	case "blocked":
		if !isHeading {
			out.marker = "✗"
			out.markerFG = pal.Rose
			out.markerAttr = vt.AttrBold
		}
		out.titleFG = pal.Rose
		out.titleAttr = vt.AttrBold
	case "review":
		if !isHeading {
			out.marker = "◉"
			out.markerFG = pal.Cyan
			out.markerAttr = vt.AttrBold
		}
		out.titleFG = pal.Cyan
		if selected || prio == "p0" {
			out.titleAttr = vt.AttrBold
		} else {
			out.titleAttr = 0
		}
	case "in_progress":
		if !isHeading {
			out.marker = "●"
			out.markerFG = pal.Blue
			out.markerAttr = vt.AttrBold
		}
		if !isHeading {
			out.titleFG = pal.Text
		}
		out.titleAttr = vt.AttrBold
	default:
		// Open/todo tasks differentiate clearly by priority.
		switch prio {
		case "p0":
			if !isHeading {
				out.markerFG = pal.Crimson
				out.markerAttr = vt.AttrBold
				out.titleFG = pal.Rose
			}
			out.titleAttr = vt.AttrBold
		case "p1":
			if !isHeading {
				out.markerFG = pal.Cyan
				out.markerAttr = vt.AttrBold
				out.titleFG = pal.Text
			}
			out.titleAttr = vt.AttrBold
		case "p2":
			if !isHeading {
				out.markerFG = pal.Slate
				out.markerAttr = 0
				out.titleFG = pal.Text
				out.titleAttr = 0
			}
		case "p3":
			if !isHeading {
				out.markerFG = pal.Muted
				out.markerAttr = vt.AttrDim
				out.titleFG = pal.TextDim
				out.titleAttr = vt.AttrDim
			}
		}
	}

	// Preserve starred highlight and crisp selected text on active tasks.
	if st != "done" && st != "cancelled" && st != "canceled" {
		if selected {
			out.titleAttr |= vt.AttrBold
		}
		out.titleFG, out.titleAttr = render.StarredText(starred, out.titleFG, out.titleAttr, pal)
	}

	out.barFG = nonFocusGutterColor(out.barFG, pal)
	out.markerFG = nonFocusGutterColor(out.markerFG, pal)
	out.titleFG = nonFocusGutterColor(out.titleFG, pal)
	return out
}
