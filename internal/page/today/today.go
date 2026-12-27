// Package today is the Today list: the tasks of one day with their progress, as a full
// page and as a modal. Both show the same day, and each keeps its own cursor.
package today

import (
	"cmp"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
)

// board is the state that the page and the modal share. An empty date follows today.
type board struct {
	date        string
	view        string
	full, modal list.List
}

func (b *board) day(today string) string { return cmp.Or(b.date, today) }

func (b *board) cursor(modal bool) *list.List {
	if modal {
		return &b.modal
	}
	return &b.full
}

// show switches both views to a day.
func (b *board) show(date string) {
	b.date = date
	b.full.Reset()
	b.modal.Reset()
}

func (b *board) currentView() string { return b.view }

// setView switches both the full page and modal between Assigned and Created & Modified.
func (b *board) setView(view string) {
	b.view = domain.NormalizeTodayView(view)
	b.full.Reset()
	b.modal.Reset()
}

// Page is one view of the board.
type Page struct {
	board        *board
	modal        bool
	lastW, lastH int
}

// Specs returns the full page and the modal, which share one board.
func Specs() (full, modal page.Spec) {
	b := &board{}
	full = page.Spec{New: func() page.Page { return &Page{board: b} }, Keys: append(keys(), key("c", "checklist"))}
	modal = page.Spec{New: func() page.Page { return &Page{board: b, modal: true} }, Keys: modalKeys()}
	return full, modal
}

func modalKeys() []page.Key {
	return append(keys(),
		key("esc", "close"), key("q", "close"), key("space", "close"),
		key("j", "next"), key("down", "next"), key("k", "previous"), key("up", "previous"),
		key("ctrl+n", "next_wrap"), key("ctrl+p", "previous_wrap"),
		key("o", "page"),
		page.Key{Name: "d", Mode: "normal", When: "hasTask", Intent: page.Command{Name: "delete"}},
	)
}

func key(name, command string) page.Key {
	return page.Key{Name: name, Mode: "normal", Intent: page.Command{Name: command}}
}

// keys are the ones both views have.
func keys() []page.Key {
	return []page.Key{
		key("h", "older"), key("left", "older"), key("l", "newer"), key("right", "newer"),
		key("alt+y", "switch_view"),
		key("a", "add"), key("t", "toggle"), key("R", "rollover"), key("S", "sweep"),
		key("enter", "checklist"),
	}
}

func todayViewsEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag(domain.TodayViewsSetting, true)
}

func todayViewLabel(view string) string {
	if domain.NormalizeTodayView(view) == domain.TodayViewCreatedModified {
		return "Created & Modified"
	}
	return "Assigned"
}

func (p *Page) activeView(s page.Snapshot) string {
	if !todayViewsEnabled(s) {
		return domain.TodayViewAssigned
	}
	return domain.NormalizeTodayView(p.board.currentView())
}

func readlineWrap(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.readline_wrap", true)
}

// Facts puts the shown day in Extra["date"].
func (p *Page) Facts(s page.Snapshot) page.Facts {
	tasks := p.tasks(s)
	cur := p.board.cursor(p.modal)
	at := cur.At(len(tasks))
	vt, vb := cur.ViewRange(len(tasks))
	extra := map[string]string{"date": p.day(s), "todayView": p.activeView(s)}
	if len(tasks) > 0 {
		extra["hasTask"] = "true"
	}
	f := page.Facts{
		Cursor: page.Cursor{
			At: at, Size: len(tasks), Chrome: 6, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true, InHistory: true,
		},
		ModeFor: "*",
		Extra:   extra,
	}
	if len(tasks) > 0 {
		f.Focused, f.HasFocused = tasks[at], true
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in.Name, s)
	case page.Select:
		p.board.cursor(p.modal).Select(in.Index, len(p.tasks(s)))
		p.settle(s)
	case page.Click:
		switch in.Kind {
		case "row":
			p.board.cursor(p.modal).Select(in.Index, len(p.tasks(s)))
			p.settle(s)
		case "today_tab":
			return p.switchView(in.ID, s)
		}
	case page.Show:
		tasks := p.tasks(s)
		at := slices.IndexFunc(tasks, func(t domain.Record) bool { return t.ID == in.Record.ID })
		p.board.cursor(p.modal).Select(at, len(tasks))
		p.settle(s)
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.settle(s)
	}
	return nil
}

func (p *Page) command(name string, s page.Snapshot) []page.Effect {
	switch name {
	case "older":
		return p.step(1, s)
	case "newer":
		return p.step(-1, s)
	case "switch_view":
		return p.switchView("", s)
	case "next":
		p.board.cursor(p.modal).Move(1, len(p.tasks(s)))
		p.settle(s)
		return nil
	case "previous":
		p.board.cursor(p.modal).Move(-1, len(p.tasks(s)))
		p.settle(s)
		return nil
	case "next_wrap":
		n := len(p.tasks(s))
		if readlineWrap(s) {
			p.board.cursor(p.modal).WrapMove(1, n)
		} else {
			p.board.cursor(p.modal).Move(1, n)
		}
		p.settle(s)
		return nil
	case "previous_wrap":
		n := len(p.tasks(s))
		if readlineWrap(s) {
			p.board.cursor(p.modal).WrapMove(-1, n)
		} else {
			p.board.cursor(p.modal).Move(-1, n)
		}
		p.settle(s)
		return nil
	case "close":
		return []page.Effect{page.Close{}}
	case "page":
		return []page.Effect{page.Close{}, page.GoTo{Page: "today"}}
	case "add":
		return p.leaving(addPicker(s, p.day(s)))
	case "sweep":
		return []page.Effect{page.Run{Action: "today.sweep"}}
	}

	f := p.Facts(s)
	if !f.HasFocused {
		return nil
	}
	switch name {
	case "toggle":
		return []page.Effect{page.Run{Action: "task.mark_today", Args: map[string]any{"id": f.Focused.ID}}}
	case "rollover":
		return []page.Effect{page.Run{Action: "task.rollover_today", Args: map[string]any{"id": f.Focused.ID}}}
	case "checklist":
		return p.leaving(checklist(f.Focused, s))
	case "delete":
		return []page.Effect{page.Bound{Action: "record.delete"}}
	}
	return nil
}

// leaving closes the modal before an effect that shows something else.
func (p *Page) leaving(e page.Effect) []page.Effect {
	if p.modal {
		return []page.Effect{page.Close{}, e}
	}
	return []page.Effect{e}
}

// step moves by rows in days, so a positive delta goes back in time.
func (p *Page) step(delta int, s page.Snapshot) []page.Effect {
	all := days(s)
	at := max(0, slices.Index(all, p.day(s)))
	date := all[max(0, min(at+delta, len(all)-1))]
	p.board.show(date)
	return []page.Effect{page.Status{Text: "Today list -> " + date}}
}

func (p *Page) switchView(target string, s page.Snapshot) []page.Effect {
	if !todayViewsEnabled(s) {
		return []page.Effect{page.Status{Text: "Today filter views are disabled (setting ui.tasks_today_views)"}}
	}
	next := domain.NormalizeTodayView(target)
	if target == "" {
		if p.activeView(s) == domain.TodayViewAssigned {
			next = domain.TodayViewCreatedModified
		} else {
			next = domain.TodayViewAssigned
		}
	}
	p.board.setView(next)
	p.settle(s)
	rows := p.tasks(s)
	return []page.Effect{page.Status{Text: "Today view: " + todayViewLabel(next) + " (" + p.day(s) + ", " + itoa(len(rows)) + ")"}}
}

func (p *Page) day(s page.Snapshot) string { return p.board.day(today(s)) }

func (p *Page) tasksForView(s page.Snapshot, view string) []domain.Record {
	all := slices.Collect(s.Records("task"))
	if domain.NormalizeTodayView(view) == domain.TodayViewCreatedModified {
		return page.TodayActivityTasks(s, p.day(s)).Rows(all, all)
	}
	return page.TodayTasks(s, p.day(s)).Rows(all, all)
}

func (p *Page) tasks(s page.Snapshot) []domain.Record {
	return p.tasksForView(s, p.activeView(s))
}

func today(s page.Snapshot) string { return s.Now().Local().Format(domain.DateISO) }

// days lists today and every day with a Today list (or task activity when Today views are enabled), newest first.
func days(s page.Snapshot) []string {
	out := []string{today(s)}
	loc := s.Now().Local().Location()
	withActivity := todayViewsEnabled(s)
	for t := range s.Records("task") {
		out = append(out, domain.TaskDates(t)...)
		if withActivity {
			if !t.CreatedAt.IsZero() {
				out = append(out, t.CreatedAt.In(loc).Format(domain.DateISO))
			}
			if !t.UpdatedAt.IsZero() {
				out = append(out, t.UpdatedAt.In(loc).Format(domain.DateISO))
			}
		}
	}
	slices.SortFunc(out, func(a, b string) int { return cmp.Compare(b, a) })
	return slices.Compact(out)
}

func addPicker(s page.Snapshot, date string) page.Pick {
	date = cmp.Or(date, today(s))
	pick := page.Pick{
		Title:  "Add Task to Today (" + date + ")",
		Hint:   "Pick a task or type a new task title to create & add to Today",
		Create: "task",
		Action: "task.mark_today",
		Arg:    "id",
		Args:   map[string]any{"ensure": true, "date": date},
	}
	day := page.TodayTasks(s, date)
	for t := range s.Records("task") {
		badge := t.StringProp("status")
		if t.StringProp("todayDate") == date {
			badge = "☀ TODAY"
		} else if day.Inherited(t.ID) {
			badge = "☀ via parent"
		}
		pick.Choices = append(pick.Choices, page.Choice{ID: t.ID, Label: t.Title(), Detail: t.ID + " · " + t.StringProp("priority"), Badge: badge, Color: "amber"})
	}
	return pick
}

// checklist opens the task's checklist document, which starts from its progress.
func checklist(task domain.Record, s page.Snapshot) page.Open {
	prog := progress(task, s)
	return page.Open{
		Ref: domain.Ref{Kind: "document", ID: cmp.Or(task.StringProp("todayChecklistDocId"), "doc-today-"+task.ID)},
		Missing: map[string]any{
			"title":   "Today Checklist · " + task.Title(),
			"format":  "md",
			"status":  prog.Health,
			"taskId":  task.ID,
			"body":    prog.ChecklistMarkdown,
			"summary": prog.StatusLine,
		},
	}
}

// progress sums up everything linked to the task or to one of its panes.
func progress(task domain.Record, s page.Snapshot) domain.TodayTaskProgress {
	var panes []domain.Record
	ours := map[string]bool{}
	for p := range s.Records("pane") {
		if p.StringProp("taskId") == task.ID {
			panes = append(panes, p)
			ours[p.ID] = true
		}
	}
	for p := range s.LivePanes() {
		if p.StringProp("taskId") == task.ID && !ours[p.ID] {
			panes = append(panes, p)
			ours[p.ID] = true
		}
	}
	linked := func(kind string) []domain.Record {
		var out []domain.Record
		for r := range s.Records(kind) {
			if r.StringProp("taskId") == task.ID || ours[r.StringProp("paneId")] {
				out = append(out, r)
			}
		}
		return out
	}
	return domain.BuildTodayTaskProgress(task, panes, linked("turn"), append(linked("question"), linked("decision")...), linked("service"))
}
