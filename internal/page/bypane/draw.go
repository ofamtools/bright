package bypane

import (
	"fmt"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/view"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	labelW   = 8 // "Task", "Lane", "Branch", "Note", "Now"
	badgeGap = 2
	ageW     = 4
)

// layout is where each part of the page is, counted from the corner of the page.
type layout struct {
	ok, single      bool
	listX, listW    int
	listTop         int
	listRows        int
	x, w            int // the right side
	workY           int // its heading; the lines follow
	badgeY          int // first line of badges
	badgeLines      int
	talkY, talkRows int // heading of the conversation, and the lines for one exchange
	footY           int
}

func (p *Page) layout() layout {
	w, h := p.lastW, p.lastH
	if w < 30 || h < 10 {
		return layout{}
	}
	lay := layout{ok: true, listX: 2, listTop: 3, listRows: h - 5, footY: h - 1}
	switch {
	case w >= 150:
		lay.listW = 48
	case w >= 110:
		lay.listW = 40
	case w >= 84:
		lay.listW = 32
	case w >= 60:
		lay.listW = 26
	default:
		lay.single, lay.listW = true, w-4
	}
	lay.x, lay.w = lay.listX+lay.listW+3, w-lay.listW-7
	if lay.single {
		lay.x, lay.w = 2, w-4
	}
	lay.workY = 3
	y := lay.workY + 1 + len(p.det.workLines()) + 1
	if places := placeBadges(p.det.chips(), lay.w); len(places) > 0 {
		lay.badgeY, lay.badgeLines = y, places[len(places)-1].line+1
		y += lay.badgeLines + 1
	}
	lay.talkY = y
	lay.talkRows = max(1, lay.footY-1-(y+1))
	return lay
}

// workLine is one line of what the pane works on.
type workLine struct{ label, text, note string }

func (d detail) workLines() []workLine {
	var out []workLine
	add := func(label, text, note string) {
		if text != "" {
			out = append(out, workLine{label, text, note})
		}
	}
	add("Task", d.task, "")
	add("Lane", d.lane, d.laneStatus)
	add("Branch", d.branch, "")
	add("Note", d.note, "")
	add("Now", d.now, "")
	if len(out) == 0 {
		out = append(out, workLine{text: "No task or lane is linked to this pane."})
	}
	return out
}

// badgePlace is where a badge starts on the lines of badges.
type badgePlace struct{ x, line, w int }

func placeBadges(badges []badge, w int) []badgePlace {
	var out []badgePlace
	x, line := 0, 0
	for _, b := range badges {
		bw := runewidth.StringWidth(b.label) + 2
		if x > 0 && x+bw > w {
			x, line = 0, line+1
		}
		out = append(out, badgePlace{x: x, line: line, w: bw})
		x += bw + badgeGap
	}
	return out
}

// bodyLine is one line of an exchange.
type bodyLine struct {
	text string
	fg   vt.Color
	attr vt.Attr
	rich bool
}

// body lays out one exchange: who said it, the text, and the answer as Markdown.
func body(ex exchange, w int, pal render.Palette, now time.Time) []bodyLine {
	who, col := "You", pal.Cyan
	if ex.from != "" {
		who, col = "Not you: "+ex.from, pal.Violet
	}
	if age := domain.AgeSince(ex.rec.CreatedAt, now); age != "" && age != "now" {
		who += "  ·  " + age + " ago"
	}
	out := []bodyLine{{text: who, fg: col, attr: vt.AttrBold}}
	for _, line := range render.Wrap(said(ex.rec), w) {
		out = append(out, bodyLine{text: line, fg: pal.Text})
	}
	out = append(out, bodyLine{})
	answer := strings.TrimSpace(ex.rec.StringProp("response"))
	status := ex.rec.StringProp("status")
	head := "Agent"
	switch {
	case status == "working" || status == "running":
		head += "  ·  still working"
	case answer == "":
		head += "  ·  no answer recorded"
	}
	out = append(out, bodyLine{text: head, fg: pal.Emerald, attr: vt.AttrBold})
	if answer == "" {
		return out
	}
	for _, line := range view.Markdown(answer, w, pal, pal.Text) {
		l := bodyLine{text: line.Text, fg: line.FG, rich: true}
		if line.Bold {
			l.attr = vt.AttrBold
		}
		out = append(out, l)
	}
	return out
}

func bodyHeight(ex exchange, w int) int {
	return len(body(ex, w, render.DefaultPalette(), time.Time{}))
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	lay := p.layout()
	if !lay.ok {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "By pane needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	if len(p.data.panes()) == 0 {
		text := "No pane is open, and no closed pane has a conversation."
		if !p.loaded {
			text = "Reading the panes…"
		}
		c.Screen.DrawTruncated(r.X+2, r.Y+1, r.W-4, text, pal.Muted, pal.Bg, 0)
		return
	}
	if !lay.single || p.side == sidePanes {
		p.drawPanes(c, s, lay)
	}
	if !lay.single || p.side == sideContent {
		p.drawContent(c, s, lay)
	}
	c.Screen.DrawTruncated(r.X+2, r.Y+lay.footY, r.W-4, p.hint(), pal.Muted, pal.Bg, 0)
}

func (p *Page) hint() string {
	rest := " · a go to pane · t task · L lane · f only my texts"
	if p.mine {
		rest = " · a go to pane · t task · L lane · f every text"
	}
	if p.side == sidePanes {
		return "j/k pane · enter look inside" + rest
	}
	switch p.stop {
	case stopTalk:
		return "h/l older, newer · j/k scroll, then up to the badges · enter Feed · esc panes" + rest
	case stopBadges:
		return "h/l badge · enter open it · j/k up, down · esc panes" + rest
	}
	return "enter open the task · j down · esc panes" + rest
}

func groupName(group int) string {
	return [...]string{"NEEDS YOU", "WORKING", "IDLE", "CLOSED"}[group]
}

// groupLook is the mark before a pane, and the colour of the mark and of the group's heading.
func groupLook(group int, pal render.Palette) (string, vt.Color) {
	switch group {
	case groupNeedsYou:
		return "?", pal.Orange
	case groupWorking:
		return "●", pal.Emerald
	case groupIdle:
		return "○", pal.Slate
	}
	return "·", pal.Zinc
}

func (p *Page) drawPanes(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal, rows := c.Area, c.Palette, p.data.panes()
	x, w := r.X+lay.listX, lay.listW
	open := 0
	for _, row := range rows {
		if row.open {
			open++
		}
	}
	end := c.Screen.DrawText(x+1, r.Y+1, w, "By pane", pal.Text, pal.Bg, vt.AttrBold)
	c.Screen.DrawTruncated(end+3, r.Y+1, x+w-end-3, fmt.Sprintf("%d open", open), pal.Muted, pal.Bg, 0)

	needW := 0
	if w >= 40 {
		needW = 13
	}
	titleX := x + 5
	titleW := w - 5 - ageW - 1
	if needW > 0 {
		titleW -= needW + 1
	}
	cur, top := p.panes.At(len(rows)), p.panes.Top()
	y, bottom, drawn := r.Y+lay.listTop, r.Y+lay.listTop+lay.listRows, 0
	for i := top; i < len(rows); i++ {
		row := rows[i]
		height := rowHeight(rows, i, i == top)
		if y+height > bottom {
			break
		}
		mark, markCol := groupLook(row.group, pal)
		if height > 1 {
			y += height - 2
			headCol, attr := markCol, vt.AttrBold
			if row.group != groupNeedsYou {
				headCol, attr = pal.Muted, 0
			}
			c.Screen.DrawTruncated(x+1, y, w-1, groupName(row.group), headCol, pal.Bg, attr)
			y++
		}
		bg, attr := pal.Bg, vt.Attr(0)
		if i == cur {
			attr = vt.AttrBold
			bg = pal.SurfaceHi
			if p.side == sidePanes && c.Live {
				bg = pal.FocusBg
			}
			c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Text, bg, 0)
			if bg == pal.FocusBg {
				c.Screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		titleCol, dim := pal.Text, pal.TextDim
		switch {
		case row.group == groupClosed:
			titleCol, dim = pal.Muted, pal.Muted
		case row.assigned:
			titleCol = row.color
		}
		c.Screen.SetCell(x+1, y, vt.Cell{Rune: '▎', FG: row.color, BG: bg, Width: 1})
		c.Screen.DrawText(x+3, y, 1, mark, markCol, bg, vt.AttrBold)
		c.Screen.DrawTruncated(titleX, y, titleW, row.title, titleCol, bg, attr)
		if needW > 0 {
			c.Screen.DrawTruncated(titleX+titleW+1, y, needW, row.need, pal.Orange, bg, 0)
		}
		age := domain.AgeSince(row.at, s.Now())
		c.Screen.DrawText(x+w-ageW, y, ageW, fmt.Sprintf("%*s", ageW, age), dim, bg, 0)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: 1}, Scope: "page", Kind: "pane", ID: row.rec.ID, Index: i})
		y++
		drawn++
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+1, top, drawn, len(rows), pal, pal.Bg)
}

// focusOn marks the lines of the thing that has the focus.
func (p *Page) focusOn(c page.Canvas, lay layout, stop string, y, lines int) {
	r, pal := c.Area, c.Palette
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X + lay.x - 2, Y: y, W: lay.w + 2, H: lines}, Scope: "page", Kind: "stop", ID: stop})
	if p.side != sideContent || p.stop != stop || !c.Live {
		return
	}
	for i := range lines {
		c.Screen.SetCell(r.X+lay.x-2, y+i, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
	}
}

func (p *Page) drawContent(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal, d := c.Area, c.Palette, p.det
	if !d.known() {
		return
	}
	x, w, right := r.X+lay.x, lay.w, r.X+lay.x+lay.w

	// The pane, its project and its state.
	_, stateCol := groupLook(d.pane().group, pal)
	state := strings.ToLower(groupName(d.pane().group))
	stateX := right - runewidth.StringWidth(state)
	end := c.Screen.DrawTruncated(x, r.Y+1, stateX-x-2, d.pane().title, pal.Text, pal.Bg, vt.AttrBold)
	c.Screen.DrawText(stateX, r.Y+1, w, state, stateCol, pal.Bg, vt.AttrBold)
	if room := stateX - 2 - (end + 3); room >= 8 {
		c.Screen.DrawTruncated(end+3, r.Y+1, room, "◆ "+d.pane().project, d.pane().color, pal.Bg, 0)
	}

	// What it works on.
	lines := d.workLines()
	y := r.Y + lay.workY
	p.focusOn(c, lay, stopWork, y, len(lines)+1)
	c.Screen.DrawText(x, y, w, "WORKING ON", pal.Cyan, pal.Bg, vt.AttrBold)
	for i, line := range lines {
		ly := y + 1 + i
		if line.label == "" {
			c.Screen.DrawTruncated(x, ly, w, line.text, pal.Muted, pal.Bg, 0)
			continue
		}
		fg := pal.TextDim
		if line.label == "Task" || line.label == "Lane" {
			fg = pal.Text
		}
		c.Screen.DrawText(x, ly, labelW, line.label, pal.Muted, pal.Bg, 0)
		noteW := runewidth.StringWidth(line.note)
		room := w - labelW - 1
		if noteW > 0 {
			room -= noteW + 2
		}
		after := c.Screen.DrawTruncated(x+labelW+1, ly, room, line.text, fg, pal.Bg, 0)
		if noteW > 0 {
			c.Screen.DrawText(after+2, ly, noteW, line.note, pal.StatusColor(line.note), pal.Bg, 0)
		}
	}

	// Badges.
	_, focused := p.focusedBadge()
	onBadges := p.side == sideContent && p.stop == stopBadges && c.Live
	for i, at := range placeBadges(d.chips(), w) {
		b := d.chips()[i]
		fg, bg, bold := pal.Text, pal.SurfaceHi, false
		if b.urgent {
			fg, bg, bold = pal.Bg, pal.Orange, true
		}
		if onBadges && i == focused {
			fg, bg, bold = pal.Bg, pal.Focus, true
		}
		by := r.Y + lay.badgeY + at.line
		c.Screen.DrawBadge(x+at.x, by, right+1, b.label, fg, bg, bold)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x + at.x, Y: by, W: at.w, H: 1}, Scope: "page", Kind: "badge", ID: b.kind, Index: i})
	}

	p.drawTalk(c, s, lay)
}

// drawTalk shows one exchange of the conversation, and which one it is.
func (p *Page) drawTalk(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal := c.Area, c.Palette
	x, w, y := r.X+lay.x, lay.w, r.Y+lay.talkY
	list := p.shown()
	others := len(p.det.talk()) - len(list)
	end := c.Screen.DrawText(x, y, w, "CONVERSATION", pal.Cyan, pal.Bg, vt.AttrBold)
	if len(list) == 0 {
		text := "Nothing was said in this pane yet."
		if others > 0 {
			text = fmt.Sprintf("Only %s that you did not send. f shows them.", plural(others, "text"))
		}
		c.Screen.DrawTruncated(x, y+1, w, text, pal.Muted, pal.Bg, 0)
		return
	}
	at := p.at(list)
	end = c.Screen.DrawText(end+3, y, w, fmt.Sprintf("%d of %d", at+1, len(list)), pal.Text, pal.Bg, 0)
	note := ""
	switch {
	case at == len(list)-1 && len(list) > 1:
		note = "newest · h older"
	case at == 0 && len(list) > 1:
		note = "oldest · l newer"
	case len(list) > 1:
		note = "h older · l newer"
	}
	if others > 0 {
		note = strings.TrimPrefix(note+" · ", " · ") + fmt.Sprintf("%d not from you hidden", others)
	}
	lines := body(list[at], w, pal, s.Now())
	p.focusOn(c, lay, stopTalk, y, min(lay.talkRows, len(lines)-p.scroll)+1)
	scrollW := 0
	if len(lines) > lay.talkRows {
		scrollW = 16
	}
	c.Screen.DrawTruncated(end+3, y, x+w-end-3-scrollW, note, pal.Muted, pal.Bg, 0)
	c.Screen.DrawScrollBadge(x+w, y, p.scroll, min(lay.talkRows, len(lines)-p.scroll), len(lines), pal, pal.Bg)
	for i := 0; i < lay.talkRows && p.scroll+i < len(lines); i++ {
		line := lines[p.scroll+i]
		if line.rich && line.attr == 0 {
			c.Screen.DrawRichText(x, y+1+i, w, line.text, line.fg, pal.Bg, pal)
			continue
		}
		c.Screen.DrawText(x, y+1+i, w, line.text, line.fg, pal.Bg, line.attr)
	}
}
