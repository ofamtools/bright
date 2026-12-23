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

// TasksOnDate selects the candidates on that day's Today list and all their ancestors, in
// the order of all, so a Today view never shows a subtask without its parents.
func TasksOnDate(all, candidates []Record, date string) []Record {
	byID := make(map[string]Record, len(all))
	for _, t := range all {
		byID[t.ID] = t
	}
	included := map[string]bool{}
	for _, t := range candidates {
		if !TaskOnDate(t, date) {
			continue
		}
		included[t.ID] = true
		seen := map[string]bool{t.ID: true}
		for id := t.StringProp("parentId"); id != "" && !seen[id]; id = byID[id].StringProp("parentId") {
			seen[id], included[id] = true, true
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
