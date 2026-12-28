package tasks

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

// The golden file was written by the Go lane-strip drawing before task.lanes replaced it.
// Do not update it to make a change pass: it is the cell-by-cell reference for the old look.
var updateLaneLook = flag.Bool("update-lane-look", false, "rewrite testdata/lane_strip.golden")

func laneStripFixture() *fakeSnap {
	s := newFakeSnap()
	s.flags["ui.tasks_hub_split"] = true
	s.flags["ui.tasks_lane_strip"] = true
	s.flags["ui.tasks_gutter_styling"] = false
	s.flags["ui.tasks_focus_plain_title"] = false
	t0 := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	mk := func(kind, id string, at time.Time, props map[string]any) domain.Record {
		r := rec(kind, id, props)
		r.CreatedAt = at
		return r
	}
	s.records["task"] = []domain.Record{
		mk("task", "t-selected", t0, map[string]any{
			"title": "Selected task with wrapped body", "body": "Selected task with wrapped body that spans more than one line when focused",
			"status": "in_progress", "priority": "p0", "level": 1, "order": 10,
		}),
		mk("task", "t-sub", t0.Add(time.Second), map[string]any{
			"title": "Sub-lane task", "status": "todo", "priority": "p1", "level": 2, "order": 20, "parentId": "t-selected",
		}),
		mk("task", "t-grand", t0.Add(2*time.Second), map[string]any{
			"title": "Grandchild and orphan", "status": "todo", "priority": "p1", "level": 1, "order": 30,
		}),
		mk("task", "t-planned-root", t0.Add(3*time.Second), map[string]any{
			"title": "Planned root lane", "status": "todo", "priority": "p2", "level": 1, "order": 40,
		}),
		mk("task", "t-empty", t0.Add(4*time.Second), map[string]any{
			"title": "No lanes or runs", "status": "todo", "priority": "p2", "level": 1, "order": 50,
		}),
		mk("task", "t-long", t0.Add(5*time.Second), map[string]any{
			"title": "Truncated long strip", "status": "in_progress", "priority": "p1", "level": 1, "order": 60,
		}),
	}
	s.records["lane"] = []domain.Record{
		// Shared tree: t-selected owns root (all own), t-sub owns sub-1, t-grand owns grand (under sub-1).
		mk("lane", "l-root", t0, map[string]any{"title": "Root", "laneStatus": "running", "taskId": "t-selected"}),
		mk("lane", "l-sub-2", t0.Add(time.Second), map[string]any{"title": "Sub 2", "laneStatus": "blocked", "parentId": "l-root"}),
		mk("lane", "l-sub-1", t0.Add(time.Second), map[string]any{"title": "Sub 1", "laneStatus": "done", "parentId": "l-root", "taskId": "t-sub"}),
		mk("lane", "l-sub-3", t0.Add(2*time.Second), map[string]any{"title": "Sub 3", "laneStatus": "planned", "parentId": "l-root"}),
		mk("lane", "l-grand", t0.Add(3*time.Second), map[string]any{"title": "Grand", "laneStatus": "review", "parentId": "l-sub-1"}),
		// Orphan root (missing parent) linked via TrackedTasks to t-grand.
		mk("lane", "l-orphan", t0.Add(4*time.Second), map[string]any{"title": "Orphan", "laneStatus": "merged", "parentId": "missing"}),
		// Planned root lane (own root with unknown spot status stays solid ▪ in Muted).
		mk("lane", "l-plan-root", t0.Add(5*time.Second), map[string]any{"title": "PlanRoot", "laneStatus": "planned", "taskId": "t-planned-root"}),
		mk("lane", "l-plan-child", t0.Add(6*time.Second), map[string]any{"title": "PlanChild", "laneStatus": "planned", "parentId": "l-plan-root"}),
		// Long lane tree to exercise horizontal truncation.
		mk("lane", "l-long-root", t0.Add(7*time.Second), map[string]any{"title": "LongRoot", "laneStatus": "review", "taskId": "t-long"}),
	}
	for i := range 36 {
		statuses := []string{"done", "running", "review", "blocked", "planned"}
		s.records["lane"] = append(s.records["lane"], mk("lane", fmt.Sprintf("l-long-%02d", i), t0.Add(time.Duration(8+i)*time.Second), map[string]any{
			"title": fmt.Sprintf("Long %d", i), "laneStatus": statuses[i%len(statuses)], "parentId": "l-long-root",
		}))
	}
	s.records["run"] = []domain.Record{
		mk("run", "run-1", t0, map[string]any{
			"title": "TDD run", "taskId": "t-selected", "status": "running",
			"stepLogs": []map[string]any{
				{"name": "Design", "status": "passed"},
				{"name": "Build", "status": "running"},
				{"name": "Verify", "status": "pending"},
				{"name": "Land", "status": "pending"},
			},
		}),
	}
	s.links[domain.Ref{Kind: "lane", ID: "l-grand"}] = []string{"t-grand"}
	s.tracks[domain.Ref{Kind: "lane", ID: "l-orphan"}] = []string{"t-grand"}
	return s
}

func dumpCells(scr *render.Screen, w, h int) string {
	var b strings.Builder
	for y := range h {
		var text, runs strings.Builder
		var last vt.Cell
		n := 0
		flush := func() {
			if n > 0 {
				fmt.Fprintf(&runs, " %x/%x/%x*%d", uint32(last.FG), uint32(last.BG), uint32(last.Attrs), n)
			}
		}
		for x := range w {
			c := scr.CellAt(x, y)
			if c.Width != 0 {
				text.WriteRune(max(c.Rune, ' '))
			}
			if n > 0 && (c.FG != last.FG || c.BG != last.BG || c.Attrs != last.Attrs) {
				flush()
				n = 0
			}
			last = c
			n++
		}
		flush()
		fmt.Fprintf(&b, "%s\n   %s\n", strings.TrimRight(text.String(), " "), runs.String())
	}
	return b.String()
}

func TestLaneStripKeepsTheOldLook(t *testing.T) {
	var got strings.Builder
	for _, tc := range []struct {
		name  string
		sel   int
		w, h  int
		split bool
	}{
		{"split wide, first selected", 0, 120, 26, true},
		{"split wide, sub-lane selected", 1, 120, 26, true},
		{"narrow truncation, long selected", 5, 44, 24, false},
	} {
		s := laneStripFixture()
		s.w, s.h, s.fw = tc.w, tc.h, tc.w
		s.flags["ui.tasks_hub_split"] = tc.split
		s.flags["ui.collapse_dispatched_subtasks"] = false // the strips of all rows are compared
		fullSpec, _ := Specs()
		p := fullSpec.New()
		p.Do(SelectTask(tc.sel), s)
		p.Do(page.Settle{W: tc.w, H: tc.h}, s)
		scr := render.NewScreen(tc.w, tc.h)
		pal := render.DefaultPalette()
		scr.BeginFrame(pal.Bg)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: tc.w, H: tc.h}, Palette: pal, Live: true}, s)
		outW := tc.w
		if tc.split {
			outW = max(36, tc.w*42/100)
		}
		fmt.Fprintf(&got, "== %s (%dx%d outW=%d)\n%s", tc.name, tc.w, tc.h, outW, dumpCells(scr, outW, tc.h))
	}

	const golden = "testdata/lane_strip.golden"
	if *updateLaneLook {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(golden, []byte(got.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != string(want) {
		gl, wl := strings.Split(got.String(), "\n"), strings.Split(string(want), "\n")
		for i := range min(len(gl), len(wl)) {
			if gl[i] != wl[i] {
				t.Fatalf("line %d differs from the old look\n got: %s\nwant: %s", i+1, gl[i], wl[i])
			}
		}
		t.Fatalf("got %d lines, the old look has %d", len(gl), len(wl))
	}
}
