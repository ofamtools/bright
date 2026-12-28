package tasks

import (
	"cmp"
	"fmt"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/tui/value"
	"bright/internal/vt"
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
	all := allTasks(s)
	views := allTaskViews(all, idx, s, p.active.picker(s))
	activeView := p.activeViewIndex(views)
	modalOpen := !c.Live
	base := p.baseTasks(s)
	if modalOpen && !p.twoScreens(s) {
		base = all
	}
	fv := p.foldViewFor(base, modalOpen, s)
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	curIdx := p.at(len(tasks))

	c.Screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', pal.Text, pal.Surface, 0)
	tx := c.Screen.DrawText(r.X+1, r.Y, min(7, r.W), "Tasks ", pal.Text, pal.Surface, vt.AttrBold) + 1
	maxX := r.X + r.W - 1
	for i, v := range views {
		if tx >= maxX {
			break
		}
		label := fmt.Sprintf("%s (%d)", v.label, p.countOnScreen(v.tasks, i, s))
		if i == activeView {
			badgeCol := pal.Accent
			if v.custom {
				if ccol := pal.SemanticColor(v.color); !ccol.IsDefault() && ccol != pal.Focus {
					badgeCol = ccol
				} else {
					badgeCol = pal.Pink
				}
			}
			tx = c.Screen.DrawBadge(tx, r.Y, maxX, "["+label+"]", pal.Bg, badgeCol, true) + 1
		} else {
			fg := pal.TextDim
			var attr vt.Attr
			if i == 2 && len(v.tasks) > 0 {
				fg = pal.Amber
				attr = vt.AttrBold
			} else if v.custom {
				if ccol := pal.SemanticColor(v.color); !ccol.IsDefault() && ccol != pal.Focus {
					fg = ccol
				} else {
					fg = pal.Pink
				}
			}
			tx = c.Screen.DrawTruncated(tx, r.Y, max(0, maxX-tx), label, fg, pal.Surface, attr) + 2
		}
	}
	today := todayISO(s)
	todayCnt := p.countOnScreen(p.todayRowsFor(s, today, domain.TodayViewAssigned), activeView, s)
	if tx < maxX {
		startX := tx
		var endX int
		tLbl := fmt.Sprintf("☀ Today (%d)", todayCnt)
		if p.todayOnly {
			d := cmp.Or(p.todayDate, today)
			activeCnt := p.countOnScreen(p.todayRows(s, d), activeView, s)
			if d != today {
				tLbl = fmt.Sprintf("☀ %s (%d)", d, activeCnt)
			} else {
				tLbl = fmt.Sprintf("☀ Today (%d)", activeCnt)
			}
			endX = c.Screen.DrawBadge(tx, r.Y, maxX, "["+tLbl+"]", pal.Bg, pal.Amber, true)
			tx = endX + 1
		} else {
			endX = c.Screen.DrawTruncated(tx, r.Y, max(0, maxX-tx), tLbl, pal.Amber, pal.Surface, 0)
			tx = endX + 2
		}
		if endX > startX {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: r.Y, W: endX - startX, H: 1},
				Scope: "page",
				Kind:  "today_toggle",
				ID:    "today",
			})
		}
	}
	if sc, hasScope := page.ActiveScope(s); hasScope && !sc.IsEmpty() && tx+4 < maxX {
		scopeCol := pal.SemanticColor(cmp.Or(sc.Color, domain.DefaultScopeColor))
		if scopeCol == pal.Focus || scopeCol.IsDefault() {
			scopeCol = pal.Violet
		}
		chip := sc.Icon + " " + render.Truncate(sc.Title, 18)
		tx = c.Screen.DrawBadge(tx, r.Y, maxX, chip, pal.Bg, scopeCol, true) + 1
	}
	if tx+6 < maxX {
		hints := "· alt+v view · Y today · space fold · zM/zR all · E expand · m msg"
		if p.lanesLayout(s) {
			hints = "· enter drawer · space fold · zM/zR all · alt+v view · Y today · m msg"
		}
		if fv.onlyRoots() {
			hints = "· l open · ctrl+w l hub · alt+v view · Y today · m msg"
		} else if fv.isOpened() {
			hints = "· l unfold · h fold or back · backspace all tasks · ctrl+w l hub · alt+v view"
		}
		c.Screen.DrawTruncated(tx, r.Y, maxX-tx, hints, pal.Muted, pal.Surface, 0)
	}
	if p.showTodayTabs(r.H, s) {
		p.drawTodayTabsBar(c, r, s)
	}
	focused := p.focusedTask(tasks)
	fr := p.frameOf(r, focused, s)
	drawHub := func() {
		c.Screen.AddHit(render.HitZone{
			Rect:  fr.hub,
			Scope: "page",
			Kind:  "region",
			ID:    "hub",
		})
		if len(tasks) == 0 {
			p.drawHubEdge(c, fr.hub, pal.Border, s)
			c.Screen.DrawTruncated(fr.hub.X+3, fr.hub.Y+1, max(0, fr.hub.W-4), "Select or create a task to inspect its lanes, panes, artifacts and thread.", pal.Muted, pal.Bg, vt.AttrItalic)
		} else if p.useGroupedLanesHub(s) {
			p.drawLanesHub(c, fr.hub, focused, idx[focused.ID], s)
		} else {
			p.drawHub(c, fr.hub, focused, idx[focused.ID], s)
		}
	}
	// A hub beside the list is drawn first; a drawer goes over the list, so it comes last.
	if fr.hasHub && !fr.overlay {
		drawHub()
	}
	r = fr.list
	c.Screen.AddHit(render.HitZone{
		Rect:  r,
		Scope: "page",
		Kind:  "region",
		ID:    "tree",
	})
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
		c.Screen.DrawTruncated(r.X+1, r.Y, r.W-2, msg, pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		if fr.header {
			p.drawLanesHeader(c, r, fv, folding, s)
		}
		ol := p.layOut(value.Size{W: r.W, H: r.H}, fv, curIdx, modalOpen, pal, s)
		p.drawOutline(c, r, ol, s)
		if fv.isOpened() && len(p.forest.of(s).under(fv.openedID(), base)) == 0 && len(tasks) == 1 {
			p.drawEmptyList(c, r, r.Y+ol.total+1, views[activeView].label, s)
		}
		if fr.dots.H > 0 {
			drawInlineDots(c.Screen, fr.dots.X+2, fr.dots.Y, fr.dots.W-3, fr.dots.H, focused, pal.Bg, pal, s)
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
