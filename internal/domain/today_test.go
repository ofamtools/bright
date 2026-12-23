package domain

import (
	"slices"
	"testing"
)

func TestTasksOnDateKeepsAncestorsInTreeOrder(t *testing.T) {
	task := func(id, parent string, props map[string]any) Record {
		if props == nil {
			props = map[string]any{}
		}
		props["parentId"] = parent
		return Record{Kind: "task", ID: id, Props: props}
	}
	all := []Record{
		task("root", "", nil),
		task("mid", "root", nil),
		task("leaf", "mid", map[string]any{"todayDate": "2026-12-02", "todayHistory": []any{"2026-12-01", " ", "2026-12-02"}}),
		task("other", "root", map[string]any{"todayDate": "2026-12-03"}),
		task("loop", "loop", map[string]any{"todayDate": "2026-12-01"}),
		task("orphan", "gone", map[string]any{"todayDate": "2026-12-01"}),
	}
	if got := TaskDates(all[2]); !slices.Equal(got, []string{"2026-12-02", "2026-12-01"}) {
		t.Errorf("dates %v", got)
	}
	for date, want := range map[string][]string{
		"2026-12-01": {"root", "mid", "leaf", "loop", "orphan"},
		"2026-12-03": {"root", "other"},
		"2026-12-09": nil,
	} {
		var got []string
		for _, r := range TasksOnDate(all, all, date) {
			got = append(got, r.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", date, got, want)
		}
	}
}
