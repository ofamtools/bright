package tasks

import (
	"bright/internal/domain"
	"bright/internal/page"
)

// dayMemo keeps the tasks of each shown day until a record or the setting changes.
type dayMemo struct {
	version, epoch int64
	subtasks       bool
	days           map[string]domain.DayTasks
}

func (m *dayMemo) of(s page.Snapshot, date string) domain.DayTasks {
	v, ep, sub := s.Version(), s.Epoch(), s.Flag(domain.IncludeSubtasksSetting, true)
	if m.days == nil || m.version != v || m.epoch != ep || m.subtasks != sub {
		m.version, m.epoch, m.subtasks = v, ep, sub
		m.days = map[string]domain.DayTasks{}
	}
	day, ok := m.days[date]
	if !ok {
		day = page.TodayTasks(s, date)
		m.days[date] = day
	}
	return day
}

// todayRows is what the Today filter shows for a day, before folding.
func (p *Page) todayRows(s page.Snapshot, date string) []domain.Record {
	all, base := p.viewTasks(s)
	return p.days.of(s, date).Rows(all, base)
}
