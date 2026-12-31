package tasks

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/page/tasks/thoughts"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/value"
)

// outline is the list of tasks laid out for one size, on the page or in the modal. Columns count from the
// left edge of the list, which has one cell for the focus bar and one that stays empty at its right end.
type outline struct {
	size     value.Size
	modal    bool // it is in the modal
	covered  bool // something lies over the page, so that no task is active
	away     bool // the keys are not in the page, so that the task at the cursor is not lit
	fv       taskFoldView
	states   []string
	tasks    []domain.Record
	cur      int
	cols     *lanesColumns // of the lanes layout
	markdown bool          // ui.tasks_tree_layout is outline
	folding  bool
	split    bool
	pins     int
	rows     []outlineRow
	total    int // lines
	heights  outlineLines
	settings outlineSettings
	pills    refpill.Set
	groups   map[string]hubGroups
}

// outlineSettings are read once for all rows.
type outlineSettings struct {
	rootSpacing, detailRight, wrap, visualLines, laneStrip, expandFocused bool
	maxLines                                                              int
	cmdMode                                                               cmdStripMode
}

// outlineRow is where the parts of one task are, and what it says.
type outlineRow struct {
	kind                          outlineNodeKind
	cfg                           taskChecklistConfig
	selected, editing             bool
	above, start, end             int // empty lines above it, and its lines among all lines
	indent, foldW, markerW, textX int
	textW                         int
	markW                         int // of the Today marker before the title
	markAfter, folded             bool
	statusW, prioW, tagsW, badgeW int
	badges                        []outlineBadge
	lines                         []string
	noteLines                     []thoughts.Line
	truncate, overflow            bool
	curRow, curCol                int
	strip                         view.Bound
	hasStrip, hasCmds             bool
	dotRows                       int
}

func textLines(r outlineRow) int { return len(r.lines) + len(r.noteLines) }

func subLines(r outlineRow) int {
	if r.hasStrip || r.hasCmds {
		return 1
	}
	return 0
}

const maxStickyAncestors = 3 // so many of the tasks that hold the one with the cursor stay in sight

// layOut lays out the rows of fv. pal is only needed to draw them.
func (p *Page) layOut(size value.Size, fv taskFoldView, cur int, covered bool, pal render.Palette, s page.Snapshot) outline {
	ol := outline{groups: p.index.of(s), size: size, modal: p.modal, covered: covered, fv: fv, states: p.activeChecklistStateNames(s), tasks: fv.rows(), cur: cur, folding: p.foldingEnabled(s), pills: refpill.For(s)}
	ol.split = !p.modal && p.canSplit(s)
	if cols, ok := p.lanesColumns(render.Rect{W: size.W, H: size.H}, s); ok {
		ol.cols = &cols
	}
	ol.markdown = ol.cols == nil && isOutlineLayout(s) && !fv.onlyRoots()
	if tasksStickyAncestors(s) && !covered {
		ol.pins = maxStickyAncestors
	}
	ol.settings = outlineSettings{
		rootSpacing: tasksRootSpacing(s, p.modal, ol.markdown), detailRight: tasksDetailRight(s, ol.split), wrap: tasksWrapEnabled(s),
		visualLines: readlineVisualLines(s), expandFocused: tasksExpandFocusedEnabled(s), maxLines: tasksExpandMaxLines(s), cmdMode: cmdStripOff,
	}
	if p.modal {
		ol.settings.maxLines = modalExpandMaxLines(s, size.H)
	} else if ol.cols == nil && !fv.onlyRoots() {
		ol.settings.laneStrip, ol.settings.cmdMode = s.Flag("ui.tasks_lane_strip", true), tasksCmdStripMode(s)
	}
	// A cached fold owns its row slice. Replacing that slice invalidates its metrics.
	// The editor sets wrapping and caret state during layout, so always lay it out live.
	// Dot loading and dot focus may change independently of the record epoch.
	dots := 0
	if !ol.modal && ol.cols == nil && !fv.onlyRoots() && !ol.split && !covered && cur >= 0 && cur < len(ol.tasks) {
		dots = dotstrip.RecordRows(ol.tasks[cur], s)
	}
	if p.b.isEditing() || len(ol.tasks) == 0 {
		return p.layoutRows(ol, dots, pal, s)
	}
	// Reference pills carry their snapshot's dot focus callback. Rebind a
	// worker layout to the live callback when a dot has the focus.
	liveDot := false
	if projectionHost(s) != nil {
		_, liveDot = s.FocusedDot()
	}
	key := layoutStamp{liveDot: liveDot, dots: dots, first: &ol.tasks[0], count: len(ol.tasks), size: size, cur: cur, pal: pal, settings: ol.settings, pins: ol.pins,
		hub: p.index.rowsShown(), notes: p.notesRevision, covered: covered, split: ol.split, lanes: ol.cols != nil,
		markdown: ol.markdown, inline: tasksInlineNotesDefault(s), minimal: tasksMinimalAwarenessEnabled(s),
		comments: tasksCommentGutterEnabled(s), gutter: tasksNotesGutterEnabled(s)}
	// Settling uses a colourless palette and drawing uses the actual theme.
	slot := 0
	if pal != (render.Palette{}) {
		slot = 1
	}
	return p.layouts[slot].read(key, func() outline { return p.layoutRows(ol, dots, pal, s) })
}

func (p *Page) layoutRows(ol outline, dots int, pal render.Palette, s page.Snapshot) outline {
	ol.rows = make([]outlineRow, len(ol.tasks))
	for i, t := range ol.tasks {
		row := p.layoutRow(ol, i, pal, s)
		if !p.modal && ol.cols == nil && !ol.fv.onlyRoots() { // else a task is one line, and its notes
			if ol.settings.laneStrip {
				row.strip, row.hasStrip = p.index.laneStripPreloaded(t, s)
			}
			row.hasCmds = hasCmdStripSubLine(p.index.cmdStrip(t.ID), ol.settings.cmdMode, row.selected)
			if !ol.split && row.selected {
				row.dotRows = dots
			}
		}
		if i > 0 {
			row.above = spaceAbove(ol, i)
		}
		row.start = ol.total + row.above
		row.end = row.start + textLines(row) + subLines(row) + row.dotRows
		ol.rows[i], ol.total = row, row.end
	}
	ol.heights = measureRows(ol)
	return ol
}

// spaceAbove is how many empty lines are above row i. The Done divider stands on them.
func spaceAbove(ol outline, i int) int {
	fv := ol.fv
	gap := false
	switch {
	case fv.isDoneDividerBefore(i):
		return doneDividerLines
	case !ol.modal && (fv.onlyRoots() || fv.isOpened() && !ol.markdown):
		gap = screenGapBefore(ol.tasks, fv, i)
	case ol.cols != nil:
		gap = lanesGapBefore(ol.tasks, fv, i)
	default:
		gap = outlineGapBefore(ol.tasks, fv, ol.markdown, ol.settings.rootSpacing, i)
	}
	if gap {
		return 1
	}
	return 0
}

// heightsOf is what the presenter of the outline scrolls by.
func heightsOf(ol outline) outlineLines { return ol.heights }

func measureRows(ol outline) outlineLines {
	n := len(ol.rows)
	out := outlineLines{ids: make([]string, n), above: make([]int, n), lines: make([]int, n), parent: make([]int, n), cur: ol.cur, caret: -1}
	at := make(map[string]int, n)
	for i, row := range ol.rows {
		id := ol.tasks[i].ID
		out.ids[i], out.above[i], out.lines[i] = id, row.above, row.end-row.start
		for up := ol.fv.parent(id); up != "" && out.parent[i] == 0; up = ol.fv.parent(up) {
			out.parent[i] = at[up]
		}
		at[id] = i + 1
		if row.editing && i == ol.cur {
			out.caret = row.curRow
		}
	}
	return out
}

// place says what stands on the left of the title of t.
func (p *Page) place(ol outline, t domain.Record) (row outlineRow) {
	edge, step, most := 1, 3, ol.size.W-42
	if ol.cols != nil {
		edge, step = lanesEdgeW, 2
	} else if ol.modal {
		step, most = 2, ol.size.W-24
	}
	depth := taskDepth(t, ol.fv)
	row.kind = nodeKindFor(depth, ol.fv.hasChildren(t.ID), ol.markdown)
	row.indent = outlineIndent(ol.fv.shownDepth(depth, row.kind), row.kind, step, max(0, most))
	row.foldW, row.markerW = ol.fv.foldWidth(ol.folding), outlineMarkerWidth(row.kind)
	row.textX = edge + render.StarGutterWidth + row.indent + row.foldW + row.markerW
	return row
}

// layoutRow lays out row i. In the lanes layout, and for the root tasks alone, a task has one line with its
// title cut, except while the title is edited or the notes are shown.
func (p *Page) layoutRow(ol outline, i int, pal render.Palette, s page.Snapshot) outlineRow {
	t, set := ol.tasks[i], ol.settings
	row, end, least := p.place(ol, t), ol.size.W-1, 1
	row.cfg = checklistConfigFor(t, s)
	row.selected = i == ol.cur && !ol.covered
	row.editing = p.b.editingTask(t.ID) && !ol.covered
	if ol.modal {
		least = 8
	}
	if p.markFollows(t, ol.fv) {
		row.markAfter = true
	} else if p.hasTodayMark(t, ol.fv) && (!ol.modal || ol.size.W-2-row.indent > 14) {
		row.markW = 2
		row.textX += 2
	}
	row.folded = ol.fv.isFolded(t.ID)
	if row.editing {
		if ol.cols != nil {
			end = min(end, ol.cols.shownEnd-1)
		}
		row.textW, row.markAfter = max(least, end-row.textX), false
		p.b.setEditWrap(row.textW, set.visualLines)
		caret, _ := p.b.editCaret()
		row.lines, row.curRow, row.curCol = render.WrapCells(p.b.editText(), caret, row.textW)
		return row
	}
	gutter, gutterW := p.rowGutterBadges(t, ol.groups[t.ID], row.selected, pal, s)
	hidden := ""
	if n := ol.fv.descendantCount(t.ID); ol.folding && n > 0 && row.folded {
		hidden = fmt.Sprintf("(+%d)", n)
	}
	switch {
	case ol.cols != nil:
		if end = ol.cols.textEnd; end-gutterW-row.textX >= 10 {
			row.badges, row.badgeW = gutter, gutterW
		}
	case ol.modal:
		if ol.size.W >= 58 {
			row.statusW = 12
		}
		if ol.size.W >= 38 && row.cfg.showPriority {
			row.prioW = 4
		}
		end -= row.statusW + row.prioW
		if w := len(hidden) + 1; w > 1 && end-w > row.textX+8 {
			row.badges, row.badgeW = []outlineBadge{{text: hidden, col: pal.Cyan, bold: true}}, w
		}
		if max(least, end-row.badgeW-row.textX)-gutterW >= least {
			row.badges, row.badgeW = append(gutter, row.badges...), row.badgeW+gutterW
		}
		if tasksMinimalAwarenessEnabled(s) {
			assoc := p.assocBadges(ol.groups[t.ID], pal)
			if addW := badgesWidth(assoc); addW > 0 && end-row.badgeW-addW-row.textX >= least+6 {
				row.badges, row.badgeW = append(row.badges, assoc...), row.badgeW+addW
			} else if n := thoughts.AssocCount(ol.groups[t.ID]); n > 0 {
				compact := outlineBadge{text: fmt.Sprintf("↳%d", n), col: pal.TextDim}
				if cw := len([]rune(compact.text)) + 1; end-row.badgeW-cw-row.textX >= least+4 {
					row.badges, row.badgeW = append(row.badges, compact), row.badgeW+cw
				}
			}
		}
	default:
		if row.cfg.showPriority {
			row.prioW = 4
		}
		if ol.size.W >= 66 {
			row.statusW = 12
		}
		end -= row.statusW
		badges := p.countBadges(ol, t, hidden, gutter, pal, s)
		if w := badgesWidth(badges); w > 0 && end-w-4 > row.textX+8 {
			row.badges, row.badgeW = badges, w
		}
		end -= row.prioW
	}
	row.textW = max(1, end-row.badgeW-row.textX)
	if !ol.modal && ol.cols == nil && len(t.Tags()) > 0 && row.textW > 33 {
		row.tagsW = 16
		row.textW -= row.tagsW
	}
	if row.markAfter {
		row.textW -= 2
	}
	row.textW = max(least, row.textW)
	focusedInList := row.selected && !p.hubFocus && !p.dockFocus && !p.listsFocus
	switch {
	case ol.cols != nil:
		if focusedInList && !ol.split && set.expandFocused {
			row.lines, row.truncate, row.overflow = outlineDisplayLines(t, ol.pills, row.textW, true, false, set.wrap, set.maxLines)
		} else {
			row.lines, row.truncate = []string{ol.pills.Show(cmp.Or(firstLine(t.StringProp("title")), "(empty task)"))}, true
		}
	case ol.fv.onlyRoots(): // one quiet line for each root task when the hub/drawer is open; expand when closed
		if focusedInList && !ol.split && set.expandFocused {
			row.lines, row.truncate, row.overflow = outlineDisplayLines(t, ol.pills, row.textW, true, false, set.wrap, set.maxLines)
		} else {
			row.lines, row.truncate, row.overflow = outlineDisplayLines(t, ol.pills, row.textW, false, true, false, set.maxLines)
		}
	default:
		row.lines, row.truncate, row.overflow = outlineDisplayLines(t, ol.pills, row.textW, row.selected, set.detailRight, set.wrap, set.maxLines)
	}
	if p.notesInlineExpanded(t.ID, s) {
		row.noteLines = thoughts.Build(t, ol.groups[t.ID], row.textW, defaultInlineNotesLines, wrapText)
	}
	return row
}

// countBadges are the badges of the split layout: how many tasks are folded away and what is linked.
func (p *Page) countBadges(ol outline, t domain.Record, hidden string, gutter []outlineBadge, pal render.Palette, s page.Snapshot) (out []outlineBadge) {
	if ol.fv.onlyRoots() {
		label, col := p.rootCount(t, ol.fv, pal)
		out = append(out, outlineBadge{text: fmt.Sprintf("%*s", lanesDoneW, label), col: col}) // the same width on every row
	}
	if hidden != "" {
		out = append(out, outlineBadge{text: hidden, col: pal.Cyan, bold: true})
	}
	out = append(out, gutter...)
	if ol.size.W < 43 {
		if tasksMinimalAwarenessEnabled(s) {
			if n := thoughts.AssocCount(ol.groups[t.ID]); n > 0 {
				out = append(out, outlineBadge{text: fmt.Sprintf("↳%d", n), col: pal.TextDim})
			}
		}
		return out
	}
	return append(out, p.assocBadges(ol.groups[t.ID], pal)...)
}

func (p *Page) assocBadges(g hubGroups, pal render.Palette) []outlineBadge {
	raw := thoughts.AssocBadges(g, pal)
	out := make([]outlineBadge, len(raw))
	for i, b := range raw {
		out[i] = outlineBadge{text: b.Text, col: b.Col, bold: b.Bold}
	}
	return out
}

func badgesWidth(badges []outlineBadge) int {
	w := 0
	for _, b := range badges {
		w += len([]rune(b.text)) + 1
	}
	return w
}

// hasTodayMark says whether the row of t has a Today marker before its title: its own day,
// the day of a parent, or the placeholder of the Today filter. Every row layout asks here.
func (p *Page) hasTodayMark(t domain.Record, fv taskFoldView) bool {
	return t.StringProp("todayDate") != "" || p.todayOnly && !p.modal || fv.todayByParent(t.ID)
}

// markFollows says whether the Today marker of t goes behind its title, so that the titles of
// the root tasks and of an opened task all start at one edge.
func (p *Page) markFollows(t domain.Record, fv taskFoldView) bool {
	return (fv.onlyRoots() || fv.isOpened()) && !p.todayOnly && p.hasTodayMark(t, fv)
}

type outlineBadge struct {
	text           string
	col            vt.Color
	bold           bool
	indicatorKey   string
	indicatorLabel string
	glyph          string
	colorTok       string
	meaning        string
}

func (p *Page) rowGutterBadges(t domain.Record, g hubGroups, selected bool, pal render.Palette, s page.Snapshot) ([]outlineBadge, int) {
	var badges []outlineBadge
	badgeW := 0
	if tasksCommentGutterEnabled(s) {
		cs := p.index.commentSummary(t.ID)
		if txt, glyph, tok, fg, attr, ok := commentGutterBadge(cs, s, pal); ok {
			key := "tasks.gutter.comments.read"
			if cs.hasUnread {
				key = "tasks.gutter.comments.unread"
			}
			badges = append(badges, outlineBadge{
				text:           txt,
				col:            fg,
				bold:           attr&vt.AttrBold != 0,
				indicatorKey:   key,
				indicatorLabel: "Task comments",
				glyph:          glyph,
				colorTok:       tok,
				meaning:        commentSummaryMeaning(cs),
			})
			badgeW += len([]rune(txt)) + 1
		}
	}
	hasNotes := hasTaskNotes(t) || (tasksMinimalAwarenessEnabled(s) && thoughts.HasLinkedThoughts(g))
	if tasksNotesGutterEnabled(s) && hasNotes {
		exp := p.notesInlineExpanded(t.ID, s)
		fg, tok, attr := notesGutterStyle(exp, selected, pal)
		badges = append(badges, outlineBadge{
			text:           notesGutterGlyph,
			col:            fg,
			bold:           attr&vt.AttrBold != 0,
			indicatorKey:   "tasks.gutter.notes",
			indicatorLabel: "Task notes",
			glyph:          notesGutterGlyph,
			colorTok:       tok,
			meaning:        "Task has notes or linked thoughts (z n toggle inline; shown in Task Hub overview)",
		})
		badgeW += len([]rune(notesGutterGlyph)) + 1
	}
	return badges, badgeW
}

const defaultExpandMaxLines = 8

func tasksWrapEnabled(s page.Snapshot) bool {
	return s.Flag("ui.tasks_wrap", true)
}

func tasksExpandFocusedEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.tasks_expand_focused", true)
}

func tasksDetailRight(s page.Snapshot, split bool) bool {
	return split && s.Flag("ui.tasks_detail_right", false)
}

// tasksExpandMaxLines returns the maximum wrapped lines for an inline-expanded focused
// task. 0 means unlimited; when unset, it defaults to defaultExpandMaxLines.
func tasksExpandMaxLines(s page.Snapshot) int {
	raw := settingText(s, "ui.tasks_expand_max_lines")
	if raw == "" {
		return defaultExpandMaxLines
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return defaultExpandMaxLines
	}
	return max(0, n)
}

func hasTaskBody(t domain.Record) bool {
	return strings.TrimSpace(t.StringProp("body")) != ""
}

// hasDistinctTitle reports whether t has both a non-empty title and body where title is a
// distinct custom heading rather than an auto-compacted prefix of body.
func hasDistinctTitle(t domain.Record) bool {
	rawTitle := strings.TrimSpace(t.StringProp("title"))
	rawBody := strings.TrimSpace(t.StringProp("body"))
	if rawTitle == "" || rawBody == "" {
		return false
	}
	if rawTitle == rawBody || rawTitle == domain.CompactTaskTitle(rawBody) {
		return false
	}
	prefix := strings.TrimSuffix(rawTitle, "…")
	return prefix == "" || !strings.HasPrefix(rawBody, prefix)
}

// capExpandedLines limits wrapped lines to maxLines (0 = unlimited). When truncated with
// maxLines >= 2, the final slot holds a muted "+N more lines" indicator.
func capExpandedLines(lines []string, maxLines int) ([]string, bool) {
	if maxLines <= 0 || len(lines) <= maxLines {
		return lines, false
	}
	if maxLines == 1 {
		return lines[:1], false
	}
	shown := maxLines - 1
	hidden := len(lines) - shown
	out := make([]string, maxLines)
	copy(out, lines[:shown])
	out[shown] = fmt.Sprintf("… (+%d more lines)", hidden)
	return out, true
}

// outlineDisplayLines computes the display lines for a non-editing task row.
// A task without a `body` property is never truncated with an ellipsis when wrap is on;
// title abbreviation is only allowed when full content lives in `body`.
// References in the text become pills.
func outlineDisplayLines(t domain.Record, pills refpill.Set, textW int, selected, detailRight, wrap bool, maxLines int) (lines []string, truncate, overflowLine bool) {
	title := cmp.Or(t.StringProp("title"), "(empty task)")
	bodyPresent := hasTaskBody(t)
	textW = max(1, textW)

	if selected {
		if detailRight {
			if bodyPresent {
				// Full title + body live in the right detail column; keep the tree compact.
				return []string{pills.Show(title)}, true, false
			}
			if !wrap {
				return []string{pills.Show(title)}, true, false
			}
			wrapped, _, _ := render.WrapCells(pills.Show(title), 0, textW)
			wrapped = refpill.Carry(wrapped)
			capped, ov := capExpandedLines(wrapped, maxLines)
			return capped, false, ov
		}
		full := cmp.Or(t.TaskBody(), title)
		if hasDistinctTitle(t) {
			full = strings.TrimSpace(t.StringProp("title")) + "\n" + strings.TrimSpace(t.StringProp("body"))
		}
		wrapped, _, _ := render.WrapCells(pills.Show(full), 0, textW)
		wrapped = refpill.Carry(wrapped)
		capped, ov := capExpandedLines(wrapped, maxLines)
		return capped, false, ov
	}

	// Unfocused row: only abbreviate/ellipsize when a body prop preserves the full text
	// (or when the user explicitly disables ui.tasks_wrap).
	title = pills.Show(title)
	if !bodyPresent && wrap {
		if !strings.ContainsRune(title, '\n') && len(title) <= textW {
			return []string{title}, false, false
		}
		wrapped, _, _ := render.WrapCells(title, 0, textW)
		return refpill.Carry(wrapped), false, false
	}
	return []string{title}, true, false
}

func modalExpandMaxLines(s page.Snapshot, listAvail int) int {
	if s != nil && settingText(s, "ui.tasks_expand_max_lines") != "" {
		return tasksExpandMaxLines(s)
	}
	return max(defaultExpandMaxLines, listAvail/2)
}
