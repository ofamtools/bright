package tasks

import (
	"cmp"
	"fmt"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/refpill"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// The list of the lanes layout: one line per task, in columns whose edges are the same on
// every row. It is drawn by drawTaskOutline, which asks here for what differs.

const (
	lanesEdgeW  = 2 // the focus bar and the project strip
	lanesUnitW  = 3 // cells of one subtask in the bar
	lanesDoneW  = 7
	lanesColGap = 2
)

// lanesColumns are the column edges of the list. A column of width 0 is not shown.
type lanesColumns struct {
	gutterX      int // the star gutter
	textEnd      int // the cell after the TASK column
	shownEnd     int // the cell after the part of the list that no drawer covers
	projX, projW int
	barX, barW   int
	doneX, doneW int
}

// lanesColumnsFor fits the columns in r. As r narrows SUBTASKS goes first, then PROJECT
// and last DONE; TASK always stays. shownW is the width that no drawer covers.
func lanesColumnsFor(r render.Rect, shownW int) lanesColumns {
	end := r.X + r.W - 1
	c := lanesColumns{gutterX: r.X + lanesEdgeW, textEnd: end, shownEnd: r.X + min(shownW, r.W)}
	if r.W >= 36 {
		c.doneW = lanesDoneW
	}
	if r.W >= 64 {
		c.projW = min(20, max(13, r.W*15/100))
	}
	if r.W >= 92 {
		c.barW = min(47, max(23, r.W*30/100))
	}
	x := end
	if c.doneW > 0 {
		c.doneX = x - c.doneW
		x = c.doneX - lanesColGap
	}
	if c.barW > 0 {
		c.barX = x - c.barW
		x = c.barX - lanesColGap
	}
	if c.projW > 0 {
		c.projX = x - c.projW
		x = c.projX - lanesColGap
	}
	c.textEnd = x
	return c
}

// lanesColumns are the columns of the list in r, or false in the split layout.
func (p *Page) lanesColumns(r render.Rect, s page.Snapshot) (lanesColumns, bool) {
	if !p.lanesLayout(s) {
		return lanesColumns{}, false
	}
	shown := r.W
	if p.canSplit(s) {
		shown = r.W - drawerWidth(r.W, s)
	}
	return lanesColumnsFor(r, shown), true
}

// lanesGapBefore leaves a blank line after an expanded top-level branch.
func lanesGapBefore(tasks []domain.Record, fv taskFoldView, i int) bool {
	return i > 0 && i < len(tasks) && taskDepth(tasks[i], fv) == 0 && taskDepth(tasks[i-1], fv) > 0
}

// layoutLanesRow lays out one row: always one line with the title cut, except while its
// title is edited, when it wraps in the part of the list that is in view, or while its
// notes are shown inline.
func (p *Page) layoutLanesRow(r render.Rect, pal render.Palette, cols lanesColumns, t domain.Record, fv taskFoldView, folding, selected, editing, visualLines bool, pills refpill.Set, s page.Snapshot) outlineLayout {
	depth := taskDepth(t, fv)
	foldW := fv.foldWidth(folding)
	lay := outlineLayout{kind: nodeClassic, markerW: 2}
	lay.foldX = cols.gutterX + render.StarGutterWidth + min(2*fv.shownDepth(depth, nodeClassic), max(0, r.W-42))
	lay.glyphX = lay.foldX + foldW
	lay.textX = lay.glyphX + lay.markerW
	lay.markAfter = p.markFollows(t, fv)
	if !lay.markAfter && p.hasTodayMark(t, fv) {
		lay.textX += 2
	}
	if editing {
		lay.right = min(r.X+r.W-1, cols.shownEnd-1)
		lay.textW = max(1, lay.right-lay.textX)
		p.b.setEditWrap(lay.textW, visualLines)
		caret, _ := p.b.editCaret()
		lay.lines, lay.curRow, lay.curCol = render.WrapCells(p.b.editText(), caret, lay.textW)
		return lay
	}
	lay.right = cols.textEnd
	badges, badgeW := p.rowGutterBadges(t, selected, pal, s)
	if badgeW > 0 && lay.right-badgeW-lay.textX >= 10 {
		lay.badges = badges
		lay.badgeW = badgeW
		lay.right -= badgeW
	}
	lay.textW = max(1, lay.right-lay.textX)
	if lay.markAfter {
		lay.textW = max(1, lay.textW-2)
	}
	lay.lines = []string{pills.Show(cmp.Or(firstLine(t.StringProp("title")), "(empty task)"))}
	lay.truncate = true
	if hasTaskNotes(t) && p.notesInlineExpanded(t.ID, s) {
		lay.noteLines, lay.noteOverflow = inlineNoteLines(t, lay.textW, defaultInlineNotesLines)
	}
	return lay
}

// drawLanesHeader names the columns above the list. The TASK label sits over the titles of
// the top-level rows.
func (p *Page) drawLanesHeader(c page.Canvas, list render.Rect, fv taskFoldView, folding bool, s page.Snapshot) {
	cols, ok := p.lanesColumns(list, s)
	if !ok {
		return
	}
	pal, y := c.Palette, list.Y-1
	taskX := cols.gutterX + render.StarGutterWidth + fv.foldWidth(folding) + 2
	c.Screen.DrawTruncated(taskX, y, max(0, cols.textEnd-taskX), "TASK", pal.Muted, pal.Bg, 0)
	if cols.projW > 0 {
		c.Screen.DrawTruncated(cols.projX, y, cols.projW, "PROJECT", pal.Muted, pal.Bg, 0)
	}
	if cols.barW > 0 {
		c.Screen.DrawTruncated(cols.barX, y, cols.barW, "SUBTASKS", pal.Muted, pal.Bg, 0)
	}
	if cols.doneW > 0 {
		label := "DONE"
		if fv.isSearched() {
			label = "FOUND"
		}
		c.Screen.DrawText(cols.doneX+cols.doneW-len(label), y, len(label), label, pal.Muted, pal.Bg, 0)
	}
}

// drawProjectStrip colours the left edge of a row by its project.
func drawProjectStrip(scr *render.Screen, x, y int, mark page.ProjectMark, bg vt.Color) {
	scr.DrawText(x, y, 1, "▎", mark.Color, bg, vt.AttrBold)
}

// drawLanesCells draws the PROJECT, SUBTASKS and DONE cells of the row of t at y.
func (p *Page) drawLanesCells(c page.Canvas, cols lanesColumns, y int, t domain.Record, mark page.ProjectMark, fv taskFoldView, bg vt.Color, s page.Snapshot) {
	pal := c.Palette
	if cols.projW > 0 && p.showsProject(t, mark, fv, s) {
		if mark.Assigned || fv.onlyRoots() || fv.isOpened() { // the lists of ui.tasks_list = roots stay calm
			c.Screen.DrawTruncated(cols.projX, y, cols.projW, mark.Title, mark.Color, bg, 0)
		} else {
			c.Screen.DrawBadge(cols.projX, y, cols.projX+cols.projW, mark.Title, pal.Bg, mark.Color, true)
		}
	}
	subs := p.index.subtasksOf(t.ID)
	if cols.doneW > 0 {
		count, col := doneRatio(subs, pal)
		if fv.onlyRoots() {
			count, col = p.rootCount(t, fv, pal)
		}
		w := min(cols.doneW, runewidth.StringWidth(count))
		c.Screen.DrawText(cols.doneX+cols.doneW-w, y, w, count, col, bg, 0)
	}
	if len(subs) == 0 || fv.isSearched() {
		return
	}
	segs := make([]render.Segment, len(subs))
	for i, st := range subs {
		segs[i] = subtaskSegment(st, pal)
	}
	if cols.barW > 0 {
		x, w := cols.barX, cols.barW
		if fit := render.SegmentsThatFit(w, lanesUnitW, true); len(segs) > fit {
			// Leave room for the count of the segments that do not fit.
			fit = render.SegmentsThatFit(w-5, lanesUnitW, true)
			more := fmt.Sprintf("+%d", len(segs)-fit)
			end := c.Screen.DrawSegmentBar(x, y, w-5, lanesUnitW, true, segs[:fit], bg)
			c.Screen.DrawText(end+1, y, runewidth.StringWidth(more), more, pal.Muted, bg, 0)
		} else {
			c.Screen.DrawSegmentBar(x, y, w, lanesUnitW, true, segs, bg)
		}
	}
}

// doneRatio is how many of the subtasks are done, such as 3/8, or nothing without any.
func doneRatio(subs []string, pal render.Palette) (string, vt.Color) {
	if len(subs) == 0 {
		return "", pal.TextDim
	}
	done := 0
	for _, st := range subs {
		if st == "done" {
			done++
		}
	}
	col := pal.TextDim
	if done == len(subs) {
		col = pal.Emerald
	}
	return fmt.Sprintf("%d/%d", done, len(subs)), col
}

// showsProject is true for a top-level row and for a subtask in another project than its parent.
func (p *Page) showsProject(t domain.Record, mark page.ProjectMark, fv taskFoldView, s page.Snapshot) bool {
	parentID := cmp.Or(fv.parent(t.ID), t.StringProp("parentId"))
	if parentID == "" {
		return true
	}
	parent, ok := s.Record(domain.Ref{Kind: "task", ID: parentID})
	if !ok {
		return true
	}
	of := projectMarkOf(parent, s)
	return of.Assigned != mark.Assigned || of.Title != mark.Title
}

// subtaskRank orders the segments of a bar: done first, todo last.
func subtaskRank(status string) int {
	switch status {
	case "done":
		return 0
	case "in_progress":
		return 1
	case "review":
		return 2
	case "blocked":
		return 3
	default:
		return 4
	}
}

// subtaskSegment is the bar piece of one subtask. A task still to do is a thin line.
func subtaskSegment(status string, pal render.Palette) render.Segment {
	if subtaskRank(status) == 4 {
		return render.Segment{Rune: '─', FG: pal.Muted}
	}
	return render.Segment{Rune: '━', FG: pal.StatusColor(status), Attr: vt.AttrBold}
}

// subtaskStatuses is the status of every direct subtask of each task, in bar order.
func subtaskStatuses(s page.Snapshot) map[string][]string {
	out := map[string][]string{}
	for t := range s.Records("task") {
		if parent := t.StringProp("parentId"); parent != "" && !isBlankSpacerTask(t) {
			out[parent] = append(out[parent], t.StringProp("status"))
		}
	}
	for id := range out {
		slices.SortStableFunc(out[id], func(a, b string) int { return cmp.Compare(subtaskRank(a), subtaskRank(b)) })
	}
	return out
}

// lanesColumnsOrNil is lanesColumns for the one renderer of the list: nil in the split layout.
func (p *Page) lanesColumnsOrNil(r render.Rect, s page.Snapshot) *lanesColumns {
	if cols, ok := p.lanesColumns(r, s); ok {
		return &cols
	}
	return nil
}
