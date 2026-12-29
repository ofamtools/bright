package app

import (
	"cmp"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func todayISO() string {
	return time.Now().Local().Format(domain.DateISO)
}

func taskDates(tk domain.Record) []string { return domain.TaskDates(tk) }

func taskOnDate(tk domain.Record, date string) bool {
	return domain.TaskOnDate(tk, cmp.Or(date, todayISO()))
}

func (a *App) todayTasksForDate(date string) []domain.Record {
	tasks := a.ui.cachedTasks()
	return a.dayTasks(cmp.Or(date, todayISO())).Rows(tasks, tasks)
}

func (a *App) dayTasks(date string) domain.DayTasks {
	return page.TodayTasks(newPageSnapshot(a), date)
}

// markNeeded reports whether a new task needs its own mark to be on the day. Below a task
// that is on it, it does not.
func (a *App) markNeeded(date, parentID string) bool {
	return date != "" && (!a.ui.settingBool(domain.IncludeSubtasksSetting, true) || !a.dayTasks(date).Has(parentID))
}

// activeTodayDate is the day that the Today page and modal show.
func (a *App) activeTodayDate() string {
	f, _ := a.factsOf(pageToday)
	return f.Extra["date"]
}

// inspectorTodayContext returns the active calendar date, whether the user is on a Today
// surface, and the active Today view ID (assigned | created_modified) for the Inspector.
func (a *App) inspectorTodayContext() (date string, onToday bool, activeView string) {
	if a.ui.onPage(pageToday) || a.ui.showsOverlay(overlayToday) {
		f, _ := a.factsOf(pageToday)
		return cmp.Or(f.Extra["date"], todayISO()), true, domain.NormalizeTodayView(f.Extra["todayView"])
	}
	if a.ui.onPage(pageTasks) {
		f := a.tasksFacts()
		if f.Extra["todayOnly"] == "true" || f.Extra["todayDate"] != "" {
			return cmp.Or(f.Extra["todayDate"], todayISO()), true, domain.NormalizeTodayView(f.Extra["todayView"])
		}
	}
	return todayISO(), false, domain.TodayViewAssigned
}
