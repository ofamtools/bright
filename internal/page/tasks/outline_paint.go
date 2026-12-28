package tasks

import (
	"cmp"
	_ "embed"
	"fmt"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/declarative"
	"bright/internal/page/refpill"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/tui/presenter"
	"bright/internal/tui/value"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// The view of the list says where the parts of a row are. What needs more than words and tones is painted
// here: titles with pills, gradients and what a search found, and the text that is edited.

//go:embed views/outline.json
var outlineView []byte

// outlineCanvases are the names of the canvases in views/outline.json.
var outlineCanvases = []string{"bar", "marker", "title", "today", "text", "badges", "tags", "cells", "strip", "dots", "hit"}

// withList gives a page the host of its list.
func (p *Page) withList() *Page {
	painters := map[string]declarative.Painter{}
	for _, name := range outlineCanvases {
		painters[name] = func(at declarative.Place) { p.painting(name, at) }
	}
	p.list = declarative.New(declarative.Spec{
		View: outlineView, Arrange: presenter.NewOutline, Painters: painters,
		Read: func(page.Snapshot) declarative.Reading { return p.reading },
	})
	return p
}

// shownRow is a part of the list that is in sight: a task, one that is pinned, or the Done divider.
type shownRow struct {
	laid               outlineRow
	is                 string
	task               domain.Record
	at                 int // among the tasks
	space, skip        int // empty lines above it, and lines of it that are out of sight above
	main, sub, dots    int // lines in sight
	blank, on          bool
	mark               page.ProjectMark
	back               vt.Color
	bar, marker, title styled
	running            bool
}

// atTop says whether its first line is in sight.
func atTop(r shownRow) bool { return r.skip == 0 && r.main > 0 || r.is == "pin" }

// styled is a text with colors of its own.
type styled struct {
	text string
	fg   vt.Color
	attr vt.Attr
}

// inSight are the parts of the list to draw. scrolled are the first task in sight and how many are.
func (p *Page) inSight(ol outline, c page.Canvas, s page.Snapshot) (out []shownRow, first, count int) {
	list := p.oScroll.present(heightsOf(ol), ol.pins)
	win, _ := list.Window(ol.size.H)
	var pins []int
	if l, ok := list.(presenter.PinnedPresenter); ok {
		pins, _ = l.Pinned(ol.size.H)
	}
	from := win.Top
	if win.First > 0 {
		from += ol.rows[win.First-1].end
	}
	to := from - len(pins) + ol.size.H
	for _, i := range pins {
		t := ol.tasks[i]
		row := shownRow{laid: p.place(ol, t), is: "pin", task: t, at: i}
		row.marker, row.title = pinStyle(row.laid.kind, t, s, c.Palette)
		out = append(out, row)
	}
	y := from
	for i := win.First; i < len(ol.rows) && ol.rows[i].start-ol.rows[i].above < to; i++ {
		row := ol.rows[i]
		if rule := row.start - doneDividerRowOffset; ol.fv.isDoneDividerBefore(i) && rule >= y && rule < to {
			out = append(out, shownRow{is: "divider", space: rule - y})
			y = rule + 1
		}
		if row.start >= to {
			break
		}
		if count++; count == 1 {
			first = i
		}
		at := shownRow{laid: row, is: "task", task: ol.tasks[i], at: i, space: max(0, row.start-y), skip: max(0, y-row.start)}
		inView := func(line, n int) int { return max(0, min(to, line+n)-max(y, line)) }
		at.main = inView(row.start, textLines(row))
		at.sub = inView(row.start+textLines(row), subLines(row))
		at.dots = inView(row.end-row.dotRows, row.dotRows)
		p.styleRow(ol, &at, c.Palette, s)
		out, y = append(out, at), row.end
	}
	return out, first, count
}

// drawOutline draws the list, and beside its title which part of it is in sight.
func (p *Page) drawOutline(c page.Canvas, r render.Rect, ol outline, s page.Snapshot) {
	rows, first, count := p.inSight(ol, c, s)
	p.painting = func(name string, at declarative.Place) { p.paintRow(name, ol, rows[at.Line], at) }
	p.reading = declarative.Reading{Lines: make([]declarative.Line, len(rows)), Values: func() []value.Field { return outlineValues(ol) }}
	for i, row := range rows {
		p.reading.Lines[i] = declarative.Line{
			Key: row.is + strconv.Itoa(row.at), Record: row.task, Height: row.space + max(1, row.main+row.sub+row.dots),
			Values: func() []value.Field { return rowValues(ol, row) },
		}
	}
	c.Area = r
	p.list.Reset()
	p.list.Draw(c, s)
	above := 1
	if ol.modal || ol.cols != nil { // the row above the list names the columns, or is a line
		above = 2
	}
	if ol.modal || r.W >= 86 {
		c.Screen.DrawScrollBadge(r.X+r.W-1, r.Y-above, first, count, len(ol.tasks), c.Palette, c.Palette.Surface)
	}
}

func outlineValues(ol outline) []value.Field {
	return []value.Field{declarative.Flag("modal", ol.modal), declarative.Flag("columns", ol.cols != nil)}
}

func number(name string, n int) value.Field { return value.Field{Name: name, Value: value.IntOf(n)} }

// rowValues are what the view asks about a row.
func rowValues(ol outline, r shownRow) []value.Field {
	strip := 0
	if ol.cols != nil {
		strip = lanesEdgeW - 1
	}
	out := []value.Field{declarative.Text("is", r.is), number("space", r.space), number("strip", strip), number("edge", strip+1)}
	if r.is == "divider" {
		label := fmt.Sprintf("Done (%d)", ol.fv.doneCount())
		return append(out, declarative.Text("label", label), declarative.Flag("ruled", ol.size.W-2-strip >= len(label)+7))
	}
	top, arrow, cells := atTop(r), "", 0
	switch {
	case !top:
	case ol.fv.isHeading(r.task.ID) && !r.blank:
		arrow = "‹"
	case !ol.folding || !ol.fv.hasTree() || !ol.fv.hasChildren(r.task.ID):
	case r.is == "task" && r.laid.folded:
		arrow = "▸"
	default:
		arrow = "▾"
	}
	if ol.cols != nil {
		cells = ol.size.W - 1 - ol.cols.textEnd
	}
	status, priority := r.task.StringProp("status"), r.task.StringProp("priority")
	return append(out,
		number("main", r.main), number("sub", r.sub), number("dots", r.dots), number("indent", r.laid.indent), number("foldW", r.laid.foldW),
		number("markerW", r.laid.markerW), number("markW", r.laid.markW), number("badgeW", r.laid.badgeW), number("tagsW", r.laid.tagsW), number("prioW", r.laid.prioW),
		number("statusW", r.laid.statusW), number("cellsW", cells), declarative.Flag("starred", top && r.task.BoolProp("starred")),
		declarative.Flag("on", r.on), declarative.Flag("lit", r.laid.selected), declarative.Flag("head", top && !r.blank), declarative.Flag("aside", top && !r.blank && !r.laid.editing),
		declarative.Flag("roomy", ol.size.W-2-r.laid.textX > 10), declarative.Text("arrow", arrow),
		declarative.Toned("status", status, status), declarative.Toned("priority", priority, priority),
	)
}

// paintRow draws a canvas of a row in sight.
func (p *Page) paintRow(name string, ol outline, row shownRow, at declarative.Place) {
	scr, pal, s := at.Canvas.Screen, at.Canvas.Palette, at.Snapshot
	r, t := at.Rect, row.task
	owner := render.Rect{X: r.X, Y: r.Y, W: ol.size.W, H: 1}
	if owner.X = at.Canvas.Area.X; ol.modal {
		owner.W--
	}
	switch name {
	case "bar":
		paintBar(ol, row, at)
	case "marker":
		if atTop(row) && !row.blank {
			scr.DrawText(r.X, r.Y, row.laid.markerW, row.marker.text, row.marker.fg, at.Back, row.marker.attr)
		}
	case "title":
		scr.DrawTruncated(r.X, r.Y, r.W, row.title.text, row.title.fg, at.Back, row.title.attr)
	case "today":
		if row.laid.markW > 0 && atTop(row) && !row.blank {
			paintToday(ol, t, r.X, r.Y, at)
		}
	case "text":
		if !row.blank {
			p.paintText(ol, row, at)
		}
		if row.laid.markAfter && atTop(row) && !row.blank {
			paintToday(ol, t, r.X+min(row.laid.textW, runewidth.StringWidth(row.laid.lines[0]))+1, r.Y, at)
		}
	case "badges":
		drawOutlineBadges(scr, r.X+1, r.Y, owner, t, row.laid.badges, at.Back)
	case "tags":
		if row.laid.tagsW > 0 {
			drawTagChips(scr, r.X+1, r.Y, r.X+row.laid.tagsW-1, t.Tags(), pal, s)
		}
	case "cells":
		p.drawLanesCells(at.Canvas, *ol.cols, owner.X, r.Y, t, row.mark, ol.fv, at.Back, s)
	case "strip":
		if row.sub > 0 {
			p.paintStrip(ol, row, owner, at)
		}
	case "dots":
		if row.laid.dotRows > 0 && row.dots == row.laid.dotRows {
			drawInlineDots(scr, r.X+2, r.Y, r.W-3, row.laid.dotRows, t, pal.Bg, pal, s)
		}
	case "hit":
		scope := "page"
		if ol.modal {
			scope = "modal"
		}
		owner.H = r.H
		scr.AddHit(render.HitZone{Rect: owner, Scope: scope, Kind: "task_row", ID: t.ID, Index: row.at})
		if row.is == "task" && ol.fv.isHeading(t.ID) {
			back := render.Rect{X: r.X, Y: r.Y, W: row.laid.textX - row.laid.markerW - row.laid.markW, H: 1}
			scr.AddHit(render.HitZone{Rect: back, Scope: scope, Kind: "all_tasks", ID: t.ID})
		}
	}
}

// paintBar draws the focus bar, or else the color of the status, and in the lanes layout that of the project.
func paintBar(ol outline, row shownRow, at declarative.Place) {
	scr, x := at.Canvas.Screen, at.Rect.X
	for i := range row.main {
		y, line := at.Rect.Y+i, row.skip+i
		switch {
		case row.on && ol.modal:
			scr.DrawText(x, y, 1, "▌", at.Canvas.Palette.Focus, row.back, 0)
		case row.on:
			scr.DrawText(x, y, 1, "▌", at.Canvas.Palette.Focus, row.back, vt.AttrBold)
		case line >= len(row.laid.lines) || row.bar.text == "":
		case line == 0 || ol.cols != nil:
			scr.DrawText(x, y, 1, row.bar.text, row.bar.fg, row.back, row.bar.attr)
		default:
			scr.DrawText(x, y, 1, "▏", row.bar.fg, row.back, vt.AttrDim)
		}
		if ol.cols != nil {
			scr.DrawText(x+1, y, 1, "▎", row.mark.Color, row.back, vt.AttrBold)
		}
	}
}

// paintToday draws whether a task is on Today, was on another day, or is there because of a parent.
func paintToday(ol outline, t domain.Record, x, y int, at declarative.Place) {
	pal := at.Canvas.Palette
	mark := styled{"◌", pal.Muted, 0}
	if ol.fv.todayByParent(t.ID) {
		mark.text = "☀"
	} else if t.StringProp("todayDate") == todayISO(at.Snapshot) {
		mark = styled{"☀", pal.Amber, vt.AttrBold}
	}
	at.Canvas.Screen.DrawText(x, y, 2, mark.text, mark.fg, at.Back, mark.attr)
}

// paintText draws the lines of a task in sight, and its notes below them.
func (p *Page) paintText(ol outline, row shownRow, at declarative.Place) {
	scr, pal, x, w := at.Canvas.Screen, at.Canvas.Palette, at.Rect.X, row.laid.textW
	found := tasksLeftMatcher(at.Snapshot)
	if !at.Snapshot.Flag("ui.filter_highlight", true) {
		found = domain.FilterMatcher{}
	}
	for i := range row.main {
		y, n := at.Rect.Y+i, row.skip+i
		if note := n - len(row.laid.lines); note >= 0 {
			drawInlineNoteLine(scr, x, y, max(0, ol.size.W-1-row.laid.textX), row.laid.noteLines[note], note == 0, row.laid.noteOverflow && note == len(row.laid.noteLines)-1, at.Back, pal)
			continue
		}
		line, fg, attr := row.laid.lines[n], row.title.fg, row.title.attr
		switch spans := found.Spans(line); {
		case row.laid.editing:
			scr.DrawText(x, y, w, line, pal.Emerald, at.Back, vt.AttrBold)
			if n == row.laid.curRow {
				scr.SetCursor(x+min(row.laid.curCol, max(w-1, 0)), y, true)
			}
		case row.laid.overflow && n == len(row.laid.lines)-1:
			scr.DrawTruncated(x, y, w, line, pal.Muted, at.Back, vt.AttrItalic)
		case refpill.Has(line):
			look := refpill.Look{FG: fg, BG: at.Back, Attrs: attr, Live: row.laid.selected, Cut: row.laid.truncate}
			if !ol.modal {
				look.Scope = "page"
			}
			if row.running {
				look.Plain = p.gradient.painter(scr, at.Back, attr, pal)
			}
			ol.pills.Draw(scr, x, y, w, line, look, pal)
		case len(spans) > 0:
			searchbox.DrawHighlighted(scr, x, y, w, line, fg, at.Back, attr, spans, pal, true)
		case row.running:
			drawGradientText(scr, x, y, w, line, at.Back, attr, p.gradient.frameIndex(), row.laid.truncate, pal)
		case row.laid.truncate:
			scr.DrawTruncated(x, y, w, line, fg, at.Back, attr)
		default:
			scr.DrawText(x, y, w, line, fg, at.Back, attr)
		}
	}
}

// paintStrip draws the lanes of a task and its commands below it.
func (p *Page) paintStrip(ol outline, row shownRow, owner render.Rect, at declarative.Place) {
	scr, pal, y := at.Canvas.Screen, at.Canvas.Palette, at.Rect.Y
	x, end := at.Rect.X+row.laid.textX, at.Rect.X+ol.size.W-1
	if row.laid.hasStrip {
		row.laid.strip.DrawInline(scr, x, y, max(0, end-x), pal, pal.Bg)
		if after := inlineRowEndX(scr, x, end, y); row.laid.hasCmds && after > x {
			x = after + 2
		}
	}
	if row.laid.hasCmds && x < end {
		drawCmdStrip(scr, x, y, end, owner, row.task, p.index.cmdStrip(row.task.ID), ol.settings.cmdMode, row.laid.selected, pal)
	}
}

// styleRow gives a task its colors.
func (p *Page) styleRow(ol outline, row *shownRow, pal render.Palette, s page.Snapshot) {
	t, status := row.task, row.task.StringProp("status")
	starred, done, written := t.BoolProp("starred"), isTaskStatusDone(t), !ol.modal || t.TaskBody() != ""
	icon, color := s.Style("task")
	styledGutter, strike := tasksGutterStylingEnabled(s), tasksDoneStrikethroughEnabled(s)
	row.blank = !row.laid.editing && tasksKeepSpacersEnabled(s) && isBlankSpacerTask(t)
	row.running = !row.laid.editing && written && (ol.modal || !row.blank) && tasksRunningGradientEnabled(s) && p.index.hasRunningPane(t.ID)
	row.back = pal.Bg
	if row.on = row.laid.selected && !p.hubFocus && !p.dockFocus; ol.modal {
		row.on, row.back = row.laid.selected || row.laid.editing, pal.Surface
	}
	if row.on {
		row.back = pal.FocusBg
	} else if row.laid.selected {
		row.back = pal.SurfaceHi
	}
	if ol.cols != nil {
		row.mark = projectMarkOf(t, s)
	}
	gs := taskGutterStyle{}
	if styledGutter {
		if gs = resolveTaskGutterStyle(row.laid.kind, status, t.StringProp("priority"), starred, row.laid.selected, icon, color, pal); gs.barRune != 0 && !row.blank {
			row.bar = styled{string(gs.barRune), gs.barFG, gs.barAttr}
		}
	} else {
		gs.marker, gs.markerFG, gs.markerAttr, gs.titleFG, gs.titleAttr = outlineNodeColors(row.laid.kind, status, starred, row.laid.selected, icon, color, pal)
		if ol.modal && row.laid.kind == nodeClassic { // the modal is calmer
			gs.markerAttr = vt.AttrBold
			if status == "in_progress" {
				gs.marker, gs.markerFG = icon, pal.SemanticColor(status)
			}
			if !starred && !row.laid.selected {
				gs.titleAttr &^= vt.AttrBold
			}
		}
	}
	row.marker, row.title = styled{gs.marker, gs.markerFG, gs.markerAttr}, styled{"", gs.titleFG, gs.titleAttr}
	if ol.cols != nil && gs.marker == icon { // a task still to do is an open circle, as in the Lanes list
		row.marker = styled{"○", pal.TextDim, 0}
	}
	switch {
	case !written:
		row.title.fg, row.title.attr = pal.Muted, vt.AttrItalic
	case done && strike:
		row.title.fg, row.title.attr = applyDoneTaskStyle(status, true, row.title.fg, row.title.attr, pal)
		if row.marker.fg = nonFocusGutterColor(row.marker.fg, pal); !ol.modal {
			row.marker.attr &^= vt.AttrDim
		}
	case done && ol.modal:
		row.title.attr = vt.AttrDim
	}
	if written {
		row.title.fg, row.title.attr = resolveTaskTitleStyle(isTaskUnstyled(t), row.laid.selected, row.laid.editing, tasksFocusPlainTitleEnabled(s), row.title.fg, row.title.attr, pal)
	}
	if ol.fv.isHeading(t.ID) {
		row.title.attr |= vt.AttrBold
	}
}

// pinStyle gives a task that is pinned above the list quieter colors, never those of the focus.
func pinStyle(kind outlineNodeKind, t domain.Record, s page.Snapshot, pal render.Palette) (marker, title styled) {
	icon, color := s.Style("task")
	starred, status := t.BoolProp("starred"), t.StringProp("status")
	marker.text, marker.fg, marker.attr, title.fg, title.attr = outlineNodeColors(kind, status, starred, false, icon, color, pal)
	if title.text = cmp.Or(t.StringProp("title"), "(empty task)"); status == "done" {
		return marker, title
	}
	switch kind {
	case nodeClassic:
		marker.fg = pal.Cyan
		title.fg, title.attr = render.StarredText(starred, pal.TextDim, 0, pal)
	case nodeBullet:
		title.fg, title.attr = render.StarredText(starred, pal.TextDim, title.attr, pal)
	}
	title.text = strings.TrimRight(title.text, "\n")
	return marker, title
}
