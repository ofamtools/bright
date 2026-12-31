package system

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

type searchSnap struct {
	page.Snapshot
	search string
}

func (s searchSnap) Search() string                        { return s.search }
func (searchSnap) FilterMode(string) domain.FilterModeSpec { return domain.ResolveFilterMode(nil, "") }
func (searchSnap) Flag(_ string, fallback bool) bool       { return fallback }
func (searchSnap) Now() time.Time                          { return time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC) }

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

// Each part remembers its row, also over an update in which the rows come later and in another order.
func TestEachPartRemembersItsRow(t *testing.T) {
	rows := func(ids ...string) (out []domain.SystemRow) {
		for i, id := range ids {
			out = append(out, domain.SystemRow{ID: id, Name: id, PID: i + 1, CPU: float64(9 - i), Bytes: uint64(9 - i)})
		}
		return out
	}
	p := Spec().New()
	do := func(in page.Intent) { p.Do(in, nil) }
	want := func(when, id string) {
		t.Helper()
		if got := p.Facts(nil).Extra["row"]; got != id {
			t.Fatalf("%s the cursor is on %q, want %q", when, got, id)
		}
	}
	do(page.Settle{W: 120, H: 40})
	do(page.ShowSystem{View: domain.SystemView{Rows: rows("a", "b", "c")}})
	do(page.Select{Index: 2})
	do(page.ShowSystemPart{Part: domain.PartMemory})
	want("in memory", "a")
	do(page.Select{Index: 1})
	do(page.ShowSystemPart{Part: domain.PartCPU})
	want("back in CPU", "c")

	for range 2 { // the second update comes before the rows of the first
		raw, err := json.Marshal(p.(page.Keeper).Keep(nil))
		if err != nil {
			t.Fatal(err)
		}
		p = Spec().New()
		p.(page.Keeper).Resume(raw, nil)
		do(page.Settle{W: 120, H: 40})
	}
	do(page.ShowSystem{Err: errors.New("busy")})
	do(page.ShowSystem{View: domain.SystemView{Rows: rows("c", "b", "a")}})
	want("after an update", "c")
	do(page.ShowSystemPart{Part: domain.PartMemory})
	want("in memory after an update", "b")
}

func TestLeftLeavesARowWhoseChildrenAreGone(t *testing.T) {
	p := Spec().New()
	show := func(children ...domain.SystemRow) {
		p.Do(page.ShowSystem{View: domain.SystemView{Rows: []domain.SystemRow{{ID: "a", Children: children}}}}, nil)
	}
	show(domain.SystemRow{ID: "child"})
	p.Do(page.Command{Name: "in"}, nil)
	show()
	p.Do(page.Command{Name: "out"}, nil)
	if f := p.Facts(nil); f.Extra["side"] != "parts" || f.Guards["side"] != "parts" || f.Extra["nestedNav"] != "" {
		t.Errorf("h goes to side=%q guards=%v extra=%v", f.Extra["side"], f.Guards, f.Extra)
	}
	p.Do(page.Command{Name: "in"}, nil)
	if f := p.Facts(nil); f.Guards["side"] != "rows" || f.Extra["nestedNav"] != "true" {
		t.Errorf("in rows: guards=%v extra=%v", f.Guards, f.Extra)
	}
	p.Do(page.Command{Name: "esc"}, nil)
	if side := p.Facts(nil).Extra["side"]; side != "parts" {
		t.Errorf("esc goes to %q, want parts", side)
	}
}

func TestSystemLiveSearchFiltersTree(t *testing.T) {
	p := Spec().New().(*Page)
	s := searchSnap{}
	p.Do(page.Settle{W: 120, H: 40}, s)
	p.Do(page.ShowSystem{View: domain.SystemView{Rows: []domain.SystemRow{
		{ID: "parent-go", Name: "gopls", Purpose: "language server", PID: 1001, Children: []domain.SystemRow{
			{ID: "child-worker", Name: "analyzer", Purpose: "static checks", PID: 1002},
		}},
		{ID: "node-dev", Name: "node", Purpose: "dev server", PID: 2001},
	}}}, s)
	if f := p.Facts(s); f.ModeFor != "*" {
		t.Fatalf("ModeFor = %q, want *", f.ModeFor)
	}
	s.search = "analyzer"
	f := p.Facts(s)
	if f.Cursor.Size != 2 {
		t.Fatalf("search for child should show parent + child (2 rows), got %d", f.Cursor.Size)
	}
	s.search = "dev server"
	if f = p.Facts(s); f.Cursor.Size != 1 || f.Extra["row"] != "node-dev" {
		t.Fatalf("search for dev server => size=%d row=%q, want 1 and node-dev", f.Cursor.Size, f.Extra["row"])
	}
}
