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
	if p.modal {
		p.drawModal(c, s)
	} else {
		p.drawFull(c, s)
	}
}

func (p *Page) drawFull(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	idx := p.index.of(s)
	all := p.listScopedAllTasks(s)
	views := allTaskViews(all, idx, s, p.active.picker(s))
	activeView := p.activeViewIndex(views)
	modalOpen := c.Covered
	base := p.baseTasks(s)
	if modalOpen && !p.twoScreens(s) {
		base = all
	}
	fv := p.foldViewFor(base, modalOpen, s)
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
		label := fmt.Sprintf("%s (%d)", v.label, p.countOnScreen(v.tasks, i, s))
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
			label := fmt.Sprintf("[☀ %s (%d)]", name, p.countOnScreen(p.todayRows(s, d), activeView, s))
			head.chip(label, "bg", "amber").zone("today_toggle", "today", 0).skip(1)
		} else {
			n := p.countOnScreen(p.todayRowsFor(s, today, domain.TodayViewAssigned), activeView, s)
			head.text(fmt.Sprintf("☀ Today (%d)", n), "amber", "").zone("today_toggle", "today", 0).skip(2)
		}
	}
	if label, fill, ok := scopeChip(s, 18); ok && head.room() > 4 {
		head.chip(label, "bg", fill).skip(1)
	}
	if head.room() > 6 {
		hints := "· alt+v view · Y today · space fold · zM/zR all · E expand · m msg"
		if p.lanesLayout(s) {
			hints = "· enter drawer · space fold · zM/zR all · alt+v view · Y today · m msg"
		}
		if fv.onlyRoots() {
			hints = "· l open · ctrl+w l hub · alt+v view · Y today · m msg"
		} else if fv.isOpened() {
			hints = "· l unfold · h fold or back · backspace all tasks · ctrl+w l hub · alt+v view"
		}
		head.text(hints, "muted", "")
	}
	p.drawBar(c, r.X, r.Y, r.W, "surface", head, s)
	if p.showTodayTabs(r.H, s) {
		p.drawTodayTabsBar(c, r, s)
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
		if fv.onlyRoots() && !p.todayOnly && s.Search() == "" && p.countOnScreen(views[doneViewIndex].tasks, doneViewIndex, s) > 0 && activeView == 0 {
			msg = "No open tasks — alt+v shows the done ones · o adds one"
		} else if p.todayOnly {
			if todayViewsEnabled(s) {
				msg = "No tasks in Today · " + todayViewLabel(p.activeTodayView(s)) + " — alt+y switch · Y exit today"
			} else {
				msg = "No tasks in Today — Y exit today"
			}
		} else if activeView != 0 || s.Search() != "" || len(all) > 0 {
			msg = "No tasks in " + views[activeView].label + " view — alt+v switch · esc clear"
		}
		p.say(c, r.X+1, r.Y, r.W-2, msg, s)
	} else {
		if fr.header {
			p.drawLanesHeader(c, r, fv, folding, s)
		}
		ol := p.layOut(value.Size{W: r.W, H: r.H}, fv, curIdx, modalOpen, pal, s)
		ol.away = !c.Live
		p.drawOutline(c, r, ol, s)
		if fv.isOpened() && len(p.forest.of(s).under(fv.openedID(), base)) == 0 && len(tasks) == 1 {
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
