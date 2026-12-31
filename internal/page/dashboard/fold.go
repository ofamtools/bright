package dashboard

import (
	"maps"
	"strings"

	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dashboard/board"
)

// fold folds or unfolds one task or all of them. The cursor stays on its task, or goes to the one
// above that now hides it.
func (p *Page) fold(state, id string) []page.Effect {
	if p.cardOpen && id == "" {
		p.closeExpandedCard()
		return nil
	}
	if p.view.OnUpdate && p.view.HasUpdateButton() && id == "" {
		switch state {
		case "expand", "expand_all":
			p.view.UpdateExpanded = true
		case "collapse", "collapse_all":
			p.view.UpdateExpanded = false
		default:
			p.view.UpdateExpanded = !p.view.UpdateExpanded
		}
		return nil
	}
	rows, at := p.taskRows(id)
	on := state == "expand" || state == "expand_all"
	if state == "expand_all" || state == "collapse_all" {
		p.unfolded = map[string]bool{"": on}
		if at >= 0 {
			for !on && rows[at].Branch.Depth > 0 && at > 0 {
				at--
			}
			p.show = rows[at].Record.Ref()
		}
		return nil
	}
	if at < 0 {
		if id == "" {
			return refuse("Move to a task to fold it")
		}
		p.unfolded[id] = on || state != "collapse" && !p.unfolded[id]
		return nil
	}
	is := rows[at].Branch
	if chosen, has := p.unfolded[rows[at].Record.ID]; has && is.Folds {
		is.Open = chosen // the board can be a moment behind
	}
	if state != "expand" && state != "collapse" {
		on = is.Folds && !is.Open
	}
	switch {
	case on && !is.Folds:
		return refuse("Nothing is below this task")
	case !on && !is.Open: // it is folded already, so the one above it folds
		if at = parentRow(rows, at); at < 0 {
			if id == "" && !p.inTasks() && (state == "" || state == "toggle") && p.expandEnabled {
				p.openExpandedCard(nil)
				return nil
			}
			return refuse("Nothing is unfolded here")
		}
	}
	p.unfolded[rows[at].Record.ID] = on
	p.show = rows[at].Record.Ref()
	return nil
}

// taskRows are the tasks that show, and where one of them is: the one with this ID, or else the one
// at the cursor.
func (p *Page) taskRows(id string) (rows []board.Row, at int) {
	i, ok := p.view.SectionOf(board.Tasks)
	if !ok {
		return nil, -1
	}
	if row, on := p.view.Row(); id == "" && on && (row.Record.Kind == "task" || row.Record.Kind == "checklist_item") {
		id = row.Record.ID
	}
	secs := p.view.Sections()
	if i < 0 || i >= len(secs) {
		return nil, -1
	}
	rows = secs[i].Rows
	for at, row := range rows {
		if id != "" && row.Record.ID == id {
			return rows, at
		}
	}
	return rows, -1
}

// parentRow is the row that a task is below, or -1 when that is on another page or there is none.
func parentRow(rows []board.Row, at int) int {
	for i := at - 1; i >= 0; i-- {
		if rows[i].Branch.Depth < rows[at].Branch.Depth {
			return i
		}
	}
	return -1
}

// forgetFolded keeps only what is unfolded, so that another search or filter shows all that it finds.
func (p *Page) forgetFolded() {
	maps.DeleteFunc(p.unfolded, func(_ string, open bool) bool { return !open })
}

func foldArgs(arg string) (state, id string) {
	state, id, _ = strings.Cut(arg, ":")
	return state, id
}
