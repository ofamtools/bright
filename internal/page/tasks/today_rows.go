package tasks

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

// dayMemo keeps the tasks of each shown day until a task or the setting changes.
type dayMemo struct {
	version  int64
	subtasks bool
	days     map[string]domain.DayTasks
	activity map[string]domain.DayTasks
}

func (m *dayMemo) resetIfStale(s page.Snapshot) {
	v, sub := page.Version(s, "task"), s.Flag(domain.IncludeSubtasksSetting, true)
	if m.days == nil || m.activity == nil || m.version != v || m.subtasks != sub {
		m.version, m.subtasks = v, sub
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
	p.focusHubRow(0)
	date := cmp.Or(p.todayDate, todayISO(s))
	view := p.activeTodayView(s)
	rows := p.todayRowsFor(s, date, view)
	return []page.Effect{page.Status{Text: fmt.Sprintf("Today view: %s (%d · %s)", todayViewLabel(view), len(rows), date)}}
}

func (p *Page) drawTodayTabsBar(c page.Canvas, r render.Rect, counts map[string]int, s page.Snapshot) {
	today := todayISO(s)
	date := cmp.Or(p.todayDate, today)
	prefix := "Today "
	if date != today {
		prefix = "Today · " + date + " "
	}
	line := newBar(r.W-1).skip(1).text(prefix, "amber", "bold").skip(1)
	for i, id := range domain.TodayViews() {
		if line.room() <= 0 {
			break
		}
		label := fmt.Sprintf("%s (%d)", todayViewLabel(id), counts[id])
		if id == p.activeTodayView(s) {
			line.chip("["+label+"]", "bg", "amber").zone("today_tab", id, i).skip(1)
		} else {
			line.text(label, "dim", "").zone("today_tab", id, i).skip(2)
		}
	}
	if line.room() > 6 {
		hints := page.JoinHints(
			page.Hint("switch", page.ActionKeyIn(s, "task.hub_cycle_today_view", "minor.page.tasks", defaultTodayViewKey)),
			page.Hint("exit today", page.CommandKey(s, "tasks", "toggle_today", 0, "Y")),
		)
		if hints != "" {
			line.text("· "+hints, "muted", "")
		}
	}
	p.drawBar(c, r.X, r.Y+1, r.W, "surface", line, s)
}
