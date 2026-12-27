package tasks

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// dayMemo keeps the tasks of each shown day until a record or the setting changes.
type dayMemo struct {
	version, epoch int64
	subtasks       bool
	days           map[string]domain.DayTasks
	activity       map[string]domain.DayTasks
}

func (m *dayMemo) resetIfStale(s page.Snapshot) {
	v, ep, sub := s.Version(), s.Epoch(), s.Flag(domain.IncludeSubtasksSetting, true)
	if m.days == nil || m.activity == nil || m.version != v || m.epoch != ep || m.subtasks != sub {
		m.version, m.epoch, m.subtasks = v, ep, sub
		m.days = map[string]domain.DayTasks{}
		m.activity = map[string]domain.DayTasks{}
	}
}

func (m *dayMemo) of(s page.Snapshot, date string) domain.DayTasks {
	m.resetIfStale(s)
	day, ok := m.days[date]
	if !ok {
		day = page.TodayTasks(s, date)
		m.days[date] = day
	}
	return day
}

func (m *dayMemo) activityOf(s page.Snapshot, date string) domain.DayTasks {
	m.resetIfStale(s)
	day, ok := m.activity[date]
	if !ok {
		day = page.TodayActivityTasks(s, date)
		m.activity[date] = day
	}
	return day
}

func todayViewsEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag(domain.TodayViewsSetting, true)
}

func todayViewLabel(view string) string {
	if domain.NormalizeTodayView(view) == domain.TodayViewCreatedModified {
		return "Created & Modified"
	}
	return "Assigned"
}

func (p *Page) activeTodayView(s page.Snapshot) string {
	if !todayViewsEnabled(s) {
		return domain.TodayViewAssigned
	}
	return domain.NormalizeTodayView(p.todayView)
}

func (p *Page) showTodayTabs(h int, s page.Snapshot) bool {
	return !p.modal && p.todayOnly && todayViewsEnabled(s) && h >= 5
}

func (p *Page) todayRowsFor(s page.Snapshot, date, view string) []domain.Record {
	all, base := p.viewTasks(s)
	if domain.NormalizeTodayView(view) == domain.TodayViewCreatedModified {
		return p.days.activityOf(s, date).Rows(all, base)
	}
	return p.days.of(s, date).Rows(all, base)
}

// todayRows is what the Today filter shows for a day, before folding.
func (p *Page) todayRows(s page.Snapshot, date string) []domain.Record {
	return p.todayRowsFor(s, date, p.activeTodayView(s))
}

func (p *Page) toggleToday(s page.Snapshot) []page.Effect {
	p.todayOnly = !p.todayOnly
	p.b.setRawIdx(0)
	p.oScroll.reset()
	if !p.todayOnly {
		return []page.Effect{page.Status{Text: "Tasks Today filter cleared"}}
	}
	date := cmp.Or(p.todayDate, todayISO(s))
	if todayViewsEnabled(s) {
		return []page.Effect{page.Status{Text: fmt.Sprintf("Tasks filtered to Today · %s (%s)", todayViewLabel(p.activeTodayView(s)), date)}}
	}
	return []page.Effect{page.Status{Text: "Tasks filtered to Today (" + date + ")"}}
}

func (p *Page) cycleTodayView(arg string, s page.Snapshot) []page.Effect {
	if !todayViewsEnabled(s) {
		return []page.Effect{page.Status{Text: "Tasks Today filter views are disabled (setting ui.tasks_today_views)"}}
	}
	arg = strings.TrimSpace(arg)
	if arg != "" {
		p.todayOnly = true
		p.todayView = domain.NormalizeTodayView(arg)
	} else if !p.todayOnly {
		p.todayOnly = true
		p.todayView = p.activeTodayView(s)
	} else if p.activeTodayView(s) == domain.TodayViewAssigned {
		p.todayView = domain.TodayViewCreatedModified
	} else {
		p.todayView = domain.TodayViewAssigned
	}
	vis := p.visible(s)
	p.b.selectAt(p.b.at(len(vis)), len(vis))
	p.oScroll.reset()
	p.focusHubRow(0)
	date := cmp.Or(p.todayDate, todayISO(s))
	view := p.activeTodayView(s)
	rows := p.todayRowsFor(s, date, view)
	return []page.Effect{page.Status{Text: fmt.Sprintf("Today view: %s (%d · %s)", todayViewLabel(view), len(rows), date)}}
}

func (p *Page) drawTodayTabsBar(c page.Canvas, r render.Rect, s page.Snapshot) {
	pal := c.Palette
	y := r.Y + 1
	maxX := r.X + r.W - 1
	c.Screen.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', pal.Text, pal.Surface, 0)

	today := todayISO(s)
	date := cmp.Or(p.todayDate, today)
	prefix := "Today "
	if date != today {
		prefix = "Today · " + date + " "
	}
	tx := c.Screen.DrawTruncated(r.X+1, y, max(0, maxX-(r.X+1)), prefix, pal.Amber, pal.Surface, vt.AttrBold) + 1

	active := p.activeTodayView(s)
	views := domain.TodayViews()
	for i, id := range views {
		if tx >= maxX {
			break
		}
		cnt := p.countOnScreen(p.todayRowsFor(s, date, id), p.view, s)
		label := fmt.Sprintf("%s (%d)", todayViewLabel(id), cnt)
		startX := tx
		var endX int
		if id == active {
			endX = c.Screen.DrawBadge(tx, y, maxX, "["+label+"]", pal.Bg, pal.Amber, true)
			tx = endX + 1
		} else {
			endX = c.Screen.DrawTruncated(tx, y, max(0, maxX-tx), label, pal.TextDim, pal.Surface, 0)
			tx = endX + 2
		}
		if endX > startX {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: y, W: endX - startX, H: 1},
				Scope: "page",
				Kind:  "today_tab",
				ID:    id,
				Index: i,
			})
		}
	}
	if tx+6 < maxX {
		c.Screen.DrawTruncated(tx, y, maxX-tx, "· alt+y switch · Y exit today", pal.Muted, pal.Surface, 0)
	}
}
