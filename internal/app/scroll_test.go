package app

import (
	"context"
	"testing"

	"bright/internal/domain"
	"bright/internal/page/list"
)

func setScrolloffSetting(t *testing.T, a *App, val int) {
	t.Helper()
	ctx := context.Background()
	ref := domain.Ref{Kind: "setting", ID: "ui.scrolloff"}
	if _, err := a.store.Get(ctx, ref); err != nil {
		if _, err := a.store.Create(ctx, "setting", "ui.scrolloff", map[string]any{
			"title":     "Scrolloff Margin",
			"value":     val,
			"valueType": "int",
			"category":  "ui",
		}); err != nil {
			t.Fatal(err)
		}
	} else {
		if _, err := a.store.SetProperty(ctx, ref, "value", val); err != nil {
			t.Fatal(err)
		}
	}
	a.refreshCacheIfNeeded()
}

func TestScrollWindowVimScrolloffSettingAndOptOut(t *testing.T) {
	a := newTasksModalTestApp(t, 120, 24, "One")

	// Default fallback when ui.scrolloff is not yet seeded.
	if got := a.scrolloff(); got != list.DefaultScrolloff {
		t.Fatalf("default scrolloff() = %d, want %d", got, list.DefaultScrolloff)
	}

	type move struct {
		cur  int
		want int
	}
	cases := []struct {
		name      string
		setting   int
		total     int
		availRows int
		moves     []move
	}{
		{
			name:      "default scrolloff=3 down, bottom boundary, reverse up, top boundary",
			setting:   3,
			total:     30,
			availRows: 10,
			moves: []move{
				{0, 0}, {5, 0}, {6, 0}, // holds stationary until distance == 3
				{7, 1}, {8, 2}, {26, 20},
				{27, 20}, {28, 20}, {29, 20}, // reaches true bottom (< scrolloff)
				{28, 20}, {25, 20}, {23, 20}, // reverse up: no opposite-border hugging
				{22, 19}, {21, 18},
				{3, 0}, {2, 0}, {1, 0}, {0, 0}, // reaches true top (< scrolloff)
			},
		},
		{
			name:      "custom scrolloff=2",
			setting:   2,
			total:     20,
			availRows: 8,
			moves: []move{
				{0, 0}, {5, 0}, // bottom=7, 7-5=2 -> stationary
				{6, 1},   // scrolls down by 1 -> [1..8]
				{19, 12}, // bottom boundary [12..19]
				{14, 12}, // 14-12=2 -> stationary on reversal
				{13, 11}, // scrolls up by 1 -> [11..18]
			},
		},
		{
			name:      "opt-out scrolloff=0",
			setting:   0,
			total:     20,
			availRows: 8,
			moves: []move{
				{0, 0}, {7, 0}, {8, 1},
				{19, 12}, {12, 12}, {11, 11},
			},
		},
		{
			name:      "tiny viewport availRows <= 2*scrolloff clamps to (height-1)/2",
			setting:   4,
			total:     20,
			availRows: 5, // effective pad = (5-1)/2 = 2
			moves: []move{
				{0, 0}, {1, 0}, {2, 0}, // center row 2 -> stationary
				{3, 1}, {4, 2},
				{19, 15}, {18, 15}, {17, 15}, // center row 17 -> stationary
				{16, 14},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setScrolloffSetting(t, a, tc.setting)
			if got := a.scrolloff(); got != tc.setting {
				t.Fatalf("scrolloff() = %d, want %d", got, tc.setting)
			}
			key := "test:" + tc.name
			for i, mv := range tc.moves {
				got := a.computeScrollWindow(key, mv.cur, tc.total, tc.availRows)
				if got != mv.want {
					t.Fatalf("step %d (cur=%d): start=%d, want %d", i, mv.cur, got, mv.want)
				}
			}
		})
	}
}

func TestVariableScrollWindowVimScrolloff(t *testing.T) {
	a := newTasksModalTestApp(t, 120, 24, "One")
	setScrolloffSetting(t, a, 3)

	// Row height: first visible row takes 1 line, others take 2 lines.
	// In 15 lines, 8 rows fit (1 + 7*2 = 15).
	rowH := func(idx, start int) int {
		if idx == start {
			return 1
		}
		return 2
	}
	const key = "var:test"
	const total, avail = 30, 15

	for cur := 0; cur <= 4; cur++ {
		if got := a.computeVariableScrollWindow(key, cur, total, avail, rowH); got != 0 {
			t.Fatalf("down cur=%d start=%d, want 0", cur, got)
		}
	}
	if got := a.computeVariableScrollWindow(key, 5, total, avail, rowH); got != 1 {
		t.Fatalf("down cur=5 start=%d, want 1", got)
	}
	if got := a.computeVariableScrollWindow(key, 29, total, avail, rowH); got != 22 {
		t.Fatalf("bottom cur=29 start=%d, want 22", got)
	}
	// Reversing up stays at 22 through cur=25, then scrolls up to 21 at cur=24.
	for cur := 28; cur >= 25; cur-- {
		if got := a.computeVariableScrollWindow(key, cur, total, avail, rowH); got != 22 {
			t.Fatalf("reverse up cur=%d start=%d, want stationary 22", cur, got)
		}
	}
	if got := a.computeVariableScrollWindow(key, 24, total, avail, rowH); got != 21 {
		t.Fatalf("up past margin cur=24 start=%d, want 21", got)
	}
}
