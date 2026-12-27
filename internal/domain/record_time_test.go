package domain

import (
	"strings"
	"testing"
	"time"
)

func TestRecordDateTimePropsAndLookup(t *testing.T) {
	sc := NounSchema{
		Kind: "task",
		Properties: []PropertySpec{
			{Name: "title", Type: PropString},
			{Name: "completedAt", Label: "Completed At", Type: PropDateTime},
			{Name: "updatedAt", Label: "Updated At", Type: PropDateTime}, // duplicate of standard
			{Name: "todayCheckedAt", Label: "Today Checked", Type: PropDateTime},
		},
	}
	props := RecordDateTimeProps(sc, true)
	if len(props) != 4 {
		t.Fatalf("got %d datetime props, want 4: %+v", len(props), props)
	}
	if props[0].Name != "updatedAt" || props[1].Name != "createdAt" || props[2].Name != "completedAt" || props[3].Name != "todayCheckedAt" {
		t.Fatalf("unexpected prop order: %+v", props)
	}

	created := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	updated := created.Add(25 * time.Minute)
	completed := updated.Add(5 * time.Minute)
	rec := Record{
		Kind:      "task",
		ID:        "task-1",
		CreatedAt: created,
		UpdatedAt: updated,
		Props: map[string]any{
			"completedAt": completed.Format(time.RFC3339),
		},
	}
	if got, ok := RecordDateTime(rec, "createdAt"); !ok || !got.Equal(created) {
		t.Fatalf("createdAt = (%v, %v), want %v", got, ok, created)
	}
	if got, ok := RecordDateTime(rec, "updatedAt"); !ok || !got.Equal(updated) {
		t.Fatalf("updatedAt = (%v, %v), want %v", got, ok, updated)
	}
	if got, ok := RecordDateTime(rec, "completedAt"); !ok || !got.Equal(completed) {
		t.Fatalf("completedAt = (%v, %v), want %v", got, ok, completed)
	}
	if _, ok := RecordDateTime(rec, "todayCheckedAt"); ok {
		t.Fatal("unset datetime prop should return false")
	}
}

func TestFormatRecordTimeRelativeAndAbsolute(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.Local)

	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{now.Add(-10 * time.Second), "now"},
		{now.Add(-5 * time.Minute), "5m ago"},
		{now.Add(-3 * time.Hour), "3h ago"},
		{now.Add(-4 * 24 * time.Hour), "4d ago"},
		{now.Add(15 * time.Minute), "in 15m"},
	} {
		if got := FormatRecordTime(tc.at, now, RecordTimeFormatRelative, 20); got != tc.want {
			t.Errorf("relative(%v) = %q, want %q", tc.at, got, tc.want)
		}
	}

	sameDay := time.Date(2026, 12, 27, 6, 41, 0, 0, time.Local)
	zone, _ := sameDay.Zone()
	gotFull := FormatRecordTime(sameDay, now, RecordTimeFormatAbsolute, 20)
	if !strings.Contains(gotFull, "06:41") || (zone != "" && !strings.Contains(gotFull, zone)) {
		t.Errorf("absolute same-day full = %q, want 06:41 and zone %q", gotFull, zone)
	}
	if gotNarrow := FormatRecordTime(sameDay, now, RecordTimeFormatAbsolute, 6); gotNarrow != "06:41" {
		t.Errorf("absolute same-day narrow = %q, want 06:41", gotNarrow)
	}

	otherYear := time.Date(2025, 11, 5, 9, 15, 0, 0, time.Local)
	if got := FormatRecordTime(otherYear, now, RecordTimeFormatAbsolute, 16); got != "2025-11-05 09:15" {
		t.Errorf("absolute other-year = %q, want 2025-11-05 09:15", got)
	}
}
