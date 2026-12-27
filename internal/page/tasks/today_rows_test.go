package tasks

import (
	"slices"
	"strings"
	"testing"
	"time"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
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
