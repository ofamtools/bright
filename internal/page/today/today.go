// Package today is the Today list: the tasks of one day with their progress, as a full
// page and as a modal. Both show the same day, and each keeps its own cursor.
// How it looks is in view.json and modal.json.
package today

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/dispatched"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/refpill"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/view"
	"ofam.dev/o-term/vt"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var fullView []byte

//go:embed modal.json
var modalView []byte

// board is the state that the page and the modal share. An empty date follows today.
type board struct {
	date     string
	view     string
	gen      int
	expanded map[string]bool
}

func (b *board) day(today string) string      { return cmp.Or(b.date, today) }
func (b *board) currentView() string          { return b.view }
func (b *board) generation() int              { return b.gen }
func (b *board) rawDate() string              { return b.date }
func (b *board) show(date string)             { b.date = date; b.gen++ }
func (b *board) setView(v string)             { b.view = domain.NormalizeTodayView(v); b.gen++ }
func (b *board) expandedMap() map[string]bool { return b.expanded }
func (b *board) setExpanded(id string, on bool) {
	if b.expanded == nil {
		b.expanded = map[string]bool{}
	}
	b.expanded[id] = on
}
func (b *board) toggleExpanded(id string) { b.setExpanded(id, !b.expanded[id]) }

// Fold returns the intent to fold/unfold dispatched subtask accordions on Today.
func Fold(state, taskID string) page.Command {
	return page.Command{Name: "fold", Arg: state + ":" + taskID}
}

// Page is one view of the board.
type Page struct {
	board  *board
	modal  bool
	host   *declarative.Host
	gen    int
	tasks  []domain.Record
	rows   []dispatched.TodayRow
	width  int
	height int
	ruler  *render.Screen
}

// Specs returns the full page and the modal, which share one board.
func Specs() (full, modal page.Spec) {
	b := &board{}
	// Normal-mode page keys (h/left/l/right/alt+y/enter) live in minor.page.today and R in minor.task.
	// Keep noun-claimed keys (a/S/c/t d) that differ from minor.task on the full page.
	full = page.Spec{New: func() page.Page { return newPage(b, false) }, Keys: append(sharedKeys(), key("c", "checklist"), key("t d", "toggle")), Cycles: cycles.All(cycles.Stepping(cycles.View, "switch_view"))}
	modal = page.Spec{New: func() page.Page { return newPage(b, true) }, Keys: modalKeys()}
	return full, modal
}

func newPage(b *board, modal bool) *Page {
	p := &Page{board: b, modal: modal, ruler: render.NewScreen(1, 1)}
	v, minW, minH := fullView, 30, 10
	if modal {
		v, minW, minH = modalView, 1, 1
	}
	p.host = declarative.New(declarative.Spec{
		View: v, Arrange: presenter.NewList, MinW: minW, MinH: minH, Chrome: 6,
		Read: p.read, Do: p.do,
		Painters: map[string]declarative.Painter{
			"dots": p.drawDots, "richHead": p.drawRichHead, "detailDots": p.drawDetailDots,
			"mscroll": p.drawModalScroll, "mhit": p.drawModalHit,
			"mtabAssigned": modalTab(0), "mtabActivity": modalTab(1),
		},
	})
	return p
}

func modalKeys() []page.Key {
	return append(sharedKeys(),
		key("h", "older"), key("left", "older"), key("l", "newer"), key("right", "newer"),
		key("alt+y", "switch_view"), key("R", "rollover"),
		key("t", "toggle"),
		key("esc", "close"), key("q", "close"), key("space", "close"),
		key("j", "next"), key("down", "next"), key("k", "previous"), key("up", "previous"),
		key("ctrl+n", "next_wrap"), key("ctrl+p", "previous_wrap"), key("o", "page"),
		page.Key{Name: "d", Mode: "normal", When: "hasTask", Intent: page.Command{Name: "delete"}},
	)
}

func key(name, command string) page.Key {
	return page.Key{Name: name, Mode: "normal", Intent: page.Command{Name: command}}
}

func sharedKeys() []page.Key {
	return []page.Key{key("a", "add"), key("S", "sweep")}
}

func todayViewsEnabled(s page.Snapshot) bool {
	return s == nil || s.Flag(domain.TodayViewsSetting, true)
}

func todayViewLabel(v string) string {
	if domain.NormalizeTodayView(v) == domain.TodayViewCreatedModified {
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

func (p *Page) sync() {
	if g := p.board.generation(); p.gen != g {
		p.gen = g
		p.host.Reset()
	}
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	p.sync()
	f := p.host.Facts(s)
	f.ModeFor, f.NewKind, f.Extra = "*", "task", map[string]string{"date": p.day(s), "todayView": p.activeView(s)}
	if p.modal {
		f.Guards = map[string]string{"todayModal": "true"}
	}
	if f.Cursor.Size > 0 {
		f.Extra["hasTask"] = "true"
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.sync()
	if set, ok := in.(page.Settle); ok {
		p.width, p.height = set.W, set.H
	}
	return p.host.Do(in, s)
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	p.sync()
	p.width, p.height = c.Area.W, c.Area.H
	p.host.Draw(c, s)
}

func (p *Page) Keep(s page.Snapshot) any {
	p.sync()
	var extra []value.Field
	if d := p.board.rawDate(); d != "" {
		extra = append(extra, declarative.Text("date", d))
	}
	if v := p.board.currentView(); v != "" {
		extra = append(extra, declarative.Text("view", v))
	}
	return p.host.Keep(s, extra...)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct{ Date, View string }
	if !page.ReadKept(raw, &k) {
		return
	}
	if k.Date != "" {
		p.board.show(k.Date)
	}
	if k.View != "" {
		p.board.setView(k.View)
	}
	p.gen = p.board.generation()
	p.host.Resume(raw, s)
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Command:
		return p.command(in.Name, in.Arg, s), true
	case page.Click:
		if in.Kind == "today_tab" {
			return p.switchView(in.ID, s), true
		}
		return nil, in.Kind != "row"
	case page.Show:
		if len(p.tasks) > 0 {
			at := max(0, slices.IndexFunc(p.tasks, func(t domain.Record) bool { return t.ID == in.Record.ID }))
			p.host.Focus(p.tasks[at].ID)
		}
		return nil, true
	case page.Wheel:
		return nil, true
	}
	return nil, false
}

func (p *Page) command(name, arg string, s page.Snapshot) []page.Effect {
	move := func(delta int, wrap bool) {
		if n := len(p.tasks); n > 0 {
			cur, _ := p.host.Current()
			next := cur + delta
			if wrap && (s == nil || s.Flag("ui.readline_wrap", true)) {
				next = (next%n + n) % n
			} else {
				next = max(0, min(next, n-1))
			}
			p.host.Focus(p.tasks[next].ID)
		}
	}
	switch name {
	case "older":
		return p.step(1, s)
	case "newer":
		return p.step(-1, s)
	case "switch_view":
		return p.switchView("", s)
	case "next":
		move(1, false)
		return nil
	case "previous":
		move(-1, false)
		return nil
	case "next_wrap":
		move(1, true)
		return nil
	case "previous_wrap":
		move(-1, true)
		return nil
	case "close":
		return []page.Effect{page.Close{}}
	case "page":
		return []page.Effect{page.Close{}, page.GoTo{Page: "today"}}
	case "add":
		return p.leaving(addPicker(s, p.day(s)))
	case "sweep":
		return []page.Effect{page.Run{Action: "today.sweep"}}
	case "fold":
		cur, ok := p.host.Current()
		if parent := dispatched.ApplyTodayFold(arg, cur, ok, p.rows, p.board.setExpanded, p.board.toggleExpanded); parent != "" {
			p.host.Focus(parent)
		}
		return nil
	}
	i, ok := p.host.Current()
	if !ok || i >= len(p.tasks) {
		return nil
	}
	focused := p.tasks[i]
	switch name {
	case "toggle":
		return []page.Effect{page.Run{Action: "task.mark_today", Args: map[string]any{"id": focused.ID}}}
	case "rollover":
		return []page.Effect{page.Run{Action: "task.rollover_today", Args: map[string]any{"id": focused.ID}}}
	case "checklist":
		return p.leaving(checklist(focused, s))
	case "delete":
		return []page.Effect{page.Bound{Action: "record.delete"}}
	}
	return nil
}

func (p *Page) leaving(e page.Effect) []page.Effect {
	if p.modal {
		return []page.Effect{page.Close{}, e}
	}
	return []page.Effect{e}
}

func (p *Page) step(delta int, s page.Snapshot) []page.Effect {
	all := days(s)
	at := max(0, slices.Index(all, p.day(s)))
	date := all[max(0, min(at+delta, len(all)-1))]
	p.board.show(date)
	p.sync()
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
	p.sync()
	return []page.Effect{page.Status{Text: fmt.Sprintf("Today view: %s (%s, %d)", todayViewLabel(next), p.day(s), len(p.tasksForView(s, next)))}}
}

func (p *Page) day(s page.Snapshot) string { return p.board.day(today(s)) }

func (p *Page) tasksForView(s page.Snapshot, view string) []domain.Record {
	all := slices.Collect(s.Records("task"))
	if domain.NormalizeTodayView(view) == domain.TodayViewCreatedModified {
		return page.TodayActivityTasks(s, p.day(s)).Rows(all, all)
	}
	return page.TodayTasks(s, p.day(s)).Rows(all, all)
}

func today(s page.Snapshot) string { return s.Now().Local().Format(domain.DateISO) }

func days(s page.Snapshot) []string {
	out, loc, act := []string{today(s)}, s.Now().Local().Location(), todayViewsEnabled(s)
	for t := range s.Records("task") {
		out = append(out, domain.TaskDates(t)...)
		if act {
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
		Title: "Add Task to Today (" + date + ")", Hint: "Pick a task or type a new task title to create & add to Today",
		Create: "task", Action: "task.mark_today", Arg: "id", Args: map[string]any{"ensure": true, "date": date},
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

func checklist(task domain.Record, s page.Snapshot) page.Open {
	prog := progress(task, s)
	return page.Open{
		Ref: domain.Ref{Kind: "document", ID: cmp.Or(task.StringProp("todayChecklistDocId"), "doc-today-"+task.ID)},
		Missing: map[string]any{
			"title": "Today Checklist · " + task.Title(), "format": "md", "status": prog.Health,
			"taskId": task.ID, "body": prog.ChecklistMarkdown, "summary": prog.StatusLine,
		},
	}
}

func progress(task domain.Record, s page.Snapshot) domain.TodayTaskProgress {
	var panes []domain.Record
	ours := map[string]bool{}
	for _, seq := range []func() []domain.Record{func() []domain.Record { return slices.Collect(s.Records("pane")) }, func() []domain.Record { return slices.Collect(s.LivePanes()) }} {
		for _, p := range seq() {
			if p.StringProp("taskId") == task.ID && !ours[p.ID] {
				panes, ours[p.ID] = append(panes, p), true
			}
		}
	}
	linked := func(kind string) (out []domain.Record) {
		for r := range s.Records(kind) {
			if r.StringProp("taskId") == task.ID || ours[r.StringProp("paneId")] {
				out = append(out, r)
			}
		}
		return out
	}
	return domain.BuildTodayTaskProgress(task, panes, linked("turn"), append(linked("question"), linked("decision")...), linked("service"))
}

func (p *Page) titleWidth() int {
	w := max(30, p.width)
	if p.modal {
		return max(8, max(12, w-4)-36-render.StarGutterWidth)
	}
	return max(8, max(28, (w-4)*42/100)-18-render.StarGutterWidth)
}

func (p *Page) read(s page.Snapshot) declarative.Reading {
	p.rows, p.tasks = dispatched.ProjectToday(s, p.tasksForView(s, p.activeView(s)), p.board.expandedMap())
	cur, hasCur := p.host.Current()
	tw := p.titleWidth()
	lines := make([]declarative.Line, len(p.rows))
	for i, row := range p.rows {
		tk := row.Record
		h, title, body := 1, dispatched.FormatTodayText(tk.Title(), row), dispatched.FormatTodayText(cmp.Or(tk.TaskBody(), tk.Title()), row)
		if hasCur && i == cur {
			wrapped, _, _ := render.WrapCells(body, 0, tw)
			h = max(1, len(wrapped))
		}
		lines[i] = declarative.Line{Key: tk.ID, Height: h, Record: tk, Values: func() []value.Field {
			prog := progress(tk, s)
			g, tone := healthTone(prog.Health)
			end := page.DrawRightDots(p.ruler, 8, tw, -1, tk, 0, render.Palette{}, s)
			return []value.Field{
				declarative.Flag("starred", tk.BoolProp("starred")), declarative.Toned("glyph", g, tone),
				declarative.Text("title", title), declarative.Text("body", body),
				declarative.Toned("health", strings.ToUpper(prog.Health), tone), declarative.Toned("statusLine", prog.StatusLine, tone),
				{Name: "dotsW", Value: value.IntOf(max(0, tw-end))},
			}
		}}
	}
	return declarative.Reading{Lines: lines, Values: func() []value.Field { return p.pageValues(s) }}
}

const (
	defaultSwitchViewKey = "alt+y"
	defaultTodayModalKey = "g Y"
)

func (p *Page) pageValues(s page.Snapshot) []value.Field {
	date, tabsOn, dates := p.day(s), todayViewsEnabled(s), days(s)
	isToday, active := date == today(s), p.activeView(s)
	viewAssigned := active == domain.TodayViewAssigned
	badge := " ☀ TODAY · " + date + " "
	if !isToday {
		badge = " ◌ PAST DAY · " + date + " "
	}
	tkey := func(cmd, fb string) string { return page.CommandKey(s, "today", cmd, 0, fb) }
	addK, sweepK, checkK := tkey("add", "a"), tkey("sweep", "S"), tkey("checklist", "enter")
	olderK, newerK := tkey("older", "h"), tkey("newer", "l")
	daysKeys := page.JoinKeys("/", olderK, newerK)
	rolloverK := page.ActionKeyIn(s, "task.rollover_today", "minor.task", "R")
	markTodayK := page.ActionKeyIn(s, "task.mark_today", "minor.task", "t d")
	modalK := page.ActionKey(s, "today.open_modal", defaultTodayModalKey)
	viewK := tkey("switch_view", defaultSwitchViewKey)
	viewHint := ""
	if tabsOn {
		viewHint = page.Hint("view", viewK)
	}
	hints := page.JoinHints(viewHint,
		page.Hint("add task", addK),
		page.Hint("toggle today", markTodayK),
		page.Hint("rollover", rolloverK),
		page.Hint("sweep", sweepK),
		page.Hint("checklist", checkK),
		page.Hint("modal", modalK),
	)
	footer := page.JoinHints(viewHint,
		page.Hint("move", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
		page.Hint("past days", olderK, newerK),
		page.Hint("add", addK),
		page.Hint("toggle", "t"),
		page.Hint("rollover", rolloverK),
		page.Hint("sweep", sweepK),
		page.Hint("checklist", checkK),
		page.Hint("full page", "o"),
		page.Hint("close", "esc"),
	)
	dayCount := fmt.Sprintf("‹ %s %d day(s) ›", cmp.Or(daysKeys, "h/l"), len(dates))
	modalHints := page.JoinHints(dayCount,
		page.Hint("add", addK),
		page.Hint("rollover", rolloverK),
		page.Hint("sweep", sweepK),
		page.Hint("page", "o"),
	)
	emptyMsg := fmt.Sprintf("No tasks on %s. Press %s to add a task or %s to browse past days.", date, cmp.Or(addK, "a"), cmp.Or(daysKeys, "h/l"))
	if p.modal {
		emptyMsg = fmt.Sprintf("No tasks on %s. Press %s to add a task to Today, or %s to view past days.", date, cmp.Or(addK, "a"), cmp.Or(daysKeys, "h/l"))
	}
	if tabsOn {
		if viewK != "" {
			emptyMsg = fmt.Sprintf("No %s tasks on %s. Press %s to switch views or %s for other days.", todayViewLabel(active), date, viewK, cmp.Or(daysKeys, "h/l"))
		} else {
			emptyMsg = fmt.Sprintf("No %s tasks on %s. Use %s for other days.", todayViewLabel(active), date, cmp.Or(daysKeys, "h/l"))
		}
	}
	aCnt, mCnt := len(p.tasksForView(s, domain.TodayViewAssigned)), len(p.tasksForView(s, domain.TodayViewCreatedModified))
	tabA, tabM := fmt.Sprintf(" [Assigned (%d)] ", aCnt), fmt.Sprintf("Created & Modified (%d)", mCnt)
	if !viewAssigned {
		tabA, tabM = fmt.Sprintf("Assigned (%d) ", aCnt), fmt.Sprintf(" [Created & Modified (%d)] ", mCnt)
	}
	out := []value.Field{
		declarative.Flag("isToday", isToday), declarative.Text("dayBadge", badge),
		declarative.Flag("multiDay", len(dates) > 1), declarative.Text("dayCount", dayCount),
		declarative.Text("hints", hints), declarative.Text("footer", footer),
		declarative.Text("modalHints", modalHints),
		declarative.Flag("tabsOn", tabsOn), declarative.Flag("viewAssigned", viewAssigned),
		declarative.Text("tabAssigned", tabA), declarative.Text("tabActivity", tabM),
		declarative.Text("listTitle", fmt.Sprintf("TODAY LIST (%d)", len(p.tasks))),
		declarative.Text("emptyMsg", emptyMsg), declarative.Flag("showPreview", len(p.tasks) > 0),
	}
	if i, ok := p.host.Current(); ok && i < len(p.tasks) {
		sel := p.tasks[i]
		prog := progress(sel, s)
		_, tone := healthTone(prog.Health)
		mem := domain.TaskTodayMembership(sel, date, page.TodayTasks(s, date), s.Now().Local().Location())
		aLbl, mLbl := mem.AssignedLabel(), mem.ActivityLabel()
		next := "All clear"
		if len(prog.UserActions) > 0 {
			next = prog.UserActions[0]
		}
		iw := max(12, p.width-4)
		pEnd := page.DrawRightDots(p.ruler, 24, iw, -1, sel, 0, render.Palette{}, s)
		var agents []string
		for _, aa := range prog.AgentActions {
			agents = append(agents, fmt.Sprintf("▸ %s: %s", aa.AgentName, aa.Summary))
		}
		join := func(pref string, items []string) string {
			var b []string
			for _, it := range items {
				b = append(b, pref+it)
			}
			return strings.Join(b, "\n")
		}
		member := tabsOn && (aLbl != "" || mLbl != "")
		headLines, dotRows := p.detailRows(sel, member, s)
		out = append(out,
			declarative.Text("detailTone", tone), declarative.Text("detailHealth", " "+strings.ToUpper(prog.Health)+" "),
			declarative.Text("detailStatus", prog.StatusLine),
			declarative.Flag("hasMember", member),
			declarative.Flag("hasAssigned", aLbl != ""), declarative.Text("assignedBadge", " ☀ "+aLbl+" "),
			declarative.Flag("hasActivity", mLbl != ""), declarative.Text("activityBadge", " ✎ "+mLbl+" "),
			declarative.Text("headRoom", strings.Repeat("\n", headLines-1)),
			declarative.Flag("hasDetailDots", dotRows > 0), declarative.Text("dotsPad", dotstrip.PadLines(dotRows)),
			declarative.Flag("hasBlocked", len(prog.BlockedOn) > 0), declarative.Text("blockedText", join("• ", prog.BlockedOn)),
			declarative.Text("userActionsText", join("☐ ", prog.UserActions)),
			declarative.Flag("hasAgents", len(agents) > 0), declarative.Text("agentActionsText", strings.Join(agents, "\n")),
			declarative.Text("previewText", "Next for you: "+next+"  (enter: detailed checklist)"),
			value.Field{Name: "previewDotsW", Value: value.IntOf(max(0, iw-pEnd))},
		)
	}
	return out
}

// detailRows is how many lines the text of the chosen task and its dots take in the detail panel.
// Below them stays room for the status, and dots that do not fit are left out.
func (p *Page) detailRows(task domain.Record, member bool, s page.Snapshot) (head, dots int) {
	bodyW, room := p.width-4, max(1, p.height-5)
	w := max(8, bodyW-max(28, bodyW*42/100)-4)
	head = max(1, min(room, len(view.Rich(s, refpill.For(s), cmp.Or(task.TaskBody(), task.Title()), w))))
	above := head + 1
	if member {
		above++
	}
	if above < room {
		dots = dotstrip.RecordRows(task, s)
	}
	return head, dots
}

func (p *Page) drawDots(at declarative.Place) {
	idx, minOff := at.Line, 8
	if idx < 0 {
		cur, ok := p.host.Current()
		if !ok {
			return
		}
		idx, minOff = cur, 24
	}
	if idx < len(p.tasks) {
		page.DrawRightDots(at.Canvas.Screen, at.Rect.X+minOff, at.Rect.X+at.Rect.W, at.Rect.Y, p.tasks[idx], at.Back, at.Canvas.Palette, at.Snapshot)
	}
}

func (p *Page) drawModalHit(at declarative.Place) {
	if at.Line >= 0 && at.Line < len(p.tasks) {
		at.Canvas.Screen.AddHit(render.HitZone{Rect: at.Rect, Scope: "modal", Kind: "row", ID: p.tasks[at.Line].ID, Index: at.Line})
	}
}

// modalTab makes a tab of the modal clickable: the shell takes only clicks of the scope "modal" there.
func modalTab(i int) declarative.Painter {
	return func(at declarative.Place) {
		at.Canvas.Screen.AddHit(render.HitZone{Rect: at.Rect, Scope: "modal", Kind: "today_tab", ID: domain.TodayViews()[i], Index: i})
	}
}

func (p *Page) drawModalScroll(at declarative.Place) {
	f := p.host.Facts(at.Snapshot).Cursor
	at.Canvas.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W, at.Rect.Y, f.ViewTop, f.ViewBottom-f.ViewTop+1, f.Size, at.Canvas.Palette, at.Canvas.Palette.Surface)
}

func (p *Page) drawRichHead(at declarative.Place) {
	i, ok := p.host.Current()
	if !ok || i >= len(p.tasks) {
		return
	}
	sel, s, pal := p.tasks[i], at.Snapshot, at.Canvas.Palette
	pills := refpill.For(s)
	for hi, hl := range view.Rich(s, pills, cmp.Or(sel.TaskBody(), sel.Title()), max(8, at.Rect.W-2)) {
		if hi >= at.Rect.H {
			break
		}
		look := refpill.Look{FG: pal.Text, BG: pal.Bg}
		if hi == 0 {
			at.Canvas.Screen.DrawText(at.Rect.X, at.Rect.Y+hi, 2, "◆ ", pal.Text, pal.Bg, vt.AttrBold)
			look.Attrs = vt.AttrBold
		}
		hl.Draw(at.Canvas.Screen, at.Rect.X+2, at.Rect.Y+hi, max(8, at.Rect.W-2), pills, look, pal)
	}
}

func (p *Page) drawDetailDots(at declarative.Place) {
	if i, ok := p.host.Current(); ok && i < len(p.tasks) {
		dotstrip.DrawRecordIn(at.Canvas.Screen, at.Clip, p.tasks[i], at.Canvas.Palette.Bg, at.Canvas.Palette, at.Snapshot)
	}
}

func healthTone(health string) (string, string) {
	switch health {
	case "done":
		return "✓", "emerald"
	case "good":
		return "●", "emerald"
	case "blocked":
		return "✗", "rose"
	case "needs_you":
		return "?", "amber"
	default:
		return "◐", "cyan"
	}
}
