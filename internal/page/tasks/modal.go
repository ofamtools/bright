package tasks

import (
	"cmp"
	"fmt"
	"strconv"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/tui/value"
	"bright/internal/vt"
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

func (p *Page) drawModal(c page.Canvas, s page.Snapshot) {
	box, pal := c.Area, c.Palette
	c.Screen.DrawBox(box, pal.Focus, pal.Surface, true)
	x := box.X + 2
	iw := max(12, box.W-4)
	y := box.Y + 1
	footerY := box.Y + box.H - 2

	p.index.of(s)
	fv := p.foldView(s)
	tasks := fv.rows()
	curIdx := p.b.at(len(tasks))

	var hx int
	if p.b.isEditing() {
		hx = c.Screen.DrawBadge(x, y, x+iw, "TASKS · INSERT", pal.Bg, pal.Emerald, true) + 1
	} else {
		hx = c.Screen.DrawBadge(x, y, x+iw, "TASKS · FOCUSED", pal.Bg, pal.Focus, true) + 1
	}
	if len(tasks) > 0 {
		hx = c.Screen.DrawTruncated(hx, y, max(0, x+iw-hx-14), fmt.Sprintf("%d/%d", curIdx+1, len(tasks)), pal.Muted, pal.Surface, 0) + 1
	}
	if sc, hasScope := page.ActiveScope(s); hasScope && !sc.IsEmpty() && hx+4 < x+iw-10 {
		scopeCol := pal.SemanticColor(cmp.Or(sc.Color, domain.DefaultScopeColor))
		if scopeCol == pal.Focus || scopeCol.IsDefault() {
			scopeCol = pal.Violet
		}
		chip := sc.Icon + " " + render.Truncate(sc.Title, 16)
		c.Screen.DrawBadge(hx, y, x+iw-10, chip, pal.Bg, scopeCol, true)
	}
	y++
	c.Screen.DrawHLine(x, y, iw, pal.Border, pal.Surface)
	y++

	if len(tasks) == 0 {
		c.Screen.DrawTruncated(x, y, iw, "No tasks yet. Press o or enter to create one.", pal.Muted, pal.Surface, vt.AttrItalic)
	} else {
		list := modalList(box)
		p.drawOutline(c, list, p.layOut(value.Size{W: list.W, H: list.H}, fv, curIdx, false, pal, s), s)
	}

	if p.b.isEditing() {
		c.Screen.DrawTruncated(x, footerY, iw, "type title · enter save+new · tab/S-tab indent · Readline · esc normal", pal.Muted, pal.Surface, 0)
	} else {
		c.Screen.DrawTruncated(x, footerY, iw, "j/k move · space/za fold · zM/zR all · i/A/enter edit · o/O new · tab/S-tab indent · esc/T close", pal.Muted, pal.Surface, 0)
	}
}
