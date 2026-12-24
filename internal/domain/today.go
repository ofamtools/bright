package domain

import (
	"iter"
	"slices"
	"strings"
)

// DateISO is the layout of todayDate, todayHistory and every Today list.
const DateISO = "2006-01-02"

// TaskDates returns the days a task was on a Today list, the current one first.
func TaskDates(task Record) []string {
	days := []string{task.StringProp("todayDate")}
	if _, text := task.Props["todayHistory"].(string); !text { // only a list counts
		days = append(days, Strings(task.Props["todayHistory"])...)
	}
	var out []string
	for _, d := range days {
		if d = strings.TrimSpace(d); d != "" && !slices.Contains(out, d) {
			out = append(out, d)
		}
	}
	return out
}

// TaskOnDate reports whether the task was on that day's Today list.
func TaskOnDate(task Record, date string) bool { return slices.Contains(TaskDates(task), date) }

// IncludeSubtasksSetting makes the subtasks of a marked task count as marked too.
const IncludeSubtasksSetting = "ui.today_includes_subtasks"

// DayTasks is the tasks of one day: those marked for it and, with subtasks, everything
// below them. It is worked out once for a whole tree, and nothing is stored on the subtasks.
type DayTasks struct {
	marked map[string]bool
	above  map[string]Record // the nearest marked ancestor of each task that has one
}

// NewDayTasks works out one day's tasks. The tree may hold a task twice, and in any order.
func NewDayTasks(tree []Record, date string, subtasks bool) DayTasks {
	return newDayTasks(tree, subtasks, func(t Record) bool { return TaskOnDate(t, date) })
}

// NewAnyDayTasks is like NewDayTasks for the tasks marked for any day.
func NewAnyDayTasks(tree []Record, subtasks bool) DayTasks {
	return newDayTasks(tree, subtasks, func(t Record) bool { return len(TaskDates(t)) > 0 })
}

func newDayTasks(tree []Record, subtasks bool, isMarked func(Record) bool) DayTasks {
	d := DayTasks{marked: map[string]bool{}, above: map[string]Record{}}
	byID := make(map[string]Record, len(tree))
	for _, t := range tree {
		byID[t.ID] = t
		if isMarked(t) {
			d.marked[t.ID] = true
		}
	}
	if !subtasks || len(d.marked) == 0 {
		return d
	}
	done := make(map[string]bool, len(byID))
	for id := range byID {
		// Climb to a marked task, a task already worked out, the top, or a loop.
		var path []string
		var found Record
		for cur := id; !done[id]; {
			path = append(path, cur)
			cur = byID[cur].StringProp("parentId")
			if d.marked[cur] {
				found = byID[cur]
				break
			}
			if done[cur] {
				found = d.above[cur]
				break
			}
			if _, ok := byID[cur]; !ok || slices.Contains(path, cur) {
				break
			}
		}
		for _, step := range path {
			done[step] = true
			if found.ID != "" && found.ID != step {
				d.above[step] = found
			}
		}
	}
	return d
}

// Has reports whether the task is on the day, by its own mark or an ancestor's.
func (d DayTasks) Has(id string) bool { return d.marked[id] || d.Inherited(id) }

// Inherited reports whether the task is on the day only because an ancestor is.
func (d DayTasks) Inherited(id string) bool {
	_, ok := d.above[id]
	return ok && !d.marked[id]
}

// MarkedAbove is the nearest marked ancestor, whether or not the task has its own mark.
func (d DayTasks) MarkedAbove(id string) (Record, bool) {
	t, ok := d.above[id]
	return t, ok
}

// Rows selects the candidates that are on the day and all their ancestors, in the order of
// all, so a Today view never shows a subtask without its parents.
func (d DayTasks) Rows(all, candidates []Record) []Record {
	parents := make(map[string]string, len(all))
	for _, t := range all {
		parents[t.ID] = t.StringProp("parentId")
	}
	included := map[string]bool{}
	for _, t := range candidates {
		if !d.Has(t.ID) {
			continue
		}
		included[t.ID] = true
		for id := t.StringProp("parentId"); id != "" && !included[id]; id = parents[id] {
			included[id] = true
		}
	}
	var out []Record
	for _, t := range all {
		if included[t.ID] {
			out = append(out, t)
		}
	}
	return out
}

// RunningServices keeps the services that are running.
func RunningServices(services iter.Seq[Record]) []Record {
	var out []Record
	for s := range services {
		if strings.EqualFold(s.StringProp("status"), "running") {
			out = append(out, s)
		}
	}
	return out
}
