package app

import (
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// termViewport describes a single rendered terminal pane surface collected during a frame.
// Phase 2 resolves exactly ONE size owner per paneID, calls mux.Resize at most once per
// paneID, blits the owner clipped to its visible area, and paints a visible-only locked
// overlay on every secondary viewport of the same pane.
type termViewport struct {
	paneID     string
	rect       render.Rect
	window     render.Rect // the part of rect that is shown, or nothing for all of it
	headerRect render.Rect
	bg         vt.Color
	headerBG   vt.Color
	inOverlay  bool
	focused    bool
	live       bool
	label      string
}

type resolvedViewport struct {
	vp       termViewport
	order    int
	visRects []render.Rect
	visArea  int
	bestVis  render.Rect
}

type termViewportState struct {
	viewports    []termViewport
	lastRects    map[string]render.Rect
	inlineCopyID string
	scrolls      map[string]int
	scrollMax    map[string]int
	liveScratch  map[string]struct{}
}

func newTermViewportState() *termViewportState {
	return &termViewportState{
		lastRects: map[string]render.Rect{},
		scrolls:   map[string]int{},
		scrollMax: map[string]int{},
	}
}

func (s *termViewportState) reset() {
	s.viewports = s.viewports[:0]
	s.inlineCopyID = ""
}
func (s *termViewportState) add(vp termViewport)   { s.viewports = append(s.viewports, vp) }
func (s *termViewportState) list() []termViewport  { return s.viewports }
func (s *termViewportState) scroll(id string) int  { return s.scrolls[id] }
func (s *termViewportState) clearScroll(id string) { delete(s.scrolls, id) }
func (s *termViewportState) setLastRect(id string, r render.Rect) {
	if s.lastRects == nil {
		s.lastRects = map[string]render.Rect{}
	}
	s.lastRects[id] = r
}
func (s *termViewportState) lastRect(id string) (render.Rect, bool) {
	r, ok := s.lastRects[id]
	return r, ok && r.W > 0 && r.H > 0
}
func (s *termViewportState) setInlineCopyPane(id string) { s.inlineCopyID = id }
func (s *termViewportState) inlineCopyPane() string      { return s.inlineCopyID }
func (s *termViewportState) hasCachedPanes() bool {
	return len(s.lastRects) > 0 || len(s.scrolls) > 0 || len(s.scrollMax) > 0
}

// prune evicts closed pane IDs from cached viewport rectangles and scroll offsets.
func (s *termViewportState) prune(live map[string]struct{}) {
	for id := range s.lastRects {
		if _, ok := live[id]; !ok {
			delete(s.lastRects, id)
		}
	}
	for id := range s.scrolls {
		if _, ok := live[id]; !ok {
			delete(s.scrolls, id)
		}
	}
	for id := range s.scrollMax {
		if _, ok := live[id]; !ok {
			delete(s.scrollMax, id)
		}
	}
}

func (s *termViewportState) pruneToPanes(panes []mux.PaneInfo) {
	if !s.hasCachedPanes() {
		return
	}
	if len(panes) == 0 && s.inlineCopyID == "" {
		clear(s.lastRects)
		clear(s.scrolls)
		clear(s.scrollMax)
		return
	}
	if s.liveScratch == nil {
		s.liveScratch = make(map[string]struct{}, len(panes)+1)
	} else {
		clear(s.liveScratch)
	}
	for _, p := range panes {
		s.liveScratch[p.ID] = struct{}{}
	}
	if s.inlineCopyID != "" {
		s.liveScratch[s.inlineCopyID] = struct{}{}
	}
	s.prune(s.liveScratch)
}
func (s *termViewportState) bestViewportRect(paneID string, screenRect render.Rect) (render.Rect, bool) {
	if paneID == "" {
		return render.Rect{}, false
	}
	var best render.Rect
	var bestVP termViewport
	found := false
	for _, vp := range s.viewports {
		if vp.paneID != paneID {
			continue
		}
		clipped := intersectRect(vp.rect, screenRect)
		if clipped.W < 12 || clipped.H < 3 {
			continue
		}
		if !found ||
			(vp.inOverlay && !bestVP.inOverlay) ||
			(vp.inOverlay == bestVP.inOverlay && vp.focused && !bestVP.focused) ||
			(vp.inOverlay == bestVP.inOverlay && vp.focused == bestVP.focused && clipped.W*clipped.H > best.W*best.H) {
			best = clipped
			bestVP = vp
			found = true
		}
	}
	return best, found
}
func (s *termViewportState) setScroll(id string, v int) {
	if s.scrolls == nil {
		s.scrolls = map[string]int{}
	}
	s.scrolls[id] = v
}
func (s *termViewportState) setScrollMax(id string, v int) {
	if s.scrollMax == nil {
		s.scrollMax = map[string]int{}
	}
	s.scrollMax[id] = v
}
func (s *termViewportState) scrollInfo(id string) (off, maxOff int) {
	return s.scrolls[id], s.scrollMax[id]
}
func (s *termViewportState) jumpBottom(id string) bool {
	if s.scrolls[id] > 0 {
		s.scrolls[id] = 0
		return true
	}
	return false
}
func (s *termViewportState) jumpTop(id string) bool {
	if s.scrolls[id] > 0 && s.scrollMax[id] > 0 {
		s.scrolls[id] = s.scrollMax[id]
		return true
	}
	return false
}
func (s *termViewportState) scrollBy(id string, delta int, lookupMax func() int) {
	if s.scrolls == nil {
		s.scrolls = map[string]int{}
	}
	if s.scrollMax == nil {
		s.scrollMax = map[string]int{}
	}
	maxOff := s.scrollMax[id]
	if maxOff <= 0 && lookupMax != nil {
		if m := lookupMax(); m > 0 {
			maxOff = m
			s.scrollMax[id] = maxOff
		}
	}
	next := s.scrolls[id] + delta
	if next < 0 {
		next = 0
	}
	if maxOff > 0 && next > maxOff {
		next = maxOff
	} else if maxOff == 0 {
		next = 0
	}
	s.scrolls[id] = next
}

func (a *App) registerTermViewport(vp termViewport) {
	if vp.paneID == "" || vp.rect.W <= 0 || vp.rect.H <= 0 {
		return
	}
	a.terms.add(vp)
}

func (a *App) focusedDetachedAgentPane() (string, int, bool) {
	p, ok := a.selectedAgentPane()
	if !ok {
		return "", 0, false
	}
	rows := p.Rows
	if rows <= 0 {
		_, sh := a.screen.Size()
		rows = max(8, sh-6)
	}
	return p.ID, rows, true
}

func (a *App) scrollPaneBy(paneID string, delta int) {
	if paneID == "" || delta == 0 {
		return
	}
	a.terms.scrollBy(paneID, delta, func() int {
		if a.mux == nil {
			return 0
		}
		if a.mux.IsRemote() {
			snap, _ := a.pictures.cached(paneID)
			return snap.Scrollback
		}
		if snap, err := (pictureRequest{}).read(a.mux, paneID); err == nil {
			return snap.Scrollback
		}
		return 0
	})
}

func (a *App) renderTermViewports(pal render.Palette) {
	if a.mux != nil && a.terms.hasCachedPanes() {
		a.terms.pruneToPanes(a.mux.List())
	}
	vps := a.terms.list()
	var visible map[string]pictureRequest
	if a.mux != nil && a.mux.IsRemote() {
		visible = make(map[string]pictureRequest, len(vps))
		defer a.pictures.request(a.mux, visible, a.markDirty)
	}
	picture := func(id string, cols, rows, offset int) (vt.Snapshot, bool) {
		req := pictureRequest{cols: cols, rows: rows, offset: offset}
		if visible != nil {
			visible[id] = req
			return a.pictures.cached(id)
		}
		snap, err := req.read(a.mux, id)
		return snap, err == nil
	}
	inlineCopyID := a.terms.inlineCopyPane()
	if (a.mux == nil && inlineCopyID == "") || len(vps) == 0 {
		return
	}
	sw, sh := a.screen.Size()
	screenRect := render.Rect{X: 0, Y: 0, W: sw, H: sh}
	occluder := a.ui.currentOverlayRect()

	var paneOrder []string
	groups := make(map[string][]resolvedViewport)
	for i, vp := range vps {
		occ := render.Rect{}
		if !vp.inOverlay && occluder.W > 0 && occluder.H > 0 {
			occ = occluder
		}
		clipped := intersectRect(viewportShown(vp), screenRect)
		vis := subtractRect(clipped, occ)
		area := 0
		for _, r := range vis {
			area += r.W * r.H
		}
		rv := resolvedViewport{
			vp:       vp,
			order:    i,
			visRects: vis,
			visArea:  area,
			bestVis:  largestVisibleSubRect(clipped, occ),
		}
		if _, seen := groups[vp.paneID]; !seen {
			paneOrder = append(paneOrder, vp.paneID)
		}
		groups[vp.paneID] = append(groups[vp.paneID], rv)
	}

	for _, paneID := range paneOrder {
		group := groups[paneID]
		ownerIdx := 0
		for i := 1; i < len(group); i++ {
			if betterTermOwner(group[i], group[ownerIdx]) {
				ownerIdx = i
			}
		}
		owner := group[ownerIdx]
		a.terms.setLastRect(paneID, owner.vp.rect)

		if inlineCopyID != "" && paneID == inlineCopyID && a.copyMode != nil {
			var secondarySnap vt.Snapshot
			hasSecondarySnap := false
			if len(group) > 1 && a.mux != nil {
				secondarySnap, hasSecondarySnap = picture(paneID, 0, 0, a.terms.scroll(paneID))
			}
			for i, rv := range group {
				isOwner := i == ownerIdx
				occ := render.Rect{}
				if !rv.vp.inOverlay && occluder.W > 0 && occluder.H > 0 {
					occ = occluder
				}
				if rv.vp.headerRect.W > 0 && rv.vp.headerRect.H > 0 {
					if isOwner {
						a.chrome.drawCopyModeViewportHeader(rv.vp, screenRect, occ, pal)
					} else {
						a.chrome.drawTermViewportHeader(rv.vp, false, "copy mode", screenRect, occ, pal)
					}
				}
				if len(rv.visRects) == 0 {
					continue
				}
				if isOwner {
					clipped := intersectRect(rv.vp.rect, screenRect)
					if clipped.W > 0 && clipped.H > 0 {
						a.copyMode.renderInline(a.screen, clipped, pal)
					}
					continue
				}
				if hasSecondarySnap {
					scrimBG := pal.Surface
					if rv.vp.bg == pal.Surface {
						scrimBG = pal.Bg
					}
					for _, vr := range rv.visRects {
						a.screen.BlitVTScrimClipped(rv.vp.rect, vr, secondarySnap, pal.Muted, scrimBG, pal.Border)
					}
				}
				if rv.bestVis.W > 0 && rv.bestVis.H > 0 {
					a.chrome.drawLockedOverlayBadge(rv.bestVis, "copy mode", pal)
				}
			}
			continue
		}
		if a.mux == nil {
			continue
		}

		scrollOff := a.terms.scroll(paneID)
		if owner.vp.live {
			scrollOff = 0
			a.terms.setScroll(paneID, 0)
		}
		snap, ready := picture(paneID, owner.vp.rect.W, owner.vp.rect.H, scrollOff)
		if ready {
			a.terms.setScrollMax(paneID, snap.Scrollback)
			// A cached picture from an earlier scroll must not undo newer input.
			if scrollOff > snap.Scrollback && snap.ScrollOffset == snap.Scrollback {
				a.terms.setScroll(paneID, snap.ScrollOffset)
			}
		}
		reason := termOwnerReason(owner.vp)
		lastRow := lastTextRow(snap)

		for i, rv := range group {
			isOwner := i == ownerIdx
			occ := render.Rect{}
			if !rv.vp.inOverlay && occluder.W > 0 && occluder.H > 0 {
				occ = occluder
			}

			if rv.vp.headerRect.W > 0 && rv.vp.headerRect.H > 0 {
				a.chrome.drawTermViewportHeader(rv.vp, isOwner, reason, screenRect, occ, pal)
				subFlag := 0
				if rv.vp.inOverlay {
					subFlag = 1
				}
				for _, hr := range subtractRect(intersectRect(rv.vp.headerRect, screenRect), occ) {
					a.screen.AddHit(render.HitZone{
						Rect:  hr,
						Scope: "term",
						Kind:  "term",
						ID:    paneID,
						Index: rv.order,
						Sub:   subFlag,
					})
				}
			}

			if len(rv.visRects) == 0 {
				continue
			}

			subFlag := 0
			if rv.vp.inOverlay {
				subFlag = 1
			}
			for _, vr := range rv.visRects {
				a.screen.AddHit(render.HitZone{
					Rect:  vr,
					Scope: "term",
					Kind:  "term",
					ID:    paneID,
					Index: rv.order,
					Sub:   subFlag,
				})
			}

			if !ready {
				continue
			}
			full := viewportPlaced(rv.vp, snap, lastRow)
			if isOwner {
				for _, vr := range rv.visRects {
					a.screen.BlitVTClipped(full, vr, snap, pal.Text, rv.vp.bg, rv.vp.live)
				}
				if rv.vp.live && snap.CursorVisible {
					cx := full.X + snap.CursorX
					cy := full.Y + snap.CursorY
					if rectSliceContains(rv.visRects, cx, cy) {
						a.screen.SetCursor(cx, cy, true)
					}
				}
				continue
			}

			// Secondary viewport: NEVER resizes the PTY, and renders a locked overlay
			// strictly over the visible (unoccluded) region of this pane.
			scrimBG := pal.Surface
			if rv.vp.bg == pal.Surface {
				scrimBG = pal.Bg
			}
			for _, vr := range rv.visRects {
				a.screen.BlitVTScrimClipped(full, vr, snap, pal.Muted, scrimBG, pal.Border)
			}
			if rv.bestVis.W > 0 && rv.bestVis.H > 0 {
				a.chrome.drawLockedOverlayBadge(rv.bestVis, reason, pal)
			}
		}
	}
}

func (c *chrome) drawCopyModeViewportHeader(vp termViewport, screenRect, occ render.Rect, pal render.Palette) {
	hdr := intersectRect(vp.headerRect, screenRect)
	vis := subtractRect(hdr, occ)
	if len(vis) == 0 {
		return
	}
	best := vis[0]
	for _, vr := range vis[1:] {
		if vr.W > best.W {
			best = vr
		}
	}
	text := page.JoinHints(
		"COPY MODE",
		page.Hint("move", "hjkl"),
		page.Hint("select", "v", "V"),
		page.Hint("search", "/?"),
		page.Hint("yank", "y", "enter"),
		page.JoinKeys("/", "q", "esc"),
	)
	c.screen.FillRect(best, ' ', pal.Amber, vp.headerBG, 0)
	c.screen.DrawTruncated(best.X, best.Y, best.W, text, pal.Amber, vp.headerBG, vt.AttrBold)
}

func (c *chrome) drawTermViewportHeader(vp termViewport, isOwner bool, ownerReason string, screenRect, occ render.Rect, pal render.Palette) {
	hdr := intersectRect(vp.headerRect, screenRect)
	vis := subtractRect(hdr, occ)
	if len(vis) == 0 {
		return
	}
	text := page.JoinHints("NON-LIVE", page.Hint("attach", "enter", "i", "a"))
	fg := pal.Amber
	attrs := vt.AttrBold
	if !isOwner {
		text = "⊘ LOCKED · sized by " + ownerReason
		fg = pal.Muted
		attrs = vt.AttrBold
	} else if vp.live {
		text = "LIVE PTY · " + c.ui.muxLeader() + " d detach"
		fg = pal.Amber
		attrs = vt.AttrBold
	}
	// Draw strictly into the leftmost visible strip of the header row so we never
	// paint over an occluding overlay.
	best := vis[0]
	for _, vr := range vis[1:] {
		if vr.W > best.W {
			best = vr
		}
	}
	c.screen.FillRect(best, ' ', fg, vp.headerBG, 0)
	c.screen.DrawTruncated(best.X, best.Y, best.W, text, fg, vp.headerBG, attrs)
}

func (frame *chrome) drawLockedOverlayBadge(vis render.Rect, reason string, pal render.Palette) {
	candidates := []string{
		" ⊘ LOCKED · " + reason + " ",
		" ⊘ LOCKED ",
		"⊘ LOCKED",
		"⊘ LCK",
		"⊘",
	}
	chosen := ""
	chosenW := 0
	for _, c := range candidates {
		w := runewidth.StringWidth(c)
		if w <= vis.W {
			chosen = c
			chosenW = w
			break
		}
	}
	if chosen == "" {
		return
	}
	cy := vis.Y + vis.H/2
	cx := vis.X + (vis.W-chosenW)/2
	frame.screen.DrawText(cx, cy, vis.X+vis.W-cx, chosen, pal.Amber, pal.SurfaceHi, vt.AttrBold)
}

func betterTermOwner(a, b resolvedViewport) bool {
	if a.vp.live != b.vp.live {
		return a.vp.live
	}
	if a.vp.inOverlay != b.vp.inOverlay {
		return a.vp.inOverlay
	}
	aVis := a.visArea > 0
	bVis := b.visArea > 0
	if aVis != bVis {
		return aVis
	}
	if a.vp.focused != b.vp.focused {
		return a.vp.focused
	}
	aArea := a.vp.rect.W * a.vp.rect.H
	bArea := b.vp.rect.W * b.vp.rect.H
	if aArea != bArea {
		return aArea > bArea
	}
	return a.order < b.order
}

func termOwnerReason(vp termViewport) string {
	if vp.live {
		return "live PTY"
	}
	if vp.inOverlay {
		return "modal"
	}
	if vp.label != "" {
		return vp.label
	}
	return "active pane"
}

func intersectRect(a, b render.Rect) render.Rect {
	x0 := max(a.X, b.X)
	y0 := max(a.Y, b.Y)
	x1 := min(a.X+a.W, b.X+b.W)
	y1 := min(a.Y+a.H, b.Y+b.H)
	if x1 <= x0 || y1 <= y0 {
		return render.Rect{}
	}
	return render.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

// subtractRect decomposes a \ b into up to 4 disjoint visible rectangles covering
// every cell in a that is not covered by b.
func subtractRect(a, b render.Rect) []render.Rect {
	if a.W <= 0 || a.H <= 0 {
		return nil
	}
	if b.W <= 0 || b.H <= 0 {
		return []render.Rect{a}
	}
	inter := intersectRect(a, b)
	if inter.W <= 0 || inter.H <= 0 {
		return []render.Rect{a}
	}
	var out []render.Rect
	// Top strip (full width of a above inter)
	if h := inter.Y - a.Y; h > 0 {
		out = append(out, render.Rect{X: a.X, Y: a.Y, W: a.W, H: h})
	}
	// Bottom strip (full width of a below inter)
	if by := inter.Y + inter.H; by < a.Y+a.H {
		out = append(out, render.Rect{X: a.X, Y: by, W: a.W, H: (a.Y + a.H) - by})
	}
	// Left strip (between top and bottom, left of inter)
	if w := inter.X - a.X; w > 0 {
		out = append(out, render.Rect{X: a.X, Y: inter.Y, W: w, H: inter.H})
	}
	// Right strip (between top and bottom, right of inter)
	if rx := inter.X + inter.W; rx < a.X+a.W {
		out = append(out, render.Rect{X: rx, Y: inter.Y, W: (a.X + a.W) - rx, H: inter.H})
	}
	return out
}

// largestVisibleSubRect finds the largest single contiguous rectangle inside a \ b
// (evaluating full-width horizontal strips and full-height vertical strips) for
// placing a centered locked badge strictly inside the visible portion of a.
func largestVisibleSubRect(a, b render.Rect) render.Rect {
	if a.W <= 0 || a.H <= 0 {
		return render.Rect{}
	}
	if b.W <= 0 || b.H <= 0 {
		return a
	}
	inter := intersectRect(a, b)
	if inter.W <= 0 || inter.H <= 0 {
		return a
	}
	candidates := []render.Rect{
		{X: a.X, Y: a.Y, W: a.W, H: inter.Y - a.Y},
		{X: a.X, Y: inter.Y + inter.H, W: a.W, H: (a.Y + a.H) - (inter.Y + inter.H)},
		{X: a.X, Y: a.Y, W: inter.X - a.X, H: a.H},
		{X: inter.X + inter.W, Y: a.Y, W: (a.X + a.W) - (inter.X + inter.W), H: a.H},
	}
	var best render.Rect
	for _, c := range candidates {
		if c.W <= 0 || c.H <= 0 {
			continue
		}
		if best.W <= 0 {
			best = c
			continue
		}
		cFits := c.W >= 8
		bFits := best.W >= 8
		if cFits != bFits {
			if cFits {
				best = c
			}
			continue
		}
		if c.W*c.H > best.W*best.H {
			best = c
		}
	}
	return best
}

func rectSliceContains(rects []render.Rect, x, y int) bool {
	for _, r := range rects {
		if x >= r.X && x < r.X+r.W && y >= r.Y && y < r.Y+r.H {
			return true
		}
	}
	return false
}
