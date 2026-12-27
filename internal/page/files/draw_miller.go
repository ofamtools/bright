package files

import (
	"fmt"
	"path/filepath"

	"bright/internal/render"
	"bright/internal/vt"
)

// Prototype 1: Miller Columns (Ranger / Yazi style) — Parent | Active | Preview.
func (p *Page) drawMiller(s *render.Screen, r render.Rect, pal render.Palette, live bool, items []entry) {
	parentW := max(14, r.W*22/100)
	activeW := max(22, r.W*38/100)
	if r.W < 70 {
		parentW = 0
		activeW = r.W / 2
	}
	previewW := r.W - parentW - activeW

	x := r.X
	if parentW > 0 {
		p.drawMillerParent(s, render.Rect{X: x, Y: r.Y, W: parentW, H: r.H}, pal)
		x += parentW
	}
	p.drawMillerActive(s, render.Rect{X: x, Y: r.Y, W: activeW, H: r.H}, pal, live, items)
	x += activeW
	if previewW >= 14 {
		p.drawPreviewPane(s, render.Rect{X: x, Y: r.Y, W: previewW, H: r.H}, pal, "")
	}
}

func (p *Page) drawMillerParent(s *render.Screen, r render.Rect, pal render.Palette) {
	s.AddHit(render.HitZone{Rect: r, Scope: p.hitScope(), Kind: "region", ID: "parent"})
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	parent := p.st.parentDir()
	title := "Parent"
	if parent != "" {
		title = filepath.Base(parent)
	}
	s.DrawTruncated(r.X+2, r.Y, r.W-3, title, pal.Muted, pal.Surface, vt.AttrBold)
	pItems := p.st.parentItems()
	curDir := p.st.currentDir()
	curIdx := 0
	for i, it := range pItems {
		if it.path == curDir {
			curIdx = i
			break
		}
	}
	avail := max(1, r.H-1)
	start := windowStart(curIdx, len(pItems), avail)
	for row := 0; row < avail && start+row < len(pItems); row++ {
		it := pItems[start+row]
		y := r.Y + 1 + row
		icon, fg := entryIconAndColor(it, pal)
		bg := pal.Surface
		attr := vt.Attr(0)
		if it.path == curDir {
			bg = pal.SurfaceHi
			fg = pal.Text
			attr = vt.AttrBold
			s.FillRect(render.Rect{X: r.X, Y: y, W: r.W, H: 1}, ' ', fg, bg, 0)
		}
		s.DrawTruncated(r.X+2, y, r.W-3, icon+" "+it.name, fg, bg, attr)
		s.AddHit(render.HitZone{
			Rect:  render.Rect{X: r.X, Y: y, W: r.W, H: 1},
			Scope: p.hitScope(), Kind: "row", ID: "parent", Index: start + row,
		})
	}
}

func (p *Page) drawMillerActive(s *render.Screen, r render.Rect, pal render.Palette, live bool, items []entry) {
	s.AddHit(render.HitZone{Rect: r, Scope: p.hitScope(), Kind: "region", ID: "list"})
	s.DrawBox(r, pal.Border, pal.Bg, true)
	inner := render.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 2}
	s.DrawTruncated(r.X+2, r.Y, r.W-4, fmt.Sprintf(" %s (%d) ", filepath.Base(p.st.currentDir()), len(items)), pal.Text, pal.Bg, vt.AttrBold)

	if len(items) == 0 {
		s.DrawTruncated(inner.X+1, inner.Y+1, inner.W-2, "(no matching entries)", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	idx := p.st.focusedIndex(items)
	start := p.listStart(idx, len(items), inner.H)
	for row := 0; row < inner.H && start+row < len(items); row++ {
		it := items[start+row]
		y := inner.Y + row
		focused := start+row == idx
		rowRect := render.Rect{X: inner.X, Y: y, W: inner.W, H: 1}
		p.drawFileRow(s, rowRect, pal, it, focused, live, false)
		s.AddHit(render.HitZone{
			Rect:  rowRect,
			Scope: p.hitScope(), Kind: "row", ID: "item", Index: start + row,
		})
	}
}

// Prototype 2: Telescope Split — Prominent Fuzzy Prompt + Ranked List | Tall Preview.
func (p *Page) drawTelescope(s *render.Screen, r render.Rect, pal render.Palette, live bool, items []entry) {
	promptH := 3
	if r.H < 10 {
		promptH = 1
	}
	promptRect := render.Rect{X: r.X, Y: r.Y, W: r.W, H: promptH}
	p.drawTelescopePrompt(s, promptRect, pal, len(items))

	body := render.Rect{X: r.X, Y: r.Y + promptH, W: r.W, H: max(1, r.H-promptH)}
	leftW := max(26, body.W*48/100)
	rightW := body.W - leftW

	left := render.Rect{X: body.X, Y: body.Y, W: leftW, H: body.H}
	s.AddHit(render.HitZone{Rect: left, Scope: p.hitScope(), Kind: "region", ID: "list"})
	s.DrawBox(left, pal.Border, pal.Bg, true)
	modeTag := "flat"
	if p.st.isRecursive() {
		modeTag = "recursive"
	}
	s.DrawTruncated(left.X+2, left.Y, left.W-4, fmt.Sprintf(" Results (%d · %s) ", len(items), modeTag), pal.Text, pal.Bg, vt.AttrBold)

	inner := render.Rect{X: left.X + 1, Y: left.Y + 1, W: left.W - 2, H: left.H - 2}
	if len(items) == 0 {
		s.DrawTruncated(inner.X+1, inner.Y+1, inner.W-2, "No matches — press esc to clear /", pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		idx := p.st.focusedIndex(items)
		start := p.listStart(idx, len(items), inner.H)
		for row := 0; row < inner.H && start+row < len(items); row++ {
			it := items[start+row]
			y := inner.Y + row
			rowRect := render.Rect{X: inner.X, Y: y, W: inner.W, H: 1}
			p.drawFileRow(s, rowRect, pal, it, start+row == idx, live, true)
			s.AddHit(render.HitZone{
				Rect:  rowRect,
				Scope: p.hitScope(), Kind: "row", ID: "item", Index: start + row,
			})
		}
	}

	if rightW >= 16 {
		p.drawPreviewPane(s, render.Rect{X: body.X + leftW, Y: body.Y, W: rightW, H: body.H}, pal, "Live Preview")
	}
}

func (p *Page) drawTelescopePrompt(s *render.Screen, r render.Rect, pal render.Palette, count int) {
	if r.H >= 3 {
		s.DrawBox(r, pal.Accent, pal.Surface, true)
		y := r.Y + 1
		q := p.st.searchText()
		prompt := "press / to fuzzy-filter · R toggles recursive"
		fg := pal.Muted
		if q != "" {
			prompt = q
			fg = pal.Text
		}
		x := s.DrawText(r.X+2, y, r.W-4, "⌕ ", pal.Cyan, pal.Surface, vt.AttrBold)
		rightText := fmt.Sprintf(" %d matches ", count)
		s.DrawTruncated(x, y, max(4, r.W-4-len(rightText)-2), prompt, fg, pal.Surface, 0)
		s.DrawText(r.X+r.W-len(rightText)-2, y, len(rightText), rightText, pal.Amber, pal.Surface, vt.AttrBold)
		return
	}
	s.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	s.DrawTruncated(r.X+2, r.Y, r.W-4, fmt.Sprintf("⌕ /%s (%d)", p.st.searchText(), count), pal.Text, pal.Surface, 0)
}

func (p *Page) drawFileRow(s *render.Screen, r render.Rect, pal render.Palette, it entry, focused, live, useRel bool) {
	bg := pal.Bg
	nameFG := pal.Text
	attr := vt.Attr(0)
	if focused {
		bg = pal.SurfaceHi
		if live {
			bg = pal.FocusBg
		}
		attr = vt.AttrBold
	}
	s.FillRect(r, ' ', nameFG, bg, 0)
	if focused {
		barCol := pal.Accent
		if live {
			barCol = pal.Focus
		}
		s.SetCell(r.X, r.Y, vt.Cell{Rune: '▌', FG: barCol, BG: bg, Width: 1})
	}
	// Fixed 2-cell left mark gutter so marked & unmarked rows stay aligned.
	markGutter := "  "
	markFG := pal.Muted
	if p.st.isMarked(it.path) {
		markGutter = "✓ "
		markFG = pal.Emerald
	}
	x := s.DrawText(r.X+1, r.Y, 2, markGutter, markFG, bg, vt.AttrBold)
	icon, iconFG := entryIconAndColor(it, pal)
	x = s.DrawText(x, r.Y, 2, icon+" ", iconFG, bg, 0)

	label := it.name
	if useRel && it.rel != "" {
		label = it.rel
	}
	if it.isDir {
		label += "/"
		if !focused {
			nameFG = pal.Cyan
		}
	}
	sizeStr := formatSize(it)
	avail := r.X + r.W - x - len(sizeStr) - 2
	if avail < 6 {
		s.DrawTruncated(x, r.Y, max(1, r.X+r.W-x-1), label, nameFG, bg, attr)
		return
	}
	s.DrawTruncated(x, r.Y, avail, label, nameFG, bg, attr)
	s.DrawText(r.X+r.W-len(sizeStr)-1, r.Y, len(sizeStr), sizeStr, pal.Muted, bg, 0)
}
