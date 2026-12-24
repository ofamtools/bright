package page

import (
	"slices"

	"bright/internal/domain"
)

// TodayTasks is the tasks of one day. It reads the whole tree, so a marked parent counts
// even while a search or a scope leaves it out.
func TodayTasks(s Snapshot, date string) domain.DayTasks {
	tree := append(slices.Collect(s.Records("task")), s.TaskTree()...)
	return domain.NewDayTasks(tree, date, s.Flag(domain.IncludeSubtasksSetting, true))
}
