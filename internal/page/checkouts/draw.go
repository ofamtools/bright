package checkouts

import (
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/filelist"
	"bright/internal/page/list"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	headLines   = 5 // as on Coordination, so that the list starts on the same line in every tab
	detailLines = 8
	stripWidth  = 2 // the colour of the project, before the first column
)

// layout is how many lines each part of a page gets.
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

type (
	column  = list.Column
	columns = list.Columns
)

func drawHeads(c page.Canvas, cols columns, y int) {
	for _, col := range cols {
		x := col.X
		if col.Right {
			x += max(0, col.W-len(col.Head))
		}
		c.Screen.DrawTruncated(x, y, col.W, col.Head, c.Palette.Muted, c.Palette.Bg, 0)
	}
}

// frame is where the parts of a page are.
type frame struct {
	x, y, w       int // the head
	top           int // the first row of the list
	inner, innerW int // the columns, after the gutter and the strip
	detailY       int
}

func frameFor(c page.Canvas, lay layout) frame {
	r := c.Area
	f := frame{x: r.X + 3, y: r.Y + 1, w: r.W - 6, top: r.Y + headLines, detailY: r.Y + r.H - lay.detail}
	f.inner = f.x + render.StarGutterWidth + stripWidth
	f.innerW = f.w - render.StarGutterWidth - stripWidth
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: f.top, W: r.W, H: lay.rows}, Scope: "page", Kind: "region", ID: "list"})
	return f
}

// title names the page where no tab does, and returns where the next text starts.
func (f frame) title(c page.Canvas, name string) int {
	if c.Tabbed {
		return f.x
	}
	return c.Screen.DrawText(f.x, f.y, f.w, name, c.Palette.Text, c.Palette.Bg, vt.AttrBold) + 3
}

// text draws on the first line, as far as there is room, and returns where it ends.
func (f frame) text(c page.Canvas, x int, text string, fg vt.Color, attr vt.Attr) int {
	return f.textAt(c, x, f.y, text, fg, attr)
}

func (f frame) textAt(c page.Canvas, x, y int, text string, fg vt.Color, attr vt.Attr) int {
	return c.Screen.DrawTruncated(x, y, max(0, f.x+f.w-x), text, fg, c.Palette.Bg, attr)
}

// left is where the text of the head starts.
func (f frame) left() int { return f.x }

// below is the frame with its head one line lower.
func (f frame) below() frame {
	f.y++
	return f
}

// names is from where to where a row has its columns.
func (f frame) names() (x, end int) { return f.inner, f.inner + f.innerW }

// place is where a list of files with lines rows goes.
func (f frame) place(lines int) filelist.Place {
	return filelist.Place{X: f.inner, Y: f.top, W: f.innerW, H: lines, Gutter: f.inner - f.x + 1}
}

// fileHeads draws the column names of a list of files and returns the columns.
func (f frame) fileHeads(c page.Canvas) list.Columns {
	cols := filelist.Columns(f.inner, f.innerW, false)
	filelist.Heads(filelist.Pen{Screen: c.Screen, Palette: c.Palette, BG: c.Palette.Bg, Y: f.top - 1}, cols)
	return cols
}

// gutter draws the star and the colour of the project before a row.
func (f frame) gutter(pen filelist.Pen, starred bool, strip vt.Color) {
	pen.Screen.DrawStarGutter(f.x, pen.Y, starred, pen.BG, pen.Palette)
	pen.Screen.SetCell(f.x+render.StarGutterWidth, pen.Y, vt.Cell{Rune: '▎', FG: strip, BG: pen.BG, Width: 1})
}

// rule is the line above the detail.
func (f frame) rule(c page.Canvas) {
	c.Screen.DrawHLine(f.x, f.detailY, f.w, c.Palette.Border, c.Palette.Bg)
}

// chip draws one view on the first line, as far as there is room.
func (f frame) chip(c page.Canvas, x int, label string, i int, on bool) int {
	if x >= f.x+f.w-6 {
		return x
	}
	next := c.Screen.DrawFilterChip(x, f.y, f.x+f.w, label, on, c.Palette)
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: f.y, W: next - x - 1, H: 1}, Scope: "page", Kind: "tab", Index: i})
	return next
}

func (f frame) note(c page.Canvas, text string) {
	c.Screen.DrawTruncated(f.x, f.y+1, f.w, text, c.Palette.Muted, c.Palette.Bg, 0)
}

// heads draws the column names and returns the columns that fit.
func (f frame) heads(c page.Canvas, fit func(x, w int) columns) columns {
	cols := fit(f.inner, f.innerW)
	drawHeads(c, cols, f.top-1)
	return cols
}

func (f frame) scroll(c page.Canvas, top, drawn, total int) {
	c.Screen.DrawScrollBadge(f.x+f.w, f.top-2, top, drawn, total, c.Palette, c.Palette.Bg)
}

func (f frame) empty(c page.Canvas, s page.Snapshot, trouble, text string) {
	switch {
	case trouble != "":
		text = trouble
	case strings.TrimSpace(s.Search()) != "":
		text = "Nothing matches the search. esc clears it."
	}
	c.Screen.DrawTruncated(f.x, f.top, f.w, text, c.Palette.Muted, c.Palette.Bg, 0)
}

// row draws the background, the star and the project colour of a line, ready for its cells. y
// counts from the top of the list.
func (f frame) row(c page.Canvas, s page.Snapshot, y int, rec domain.Record, mark page.ProjectMark, i int, selected bool) row {
	pal, bg := c.Palette, c.Palette.Bg
	y += f.top
	area := render.Rect{X: f.x - 1, Y: y, W: f.w + 2, H: 1}
	if selected {
		bg = pal.FocusBg
		c.Screen.FillRect(area, ' ', pal.Text, bg, 0)
		c.Screen.SetCell(area.X, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
	}
	starred := rec.ID != "" && s.Starred(rec)
	c.Screen.DrawStarGutter(f.x, y, starred, bg, pal)
	strip := pal.Border
	if mark.Assigned {
		strip = mark.Color
	}
	c.Screen.SetCell(f.inner-stripWidth, y, vt.Cell{Rune: '▎', FG: strip, BG: bg, Width: 1})
	c.Screen.MarkRecord(rec, area)
	c.Screen.AddHit(render.HitZone{Rect: area, Scope: "page", Kind: "row", ID: rec.ID, Index: i})
	return row{screen: c.Screen, pal: pal, rec: rec, bg: bg, y: y, selected: selected, starred: starred}
}

// row draws the cells of one line.
type row struct {
	screen            *render.Screen
	pal               render.Palette
	rec               domain.Record
	bg                vt.Color
	y                 int
	selected, starred bool
}

// name is the colour of the name: readable on the line with the cursor.
func (r row) name(fg vt.Color) vt.Color {
	if r.selected {
		return r.pal.Text
	}
	return fg
}

func (r row) attr() vt.Attr {
	if r.selected {
		return bold
	}
	return 0
}

func (r row) text(x, w int, text string, fg vt.Color, attr vt.Attr) int {
	if w <= 0 {
		return x
	}
	return r.screen.DrawTruncated(x, r.y, w, text, fg, r.bg, attr)
}

func (r row) cell(col column, text string, fg vt.Color) {
	if col.W <= 0 {
		return
	}
	x := col.X
	if col.Right {
		x += max(0, col.W-runewidth.StringWidth(text))
	}
	r.text(x, col.X+col.W-x, text, fg, 0)
}

func (r row) badge(col column, text string, fg, bg vt.Color) {
	if col.W > len(text)+1 {
		r.screen.DrawBadge(col.X, r.y, col.X+col.W, text, fg, bg, true)
	} else {
		r.cell(col, strings.ToLower(text), bg)
	}
}

// mark draws the sign and colour of a state.
func (r row) mark(x int, state string) int {
	glyph := "○"
	if spec, ok := domain.LookupStatusIndicator(state); ok {
		glyph = spec.Glyph
	}
	return r.text(x, 2, glyph, r.pal.StatusColor(state), 0) + 1
}

// agents names the first agent and counts the others.
func (r row) agents(col column, panes []domain.WorkPane) {
	if col.W == 0 || len(panes) == 0 {
		return
	}
	w, more := col.W, ""
	if len(panes) > 1 {
		more = fmt.Sprintf("+%d", len(panes)-1)
		w -= len(more) + 1
	}
	x := r.mark(col.X, panes[0].Status)
	x = r.text(x, col.X+w-x, panes[0].Name, r.pal.TextDim, 0)
	r.text(x+1, len(more), more, r.pal.Muted, 0)
}

// bar draws one piece for each state, as the lanes on Tasks have it.
func (r row) bar(col column, states []string) {
	if col.W == 0 || len(states) == 0 {
		return
	}
	segs := make([]render.Segment, len(states))
	for i, state := range states {
		segs[i] = render.Segment{Rune: '━', FG: r.pal.StatusColor(state), Attr: bold}
		if state == "planned" || state == "idle" {
			segs[i] = render.Segment{Rune: '─', FG: r.pal.Muted}
		}
	}
	w := col.W
	if fit := render.SegmentsThatFit(w, 3, true); len(segs) > fit {
		w -= 4
		fit = max(0, render.SegmentsThatFit(w, 3, true))
		r.text(col.X+w+1, 3, fmt.Sprintf("+%d", len(segs)-fit), r.pal.Muted, 0)
		segs = segs[:fit]
	}
	r.screen.DrawSegmentBar(col.X, r.y, w, 3, true, segs, r.bg)
}

func mergedInto(t domain.WorkTree) string {
	into := strings.TrimPrefix(t.MergedInto, "origin/")
	if into == "" {
		return "merged"
	}
	return into
}

// detail tells the whole line under the cursor, below the list.
type detail struct {
	c         page.Canvas
	x, w      int
	y, bottom int
}

func (f frame) detail(c page.Canvas) *detail {
	return &detail{c: c, x: f.inner - stripWidth, w: f.innerW + stripWidth, y: f.detailY + 1, bottom: f.detailY + detailLines - 1}
}

func (d *detail) hint(text string) {
	d.c.Screen.DrawTruncated(d.x, d.bottom, d.w, text, d.c.Palette.Muted, d.c.Palette.Bg, 0)
}

func (d *detail) line(label, text string, fg vt.Color) {
	if text == "" || d.y >= d.bottom {
		return
	}
	d.c.Screen.DrawText(d.x+2, d.y, 8, label, d.c.Palette.Muted, d.c.Palette.Bg, 0)
	d.c.Screen.DrawTruncated(d.x+10, d.y, d.w-10, strings.Join(strings.Fields(text), " "), fg, d.c.Palette.Bg, 0)
	d.y++
}

// head is the name with its badges, and one line of facts.
func (d *detail) head(name string, mark page.ProjectMark, badges func(x int), facts ...string) {
	pal := d.c.Palette
	strip := pal.Border
	if mark.Assigned {
		strip = mark.Color
	}
	d.c.Screen.DrawText(d.x, d.y, 1, "▎", strip, pal.Bg, 0)
	badges(d.c.Screen.DrawTruncated(d.x+2, d.y, max(10, d.w-34), name, pal.Text, pal.Bg, bold) + 2)
	facts = slices.DeleteFunc(facts, func(f string) bool { return f == "" })
	d.c.Screen.DrawTruncated(d.x+2, d.y+1, d.w-2, strings.Join(facts, " · "), pal.TextDim, pal.Bg, 0)
	d.y += 2
}

func (d *detail) badge(x int, on bool, yes, no string, col vt.Color) int {
	pal := d.c.Palette
	if on {
		return d.c.Screen.DrawBadge(x, d.y, d.x+d.w, yes, pal.Bg, col, true) + 1
	}
	return d.c.Screen.DrawBadge(x, d.y, d.x+d.w, no, pal.TextDim, pal.SurfaceHi, true) + 1
}

func (d *detail) tree(s page.Snapshot, t domain.WorkTree) {
	pal, now := d.c.Palette, s.Now()
	rec, _ := s.Record(domain.Ref{Kind: "worktree", ID: t.ID})
	path := domain.ShortCwd(t.Path)
	if t.Removed {
		path = "was at " + path
	}
	ahead := ""
	if t.Ahead > 0 && !t.Main {
		ahead = count(t.Ahead, "commit") + " ahead"
	}
	d.head(t.Branch, s.ProjectMark(rec), func(x int) {
		if t.Main {
			d.badge(x, false, "", "MAIN CHECKOUT", pal.Teal)
			return
		}
		x = d.badge(x, t.Done, "✔ DONE", "NOT DONE", pal.Emerald)
		x = d.badge(x, t.Merged, "◆ MERGED", "NOT MERGED", pal.Teal)
		if t.Removed {
			d.badge(x, false, "", "REMOVED FROM DISK", pal.Muted)
		}
	}, t.Repo, t.EditsText(), ahead, path)
	if n := page.DrawDetailDots(d.c.Screen, d.x+2, d.y, d.w-2, rec, pal.Bg, pal, s); n > 0 {
		d.y += n
	}
	if t.TaskID != "" {
		d.line("Task", s.TaskTitle(t.TaskID), pal.Text)
	}
	d.agentLine(t.Panes)
	d.laneLine(t.Lanes)
	when := "known for " + domain.AgeSince(t.Since, now) + " · last change " + domain.AgeSince(t.ChangedAt, now)
	if t.Merged && !t.MergedAt.IsZero() {
		when += " · merged into " + t.MergedInto + " " + domain.AgeSince(t.MergedAt, now)
	}
	d.line("Age", when, pal.TextDim)
}

func (d *detail) repo(s page.Snapshot, repo domain.WorkRepo) {
	pal, now := d.c.Palette, s.Now()
	rec, _ := s.Record(domain.Ref{Kind: "repo", ID: repo.ID})
	mark := s.ProjectMark(rec)
	d.head(repo.Name, mark, func(x int) { d.badge(x, false, "", "⑂ "+repo.Branch, pal.Muted) }, domain.ShortCwd(repo.Path), rec.StringProp("remote"), mark.Title)
	if n := page.DrawDetailDots(d.c.Screen, d.x+2, d.y, d.w-2, rec, pal.Bg, pal, s); n > 0 {
		d.y += n
	}
	col := pal.TextDim
	if repo.Release.Freeable(now) {
		col = pal.Orange
	} else if repo.Release.Held() {
		col = pal.Emerald
	}
	d.line("Release", repo.Release.Text(now), col)
	d.agentLine(repo.Panes())
	d.laneLine(repo.Lanes)
}

func (d *detail) agentLine(panes []domain.WorkPane) {
	names := make([]string, len(panes))
	for i, p := range panes {
		names[i] = p.Name
	}
	label := "Agent"
	if len(panes) > 1 {
		label = "Agents"
	}
	d.line(label, strings.Join(names, ", "), d.c.Palette.TextDim)
}

func (d *detail) laneLine(lanes []domain.WorkLane) {
	var open, closed []string // the newest first
	for _, l := range slices.Backward(lanes) {
		text := l.Title + " (" + l.Status + ")"
		if domain.OpenLaneStatus(l.Status) {
			open = append(open, text)
		} else {
			closed = append(closed, text)
		}
	}
	label := "Lane"
	if len(lanes) > 1 {
		label = "Lanes"
	}
	d.line(label, strings.Join(append(open, closed...), " · "), d.c.Palette.TextDim)
}
