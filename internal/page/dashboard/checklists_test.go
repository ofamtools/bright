package dashboard

import (
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
)

type listSnapshot struct {
	page.Snapshot
	mode    string
	flags   map[string]bool
	records map[domain.Ref]domain.Record
}

func (listSnapshot) Now() time.Time { return time.Unix(1000, 0) }
func (s listSnapshot) Flag(name string, fallback bool) bool {
	if v, ok := s.flags[name]; ok {
		return v
	}
	return fallback
}
func (s listSnapshot) Record(ref domain.Ref) (domain.Record, bool) {
	if rec, ok := s.records[ref]; ok {
		return rec, true
	}
	return domain.Record{Kind: ref.Kind, ID: ref.ID, Props: map[string]any{"value": s.mode}}, ref.Kind == "setting"
}

func listPage() *Page {
	row := func(id string) board.Row { return board.Row{Record: domain.Record{Kind: "checklist", ID: id}} }
	p := newPage()
	p.byList, p.view.Section = true, board.Tasks
	p.view.Places[board.Tasks] = sheet.Place{Filter: board.Open, Page: 1, Row: 1}
	p.view.Board = &board.Board{Sections: []board.Section{{ID: board.Tasks, Lists: true, Rows: []board.Row{row("a"), row("b")}}}}
	return p
}

func TestAChecklistOpensAndLeadsBack(t *testing.T) {
	s := listSnapshot{mode: domain.DashboardChecklists}
	ways := map[string][2]page.Intent{
		"action": {Checklist("focused"), Checklist("all")},
		"click":  {page.Click{Kind: sheet.ZoneRow, ID: board.Tasks, Index: 1}, page.Click{Kind: sheet.ZoneBack, ID: board.Tasks}},
		"esc":    {Checklist("focused"), Act("esc", "")},
	}
	for name, way := range ways {
		p := listPage()
		if got := p.Facts(s).Guards["dashList"]; got != "checklists" {
			t.Errorf("%s: at first the keys see %q", name, got)
		}
		p.Do(way[0], s)
		if at := p.view.Places[board.Tasks]; p.openList != "b" || at != (sheet.Place{}) {
			t.Fatalf("%s: open %q at %+v", name, p.openList, at)
		}
		if got := p.Facts(s).Guards["dashList"]; got != "one" {
			t.Errorf("%s: inside the keys see %q", name, got)
		}
		p.Do(way[1], s)
		if at := p.view.Places[board.Tasks]; p.openList != "" || at.Filter != board.Open || at.Page != 1 || p.show != (domain.Ref{Kind: "checklist", ID: "b"}) {
			t.Errorf("%s: back with %q open, at %+v, going to %v", name, p.openList, at, p.show)
		}
	}
}

func TestOneTreeOfTasksOpensNoChecklist(t *testing.T) {
	p := listPage()
	p.byList = false
	p.Do(Checklist("focused"), listSnapshot{mode: domain.DashboardTasks})
	if p.openList != "" || p.Facts(listSnapshot{}).Guards["dashList"] != "" {
		t.Errorf("open: %q", p.openList)
	}
}

func TestTickingAnItemFollowsTheStatesOfItsChecklist(t *testing.T) {
	item := domain.Record{Kind: "checklist_item", ID: "i", Props: map[string]any{"checklistId": "a"}}
	for done, want := range map[bool]string{false: "done", true: "open"} {
		out := listPage().tick(board.Row{Record: item, Done: done}, listSnapshot{})
		if patch, ok := out[0].(page.Patch); !ok || patch.Ref != item.Ref() || patch.Props["state"] != want {
			t.Errorf("done %v: %+v, want %s", done, out[0], want)
		}
	}

	// Custom multi-state cycling in parity mode steps through every state sequentially.
	cl := domain.Record{Kind: "checklist", ID: "custom", Props: map[string]any{"states": []string{"todo", "doing", "blocked", "done"}}}
	sCustom := listSnapshot{records: map[domain.Ref]domain.Record{cl.Ref(): cl}}
	cur := "todo"
	for _, want := range []string{"doing", "blocked", "done", "todo"} {
		it := domain.Record{Kind: "checklist_item", ID: "i2", Props: map[string]any{"checklistId": "custom", "state": cur}}
		out := listPage().tick(board.Row{Record: it, Status: cur, Done: cur == "done"}, sCustom)
		patch, ok := out[0].(page.Patch)
		if !ok || patch.Props["state"] != want {
			t.Fatalf("from %q: got %+v, want %q", cur, out[0], want)
		}
		cur = want
	}

	// Blank spacer rows are skipped cleanly.
	if out := listPage().tick(board.Row{Record: item, Blank: true}, sCustom); len(out) == 0 {
		t.Fatal("expected refusal status on blank spacer")
	} else if st, ok := out[0].(page.Status); !ok || !st.IsErr {
		t.Fatalf("expected error status on blank spacer, got %+v", out[0])
	}

	// Opt-out mode keeps legacy binary first<->terminal jump.
	sLegacy := listSnapshot{
		flags:   map[string]bool{domain.DashboardChecklistTreeParitySetting: false},
		records: map[domain.Ref]domain.Record{cl.Ref(): cl},
	}
	it := domain.Record{Kind: "checklist_item", ID: "i3", Props: map[string]any{"checklistId": "custom", "state": "todo"}}
	if out := listPage().tick(board.Row{Record: it, Status: "todo", Done: false}, sLegacy); len(out) == 0 {
		t.Fatal("expected patch in legacy mode")
	} else if patch, ok := out[0].(page.Patch); !ok || patch.Props["state"] != "done" {
		t.Fatalf("legacy mode from todo = %+v, want done", out[0])
	}
}
