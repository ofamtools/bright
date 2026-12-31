package tasks

import (
	"fmt"
	"strconv"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/checklisttree"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/tasks/lists"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/value"

	"github.com/mattn/go-runewidth"
)

const (
	defaultTasksModalWidthPct  = 86
	defaultTasksModalHeightPct = 86
	minTasksModalPct           = 50
	maxTasksModalPct           = 95
)

func tasksModalWidthPct(s page.Snapshot) int {
	return tasksModalPct(s, "ui.tasks_modal_width_pct", defaultTasksModalWidthPct)
}

func tasksModalHeightPct(s page.Snapshot) int {
	return tasksModalPct(s, "ui.tasks_modal_height_pct", defaultTasksModalHeightPct)
}

func tasksModalPct(s page.Snapshot, id string, fallback int) int {
	if s == nil {
		return fallback
	}
	raw := settingText(s, id)
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	return max(minTasksModalPct, min(maxTasksModalPct, n))
}

// ModalBox computes the roomier centered frame for the Tasks modal (~86% width × ~86% height,
// configurable via ui.tasks_modal_width_pct and ui.tasks_modal_height_pct, clamped to [50, 95]
// and bounded cleanly for small terminals).
func ModalBox(body render.Rect, s page.Snapshot) render.Rect {
	wPct := tasksModalWidthPct(s)
	hPct := tasksModalHeightPct(s)
	maxW := max(1, body.W-2)
	maxH := max(1, body.H-2)
	if body.W <= 4 {
		maxW = max(1, body.W)
	}
	if body.H <= 4 {
		maxH = max(1, body.H)
	}
	w := min(maxW, max(body.W*wPct/100, min(68, maxW)))
	h := min(maxH, max(body.H*hPct/100, min(20, maxH)))
	return render.Rect{
		X: body.X + (body.W-w)/2,
		Y: body.Y + (body.H-h)/2,
		W: w,
		H: h,
	}
}

// modalList is where the rows are in the modal: from the cell of the focus bar on.
func modalList(box render.Rect) render.Rect {
	return render.Rect{X: box.X + 1, Y: box.Y + 3, W: max(14, box.W-2), H: max(1, box.H-5)}
}

func (p *Page) modalBodyRects(box render.Rect, s page.Snapshot) (rail, list render.Rect) {
	inner := modalList(box)
	if !p.listsSidebarVisibleFor(inner.W, s) {
		return render.Rect{}, inner
	}
	rw := lists.RailWidth(inner.W)
	if rw <= 0 || inner.W-rw < 14 {
		return render.Rect{}, inner
	}
	rail = render.Rect{X: inner.X, Y: inner.Y, W: rw, H: inner.H}
	list = render.Rect{X: inner.X + rw, Y: inner.Y, W: inner.W - rw, H: inner.H}
	return rail, list
}

func (p *Page) drawModal(c page.Canvas, s page.Snapshot) {
	p.index.of(s)
	p.area = c.Area
	box, fv := c.Area, p.foldView(s)
	rail, list := p.modalBodyRects(box, s)
	tasks, editing := fv.rows(), p.b.isEditing()
	cur := p.b.at(len(tasks))
	values := []value.Field{declarative.Flag("editing", editing), declarative.Flag("none", len(tasks) == 0 && rail.W == 0)}
	p.sheets["modal"].draw(c, box, values, nil, func(canvas string, at declarative.Place) {
		if canvas == "list" {
			if rail.W > 0 {
				p.drawListsSidebar(c, rail, s)
			}
			if len(tasks) == 0 {
				msg := newBar(list.W).skip(1).text("No tasks yet. Press o or enter to create one.", "muted", "italic")
				p.drawBar(c, list.X, list.Y, list.W, "surface", msg, s)
				return
			}
			p.drawOutline(c, list, p.layOut(value.Size{W: list.W, H: list.H}, fv, cur, false, c.Palette, s), s)
			return
		}
		head := newBar(at.Rect.W)
		if modalChecklistMode(s) && !p.modalScoped && !lists.SidebarEnabled(s) && len(p.listsEntries(s)) > 0 {
			head.chip("Lists ▸", "text", "surfaceHi").zone("lists_toggle", "toggle", 0).skip(1)
		}
		headLabel := "TASKS"
		if p.modalScoped || (modalChecklistMode(s) && p.selectedListID() != domain.DefaultTasksChecklistID) {
			if cl, ok := p.activeChecklistRecord(s); ok {
				headLabel = lists.IconOf(cl) + " " + lists.TitleOf(cl)
			}
		}
		switch {
		case editing:
			head.chip(headLabel+" · INSERT", "bg", "emerald").skip(1)
		case p.listsFocused(s):
			head.chip("LISTS · FOCUSED", "bg", "focus").skip(1)
		default:
			head.chip(headLabel+" · FOCUSED", "bg", "focus").skip(1)
		}
		if len(tasks) > 0 {
			head.most(head.room()-14, fmt.Sprintf("%d/%d", cur+1, len(tasks)), "muted", "").skip(1)
		}
		if p.modalScoped || modalChecklistMode(s) {
			if done, total := checklisttree.Progress(p.listScopedAllTasks(s), p.activeChecklistStateNames(s), tasksKeepSpacersEnabled(s)); total > 0 && head.room() > 20 {
				tone := "muted"
				if done == total {
					tone = "emerald"
				}
				head.most(head.room()-14, fmt.Sprintf("✓%d/%d", done, total), tone, "").skip(1)
			}
		}
		if label, fill, ok := scopeChip(s, 16); ok && head.room() >= 10+runewidth.StringWidth(label)+2 && head.room() > 14 {
			head.chip(label, "bg", fill)
		}
		p.drawBar(c, at.Rect.X, at.Rect.Y, at.Rect.W, "surface", head, s)
	}, s)
}
