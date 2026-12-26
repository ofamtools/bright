package system

import (
	"testing"

	"bright/internal/domain"
	"bright/internal/page"
)

// The order changes with every measurement. The cursor stays on the program, not on the line, so
// x never means another program than the one that was chosen.
func TestCursorStaysOnTheProgram(t *testing.T) {
	row := func(id string, cpu float64, children ...domain.SystemRow) domain.SystemRow {
		return domain.SystemRow{ID: id, Name: id, PID: len(id), CPU: cpu, Safety: domain.SystemCareful, Verbs: []string{domain.SystemStop}, Children: children}
	}
	p := Spec().New()
	show := func(rows ...domain.SystemRow) { p.Do(page.ShowSystem{View: domain.SystemView{Rows: rows}}, nil) }
	want := func(id string) {
		t.Helper()
		if got := p.Facts(nil).Extra["row"]; got != id {
			t.Fatalf("the cursor is on %q, want %q", got, id)
		}
	}
	p.Do(page.Settle{W: 120, H: 40}, nil)
	show(row("a", 9), row("bb", 5, row("child", 1)), row("cccc", 1))
	p.Do(page.Select{Index: 1}, nil)
	want("bb")
	p.Do(page.Command{Name: "in"}, nil)
	p.Do(page.Select{Index: 2}, nil)
	want("child")
	show(row("cccc", 90), row("a", 50), row("bb", 5, row("child", 1)))
	want("child")
	run, ok := p.Do(page.Command{Name: "act"}, nil)[0].(page.Run)
	if !ok || run.Action != "system.stop" || run.Args["pid"] != len("child") {
		t.Errorf("x asks about %+v", run)
	}
	p.Do(page.Command{Name: "out"}, nil)
	want("bb")
}
