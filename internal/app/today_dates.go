package app

import (
	"cmp"
	"time"

	"bright/internal/domain"
)

func todayISO() string {
	return time.Now().Local().Format(domain.DateISO)
}

func taskDates(tk domain.Record) []string { return domain.TaskDates(tk) }

func taskOnDate(tk domain.Record, date string) bool {
	return domain.TaskOnDate(tk, cmp.Or(date, todayISO()))
}

func (a *App) todayTasksForDate(date string) []domain.Record {
	tasks := a.ui.cache.tasks
	return domain.TasksOnDate(tasks, tasks, cmp.Or(date, todayISO()))
}

// activeTodayDate is the day that the Today page and modal show.
func (a *App) activeTodayDate() string {
	f, _ := a.factsOf(pageToday)
	return f.Extra["date"]
}
