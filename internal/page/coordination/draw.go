package coordination

import (
	"cmp"
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	headLines   = 5 // title, release turn, column names and the blank lines around them
	detailLines = 8
	colGap      = 2
)

// layout is how many lines each part of the page gets.
type layout struct{ rows, detail int }

func layoutFor(w, h int) (layout, bool) {
	if w < 40 || h < headLines+4 {
		return layout{}, false
	}
	detail := 0
	if h >= 20 {
		detail = detailLines
	}
	return layout{rows: h - headLines - detail, detail: detail}, true
}

// columns says where each cell of a row starts. A column with width 0 is left out.
type columns struct {
	who, what, status, branch, files, overlap, age     int
	whoW, whatW, statusW, branchW, filesW, overW, ageW int
}

func columnsFor(x, w int) columns {
	c := columns{whoW: 12, statusW: 9, filesW: 5, overW: 14, ageW: 4}
	switch {
	case w >= 150:
		c.whoW, c.branchW, c.filesW, c.overW = 24, 28, 10, 32
	case w >= 110:
		c.whoW, c.branchW, c.filesW, c.overW = 18, 20, 10, 22
	case w < 50:
		c.filesW, c.overW = 0, 0
	case w < 66:
		c.filesW = 0
	}
	c.whatW = w
	for _, width := range []int{c.whoW, c.statusW, c.branchW, c.filesW, c.overW, c.ageW} {
		if width > 0 {
			c.whatW -= width + colGap
		}
	}
	c.whatW = max(8, c.whatW)
	next := func(width int) int {
		at := x
		if width > 0 {
			x += width + colGap
		}
		return at
	}
	c.who, c.what, c.status = next(c.whoW), next(c.whatW), next(c.statusW)
	c.branch, c.files, c.overlap, c.age = next(c.branchW), next(c.filesW), next(c.overW), next(c.ageW)
	return c
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	lay, ok := layoutFor(r.W, r.H)
	if !ok {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "Coordination needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	x, w := r.X+3, r.W-6
	b, _ := p.board()
	p.drawHead(c, s.Now(), x, r.Y+1, w)
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: r.Y + headLines, W: r.W, H: lay.rows}, Scope: "page", Kind: "region", ID: "list"})
	if len(b.Items) == 0 {
		p.drawEmpty(c, x, r.Y+headLines, w)
		return
	}

	inner := x + render.StarGutterWidth
	cols := columnsFor(inner, w-render.StarGutterWidth)
	head := func(at, width int, text string) {
		if width > 0 {
			c.Screen.DrawTruncated(at, r.Y+headLines-1, width, text, pal.Muted, pal.Bg, 0)
		}
	}
	head(cols.who, cols.whoW, "WHO")
	head(cols.what, cols.whatW, "WHAT")
	head(cols.status, cols.statusW, "STATUS")
	head(cols.branch, cols.branchW, "BRANCH")
	head(cols.files, cols.filesW, "FILES")
	head(cols.overlap, cols.overW, "OVERLAP")
	head(cols.age, cols.ageW, "AGE")

	view := p.cursor
	cur, top := view.At(len(b.Items)), view.Top()
	y, bottom, drawn := r.Y+headLines, r.Y+headLines+lay.rows, 0
	for i := top; i < len(b.Items); i++ {
		height := rowHeight(b.Items, i, i == top)
		if y+height > bottom {
			break
		}
		if height > 1 {
			y += height - 2
			end := c.Screen.DrawTruncated(inner, y, w, strings.ToUpper(b.Heading(b.Items[i].Group)), pal.Cyan, pal.Bg, vt.AttrBold)
			if hint := p.doneHint(b); hint != "" && b.Items[i].Group == domain.WorkDone {
				c.Screen.DrawTruncated(end+2, y, x+w-end-2, hint, pal.Muted, pal.Bg, 0)
			}
			y++
		}
		p.drawRow(c, s, render.Rect{X: x, Y: y, W: w, H: 1}, cols, b.Items[i], i, i == cur && c.Live)
		y++
		drawn++
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+headLines-2, top, drawn, len(b.Items), pal, pal.Bg)
	if lay.detail > 0 {
		p.drawDetail(c, s, render.Rect{X: inner, Y: r.Y + r.H - lay.detail, W: w - render.StarGutterWidth, H: lay.detail}, b.Items[cur])
	}
}

// doneHint names the key that shows more or less of the finished work.
func (p *Page) doneHint(b domain.WorkBoard) string {
	switch {
	case b.DoneMore > 0:
		return "o shows all"
	case p.allDone && b.ShortDone().DoneMore > 0:
		return "o shows fewer"
	}
	return ""
}

// drawHead shows the repos and the release turn.
func (p *Page) drawHead(c page.Canvas, now time.Time, x, y, w int) {
	pal := c.Palette
	board, at := p.board()
	left := x
	if !c.Tabbed {
		left = c.Screen.DrawText(x, y, w, "Coordination", pal.Text, pal.Bg, vt.AttrBold) + 3
	}
	first := 0
	if len(p.boards)*24 > w {
		first = at // not all repos fit, so the chosen one comes first
	}
	for i := range p.boards {
		b := p.boards[(first+i)%len(p.boards)]
		if left >= x+w-6 {
			break
		}
		start := left
		n := len(b.Group(domain.WorkNow))
		if b.RepoID == domain.NoRepo { // all open lanes: this tab is there so that none is missed
			n += len(b.Group(domain.WorkPlanned)) + len(b.Group(domain.WorkNobody))
		}
		left = c.Screen.DrawFilterChip(left, y, x+w, fmt.Sprintf("%s %d", b.Repo, n), b.RepoID == board.RepoID, pal)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: start, Y: y, W: left - start - 1, H: 1}, Scope: "page", Kind: "tab", ID: b.RepoID, Index: i})
	}
	if board.RepoID == "" {
		return
	}
	if board.RepoID == domain.NoRepo {
		c.Screen.DrawTruncated(x, y+1, w, "No known repo. To link one, run in it: bright coordination report --lane-id ID", pal.Muted, pal.Bg, 0)
		return
	}
	turn, col := board.Release, pal.Muted
	text := turn.Text(now)
	switch {
	case turn.Freeable(now):
		col = pal.Orange
		text += "  ·  bright coordination free_release frees it"
	case turn.Held():
		col = pal.Emerald
	}
	next := c.Screen.DrawText(x, y+1, w, "Release turn", pal.Muted, pal.Bg, 0) + 2
	c.Screen.DrawTruncated(next, y+1, x+w-next, text, col, pal.Bg, 0)
}

func (p *Page) drawEmpty(c page.Canvas, x, y, w int) {
	pal := c.Palette
	lines := []string{
		"No agent works on code now.",
		"One shows up here when it runs: bright coordination report --title \"...\"",
		"or when it changes files in a git worktree that Bright knows.",
	}
	switch {
	case p.problem != "":
		lines = []string{"Could not read the repos: " + p.problem}
	case !p.loaded:
		lines = []string{"Reading the repos…"}
	}
	for i, line := range lines {
		c.Screen.DrawTruncated(x, y+i, w, line, pal.Muted, pal.Bg, 0)
	}
}

func (p *Page) drawRow(c page.Canvas, s page.Snapshot, r render.Rect, cols columns, it domain.WorkItem, i int, selected bool) {
	pal, bg, y := c.Palette, c.Palette.Bg, r.Y
	if selected {
		bg = pal.FocusBg
		c.Screen.FillRect(render.Rect{X: r.X - 1, Y: y, W: r.W + 2, H: 1}, ' ', pal.Text, bg, 0)
		c.Screen.SetCell(r.X-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	}
	rec, found := s.Record(it.Ref())
	starred := found && s.Starred(rec)
	c.Screen.DrawStarGutter(r.X, y, starred, bg, pal)

	text, dim, statusCol := pal.Text, pal.TextDim, pal.StatusColor(it.State())
	if it.Releasing {
		statusCol = pal.Amber
	}
	whoCol := dim
	if it.Group == domain.WorkNobody || it.Group == domain.WorkDone {
		text, dim, statusCol, whoCol = pal.Muted, pal.Muted, pal.Muted, pal.Muted
	}
	if it.Group == domain.WorkNobody {
		whoCol = pal.Orange // nobody is there to finish it
	}
	cell := func(at, width int, text string, fg vt.Color, attr vt.Attr) {
		if width > 0 {
			c.Screen.DrawTruncated(at, y, width, text, fg, bg, attr)
		}
	}
	cell(cols.who, cols.whoW, whoCell(it, cols.whoW), whoCol, 0)
	if it.LaneID == "" {
		cell(cols.what, cols.whatW, it.Name(), pal.Orange, vt.AttrItalic)
	} else {
		fg, attr := render.StarredText(starred, text, 0, pal)
		at, width := indented(it.Depth, cols.what, cols.whatW)
		if found {
			endX := page.DrawRightDots(c.Screen, at+10, at+width, y, rec, bg, pal, s)
			width = max(6, endX-at)
		}
		cell(at, width, it.Name(), fg, attr)
		used := runewidth.StringWidth(it.Name()) + 2
		if room := width - used; it.Parent != "" && room >= 10 {
			cell(at+used, room, "in "+it.Parent, pal.Muted, 0)
		}
	}
	cell(cols.status, cols.statusW, it.State(), statusCol, 0)
	cell(cols.branch, cols.branchW, it.Branch, dim, 0)
	files := it.FilesText()
	if cols.filesW < 10 {
		files, _, _ = strings.Cut(files, " ") // the line below the list tells planned files apart
	}
	cell(cols.files, cols.filesW, files, dim, 0)
	cell(cols.overlap, cols.overW, it.OverlapText(), pal.Orange, 0)
	cell(cols.age, cols.ageW, domain.AgeSince(it.UpdatedAt, s.Now()), dim, 0)
	if found {
		c.Screen.MarkRecord(rec, render.Rect{X: r.X, Y: y, W: r.W, H: 1})
	}
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X - 1, Y: y, W: r.W + 2, H: 1}, Scope: "page", Kind: "row", ID: it.Ref().ID, Index: i})
}

// indented is where the title of a lane starts below its parent, like in the outline of Tasks.
func indented(depth, at, width int) (int, int) {
	step := 3
	if width < 40 {
		step = 2
	}
	in := max(0, min(depth*step, width-12))
	return at + in, width - in
}

// whoCell keeps "closed" in view when the name of the pane is long. In a narrow column the name
// comes first: the heading says that no agent is there.
func whoCell(it domain.WorkItem, width int) string {
	const closed = " (closed)"
	name, was := strings.CutSuffix(it.Who(), closed)
	if !was || width < 18 {
		return name
	}
	if room := max(1, width-len(closed)); len([]rune(name)) > room {
		name = string([]rune(name)[:room-1]) + "…"
	}
	return name + closed
}

// drawDetail tells the whole line under the cursor.
func (p *Page) drawDetail(c page.Canvas, s page.Snapshot, r render.Rect, it domain.WorkItem) {
	pal := c.Palette
	y, end := r.Y+1, r.Y+r.H-1
	line := func(label, text string, fg vt.Color) {
		if text == "" || y >= end {
			return
		}
		c.Screen.DrawText(r.X, y, 10, label, pal.Muted, pal.Bg, 0)
		c.Screen.DrawTruncated(r.X+10, y, r.W-10, strings.Join(strings.Fields(text), " "), fg, pal.Bg, 0)
		y++
	}
	title := it.Name()
	if it.Parent != "" {
		title += "  ·  in " + it.Parent
	}
	if it.TaskID != "" {
		title += "  ·  task: " + s.TaskTitle(it.TaskID)
	}
	line("Work", title, pal.Text)
	if rec, ok := s.Record(it.Ref()); ok && y < end {
		if n := page.DrawDetailDots(c.Screen, r.X, y, r.W, rec, pal.Bg, pal, s); n > 0 {
			y += n
		}
	}
	line("Waits for", it.WaitingFor, pal.Amber)
	label := "Overlap"
	for i, o := range it.Overlaps {
		if i == 2 && len(it.Overlaps) > 3 {
			line("", fmt.Sprintf("and %d more", len(it.Overlaps)-i), pal.Orange)
			break
		}
		name := cmp.Or(o.Name, o.Who)
		if o.With.Kind != "lane" {
			name = o.Who
		}
		text := name + ": " + domain.SomeFiles(o.Files, o.FilesN)
		if o.SameFolder {
			text = name + " works in the same folder"
		}
		line(label, text, pal.Orange)
		label = ""
	}
	line("Note", it.Note, pal.TextDim)
	if len(it.Changed) > 0 {
		line("Files", domain.SomeFiles(it.Changed, it.ChangedN), pal.TextDim)
	} else if it.Group != domain.WorkDone {
		line("Files", strings.Join(it.Declared, ", "), pal.TextDim)
	}
	line("Folder", domain.ShortCwd(it.Path), pal.TextDim)
	if it.RepoBy != "" {
		line("Repo", "known from "+it.RepoBy, pal.TextDim)
	}
	c.Screen.DrawTruncated(r.X, end, r.W, "enter lane · a agent · t task · e edit · o all done · tab repo · r reread", pal.Muted, pal.Bg, 0)
}
