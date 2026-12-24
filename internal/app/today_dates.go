package app

import (
	"cmp"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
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
	return a.dayTasks(cmp.Or(date, todayISO())).Rows(tasks, tasks)
}

func (a *App) dayTasks(date string) domain.DayTasks {
	return page.TodayTasks(newPageSnapshot(a), date)
}

// markNeeded reports whether a new task needs its own mark to be on the day. Below a task
// that is on it, it does not.
func (a *App) markNeeded(date, parentID string) bool {
	return date != "" && (!a.settingBool(domain.IncludeSubtasksSetting, true) || !a.dayTasks(date).Has(parentID))
}

// activeTodayDate is the day that the Today page and modal show.
func (a *App) activeTodayDate() string {
	f, _ := a.factsOf(pageToday)
	return f.Extra["date"]
}
