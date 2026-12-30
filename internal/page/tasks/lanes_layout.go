package tasks

import (
	"cmp"
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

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

// drawLanesHeader names the columns above the list. The TASK label sits over the titles of
// the top-level rows.
func (p *Page) drawLanesHeader(c page.Canvas, list render.Rect, fv taskFoldView, folding bool, s page.Snapshot) {
	cols, ok := p.lanesColumns(list, s)
	if !ok {
		return
	}
	line := newBar(list.W)
	line.skip(cols.gutterX + render.StarGutterWidth + fv.foldWidth(folding) + 2 - list.X)
	line.most(cols.textEnd-list.X-line.used(), "TASK", "muted", "")
	at := func(x, w int, label string) {
		if w > 0 {
			line.to(x-list.X).most(w, label, "muted", "")
		}
	}
	at(cols.projX, cols.projW, "PROJECT")
	at(cols.barX, cols.barW, "SUBTASKS")
	label := "DONE"
	if fv.isSearched() {
		label = "FOUND"
	}
	at(cols.doneX+cols.doneW-len(label), min(cols.doneW, 1)*len(label), label)
	p.drawBar(c, list.X, list.Y-1, list.W, "", line, s)
}

// drawLanesCells draws the PROJECT, SUBTASKS and DONE cells of the row of t at y. The columns count from left.
func (p *Page) drawLanesCells(c page.Canvas, cols lanesColumns, left, y int, t domain.Record, mark page.ProjectMark, fv taskFoldView, bg vt.Color, s page.Snapshot) {
	pal := c.Palette
	if cols.projW > 0 && p.showsProject(t, mark, fv, s) {
		if mark.Assigned || fv.onlyRoots() || fv.isOpened() { // the lists of ui.tasks_list = roots stay calm
			c.Screen.DrawTruncated(left+cols.projX, y, cols.projW, mark.Title, mark.Color, bg, 0)
		} else {
			c.Screen.DrawBadge(left+cols.projX, y, left+cols.projX+cols.projW, mark.Title, pal.Bg, mark.Color, true)
		}
	}
	subs := p.index.subtasksOf(t.ID)
	if cols.doneW > 0 {
		count, col := doneRatio(subs, pal)
		if fv.onlyRoots() {
			count, col = p.rootCount(t, fv, pal)
		}
		w := min(cols.doneW, runewidth.StringWidth(count))
		c.Screen.DrawText(left+cols.doneX+cols.doneW-w, y, w, count, col, bg, 0)
	}
	if len(subs) == 0 || fv.isSearched() {
		return
	}
	segs := make([]render.Segment, len(subs))
	for i, st := range subs {
		segs[i] = subtaskSegment(st, pal)
	}
	if cols.barW > 0 {
		x, w := left+cols.barX, cols.barW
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

// subtaskState captures the resolved state presentation of one direct subtask for progress bars.
// Kept methodless so strict encapsulation treats it as pure data.
type subtaskState struct {
	status   string
	color    string
	terminal bool
	initial  bool
}

// doneRatio is how many of the subtasks are done, such as 3/8, or nothing without any.
func doneRatio(subs []subtaskState, pal render.Palette) (string, vt.Color) {
	if len(subs) == 0 {
		return "", pal.TextDim
	}
	done := 0
	for _, st := range subs {
		if st.terminal {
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

// subtaskRank orders the segments of a bar: terminal/done first, initial/todo last.
func subtaskRank(st subtaskState) int {
	if st.terminal {
		return 0
	}
	switch st.status {
	case "in_progress":
		return 1
	case "review":
		return 2
	case "blocked":
		return 3
	}
	if st.initial {
		return 4
	}
	return 2
}

// subtaskSegment is the bar piece of one subtask. A task still to do is a thin line.
func subtaskSegment(st subtaskState, pal render.Palette) render.Segment {
	if subtaskRank(st) == 4 {
		return render.Segment{Rune: '─', FG: pal.Muted}
	}
	col := pal.StatusColor(st.status)
	if st.color != "" && col == pal.TextDim {
		col = pal.SemanticColor(st.color)
	}
	return render.Segment{Rune: '━', FG: nonFocusGutterColor(col, pal), Attr: vt.AttrBold}
}

// subtaskStatuses is the status of every direct subtask of each task, in bar order.
func subtaskStatuses(s page.Snapshot) map[string][]subtaskState {
	out := map[string][]subtaskState{}
	for t := range s.Records("task") {
		if parent := t.StringProp("parentId"); parent != "" && !isBlankSpacerTask(t) {
			cfg := checklistConfigFor(t, s)
			raw := t.StringProp("status")
			matched, idx := listStateIndex(cfg.states, raw)
			st := subtaskState{
				status:   raw,
				color:    matched.Color,
				terminal: idx >= 0 && matched.Terminal,
				initial:  idx == 0 || (idx < 0 && raw != "in_progress" && raw != "review" && raw != "blocked" && raw != "done"),
			}
			out[parent] = append(out[parent], st)
		}
	}
	for id := range out {
		slices.SortStableFunc(out[id], func(a, b subtaskState) int { return cmp.Compare(subtaskRank(a), subtaskRank(b)) })
	}
	return out
}
