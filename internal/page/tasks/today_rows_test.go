package tasks

import (
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
)

func TestTodayFilterShowsTheWholeBranchAndCountsIt(t *testing.T) {
	for _, c := range []struct {
		subtasks    bool
		want, count string
	}{
		{true, "root child leaf", "☀ Today (3)"},
		{false, "root", "☀ Today (1)"},
	} {
		s := newFakeSnap()
		s.flags[domain.IncludeSubtasksSetting] = c.subtasks
		s.records["task"] = []domain.Record{
			rec("task", "root", map[string]any{"title": "root", "status": "todo", "todayDate": todayISO(s)}),
			rec("task", "child", map[string]any{"title": "child", "status": "todo", "parentId": "root", "level": 2}),
			rec("task", "leaf", map[string]any{"title": "leaf", "status": "done", "parentId": "child", "level": 3}),
			rec("task", "other", map[string]any{"title": "other", "status": "todo"}),
		}
		full, _ := Specs()
		p := full.New().(*Page)
		draw := func() string {
			scr := render.NewScreen(s.w, s.h)
			p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: s.w, H: s.h}, Palette: render.DefaultPalette(), Live: true}, s)
			return screenPlain(scr)
		}
		before := draw()
		p.Do(page.Command{Name: "toggle_today"}, s)
		var ids []string
		for _, r := range p.visible(s) {
			ids = append(ids, r.ID)
		}
		if got := strings.Join(ids, " "); got != c.want {
			t.Errorf("subtasks %v: rows %q, want %q", c.subtasks, got, c.want)
		}
		if after := draw(); !strings.Contains(before, c.count) || !strings.Contains(after, c.count) {
			t.Errorf("subtasks %v: the header must say %q with and without the filter:\n%s", c.subtasks, c.count, after)
		}
		if marks := strings.Count(before, "☀") - 1; marks != len(ids) { // one is in the header
			t.Errorf("subtasks %v: %d ☀ markers, want %d", c.subtasks, marks, len(ids))
		}
	}
}

func TestTodayFilterSwitchesAssignedAndCreatedModified(t *testing.T) {
	s := newFakeSnap()
	now := s.now.Local()
	yesterday := now.Add(-24 * time.Hour)
	today := todayISO(s)

	mk := func(id, title, parent string, level int, created, updated time.Time, todayDate string) domain.Record {
		props := map[string]any{"title": title, "status": "todo", "level": level}
		if parent != "" {
			props["parentId"] = parent
		}
		if todayDate != "" {
			props["todayDate"] = todayDate
			props["todayHistory"] = []string{todayDate}
		}
		r := rec("task", id, props)
		r.CreatedAt = created
		r.UpdatedAt = updated
		return r
	}
	s.records["task"] = []domain.Record{
		mk("assigned-root", "Assigned Root", "", 1, yesterday, yesterday, today),
		mk("assigned-child", "Assigned Child", "assigned-root", 2, yesterday, yesterday, ""),
		mk("created-only", "Created Only", "", 1, now, now, ""),
		mk("old-parent", "Old Parent", "", 1, yesterday, yesterday, ""),
		mk("modified-child", "Modified Child", "old-parent", 2, yesterday, now, ""),
		mk("untouched-sibling", "Untouched Sibling", "old-parent", 2, yesterday, yesterday, ""),
		mk("both", "Both Assigned And Created", "", 1, now, now, today),
	}

	full, _ := Specs()
	p := full.New().(*Page)
	draw := func() (*render.Screen, string) {
		scr := render.NewScreen(140, 30)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: 30}, Palette: render.DefaultPalette(), Live: true}, s)
		return scr, screenPlain(scr)
	}
	visibleIDs := func() []string {
		var ids []string
		for _, r := range p.visible(s) {
			ids = append(ids, r.ID)
		}
		return ids
	}

	// Off by default: no Today sub-bar.
	_, before := draw()
	if strings.Contains(before, "Created & Modified") {
		t.Fatalf("Today views sub-bar must stay hidden when Today filter is off:\n%s", before)
	}

	// Press Y: defaults to Assigned view with both tabs shown and accurate counts.
	p.Do(page.Command{Name: "toggle_today"}, s)
	if f := p.Facts(s); f.Extra["todayView"] != domain.TodayViewAssigned || f.Extra["todayDate"] != today {
		t.Fatalf("facts after Y = %+v", f.Extra)
	}
	wantAssigned := []string{"assigned-root", "assigned-child", "both"}
	if got := visibleIDs(); !slices.Equal(got, wantAssigned) {
		t.Fatalf("assigned rows = %v, want %v", got, wantAssigned)
	}
	scrAssigned, outAssigned := draw()
	for _, want := range []string{"[Assigned (3)]", "Created & Modified (4)"} {
		if !strings.Contains(outAssigned, want) {
			t.Errorf("assigned Today sub-bar missing %q:\n%s", want, outAssigned)
		}
	}

	// Inserting in Assigned view stamps todayDate.
	fx := p.Do(page.Command{Name: "insert_below"}, s)
	if len(fx) != 1 {
		t.Fatalf("insert_below in Assigned returned %d effects, want 1", len(fx))
	}
	if ins, ok := fx[0].(page.InsertTask); !ok || ins.TodayDate != today {
		t.Fatalf("insert_below in Assigned effect = %#v, want TodayDate=%q", fx[0], today)
	}

	// Switch to Created & Modified via task.hub_cycle_today_view (alt+y).
	p.Do(HubAction("task.hub_cycle_today_view", ""), s)
	if f := p.Facts(s); f.Extra["todayView"] != domain.TodayViewCreatedModified || f.Extra["todayDate"] != today {
		t.Fatalf("facts after alt+y = %+v", f.Extra)
	}
	wantActivity := []string{"created-only", "old-parent", "modified-child", "both"}
	if got := visibleIDs(); !slices.Equal(got, wantActivity) {
		t.Fatalf("created_modified rows = %v, want %v", got, wantActivity)
	}
	_, outActivity := draw()
	for _, want := range []string{"Assigned (3)", "[Created & Modified (4)]"} {
		if !strings.Contains(outActivity, want) {
			t.Errorf("created_modified Today sub-bar missing %q:\n%s", want, outActivity)
		}
	}

	// Inserting in Created & Modified does NOT silently stamp todayDate.
	fx = p.Do(page.Command{Name: "insert_below"}, s)
	if len(fx) != 1 {
		t.Fatalf("insert_below in Created & Modified returned %d effects, want 1", len(fx))
	}
	if ins, ok := fx[0].(page.InsertTask); !ok || ins.TodayDate != "" {
		t.Fatalf("insert_below in Created & Modified effect = %#v, want empty TodayDate", fx[0])
	}

	// Clicking the Assigned tab switches straight back to Assigned.
	z, x, y, ok := findTaskHit(scrAssigned, "page", "today_tab", domain.TodayViewAssigned, 0)
	if !ok {
		t.Fatal("expected clickable today_tab hit zone for assigned")
	}
	clickTaskZone(p, s, z, x, y)
	if f := p.Facts(s); f.Extra["todayView"] != domain.TodayViewAssigned {
		t.Fatalf("click assigned tab left todayView=%q, want assigned", f.Extra["todayView"])
	}

	// Opt-out setting disables the Today views sub-bar and pins Today to Assigned.
	p.Do(HubAction("task.hub_cycle_today_view", domain.TodayViewCreatedModified), s)
	s.flags[domain.TodayViewsSetting] = false
	if got := visibleIDs(); !slices.Equal(got, wantAssigned) {
		t.Fatalf("opt-out rows = %v, want assigned %v", got, wantAssigned)
	}
	if _, outOff := draw(); strings.Contains(outOff, "Created & Modified") {
		t.Fatalf("opt-out must hide Today views sub-bar:\n%s", outOff)
	}
}

// The Today tabs take a row of the body, so the dock goes one row of height earlier. Its
// focus must go with it, and its cursor must know how many rows are drawn.
func TestTodayTabsAndDockAgreeOnTheBodyHeight(t *testing.T) {
	s := newFakeSnap()
	s.w, s.h, s.fw = 140, 40, 140
	s.flags["ui.tasks_active_panes_dock"] = true
	s.records["task"] = []domain.Record{
		rec("task", "t1", map[string]any{"title": "Only Task", "status": "todo", "level": 1, "todayDate": todayISO(s)}),
	}
	for _, id := range []string{"p1", "p2", "p3", "p4"} {
		s.panes = append(s.panes, page.Pane{Record: rec("pane", id, map[string]any{
			"title": "Worker " + id, "harness": "claude", "runStatus": "running", "alive": true,
		})})
	}
	full, _ := Specs()
	p := full.New().(*Page)
	// The page is lower than MainSize says, as in the app, where that counts the rows around it.
	layout := func(h int) string {
		p.Do(page.Settle{W: 140, H: h}, s)
		scr := render.NewScreen(140, h)
		p.Draw(page.Canvas{Screen: scr, Area: render.Rect{W: 140, H: h}, Palette: render.DefaultPalette(), Live: true}, s)
		return screenPlain(scr)
	}
	p.Do(page.Command{Name: "toggle_today"}, s)
	layout(30)
	p.Do(page.Window{Step: 1, Vertical: true}, s)

	// 17 rows give 15 of body and 3 panes. Counting one header row, or MainSize, gives 4.
	for _, h := range []int{17, 12, 10} {
		out := layout(h)
		f := p.Facts(s)
		if f.Extra["dockFocus"] != "true" {
			t.Fatalf("height %d: the visible dock lost its focus:\n%s", h, out)
		}
		drawn := strings.Count(out, "Worker p")
		if got := f.Cursor.ViewBottom - f.Cursor.ViewTop + 1; drawn > 0 && got != drawn {
			t.Errorf("height %d: the cursor sees %d dock rows, %d are drawn:\n%s", h, got, drawn, out)
		}
	}

	out := layout(8)
	if strings.Contains(out, "Active Panes") || !strings.Contains(out, "Only Task") {
		t.Fatalf("8 rows with Today tabs must show the task and no dock:\n%s", out)
	}
	if f := p.Facts(s); f.Extra["dockFocus"] == "true" || f.Focused.ID != "t1" {
		t.Errorf("focus is on %s, extra %+v, want the visible task t1", f.Focused.Ref(), f.Extra)
	}

	// Without the tabs the same 8 rows have room for the dock.
	s.flags[domain.TodayViewsSetting] = false
	p.Do(page.Window{Step: 1, Vertical: true}, s)
	if out := layout(8); !strings.Contains(out, "Active Panes") || p.Facts(s).Extra["dockFocus"] != "true" {
		t.Errorf("8 rows without Today tabs must keep the focused dock:\n%s", out)
	}
}
