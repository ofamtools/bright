package tasks

import (
	"strings"
	"testing"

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
