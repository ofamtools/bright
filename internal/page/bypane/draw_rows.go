package bypane

import (
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	statusW = 11 // "in progress"
	partW   = 7  // "current"
	turnsW  = 9  // "999 turns"
	storyIn = 2  // how far the exchanges of an open topic stand in
)

// fact is a line about the current work. It opens nothing.
type fact struct{ label, text string }

func (d detail) facts(most int) []fact {
	out := slices.DeleteFunc([]fact{{"Branch", d.branch}, {"Note", d.note}, {"Now", d.now}}, func(f fact) bool { return f.text == "" })
	return out[:min(len(out), most)]
}

// rowBack fills a row and marks it when it has the focus.
func (p *Page) rowBack(c page.Canvas, x, y, w int, focused bool) vt.Color {
	pal := c.Palette
	if !focused || p.side != sideContent || !c.Live {
		return pal.Bg
	}
	c.Screen.FillRect(render.Rect{X: x - 1, Y: y, W: w + 1, H: 1}, ' ', pal.Text, pal.FocusBg, 0)
	c.Screen.SetCell(x-2, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: pal.Bg, Width: 1})
	return pal.FocusBg
}

func moreText(rest int) string {
	if rest == 0 {
		return "− show fewer"
	}
	return fmt.Sprintf("+ %d more", rest)
}

// drawWork shows the tasks and lanes of the pane in columns, the current one first, and what
// there is to say about the current work.
func (p *Page) drawWork(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal, d := c.Area, c.Palette, p.det
	x, y, w := r.X+lay.x, r.Y+lay.workY, lay.w
	end := c.Screen.DrawText(x, y, w, "WORKING ON", pal.Cyan, pal.Bg, vt.AttrBold)
	var counts []string
	if n := len(d.onTasks()); n > 1 {
		counts = append(counts, plural(n, "task"))
	}
	if n := len(d.inLanes()); n > 1 {
		counts = append(counts, plural(n, "lane"))
	}
	c.Screen.DrawTruncated(end+3, y, x+w-end-3, strings.Join(counts, " · "), pal.Muted, pal.Bg, 0)
	y++
	if len(d.onTasks())+len(d.inLanes())+len(d.facts(lay.most.facts)) == 0 {
		p.rowBack(c, x, y, w, p.stop == stopWork)
		c.Screen.DrawTruncated(x, y, w, "No task or lane is linked to this pane.", pal.Muted, pal.Bg, 0)
		return
	}
	tasks, moreT := p.taskRows(lay.most)
	lanes, moreL := p.laneRows(lay.most)
	y = p.drawItems(c, s, lay, y, "Task", d.onTasks(), tasks, moreT)
	y = p.drawItems(c, s, lay, y, "Lane", d.inLanes(), lanes, moreL)
	for _, f := range d.facts(lay.most.facts) {
		c.Screen.DrawText(x, y, labelW, f.label, pal.Muted, pal.Bg, 0)
		c.Screen.DrawTruncated(x+labelW+3, y, w-labelW-3, f.text, pal.TextDim, pal.Bg, 0)
		y++
	}
}

func (p *Page) drawItems(c page.Canvas, s page.Snapshot, lay layout, y int, label string, items []workItem, rows []string, rest int) int {
	pal := c.Palette
	x, w := c.Area.X+lay.x, lay.w
	for i, id := range rows {
		focused := p.stop == stopWork && p.row == id
		bg := p.rowBack(c, x, y, w, focused)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x - 2, Y: y, W: w + 2, H: 1}, Scope: "page", Kind: "work", ID: id, Index: i})
		if i == 0 {
			c.Screen.DrawText(x, y, labelW, label, pal.Muted, bg, 0)
		}
		at := slices.IndexFunc(items, func(item workItem) bool { return item.id() == id })
		if at < 0 {
			c.Screen.DrawText(x+labelW+1, y, w-labelW-1, moreText(rest), pal.Cyan, bg, 0)
			y++
			continue
		}
		item := items[at]
		mark, markCol, fg, attr := "·", pal.Muted, pal.TextDim, vt.Attr(0)
		if at == 0 && item.role() != "" {
			mark, markCol, fg, attr = "●", pal.Emerald, pal.Text, vt.AttrBold
			if item.role() == "last" {
				markCol = pal.Muted
			}
		}
		// The columns from the right: age, status, and on a wide page what the pane does there.
		right := x + w - ageW
		c.Screen.DrawText(right, y, ageW, fmt.Sprintf("%*s", ageW, domain.AgeSince(item.at(), s.Now())), pal.TextDim, bg, 0)
		right -= statusW + 1
		c.Screen.DrawTruncated(right, y, statusW, strings.ReplaceAll(item.state(), "_", " "), pal.StatusColor(item.state()), bg, 0)
		if w >= 64 {
			right -= partW + 2
			c.Screen.DrawText(right, y, partW, item.role(), markCol, bg, 0)
		}
		c.Screen.DrawText(x+labelW+1, y, 1, mark, markCol, bg, vt.AttrBold)
		nameEnd := page.DrawRightDots(c.Screen, x+labelW+13, right-2, y, item.record(), bg, pal, s)
		c.Screen.DrawTruncated(x+labelW+3, y, max(4, nameEnd-(x+labelW+3)), item.name(), fg, bg, attr)
		y++
	}
	return y
}

// drawTopicRows shows the topics as rows. The open one has its exchanges below it, and then
// the conversation is one closed row at the end.
func (p *Page) drawTopicRows(c page.Canvas, s page.Snapshot, lay layout) {
	pal, about := c.Palette, p.det.about()
	x, y, w := c.Area.X+lay.x, c.Area.Y+lay.topicY, lay.w
	end := c.Screen.DrawText(x, y, w, topicLabel, pal.Cyan, pal.Bg, vt.AttrBold)
	c.Screen.DrawTruncated(end+3, y, x+w-end-3, fmt.Sprint(len(p.uses)), pal.Muted, pal.Bg, 0)
	y++
	row := func(id, fold string) vt.Color {
		bg := p.rowBack(c, x, y, w, p.stop == stopTopics && p.chip == id)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x - 2, Y: y, W: w + 2, H: 1}, Scope: "page", Kind: "topic", ID: id})
		c.Screen.DrawText(x, y, 1, fold, pal.Muted, bg, 0)
		return bg
	}
	uses := p.topicUses()
	rows, rest := p.topicRows(lay.most)
	for _, id := range rows {
		if id == chipMore {
			bg := row(id, "")
			c.Screen.DrawText(x+2, y, w-2, moreText(rest), pal.Cyan, bg, 0)
			y++
			continue
		}
		open, fold, attr := id == p.topic, "▸", vt.Attr(0)
		if open {
			fold, attr = "▾", vt.AttrBold
		}
		bg := row(id, fold)
		title, col := "· No topic", pal.Muted
		if id != noTopic {
			title, col = about.Mark(id)+" "+about.Title(id), about.Color(id, pal)
		}
		use := uses[slices.Index(p.topicIDs(), id)]
		right := x + w - ageW
		c.Screen.DrawText(right, y, ageW, fmt.Sprintf("%*s", ageW, domain.AgeSince(use.Last(), s.Now())), pal.TextDim, bg, 0)
		right -= turnsW + 1
		c.Screen.DrawText(right, y, turnsW, fmt.Sprintf("%*s", turnsW, plural(use.Count(), "turn")), pal.TextDim, bg, 0)
		end := c.Screen.DrawTruncated(x+2, y, right-1-(x+2), title, col, bg, attr)
		if open {
			list := p.shown() // the newest is the first one here
			c.Screen.DrawTruncated(end+3, y, right-1-(end+3), fmt.Sprintf("%d of %d", len(list)-p.story.At(list), len(list)), pal.TextDim, bg, 0)
		}
		y++
		if open {
			y = p.drawStory(c, s, lay, y) + 1
		}
	}
	if !p.stacked() {
		return
	}
	bg := row(chipAll, "▸")
	end = c.Screen.DrawText(x+2, y, w-2, "CONVERSATION", pal.Cyan, bg, vt.AttrBold)
	c.Screen.DrawTruncated(end+3, y, x+w-end-3, "every topic, "+plural(len(p.mineOnly()), "turn"), pal.Muted, bg, 0)
}

// drawStory shows the exchanges of the open topic. The bar of the focus stands beside the one
// that enter, c, h and l go by.
func (p *Page) drawStory(c page.Canvas, s page.Snapshot, lay layout, y int) int {
	list, x, w := p.shown(), c.Area.X+lay.x, lay.w
	at, col := p.story.At(list), p.det.about().Color(p.topic, c.Palette)
	first := y
	for _, placed := range p.story.Shown(list, p.body(s.Now(), c.Palette)) {
		placed.Line().Draw(c.Screen, x+storyIn, y, w-storyIn, col, c.Palette)
		if placed.At() == at {
			p.focusOn(c, lay, stopTalk, y, 1)
		}
		y++
	}
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: first, W: w, H: y - first}, Scope: "page", Kind: "stop", ID: stopTalk})
	return y
}
