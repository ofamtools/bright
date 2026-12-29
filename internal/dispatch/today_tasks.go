package dispatch

import (
	"context"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/store"
)

// TodayTasks is the tasks of one day, read from the store.
func TodayTasks(ctx context.Context, st *store.Store, date string) domain.DayTasks {
	return domain.NewDayTasks(listKind(ctx, st, "task"), date, settingBool(ctx, st, domain.IncludeSubtasksSetting, true))
}

func anyDayTasks(ctx context.Context, st *store.Store) domain.DayTasks {
	return domain.NewAnyDayTasks(listKind(ctx, st, "task"), settingBool(ctx, st, domain.IncludeSubtasksSetting, true))
}
