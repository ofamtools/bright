package app

import (
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-term/vt"
)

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

// recordScopeHeader describes the 2-line left-gutter label for the ScopeNoun ("This Record") group:
// line 1 shows "<glyph> <human title>", line 2 shows "<noun name>".
type recordScopeHeader struct {
	line1 string
	line2 string
	fg    vt.Color
	tone  string
}

func (u *uiState) modalBox(r render.Rect) render.Rect {
	return centeredModalBox(r, u.settingInt("ui.modal_width_pct", 60), u.settingInt("ui.modal_height_pct", 60))
}

func (a *App) modalBox(r render.Rect) render.Rect { return a.ui.modalBox(r) }

func (c *chrome) modalBounds() render.Rect {
	w, h := c.screen.Size()
	return render.Rect{W: w, H: max(4, h-2)}
}

// Encapsulated uiState accessors used by modal/overlay and form hosts.
func (u *uiState) currentMajorMode() string {
	if u.majorMode == domain.PasteModeID && !u.pasteModeEnabled() {
		return u.pastePrior()
	}
	return u.majorMode
}
func (u *uiState) setOverlayRect(r render.Rect)     { u.overlayRect = r }
func (u *uiState) isOverlayInsert() bool            { return u.overlayInsert }
func (u *uiState) overlayBuffer() *textedit.Buffer  { return u.overlayBuf }
func (u *uiState) overlayIndex() int                { return u.overlayIdx }
func (u *uiState) resetOverlayIndex()               { u.overlayIdx = 0 }
func (u *uiState) overlayCursor() *int              { return &u.overlayIdx }
func (u *uiState) closeToOverlayUnder()             { u.setOverlay(u.takeOverlayUnder()) }
func (u *uiState) overlayDraft(title string) string { return u.overlayDrafts[title] }
func (u *uiState) clearOverlayDraft(title string)   { delete(u.overlayDrafts, title) }
