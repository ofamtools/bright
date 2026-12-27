package bypane

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/talk"
	"bright/internal/render"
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
	most            caps
	topicY          int // the topics
	talkY, talkRows int // heading of the conversation, and the lines for one exchange
	termOpen        bool
	termFull        bool
	termY, termH    int
	footY           int
}

// columns are the places of the two sides on a page of this width.
func columns(w int) layout {
	lay := layout{listX: 2}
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
	return lay
}

func (p *Page) layout() layout {
	w, h := p.lastW, p.lastH
	if w < 30 || h < 10 {
		return layout{}
	}
	lay := columns(w)
	lay.ok, lay.listTop, lay.listRows, lay.footY = true, 3, h-5, h-1
	lay.workY = 3
	p.placeDrawer(&lay)
	if lay.termFull {
		return lay
	}
	lay.most, lay.talkRows = p.share(lay)
	y := lay.workY + p.workHeight(lay.most)
	if places := placeBadges(p.det.chips(), lay.w); len(places) > 0 {
		lay.badgeY, lay.badgeLines = y, places[len(places)-1].line+1
		y += lay.badgeLines + 1
	}
	lay.topicY = y
	lay.talkY = y + p.topicsHeight(lay.most)
	return lay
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
	if p.side == sideTerminal {
		return "enter/i attach · [ copy mode · j/k scroll · z zoom · v close · esc panes"
	}
	drawer := ""
	if p.drawerAllowed {
		if p.drawerOpen {
			drawer = " · v close terminal"
		} else {
			drawer = " · v terminal"
		}
	}
	rest := drawer + " · a go to pane · t task · L lane · f only my texts"
	if p.mine {
		rest = drawer + " · a go to pane · t task · L lane · f every text"
	}
	if len(p.chips()) > 0 {
		rest = " · o topics" + rest
	}
	if p.side == sidePanes {
		return "j/k pane · enter look inside" + rest
	}
	esc := " · esc panes"
	if p.stacked() {
		esc = " · esc close the topic"
	} else if p.topic != "" {
		esc = " · esc every topic"
	}
	switch p.stop {
	case stopTalk:
		fix := ""
		if p.topicsOn() {
			fix = " · c change topic"
		}
		return "h/l older, newer · j/k scroll" + fix + " · enter Feed" + esc + rest
	case stopBadges:
		return "h/l badge · enter open it · j/k up, down" + esc + rest
	case stopTopics:
		if p.asRows() {
			return p.foldHint() + " · j/k up, down" + esc + rest
		}
		return "h/l topic · enter show only that · j/k up, down" + esc + rest
	}
	if p.opens() {
		return p.foldHint() + " · j/k up, down" + esc + rest
	}
	return "enter open it · j/k up, down" + esc + rest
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
		titleEnd := page.DrawRightDots(c.Screen, titleX+10, titleX+titleW, y, row.rec, bg, pal, s)
		c.Screen.DrawTruncated(titleX, y, max(4, titleEnd-titleX), row.title, titleCol, bg, attr)
		if needW > 0 {
			c.Screen.DrawTruncated(titleX+titleW+1, y, needW, row.need, pal.Orange, bg, 0)
		}
		age := domain.AgeSince(row.at, s.Now())
		c.Screen.DrawText(x+w-ageW, y, ageW, fmt.Sprintf("%*s", ageW, age), dim, bg, 0)
		c.Screen.MarkRecord(row.rec, render.Rect{X: x, Y: y, W: w, H: 1})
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
	if p.drawerAllowed && w >= 52 {
		toggleLabel := "▸ terminal"
		if p.drawerOpen {
			toggleLabel = "▾ terminal"
		}
		tw := runewidth.StringWidth(toggleLabel) + 2
		tx := stateX - tw - 2
		if tx > end+4 {
			c.Screen.DrawBadge(tx, r.Y+1, stateX-1, toggleLabel, pal.Cyan, pal.SurfaceHi, false)
			c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: tx, Y: r.Y + 1, W: tw, H: 1}, Scope: "page", Kind: "drawer_toggle", ID: p.paneID})
			stateX = tx
		}
	}
	if room := stateX - 2 - (end + 3); room >= 8 {
		projEnd := page.DrawRightDots(c.Screen, end+11, stateX-2, r.Y+1, d.pane().rec, pal.Bg, pal, s)
		c.Screen.DrawTruncated(end+3, r.Y+1, max(4, projEnd-(end+3)), "◆ "+d.pane().project, d.pane().color, pal.Bg, 0)
	} else {
		page.DrawRightDots(c.Screen, end+3, stateX-2, r.Y+1, d.pane().rec, pal.Bg, pal, s)
	}

	if lay.termFull {
		p.drawDrawer(c, lay)
		return
	}

	contentLimit := lay.footY - 1
	if lay.termOpen {
		contentLimit = lay.termY - 1
	}

	p.drawWork(c, s, lay)

	// Badges.
	if lay.badgeY > 0 && lay.badgeY < contentLimit {
		_, focused := p.focusedBadge()
		onBadges := p.side == sideContent && p.stop == stopBadges && c.Live
		for i, at := range placeBadges(d.chips(), w) {
			if lay.badgeY+at.line >= contentLimit {
				break
			}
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
	}

	if lay.topicY < contentLimit {
		if p.asRows() {
			p.drawTopicRows(c, s, lay)
		} else {
			p.drawTopics(c, lay)
		}
	}
	if !p.stacked() && lay.talkY < contentLimit && lay.talkRows > 0 {
		p.drawTalk(c, s, lay)
	}
	if lay.termOpen {
		p.drawDrawer(c, lay)
	}
}

// drawTalk shows one exchange of the conversation, and which one it is.
func (p *Page) drawTalk(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal := c.Area, c.Palette
	x, w, y := r.X+lay.x, lay.w, r.Y+lay.talkY
	list := p.shown()
	others := len(p.det.said()) - len(p.mineOnly())
	end := c.Screen.DrawText(x, y, w, "CONVERSATION", pal.Cyan, pal.Bg, vt.AttrBold)
	if len(list) == 0 {
		text := "Nothing was said in this pane yet."
		if others > 0 {
			text = fmt.Sprintf("Only %s that you did not send. f shows them.", plural(others, "text"))
		}
		c.Screen.DrawTruncated(x, y+1, w, text, pal.Muted, pal.Bg, 0)
		return
	}
	at := p.read.At(list)
	if p.topic != "" {
		about := p.det.about()
		end = c.Screen.DrawTruncated(end+3, y, max(12, w/3), about.Mark(p.topic)+" "+about.Title(p.topic), about.Color(p.topic, pal), pal.Bg, vt.AttrBold)
	}
	end = c.Screen.DrawText(end+3, y, x+w-end-3, fmt.Sprintf("%d of %d", at+1, len(list)), pal.Text, pal.Bg, 0)
	note := talk.StepNote(at, len(list))
	if p.topic != "" {
		note = strings.TrimPrefix(note+" · esc every topic", " · ")
	}
	if others > 0 {
		note = strings.TrimPrefix(note+" · ", " · ") + fmt.Sprintf("%d not from you hidden", others)
	}
	lines := talk.Body(list[at], p.look(s.Now()), w, pal)
	shown := min(lay.talkRows, len(lines)-p.read.Scroll())
	p.focusOn(c, lay, stopTalk, y, shown+1)
	scrollW := 0
	if len(lines) > lay.talkRows {
		scrollW = 16
	}
	c.Screen.DrawTruncated(end+3, y, x+w-end-3-scrollW, note, pal.Muted, pal.Bg, 0)
	c.Screen.DrawScrollBadge(x+w, y, p.read.Scroll(), shown, len(lines), pal, pal.Bg)
	mark := p.det.about().Color(p.topic, pal)
	for i := range shown {
		lines[p.read.Scroll()+i].Draw(c.Screen, x, y+1+i, w, mark, pal)
	}
}
