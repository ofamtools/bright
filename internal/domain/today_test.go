package domain

import (
	"slices"
	"strings"
	"testing"
	"time"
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
		for _, r := range NewDayTasks(all, date, true).Rows(all, all) {
			got = append(got, r.ID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", date, got, want)
		}
	}
}

func TestSubtasksAreOnTheDaysOfTheirParents(t *testing.T) {
	const today, past = "2026-12-02", "2026-12-01"
	task := func(id, parent string, days ...any) Record {
		return Record{Kind: "task", ID: id, Props: map[string]any{"title": id, "parentId": parent, "todayHistory": days}}
	}
	tree := []Record{
		task("leaf", "child"), // before its parents on purpose
		task("top", ""),
		task("root", "top", past, today),
		task("child", "root"),
		task("own", "child", today),
		task("under", "own"),
		task("beside", "top"),
		task("a", "b", past), // a and b are each other's parent
		task("b", "a"),
		task("x", "y"), // a loop without a mark
		task("y", "x"),
	}
	rows := func(d DayTasks) string {
		var ids []string
		for _, r := range d.Rows(tree, tree) {
			ids = append(ids, r.ID)
		}
		return strings.Join(ids, " ")
	}
	for _, c := range []struct {
		date     string
		subtasks bool
		want     string
	}{
		{today, true, "leaf top root child own under"},
		{past, true, "leaf top root child own under a b"},
		{today, false, "top root child own"},
	} {
		if got := rows(NewDayTasks(tree, c.date, c.subtasks)); got != c.want {
			t.Errorf("%s, subtasks %v: got %q, want %q", c.date, c.subtasks, got, c.want)
		}
	}
	for range 20 { // the order that a map is read in must not matter
		d := NewDayTasks(tree, past, true)
		for id, want := range map[string]string{"leaf": "root", "own": "root", "under": "root", "root": "", "a": "", "b": "a", "beside": ""} {
			if got, _ := d.MarkedAbove(id); got.ID != want {
				t.Fatalf("%s is on the day through %q, want %q", id, got.ID, want)
			}
		}
	}
	if d := NewDayTasks(tree, today, true); d.Inherited("own") || !d.Inherited("leaf") || d.Inherited("top") {
		t.Error("only a task without its own mark is on the day through a parent")
	}
}

func TestNormalizeTodayView(t *testing.T) {
	for raw, want := range map[string]string{
		"":                   TodayViewAssigned,
		"assigned":           TodayViewAssigned,
		"ASSIGNED":           TodayViewAssigned,
		"unknown":            TodayViewAssigned,
		"created_modified":   TodayViewCreatedModified,
		"created":            TodayViewCreatedModified,
		"modified":           TodayViewCreatedModified,
		"created, modified":  TodayViewCreatedModified,
		"Created & Modified": TodayViewCreatedModified,
		"activity":           TodayViewCreatedModified,
	} {
		if got := NormalizeTodayView(raw); got != want {
			t.Errorf("NormalizeTodayView(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestActivityDayTasksMatchesCreatedOrModifiedAndKeepsAncestors(t *testing.T) {
	loc := time.FixedZone("EST", -5*3600)
	day := "2026-12-27"
	todayMorning := time.Date(2026, 12, 27, 9, 0, 0, 0, loc)
	// 2026-12-28 02:00 UTC is still 2026-12-27 21:00 EST.
	todayLateUTC := time.Date(2026, 12, 28, 2, 0, 0, 0, time.UTC)
	yesterday := time.Date(2026, 12, 26, 15, 0, 0, 0, loc)

	mk := func(id, parent string, created, updated time.Time, todayDate string) Record {
		props := map[string]any{"title": id, "parentId": parent}
		if todayDate != "" {
			props["todayDate"] = todayDate
		}
		return Record{Kind: "task", ID: id, Props: props, CreatedAt: created, UpdatedAt: updated}
	}
	tree := []Record{
		mk("assigned-old", "", yesterday, yesterday, day),
		mk("created-today", "", todayMorning, todayMorning, ""),
		mk("modified-parent", "", yesterday, todayMorning, ""),
		mk("untouched-child", "modified-parent", yesterday, yesterday, ""),
		mk("old-parent", "", yesterday, yesterday, ""),
		mk("modified-child-utc", "old-parent", yesterday, todayLateUTC, ""),
		mk("untouched-sibling", "old-parent", yesterday, yesterday, ""),
		mk("zero-ts", "", time.Time{}, time.Time{}, ""),
	}

	act := NewActivityDayTasks(tree, day, loc)
	if act.Has("assigned-old") {
		t.Fatal("assigned-old must not match activity view")
	}
	if act.Has("untouched-child") {
		t.Fatal("untouched-child must not inherit parent modified timestamp")
	}
	if !act.Has("created-today") || !act.Has("modified-parent") || !act.Has("modified-child-utc") {
		t.Fatal("expected created-today, modified-parent, and modified-child-utc to match")
	}
	if act.Has("zero-ts") {
		t.Fatal("zero timestamps must not match")
	}

	var ids []string
	for _, r := range act.Rows(tree, tree) {
		ids = append(ids, r.ID)
	}
	want := []string{"created-today", "modified-parent", "old-parent", "modified-child-utc"}
	if !slices.Equal(ids, want) {
		t.Fatalf("activity rows = %v, want %v", ids, want)
	}
}
