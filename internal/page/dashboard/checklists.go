package dashboard

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/checklisttree"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
	"ofam.dev/mabuchii/internal/page/dashboard/reading"
	"ofam.dev/mabuchii/internal/page/dashboard/sheet"
)

// doubleClick is how long the second click of two still belongs to the one that opened a checklist.
const doubleClick = 500 * time.Millisecond

// What a checklist command can name besides the ID of one.
const (
	focusedChecklist = "focused"
	allChecklists    = "all"
)

// Checklist opens a checklist in the Tasks box: one by its ID, "focused" for the one at the cursor,
// or "all" to go back to the list of them.
func Checklist(which string) page.Intent { return Act("checklist", which) }

// byChecklist is whether the Tasks box shows checklists, and not all tasks as one tree.
func byChecklist(s page.Snapshot) bool {
	setting, _ := s.Record(domain.Ref{Kind: "setting", ID: domain.DashboardTasksModeSetting})
	return strings.TrimSpace(domain.FormatValue(setting.Props["value"])) != domain.DashboardTasks
}

func (p *Page) showChecklist(which string, s page.Snapshot) []page.Effect {
	if !byChecklist(s) {
		return refuse("The Dashboard shows all tasks as one tree (" + domain.DashboardTasksModeSetting + ")")
	}
	switch which {
	case allChecklists:
		p.leaveChecklist()
		return nil
	case focusedChecklist, "":
		row, _ := p.view.Row()
		if row.Record.Kind != "checklist" {
			return refuse("Move to a checklist to open it")
		}
		which = row.Record.ID
	default:
		if _, ok := s.Record(domain.Ref{Kind: "checklist", ID: which}); !ok {
			return refuse("There is no checklist " + which)
		}
	}
	p.openChecklist(which, s)
	return nil
}

// openChecklist shows what is in one checklist, from its first row.
func (p *Page) openChecklist(id string, s page.Snapshot) {
	if p.openList == "" {
		p.outer = p.view.Places[board.Tasks]
	}
	delete(p.unfolded, "")
	p.openList, p.openedAt = id, s.Now()
	p.view.Places[board.Tasks] = sheet.Place{}
	p.toTasks()
}

// leaveChecklist goes back to all checklists, with the cursor on the one that was open.
func (p *Page) leaveChecklist() {
	if p.openList == "" {
		return
	}
	left := domain.Ref{Kind: "checklist", ID: p.openList}
	p.view.Places[board.Tasks], p.openList = p.outer, ""
	p.toTasks()
	p.show = left
}

func (p *Page) toTasks() {
	p.closeExpandedCard()
	p.view.Section, p.view.OnGauges, p.view.OnUpdate, p.view.OnActiveFlows, p.wheeling, p.frameCard, p.view.Inspect, p.show = board.Tasks, false, false, false, false, true, 0, domain.Ref{}
}

// followChecklist takes over which checklist the board shows: turning to a task opens the one that
// it is in, and one that is gone closes.
func (p *Page) followChecklist(open string) {
	if !p.byList || open == p.openList {
		return
	}
	if p.openList == "" {
		p.outer = p.view.Places[board.Tasks]
	}
	p.openList = open
}

// inTasks is whether the cursor is in the Tasks box while it goes by checklist.
func (p *Page) inTasks() bool {
	return p.byList && p.view.Section == board.Tasks && !p.view.OnStrip()
}

// checklistFacts say what the keys can do in the Tasks box.
func (p *Page) checklistFacts(f *page.Facts) {
	if !p.inTasks() {
		return
	}
	row, _ := p.view.Row()
	switch {
	case p.openList == "":
		if row.Record.Kind == "checklist" {
			f.Guards["dashList"] = "checklists"
		}
	default:
		f.Guards["dashList"], f.Extra["nestedNav"] = "one", "true" // esc leaves it
		if row.Record.Kind == "task" || row.Record.Kind == "checklist_item" {
			f.Extra["dashTick"], f.Guards["dashTick"] = "true", "true"
		}
		if row.Record.Kind == "checklist_item" {
			f.Extra["dashItem"], f.Guards["dashItem"] = "true", "true"
		}
	}
}

// tick advances a task or checklist item through its configured states (Checklists-page parity),
// or toggles first<->terminal when ui.dashboard_checklist_tree_parity is disabled.
func (p *Page) tick(row board.Row, s page.Snapshot) []page.Effect {
	if row.Blank || row.Record.BoolProp("spacer") {
		return refuse("Editing an empty record — skipped on blank row")
	}
	parity := s == nil || s.Flag(domain.DashboardChecklistTreeParitySetting, true)
	switch row.Record.Kind {
	case "task":
		if parity {
			return []page.Effect{page.Run{Action: "task.cycle_status", Args: map[string]any{"id": row.Record.ID}}}
		}
		action := "task.complete"
		if row.Done {
			action = "task.cycle_status"
		}
		return []page.Effect{page.Run{Action: action, Args: map[string]any{"id": row.Record.ID}}}
	case "checklist_item":
		list, _ := s.Record(domain.Ref{Kind: "checklist", ID: strings.TrimSpace(row.Record.StringProp("checklistId"))})
		if parity {
			states := checklisttree.ParseStates(list)
			cur := cmp.Or(strings.TrimSpace(row.Record.StringProp("state")), strings.TrimSpace(row.Status))
			if cur == "" {
				if row.Done {
					cur = states[len(states)-1]
				} else {
					cur = states[0]
				}
			}
			next := checklisttree.NextState(cur, states, 1)
			return []page.Effect{page.Patch{Ref: row.Record.Ref(), Props: map[string]any{"state": next}, Status: true}}
		}
		states := reading.ItemStates(list)
		next := states[0]
		if !row.Done {
			next = states[len(states)-1]
			if i := slices.IndexFunc(states, func(st domain.ListState) bool { return st.Terminal }); i >= 0 {
				next = states[i]
			}
		}
		return []page.Effect{page.Patch{Ref: row.Record.Ref(), Props: map[string]any{"state": next.Name}, Status: true}}
	}
	return refuse("This cannot be ticked")
}
