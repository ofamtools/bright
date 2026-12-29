package app

import (
	"strings"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

// ModalFrame is the single reusable modal/overlay frame container for internal/app.
// It owns centered box geometry, optional backdrop dim, border/title/subtitle/footer
// chrome, scroll bounds, focused-row highlighting, preview pane layout, and key isolation.
type ModalFrame struct {
	screen  *render.Screen
	pal     render.Palette
	box     render.Rect
	x       int
	y       int
	iw      int
	footerY int
	pastEnd bool
}

// centeredModalBox computes a centered modal rectangle clamped inside r.
func centeredModalBox(r render.Rect, wPct, hPct int) render.Rect {
	wPct = max(30, min(95, wPct))
	hPct = max(30, min(95, hPct))
	maxW := max(r.W-4, 24)
	maxH := max(r.H-2, 10)
	w := min(maxW, max(r.W*wPct/100, min(64, maxW)))
	h := min(maxH, max(r.H*hPct/100, min(18, maxH)))
	return render.Rect{X: r.X + (r.W-w)/2, Y: r.Y + (r.H-h)/2, W: w, H: h}
}

func newModalFrame(scr *render.Screen, box render.Rect, pal render.Palette) *ModalFrame {
	return &ModalFrame{
		screen:  scr,
		pal:     pal,
		box:     box,
		x:       box.X + 2,
		y:       box.Y + 1,
		iw:      max(0, box.W-4),
		footerY: box.Y + box.H - 2,
	}
}

func (f *ModalFrame) rect() render.Rect        { return f.box }
func (f *ModalFrame) innerX() int              { return f.x }
func (f *ModalFrame) innerW() int              { return f.iw }
func (f *ModalFrame) cursorY() int             { return f.y }
func (f *ModalFrame) advance(n int)            { f.y += n }
func (f *ModalFrame) setScrollPastEnd(on bool) { f.pastEnd = on }

// dimBackdrop dims cells inside bounds outside the modal box.
func (f *ModalFrame) dimBackdrop(bounds render.Rect) {
	if f.screen == nil {
		return
	}
	for y := bounds.Y; y < bounds.Y+bounds.H; y++ {
		for x := bounds.X; x < bounds.X+bounds.W; x++ {
			if x >= f.box.X && x < f.box.X+f.box.W && y >= f.box.Y && y < f.box.Y+f.box.H {
				continue
			}
			if c := f.screen.CellAt(x, y); c.Width != 0 {
				c.Attrs |= vt.AttrDim
				f.screen.SetCell(x, y, c)
			}
		}
	}
}

func (f *ModalFrame) drawBox(border vt.Color) {
	f.screen.DrawBox(f.box, border, f.pal.Surface, true)
}

func (f *ModalFrame) drawTitle(title string, rightReserve int) int {
	hx := f.screen.DrawTruncated(f.x, f.y, max(12, f.iw-rightReserve), title, f.pal.Accent, f.pal.Surface, vt.AttrBold)
	f.y++
	return hx
}

func (f *ModalFrame) drawSubtitle(text string, fg vt.Color) {
	f.screen.DrawTruncated(f.x, f.y, f.iw, text, fg, f.pal.Surface, 0)
	f.y++
}

func (f *ModalFrame) drawRule() {
	f.screen.DrawHLine(f.x, f.y, f.iw, f.pal.Border, f.pal.Surface)
	f.y++
}

func (f *ModalFrame) previewHeight(count, minBoxH, want int) int {
	if f.box.H >= minBoxH && count > 0 {
		return want
	}
	return 0
}

func (f *ModalFrame) bodyRows(previewH int) int {
	return max(1, f.footerY-f.y-previewH)
}

func (f *ModalFrame) clampScroll(top, cur, n, visible, scrolloff int) (int, int) {
	if n <= 0 {
		return 0, 0
	}
	vis := max(1, visible)
	start := list.ClampTopOpt(top, cur, n, vis, scrolloff, f.pastEnd)
	return start, min(n-1, start+vis-1)
}

func (f *ModalFrame) drawRowBG(y int, focused bool) vt.Color {
	if !focused {
		return f.pal.Surface
	}
	f.screen.FillRect(render.Rect{X: f.x, Y: y, W: f.iw, H: 1}, ' ', f.pal.Text, f.pal.FocusBg, 0)
	f.screen.SetCell(f.x, y, vt.Cell{Rune: '▌', FG: f.pal.Focus, BG: f.pal.FocusBg, Width: 1})
	return f.pal.FocusBg
}

func (f *ModalFrame) drawRows(start, total, cur, maxRows int, drawRow func(i, x, w, y int, bg vt.Color)) {
	y, rendered := f.y, 0
	for i := start; i < total && rendered < maxRows; i++ {
		bg := f.drawRowBG(y, i == cur)
		drawRow(i, f.x+1, f.iw-1, y, bg)
		y++
		rendered++
	}
	f.drawScrollBadge(start, rendered, total)
}

// recordScopeHeader describes the 2-line left-gutter label for the ScopeNoun ("This Record") group:
// line 1 shows "<glyph> <human title>", line 2 shows "<noun name>".
type recordScopeHeader struct {
	line1 string
	line2 string
	fg    vt.Color
}

func (f *ModalFrame) drawScopeCell(rowX, rowW, y int, scope keymap.Scope, runIdx int, bg vt.Color, rec recordScopeHeader) (int, int) {
	scopeW := 12
	if rec.line1 != "" && rowW >= 72 {
		scopeW = 18
	}
	if scope == keymap.ScopeNoun && rec.line1 != "" {
		switch runIdx {
		case 0:
			fg := rec.fg
			if fg == vt.ColorDefault {
				fg = f.pal.Cyan
			}
			f.screen.DrawTruncated(rowX, y, scopeW-1, rec.line1, fg, bg, vt.AttrBold)
		case 1:
			if rec.line2 != "" {
				f.screen.DrawTruncated(rowX, y, scopeW-1, rec.line2, f.pal.Muted, bg, 0)
			}
		}
		return rowX + scopeW, rowW - scopeW
	}
	if runIdx == 0 {
		f.screen.DrawTruncated(rowX, y, scopeW-1, strings.ToUpper(keymap.ScopeLabel(scope)), f.pal.Muted, bg, vt.AttrBold)
	}
	return rowX + scopeW, rowW - scopeW
}

func (f *ModalFrame) drawScopedRows(start, total, cur, maxRows int, showScopes bool, rec recordScopeHeader, scopeOf func(int) keymap.Scope, drawRow func(i, x, w, y int, bg vt.Color)) {
	runIdx := 0
	var lastScope keymap.Scope
	f.drawRows(start, total, cur, maxRows, func(i, rowX, rowW, y int, bg vt.Color) {
		if showScopes {
			sc := scopeOf(i)
			if i == start || sc != lastScope {
				runIdx = 0
			} else {
				runIdx++
			}
			lastScope = sc
			rowX, rowW = f.drawScopeCell(rowX, rowW, y, sc, runIdx, bg, rec)
		}
		drawRow(i, rowX, rowW, y, bg)
	})
}

func (f *ModalFrame) drawScrollBadge(start, rendered, total int) {
	f.screen.DrawScrollBadge(f.x+f.iw, f.box.Y+1, start, rendered, total, f.pal, f.pal.Surface)
}

func (f *ModalFrame) drawPreview(previewH int, heading string, lines []string) {
	f.screen.DrawModalPreview(f.x, f.footerY-previewH, f.iw, previewH, heading, lines, f.pal)
}

func (f *ModalFrame) drawFooter(hint string) {
	f.screen.DrawTruncated(f.x, f.footerY, f.iw, hint, f.pal.Muted, f.pal.Surface, 0)
}

// modalIsolatedKey reports keys that must never leak out of an open modal to the page below.
func modalIsolatedKey(name string) bool {
	return name == "[" || name == "]" || name == "esc"
}

// modalTrapKey enforces modal focus trapping for `[` / `]` and 2-step `esc` (leave insert -> close).
func modalTrapKey(k keymap.Key, insert bool, onLeaveInsert, onClose func()) bool {
	if k.Name == "[" || k.Name == "]" {
		return true
	}
	if k.Name != "esc" {
		return false
	}
	if insert && onLeaveInsert != nil {
		onLeaveInsert()
		return true
	}
	if onClose != nil {
		onClose()
	}
	return true
}

func (u *uiState) modalBox(r render.Rect) render.Rect {
	return centeredModalBox(r, u.settingInt("ui.modal_width_pct", 60), u.settingInt("ui.modal_height_pct", 60))
}

func (a *App) modalBox(r render.Rect) render.Rect { return a.ui.modalBox(r) }

func (c *chrome) modalBounds() render.Rect {
	w, h := c.screen.Size()
	return render.Rect{W: w, H: max(4, h-2)}
}

func (c *chrome) openModalFrame(r render.Rect, pal render.Palette) *ModalFrame {
	box := c.ui.modalBox(r)
	c.ui.setOverlayRect(box)
	f := newModalFrame(c.screen, box, pal)
	f.setScrollPastEnd(c.ui.scrollPastEnd())
	if c.ui.settingBool("ui.modal_backdrop_dim", false) {
		f.dimBackdrop(r)
	}
	f.drawBox(pal.Focus)
	return f
}

// Encapsulated uiState accessors used by modal/overlay and form hosts.
func (u *uiState) currentMajorMode() string         { return u.majorMode }
func (u *uiState) setOverlayRect(r render.Rect)     { u.overlayRect = r }
func (u *uiState) isOverlayInsert() bool            { return u.overlayInsert }
func (u *uiState) overlayBuffer() *textedit.Buffer  { return u.overlayBuf }
func (u *uiState) overlayIndex() int                { return u.overlayIdx }
func (u *uiState) resetOverlayIndex()               { u.overlayIdx = 0 }
func (u *uiState) overlayCursor() *int              { return &u.overlayIdx }
func (u *uiState) closeToOverlayUnder()             { u.setOverlay(u.takeOverlayUnder()) }
func (u *uiState) overlayDraft(title string) string { return u.overlayDrafts[title] }
func (u *uiState) clearOverlayDraft(title string)   { delete(u.overlayDrafts, title) }
