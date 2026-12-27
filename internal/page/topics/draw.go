package topics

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
	labelW   = 8
	badgeGap = 2
	countW   = 4
	ageW     = 4
)

// layout is where each part of the page is, counted from the corner of the page.
type layout struct {
	ok, single      bool
	listX, listW    int
	listTop         int
	listRows        int
	x, w            int // the right side
	aboutY          int
	badgeY          int
	badges          []int // where each badge that fits starts
	talkY, talkRows int
	footY           int
}

func (p *Page) layout() layout {
	w, h := p.lastW, p.lastH
	if w < 30 || h < 10 {
		return layout{}
	}
	lay := layout{ok: true, listX: 2, listTop: 3, listRows: h - 5, footY: h - 1, aboutY: 3}
	switch {
	case w >= 150:
		lay.listW = 52
	case w >= 110:
		lay.listW = 42
	case w >= 84:
		lay.listW = 32
	case w >= 60:
		lay.listW = 28
	default:
		lay.single, lay.listW = true, w-4
	}
	lay.x, lay.w = lay.listX+lay.listW+3, w-lay.listW-7
	if lay.single {
		lay.x, lay.w = 2, w-4
	}
	y := lay.aboutY + 1 + len(p.data.aboutLines(p.topicID)) + 1
	x := 0
	for _, b := range p.data.linkedTo(p.topicID) {
		bw := runewidth.StringWidth(b.label) + 2
		if x+bw > lay.w {
			break
		}
		lay.badges = append(lay.badges, x)
		x += bw + badgeGap
	}
	if len(lay.badges) > 0 {
		lay.badgeY = y
		y += 2
	}
	lay.talkY = y
	lay.talkRows = max(1, lay.footY-1-(y+1))
	return lay
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	lay := p.layout()
	if !lay.ok {
		c.Screen.DrawTruncated(r.X, r.Y, r.W, "Topics needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	if len(p.data.topics().All()) == 0 {
		lines := []string{"No topics yet.", "", "After your next exchange with an agent, Bright sorts what you said by topic.", "Older conversations: bright topic sort_older says how many calls that takes.", "n makes a topic by hand."}
		if !p.loaded {
			lines = []string{"Reading the topics…"}
		} else if !s.Flag(domain.TopicsSetting, true) {
			lines = []string{"No topics yet.", "", "Sorting by topic is off: the setting " + domain.TopicsSetting + " in Config turns it on.", "n makes a topic by hand."}
		}
		for i, line := range lines {
			c.Screen.DrawTruncated(r.X+2, r.Y+1+i, r.W-4, line, pal.Muted, pal.Bg, 0)
		}
		return
	}
	if !lay.single || p.side == sideTopics {
		p.drawTree(c, s, lay)
	}
	if !lay.single || p.side == sideContent {
		p.drawContent(c, s, lay)
	}
	c.Screen.DrawTruncated(r.X+2, r.Y+lay.footY, r.W-4, p.hint(), pal.Muted, pal.Bg, 0)
}

func (p *Page) hint() string {
	mine := " · f only my texts"
	if p.mine {
		mine = " · f every text"
	}
	if p.side == sideTopics {
		return "j/k topic · enter look inside · / find · R rename · m merge · > put below · n new" + mine
	}
	rest := " · esc topics · a go to pane" + mine
	switch p.stop {
	case stopTalk:
		return "h/l older, newer · j/k scroll · c change topic · enter Feed" + rest
	case stopBadges:
		return "h/l badge · enter open it · j/k up, down" + rest
	}
	return "enter edit the topic · j down" + rest
}

func (p *Page) drawTree(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal, rows, about := c.Area, c.Palette, p.data.tree(), p.data.topics()
	x, w := r.X+lay.listX, lay.listW
	end := c.Screen.DrawText(x+1, r.Y+1, w, "Topics", pal.Text, pal.Bg, vt.AttrBold)
	count := fmt.Sprint(len(about.All()))
	if p.search.Text() != "" {
		found := 0
		for _, row := range rows {
			if row.score > 0 {
				found++
			}
		}
		count = fmt.Sprintf("%d of %s found", found, count)
	}
	c.Screen.DrawTruncated(end+3, r.Y+1, x+w-end-3, count, pal.Muted, pal.Bg, 0)
	if len(rows) == 0 {
		c.Screen.DrawTruncated(x+1, r.Y+lay.listTop, w-1, "No topic has a name like that.", pal.Muted, pal.Bg, 0)
		return
	}
	cur, top := p.rows.At(len(rows)), p.rows.Top()
	shown := min(lay.listRows, len(rows)-top)
	numX := x + w - ageW - 1 - countW
	for i := range shown {
		row, y := rows[top+i], r.Y+lay.listTop+i
		bg, attr := pal.Bg, vt.Attr(0)
		if top+i == cur {
			attr, bg = vt.AttrBold, pal.SurfaceHi
			if p.side == sideTopics && c.Live {
				bg = pal.FocusBg
			}
			c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Text, bg, 0)
			if bg == pal.FocusBg {
				c.Screen.SetCell(x, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		rec, _ := about.Get(row.id)
		starX := x + 1
		c.Screen.DrawStarGutter(starX, y, s.Starred(rec), bg, pal)
		markX := starX + 2 + 2*min(row.depth, 6)
		markCol, titleCol, dim := about.Color(row.id, pal), pal.Text, pal.TextDim
		if row.score == 0 || row.count == 0 {
			titleCol, dim = pal.Muted, pal.Muted
		}
		c.Screen.DrawText(markX, y, 2, about.Mark(row.id), markCol, bg, 0)
		c.Screen.DrawTruncated(markX+2, y, numX-1-markX-2, rec.Title(), titleCol, bg, attr)
		c.Screen.DrawText(numX, y, countW, fmt.Sprintf("%*d", countW, row.count), dim, bg, 0)
		age := "-"
		if row.count > 0 {
			age = domain.AgeSince(row.last, s.Now())
		}
		c.Screen.DrawText(x+w-ageW, y, ageW, fmt.Sprintf("%*s", ageW, age), dim, bg, 0)
		c.Screen.MarkRecord(rec, render.Rect{X: x, Y: y, W: w, H: 1})
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: 1}, Scope: "page", Kind: "row", ID: row.id, Index: top + i})
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+1, top, shown, len(rows), pal, pal.Bg)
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
	r, pal, about := c.Area, c.Palette, p.data.topics()
	if p.topicID == "" {
		return
	}
	x, w := r.X+lay.x, lay.w
	count := plural(len(p.data.saidAbout(p.topicID)), "exchange")
	countX := x + w - runewidth.StringWidth(count)
	titleEnd := countX - 2
	if topicRec, ok := about.Get(p.topicID); ok {
		titleEnd = page.DrawRightDots(c.Screen, x+16, countX-2, r.Y+1, topicRec, pal.Bg, pal, s)
	}
	c.Screen.DrawTruncated(x, r.Y+1, max(6, titleEnd-x), about.Mark(p.topicID)+" "+about.Title(p.topicID), about.Color(p.topicID, pal), pal.Bg, vt.AttrBold)
	c.Screen.DrawText(countX, r.Y+1, w, count, pal.TextDim, pal.Bg, 0)

	lines, y := p.data.aboutLines(p.topicID), r.Y+lay.aboutY
	p.focusOn(c, lay, stopAbout, y, len(lines)+1)
	c.Screen.DrawText(x, y, w, "ABOUT", pal.Cyan, pal.Bg, vt.AttrBold)
	for i, line := range lines {
		ly := y + 1 + i
		if line.label == "" {
			c.Screen.DrawTruncated(x, ly, w, line.text, pal.Text, pal.Bg, 0)
			continue
		}
		c.Screen.DrawText(x, ly, labelW, line.label, pal.Muted, pal.Bg, 0)
		c.Screen.DrawTruncated(x+labelW+1, ly, w-labelW-1, line.text, pal.TextDim, pal.Bg, 0)
	}

	_, focused := p.focusedBadge()
	for i, at := range lay.badges {
		b := p.data.linkedTo(p.topicID)[i]
		fg, bg, bold := pal.Text, pal.SurfaceHi, false
		if p.side == sideContent && p.stop == stopBadges && c.Live && i == focused {
			fg, bg, bold = pal.Bg, pal.Focus, true
		}
		c.Screen.DrawBadge(x+at, r.Y+lay.badgeY, x+w+1, b.label, fg, bg, bold)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x + at, Y: r.Y + lay.badgeY, W: runewidth.StringWidth(b.label) + 2, H: 1}, Scope: "page", Kind: "badge", ID: b.kind, Index: i})
	}
	p.drawTalk(c, s, lay)
}

func (p *Page) drawTalk(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal := c.Area, c.Palette
	x, w, y := r.X+lay.x, lay.w, r.Y+lay.talkY
	list := p.shown()
	others := len(p.data.saidAbout(p.topicID)) - len(list)
	end := c.Screen.DrawText(x, y, w, "CONVERSATION", pal.Cyan, pal.Bg, vt.AttrBold)
	if len(list) == 0 {
		text := "Nothing was said about this yet."
		if others > 0 {
			text = fmt.Sprintf("Only %s that you did not send. f shows them.", plural(others, "text"))
		}
		c.Screen.DrawTruncated(x, y+1, w, text, pal.Muted, pal.Bg, 0)
		return
	}
	at := p.read.At(list)
	end = c.Screen.DrawText(end+3, y, w, fmt.Sprintf("%d of %d", at+1, len(list)), pal.Text, pal.Bg, 0)
	note := talk.StepNote(at, len(list))
	if others > 0 {
		note = strings.TrimPrefix(note+" · ", " · ") + fmt.Sprintf("%d not from you hidden", others)
	}
	lines := talk.Body(list[at], p.look(list[at], s.Now()), w, pal)
	shown := min(lay.talkRows, len(lines)-p.read.Scroll())
	p.focusOn(c, lay, stopTalk, y, shown+1)
	scrollW := 0
	if len(lines) > lay.talkRows {
		scrollW = 16
	}
	c.Screen.DrawTruncated(end+3, y, x+w-end-3-scrollW, note, pal.Muted, pal.Bg, 0)
	c.Screen.DrawScrollBadge(x+w, y, p.read.Scroll(), shown, len(lines), pal, pal.Bg)
	mark := p.data.topics().Color(p.topicID, pal)
	for i := range shown {
		lines[p.read.Scroll()+i].Draw(c.Screen, x, y+1+i, w, mark, pal)
	}
}
