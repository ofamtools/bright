package tasks

import (
	"cmp"
	"fmt"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/dotstrip"
	"ofam.dev/mabuchii/internal/page/tasks/lists"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"
)

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	if p.cold() {
		return
	}
	if p.modal {
		p.drawModal(c, s)
	} else {
		p.drawFull(c, s)
	}
}

func (p *Page) drawFull(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	idx := p.index.of(s)
	headings := p.heading(s, idx)
	all, views := headings.all, headings.views
	activeView := p.activeViewIndex(views)
	modalOpen := c.Covered
	var fv taskFoldView
	if modalOpen && !p.twoScreens(s) {
		fv = p.coveredDraw.read(p.outlineStamp(s), func() taskFoldView { return p.foldViewFor(all, true, s) })
	} else {
		fv = p.foldView(s)
	}
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	curIdx := p.at(len(tasks))

	headTitle := "Tasks "
	if cl, ok := p.activeChecklistRecord(s); ok && cl.ID != domain.DefaultTasksChecklistID {
		headTitle = lists.IconOf(cl) + " " + lists.TitleOf(cl) + " "
	}
	head := newBar(r.W - 1).skip(1)
	if !lists.SidebarEnabled(s) && len(p.listsEntries(s)) > 0 {
		head.chip("Lists ▸", "text", "surfaceHi").zone("lists_toggle", "toggle", 0).skip(1)
	}
	head.most(20, headTitle, "text", "bold").skip(1)
	for i, v := range views {
		if head.room() <= 0 {
			break
		}
		label := fmt.Sprintf("%s (%d)", v.label, headings.counts[i])
		tone, weight, fill := "dim", "", "accent"
		if v.custom {
			tone, fill = colorName(v.color), colorName(v.color)
		} else if i == 2 && len(v.tasks) > 0 {
			tone, weight = "amber", "bold"
		}
		if i == activeView {
			head.chip("["+label+"]", "bg", fill).skip(1)
		} else {
			head.text(label, tone, weight).skip(2)
		}
	}
	today := todayISO(s)
	if head.room() > 0 {
		if p.todayOnly {
			d, name := cmp.Or(p.todayDate, today), "Today"
			if d != today {
				name = d
			}
			label := fmt.Sprintf("[☀ %s (%d)]", name, headings.today)
			head.chip(label, "bg", "amber").zone("today_toggle", "today", 0).skip(1)
		} else {
			n := headings.today
			head.text(fmt.Sprintf("☀ Today (%d)", n), "amber", "").zone("today_toggle", "today", 0).skip(2)
		}
	}
	if label, fill, ok := scopeChip(s, 18); ok && head.room() > 4 {
		head.chip(label, "bg", fill).skip(1)
	}
	viewKey := page.ActionKeyIn(s, "task.hub_cycle_view", "minor.page.tasks", defaultTasksViewKey)
	todayKey := page.CommandKey(s, "tasks", "toggle_today", 0, "Y")
	expandKey := page.CommandKey(s, "tasks", "toggle_expand", 0, "E")
	msgKey := page.ActionKeyIn(s, "task.hub_compose", "minor.page.tasks", "m")
	if head.room() > 6 {
		var hintParts string
		switch {
		case fv.onlyRoots():
			hintParts = page.JoinHints(
				page.Hint("open", page.ActionKeyIn(s, "task.fold", "minor.page.tasks", "l")),
				page.Hint("hub", page.WinKey("l")),
				page.Hint("view", viewKey),
				page.Hint("today", todayKey),
				page.Hint("msg", msgKey),
			)
		case fv.isOpened():
			hintParts = page.JoinHints(
				page.Hint("unfold", page.ActionKeyIn(s, "task.fold", "minor.page.tasks", "l")),
				page.Hint("fold or back", "h"),
				page.Hint("all tasks", page.ActionKeyIn(s, "task.leave_list", "minor.page.tasks", "backspace")),
				page.Hint("hub", page.WinKey("l")),
				page.Hint("view", viewKey),
			)
		case p.lanesLayout(s):
			hintParts = page.JoinHints(
				page.Hint("drawer", page.CommandKey(s, "tasks", "drawer_enter", 0, "enter")),
				page.Hint("fold", "space"),
				page.Hint("all", "zM", "zR"),
				page.Hint("view", viewKey),
				page.Hint("today", todayKey),
				page.Hint("msg", msgKey),
			)
		default:
			hintParts = page.JoinHints(
				page.Hint("view", viewKey),
				page.Hint("today", todayKey),
				page.Hint("fold", "space"),
				page.Hint("all", "zM", "zR"),
				page.Hint("expand", expandKey),
				page.Hint("msg", msgKey),
			)
		}
		if hintParts != "" {
			head.text("· "+hintParts, "muted", "")
		}
	}
	p.drawBar(c, r.X, r.Y, r.W, "surface", head, s)
	if p.showTodayTabs(r.H, s) {
		p.drawTodayTabsBar(c, r, headings.tabs, s)
	}
	focused := p.focusedTask(tasks)
	fr := p.frameOf(r, focused, s)
	drawHub := func() {
		region(c, fr.hub, "hub")
		if len(tasks) == 0 {
			p.drawHubEdge(c, fr.hub, pal.Border, s)
			p.say(c, fr.hub.X+3, fr.hub.Y+1, fr.hub.W-4, "Select or create a task to inspect its lanes, panes, artifacts and thread.", s)
		} else if p.useGroupedLanesHub(s) {
			p.drawLanesHub(c, fr.hub, focused, idx[focused.ID], s)
		} else {
			p.drawHub(c, fr.hub, focused, idx[focused.ID], s)
		}
	}
	// A hub beside the list is drawn first; a drawer goes over the list, so it comes last.
	if fr.lists.W > 0 {
		p.drawListsSidebar(c, fr.lists, s)
	}
	if fr.hasHub && !fr.overlay {
		drawHub()
	}
	r = fr.list
	region(c, r, "tree")
	if len(tasks) == 0 {
		msg := "No tasks yet. Press o or n to create your first task."
		if fv.onlyRoots() && !p.todayOnly && s.Search() == "" && headings.counts[doneViewIndex] > 0 && activeView == 0 {
			msg = "No open tasks — " + page.JoinHints(
				page.Hint("shows the done ones", viewKey),
				page.Hint("adds one", page.CommandKey(s, "tasks", "insert_below", 0, "o")),
			)
		} else if p.todayOnly {
			if todayViewsEnabled(s) {
				todayViewKey := page.ActionKeyIn(s, "task.hub_cycle_today_view", "minor.page.tasks", defaultTodayViewKey)
				msg = "No tasks in Today · " + todayViewLabel(p.activeTodayView(s)) + " — " + page.JoinHints(
					page.Hint("switch", todayViewKey),
					page.Hint("exit today", todayKey),
				)
			} else {
				msg = "No tasks in Today — " + page.Hint("exit today", todayKey)
			}
		} else if activeView != 0 || s.Search() != "" || len(all) > 0 {
			msg = "No tasks in " + views[activeView].label + " view — " + page.JoinHints(
				page.Hint("switch", viewKey),
				page.Hint("clear", "esc"),
			)
		}
		p.say(c, r.X+1, r.Y, r.W-2, msg, s)
	} else {
		if fr.header {
			p.drawLanesHeader(c, r, fv, folding, s)
		}
		ol := p.layOut(value.Size{W: r.W, H: r.H}, fv, curIdx, modalOpen, pal, s)
		ol.away = !c.Live
		p.drawOutline(c, r, ol, s)
		if fv.isOpened() && len(tasks) == 1 && len(p.forest.of(s).under(fv.openedID(), p.baseTasks(s))) == 0 {
			p.drawEmptyList(c, r, r.Y+ol.total+1, views[activeView].label, s)
		}
		if fr.dots.H > 0 {
			dotstrip.DrawRecord(c.Screen, fr.dots.X+2, fr.dots.Y, fr.dots.W-3, fr.dots.H, focused, pal.Bg, pal, s)
		}
	}
	if fr.hasHub && fr.overlay {
		c.Screen.CoverRecords(fr.hub)
		drawHub()
	}
	if fr.dock.H > 0 {
		p.drawActivePanesDock(c, fr.dock, s)
	}
}

// scopeChip names the scope that is on.
func scopeChip(s page.Snapshot, most int) (label, fill string, ok bool) {
	sc, ok := page.ActiveScope(s)
	return sc.Icon + " " + render.Truncate(sc.Title, most), colorName(cmp.Or(sc.Color, domain.DefaultScopeColor)), ok && !sc.IsEmpty()
}

// say is a line that stands where there is nothing to list.
func (p *Page) say(c page.Canvas, x, y, w int, text string, s page.Snapshot) {
	p.drawBar(c, x, y, w, "", newBar(w).text(text, "muted", "italic"), s)
}

// region is a part of the page that a click gives the keys to.
func region(c page.Canvas, r render.Rect, id string) {
	c.Screen.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: "region", ID: id})
}
