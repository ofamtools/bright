package tasks

import (
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const lanesLongBody = "FIRSTWORD of a body that is far too long for one line. "

// lanesSnap is a small tree in the lanes layout: a root in a project with three subtasks,
// one of them with a long body, and a root without a project.
func lanesSnap() *fakeSnap {
	s := newFakeSnap()
	s.layout = "lanes"
	body := strings.Repeat(lanesLongBody, 40) + "LASTWORD"
	s.records["task"] = []domain.Record{
		rec("task", "root", map[string]any{"title": "Root with a project", "status": "in_progress", "level": 1}),
		rec("task", "a", map[string]any{"title": "Sub done", "status": "done", "level": 2, "parentId": "root"}),
		rec("task", "b", map[string]any{"title": "Sub with a very long title that has to be cut " + strings.Repeat("x", 200), "body": body, "status": "todo", "level": 2, "parentId": "root"}),
		rec("task", "c", map[string]any{"title": "Sub blocked", "status": "blocked", "level": 2, "parentId": "root"}),
		rec("task", "lone", map[string]any{"title": "Root without one", "status": "todo", "level": 1}),
		rec("task", "d", map[string]any{"title": "Only child", "status": "done", "level": 2, "parentId": "lone"}),
	}
	project := rec("project", "p1", map[string]any{"title": "Mabuchii", "color": "violet"})
	s.projects[domain.Ref{Kind: "task", ID: "root"}] = []domain.Record{project}
	return s
}

func lanesPage() page.Page {
	full, _ := Specs()
	return full.New()
}

// rowOf is the screen line that holds text, and its number.
func rowOf(t *testing.T, screen, text string) (string, int) {
	t.Helper()
	for y, line := range strings.Split(screen, "\n") {
		if strings.Contains(line, text) {
			return line, y
		}
	}
	t.Fatalf("no row with %q:\n%s", text, screen)
	return "", 0
}

// endCol is the column after the last cell of text in line.
func endCol(line, text string) int {
	return len([]rune(line[:strings.Index(line, text)])) + len([]rune(text))
}

func startCol(line, text string) int { return len([]rune(line[:strings.Index(line, text)])) }

func TestLanesColumnsShareTheirEdges(t *testing.T) {
	p, s := lanesPage(), lanesSnap()
	screen := renderPage(p, s, 140, 30)
	header, _ := rowOf(t, screen, "SUBTASKS")
	root, _ := rowOf(t, screen, "Root with a project")
	lone, _ := rowOf(t, screen, "Root without one")
	if !strings.Contains(root, "1/3") || !strings.Contains(lone, "1/1") {
		t.Fatalf("DONE counts the direct subtasks:\n%s", screen)
	}
	if a, b, c := endCol(header, "DONE"), endCol(root, "1/3"), endCol(lone, "1/1"); a != b || b != c {
		t.Fatalf("DONE ends at %d, %d and %d:\n%s", a, b, c, screen)
	}
	if a, b, c := startCol(header, "PROJECT"), startCol(root, "Mabuchii"), startCol(lone, "NO PROJECT")-1; a != b || b != c {
		t.Fatalf("PROJECT starts at %d, %d and %d:\n%s", a, b, c, screen)
	}
	// Done first, then blocked, then the thin line of the one still to do.
	if a, b := startCol(header, "SUBTASKS"), startCol(root, "━━━ ━━━ ───"); a != b {
		t.Fatalf("SUBTASKS starts at %d and %d:\n%s", a, b, screen)
	}
	if a, b := startCol(root, "Root with a project"), startCol(lone, "Root without one"); a != b || a != startCol(header, "TASK") {
		t.Fatalf("TASK starts at %d and %d:\n%s", a, b, screen)
	}
	sub, _ := rowOf(t, screen, "Sub done")
	if startCol(sub, "Sub done") != startCol(root, "Root with a project")+2 {
		t.Fatalf("a subtask is indented two cells:\n%s", screen)
	}
	if strings.Contains(sub, "Mabuchii") {
		t.Fatalf("a subtask in the project of its parent does not repeat it:\n%s", screen)
	}

	// A subtask under a Today task has its own ☀, and the title starts after it.
	s.records["task"][0].Props["todayDate"] = s.now.Local().Format(domain.DateISO)
	s.version++
	sub, _ = rowOf(t, renderPage(p, s, 140, 30), "Sub done")
	if !strings.Contains(sub, "☀ Sub done") {
		t.Fatalf("an inherited Today row shows the marker and its whole title: %q", sub)
	}
}

func TestLanesFocusedRowExpandsWhenDrawerClosedAndOptOutStaysOneLine(t *testing.T) {
	p, s := lanesPage(), lanesSnap()
	// With drawer closed (default ui.tasks_expand_focused=true), focusing the long-body task expands it inline.
	p.Do(page.Select{Index: 2}, s)
	closedScreen := renderPage(p, s, 120, 30)
	if !strings.Contains(closedScreen, "FIRSTWORD") {
		t.Fatalf("expected focused row to expand body when drawer is closed:\n%s", closedScreen)
	}
	// Opening the drawer collapses the list row back to 1 compact line while the drawer shows the body.
	p.Do(page.Command{Name: "drawer_enter"}, s)
	openScreen := renderPage(p, s, 120, 30)
	edge := 120 - drawerWidth(120, s)
	if strings.Contains(sliceColumns(openScreen, 0, edge), "FIRSTWORD") {
		t.Fatalf("expected focused list row to collapse back to 1 line when drawer opens:\n%s", openScreen)
	}
	p.Do(page.Command{Name: "esc"}, s)

	// Opt-out setting ui.tasks_expand_focused=false keeps every row at 1 line even when drawer is closed.
	s.flags["ui.tasks_expand_focused"] = false
	titles := []string{"Root with a project", "Sub done", "Sub with a very long title", "Sub blocked", "Root without one", "Only child"}
	var first []int
	for at := range titles {
		p.Do(page.Select{Index: at}, s)
		screen := renderPage(p, s, 120, 30)
		var ys []int
		for _, title := range titles {
			_, y := rowOf(t, screen, title)
			ys = append(ys, y)
		}
		if first == nil {
			first = ys
		}
		for i := range ys {
			if ys[i] != first[i] {
				t.Fatalf("focus on row %d moved %q from line %d to %d:\n%s", at, titles[i], first[i], ys[i], screen)
			}
		}
		if strings.Contains(screen, "FIRSTWORD") {
			t.Fatalf("opt-out ui.tasks_expand_focused=false put the body in the list on row %d:\n%s", at, screen)
		}
		if long, _ := rowOf(t, screen, "Sub with a very long title"); !strings.Contains(long, "…") {
			t.Fatalf("the long title is cut with an ellipsis: %q", long)
		}
	}
	if first[4] != first[3]+2 || first[1] != first[0]+1 {
		t.Fatalf("one blank line follows the expanded branch only, lines %v", first)
	}
}

func TestLanesDrawerOpensOverTheListAndFollowsTheCursor(t *testing.T) {
	p, s := lanesPage(), lanesSnap()
	closed := renderPage(p, s, 140, 30)
	if strings.Contains(closed, "Overview") {
		t.Fatalf("the drawer starts closed:\n%s", closed)
	}
	p.Do(page.Command{Name: "drawer_enter"}, s)
	if f := p.Facts(s); f.Extra["hubFocus"] != "true" || f.Extra["drawer"] != "open" {
		t.Fatalf("enter opens the drawer and focuses it: %v", f.Extra)
	}
	open := renderPage(p, s, 140, 30)
	edge := 140 - drawerWidth(140, s)
	if got := sliceColumns(open, edge, 140); !strings.Contains(got, "Overview") || !strings.Contains(got, "Mabuchii") {
		t.Fatalf("the drawer shows the hub and the project:\n%s", open)
	}
	// Column 0 is the focus bar, which left the list with the focus.
	if sliceColumns(open, 1, edge) != sliceColumns(closed, 1, edge) {
		t.Fatalf("the list moved under the drawer:\n%s\n---\n%s", closed, open)
	}

	p.Do(page.Window{Step: -1}, s) // ctrl+w h
	if f := p.Facts(s); f.Extra["hubFocus"] == "true" || f.Extra["drawer"] != "open" {
		t.Fatalf("ctrl+w h goes back to the list and leaves the drawer open: %v", f.Extra)
	}
	p.Do(page.Select{Index: 4}, s)
	if got := sliceColumns(renderPage(p, s, 140, 30), edge, 140); !strings.Contains(got, "Root without one") || !strings.Contains(got, "NO PROJECT") {
		t.Fatalf("the drawer follows the cursor:\n%s", got)
	}
	p.Do(page.Select{Index: 1}, s)
	if got := sliceColumns(renderPage(p, s, 140, 30), edge, 140); !strings.Contains(got, "(from its parent)") {
		t.Fatalf("the drawer says the project is inherited:\n%s", got)
	}

	p.Do(page.Column{Step: 1}, s) // l
	if p.Facts(s).Extra["hubFocus"] != "true" {
		t.Fatal("l focuses the drawer")
	}
	p.Do(page.Command{Name: "esc"}, s)
	if f := p.Facts(s); f.Extra["hubFocus"] == "true" || f.Extra["drawer"] == "open" {
		t.Fatalf("esc in the drawer closes it: %v", f.Extra)
	}
	p.Do(page.Window{Step: 1}, s) // ctrl+w l opens it again
	p.Do(page.Window{Step: -1}, s)
	p.Do(page.Command{Name: "esc"}, s)
	if p.Facts(s).Extra["drawer"] == "open" {
		t.Fatal("esc in the list closes an open drawer")
	}
}

func TestLanesDrawerReachesTheWholeBody(t *testing.T) {
	p, s := lanesPage(), lanesSnap()
	p.Do(page.Select{Index: 2}, s)
	p.Do(page.Command{Name: "drawer_enter"}, s)
	screen := renderPage(p, s, 140, 30)
	if !strings.Contains(screen, "FIRSTWORD") || strings.Contains(screen, "LASTWORD") || !strings.Contains(screen, "Overview") {
		t.Fatalf("a long body starts at its top, above the tabs:\n%s", screen)
	}
	for range 200 { // j until the cursor stops
		f := p.Facts(s)
		if f.Cursor.At >= f.Cursor.Size-1 {
			break
		}
		p.Do(page.Select{Index: f.Cursor.At + 1}, s)
		screen = renderPage(p, s, 140, 30)
	}
	if !strings.Contains(screen, "LASTWORD") || !strings.Contains(screen, "Overview") {
		t.Fatalf("j scrolls to the end of the body and keeps the tabs:\n%s", screen)
	}
	p.Do(page.Select{Index: 0}, s) // gg
	if screen = renderPage(p, s, 140, 30); !strings.Contains(screen, "FIRSTWORD") {
		t.Fatalf("gg goes back to the top of the body:\n%s", screen)
	}
}

func TestLanesNarrowWidthsDropColumnsFromTheRight(t *testing.T) {
	for _, tc := range []struct {
		w          int
		want, gone []string
	}{
		{140, []string{"TASK", "PROJECT", "SUBTASKS", "DONE"}, nil},
		{80, []string{"TASK", "PROJECT", "DONE"}, []string{"SUBTASKS"}},
		{50, []string{"TASK", "DONE", "1/3"}, []string{"SUBTASKS", "PROJECT"}},
		{30, []string{"TASK", "Root with"}, []string{"SUBTASKS", "PROJECT", "DONE"}},
	} {
		p, s := lanesPage(), lanesSnap()
		screen := renderPage(p, s, tc.w, 20)
		for _, text := range tc.want {
			if !strings.Contains(screen, text) {
				t.Fatalf("width %d: want %q:\n%s", tc.w, text, screen)
			}
		}
		for _, text := range tc.gone {
			if strings.Contains(screen, text) {
				t.Fatalf("width %d: %q should be dropped:\n%s", tc.w, text, screen)
			}
		}
	}
	// Every size draws, with the drawer open and closed.
	for _, open := range []bool{false, true} {
		for w := 1; w <= 100; w += 7 {
			for h := 1; h <= 24; h += 5 {
				p, s := lanesPage(), lanesSnap()
				if open {
					p.Do(page.Command{Name: "drawer_enter"}, s)
				}
				renderPage(p, s, w, h)
			}
		}
	}
}

func TestSplitLayoutSettingKeepsTheOldPage(t *testing.T) {
	p, s := lanesPage(), lanesSnap()
	s.layout = "split"
	screen := renderPage(p, s, 140, 30)
	if strings.Contains(screen, "SUBTASKS") || !strings.Contains(screen, "Overview") {
		t.Fatalf("split shows the hub beside the tree and no columns:\n%s", screen)
	}
	if f := p.Facts(s); f.Extra["lanesLayout"] != "" || f.Extra["split"] != "true" {
		t.Fatalf("split facts: %v", f.Extra)
	}
	p.Do(page.Command{Name: "esc"}, s)
	if !strings.Contains(renderPage(p, s, 140, 30), "Overview") {
		t.Fatal("esc never closes the hub of the split layout")
	}
}
