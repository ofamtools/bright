package files

import (
	"fmt"
	"path/filepath"
	"strings"

	"bright/internal/domain"
	"bright/internal/render"
	"bright/internal/vt"
)

// Prototype 3: Expandable Directory Tree + Split Inspector/Preview.
func (p *Page) drawTree(s *render.Screen, r render.Rect, pal render.Palette, live bool, items []entry) {
	leftW := max(26, r.W*45/100)
	rightW := r.W - leftW

	left := render.Rect{X: r.X, Y: r.Y, W: leftW, H: r.H}
	s.AddHit(render.HitZone{Rect: left, Scope: p.hitScope(), Kind: "region", ID: "list"})
	s.DrawBox(left, pal.Border, pal.Bg, true)
	s.DrawTruncated(left.X+2, left.Y, left.W-4, fmt.Sprintf(" Tree · %s (l expand / h collapse) ", filepath.Base(p.st.currentDir())), pal.Text, pal.Bg, vt.AttrBold)

	inner := render.Rect{X: left.X + 1, Y: left.Y + 1, W: left.W - 2, H: left.H - 2}
	if len(items) == 0 {
		s.DrawTruncated(inner.X+1, inner.Y+1, inner.W-2, "(empty)", pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		idx := p.st.focusedIndex(items)
		start := p.listStart(idx, len(items), inner.H)
		for row := 0; row < inner.H && start+row < len(items); row++ {
			it := items[start+row]
			y := inner.Y + row
			focused := start+row == idx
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
			s.FillRect(render.Rect{X: inner.X, Y: y, W: inner.W, H: 1}, ' ', nameFG, bg, 0)
			if focused {
				mark := pal.Accent
				if live {
					mark = pal.Focus
				}
				s.SetCell(inner.X, y, vt.Cell{Rune: '▌', FG: mark, BG: bg, Width: 1})
			}
			markGutter := "  "
			markFG := pal.Muted
			if p.st.isMarked(it.path) {
				markGutter = "✓ "
				markFG = pal.Emerald
			}
			x := s.DrawText(inner.X+1, y, 2, markGutter, markFG, bg, vt.AttrBold)
			if it.depth > 0 {
				indent := strings.Repeat("│ ", it.depth-1) + "├ "
				x = s.DrawText(x, y, max(0, inner.X+inner.W-x), indent, pal.Border, bg, 0)
			}
			icon, iconFG := entryIconAndColor(it, pal)
			if it.isDir && it.expanded {
				icon = "▾"
			}
			x = s.DrawText(x, y, 2, icon+" ", iconFG, bg, 0)
			if it.isDir && !focused {
				nameFG = pal.Cyan
			}
			s.DrawTruncated(x, y, max(1, inner.X+inner.W-x-1), it.name, nameFG, bg, attr)
			s.AddHit(render.HitZone{
				Rect:  render.Rect{X: inner.X, Y: y, W: inner.W, H: 1},
				Scope: p.hitScope(), Kind: "row", ID: "item", Index: start + row,
			})
		}
	}

	if rightW >= 18 {
		infoH := min(8, max(6, r.H/3))
		if infoH > r.H-4 {
			infoH = max(4, r.H/2)
		}
		p.drawInspectorCard(s, render.Rect{X: r.X + leftW, Y: r.Y, W: rightW, H: infoH}, pal)
		p.drawPreviewPane(s, render.Rect{X: r.X + leftW, Y: r.Y + infoH, W: rightW, H: r.H - infoH}, pal, "Content")
	}
}

func (p *Page) drawInspectorCard(s *render.Screen, r render.Rect, pal render.Palette) {
	s.AddHit(render.HitZone{Rect: r, Scope: p.hitScope(), Kind: "region", ID: "preview"})
	s.DrawBox(r, pal.Border, pal.Surface, true)
	s.DrawTruncated(r.X+2, r.Y, r.W-4, " Inspector ", pal.Text, pal.Surface, vt.AttrBold)
	inner := render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	fp := p.st.focused()
	if fp == "" {
		s.DrawTruncated(inner.X, inner.Y, inner.W, "Nothing focused", pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}
	cur, hasCur := p.st.focusedEntry(p.items())
	isDir := hasCur && cur.isDir
	fullPath, dirName, baseName, ext := domain.FSPathParts(fp, isDir)

	// Row 0: basename + kind/ext + tracked/marked status badges
	x := inner.X
	end := inner.X + inner.W
	x = s.DrawTruncated(x, inner.Y, max(8, inner.W-20), baseName, pal.Text, pal.Surface, vt.AttrBold) + 1
	if ext != "" && x < end {
		x = s.DrawBadge(x, inner.Y, end, ext, pal.Bg, pal.Cyan, false) + 1
	} else if isDir && x < end {
		x = s.DrawBadge(x, inner.Y, end, "dir", pal.Bg, pal.Amber, false) + 1
	}
	if p.st.isMarked(fp) && x < end {
		x = s.DrawBadge(x, inner.Y, end, "✓ marked", pal.Bg, pal.Emerald, true) + 1
	} else if p.st.isTracked(fp) && x < end {
		s.DrawBadge(x, inner.Y, end, "● tracked", pal.Bg, pal.Blue, false)
	}

	// Row 1: dirname
	if inner.H >= 2 {
		lx := s.DrawText(inner.X, inner.Y+1, 6, "dir  ", pal.Muted, pal.Surface, 0)
		s.DrawTruncated(lx, inner.Y+1, max(1, end-lx), dirName, pal.TextDim, pal.Surface, 0)
	}
	// Row 2: full path
	if inner.H >= 3 {
		lx := s.DrawText(inner.X, inner.Y+2, 6, "path ", pal.Muted, pal.Surface, 0)
		s.DrawTruncated(lx, inner.Y+2, max(1, end-lx), fullPath, pal.Cyan, pal.Surface, 0)
	}
	// Row 3: size, modified, permissions, mark count
	if inner.H >= 4 {
		pv := p.st.currentPreview()
		meta := fmt.Sprintf("%s · %s", formatBytes(pv.Size()), formatAge(pv.ModTime()))
		if isDir {
			meta = fmt.Sprintf("dir · %s", formatAge(pv.ModTime()))
		}
		if hasCur && cur.mode != 0 {
			meta += " · " + cur.mode.String()
		}
		if n := p.st.markedCount(); n > 0 {
			meta += fmt.Sprintf(" · %d marked", n)
		}
		s.DrawTruncated(inner.X, inner.Y+3, inner.W, meta, pal.Muted, pal.Surface, 0)
	}
	// Row 4: quick actions hint
	if inner.H >= 5 {
		s.DrawTruncated(inner.X, inner.Y+4, inner.W, "o bright · O OS · r reveal · Y path · D dir · B base · space mark", pal.TextDim, pal.Surface, vt.AttrItalic)
	}
}

// Prototype 4: Dual-Pane Commander — Dense Table | Marked Basket + Recent Roots.
func (p *Page) drawCommander(s *render.Screen, r render.Rect, pal render.Palette, live bool, items []entry) {
	leftW := max(36, r.W*62/100)
	rightW := r.W - leftW

	left := render.Rect{X: r.X, Y: r.Y, W: leftW, H: r.H}
	s.AddHit(render.HitZone{Rect: left, Scope: p.hitScope(), Kind: "region", ID: "list"})
	s.DrawBox(left, pal.Border, pal.Bg, true)
	s.DrawTruncated(left.X+2, left.Y, left.W-4, fmt.Sprintf(" Table · %d entries ", len(items)), pal.Text, pal.Bg, vt.AttrBold)

	inner := render.Rect{X: left.X + 1, Y: left.Y + 1, W: left.W - 2, H: left.H - 2}
	// Column header row
	if inner.H >= 2 {
		sizeW, ageW := 8, 10
		nameW := max(10, inner.W-4-sizeW-ageW-2)
		s.FillRect(render.Rect{X: inner.X, Y: inner.Y, W: inner.W, H: 1}, ' ', pal.Muted, pal.Surface, 0)
		s.DrawTruncated(inner.X+3, inner.Y, nameW, "NAME", pal.Muted, pal.Surface, vt.AttrBold)
		s.DrawText(inner.X+3+nameW+1, inner.Y, sizeW, fmt.Sprintf("%*s", sizeW, "SIZE"), pal.Muted, pal.Surface, vt.AttrBold)
		s.DrawText(inner.X+3+nameW+sizeW+2, inner.Y, ageW, fmt.Sprintf("%*s", ageW, "MODIFIED"), pal.Muted, pal.Surface, vt.AttrBold)

		rowsH := inner.H - 1
		idx := p.st.focusedIndex(items)
		start := p.listStart(idx, len(items), rowsH)
		for row := 0; row < rowsH && start+row < len(items); row++ {
			it := items[start+row]
			y := inner.Y + 1 + row
			focused := start+row == idx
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
			s.FillRect(render.Rect{X: inner.X, Y: y, W: inner.W, H: 1}, ' ', nameFG, bg, 0)
			if focused {
				mark := pal.Accent
				if live {
					mark = pal.Focus
				}
				s.SetCell(inner.X, y, vt.Cell{Rune: '▌', FG: mark, BG: bg, Width: 1})
			}
			mTxt, mFG := "  ", pal.Muted
			if p.st.isMarked(it.path) {
				mTxt, mFG = "✓ ", pal.Emerald
			}
			x := s.DrawText(inner.X+1, y, 2, mTxt, mFG, bg, vt.AttrBold)
			icon, iconFG := entryIconAndColor(it, pal)
			x = s.DrawText(x, y, 2, icon+" ", iconFG, bg, 0)
			if it.isDir && !focused {
				nameFG = pal.Cyan
			}
			s.DrawTruncated(x, y, max(4, nameW-2), it.name, nameFG, bg, attr)
			s.DrawText(inner.X+3+nameW+1, y, sizeW, fmt.Sprintf("%*s", sizeW, formatSize(it)), pal.TextDim, bg, 0)
			s.DrawText(inner.X+3+nameW+sizeW+2, y, ageW, fmt.Sprintf("%*s", ageW, formatAge(it.modTime)), pal.Muted, bg, 0)
			s.AddHit(render.HitZone{
				Rect:  render.Rect{X: inner.X, Y: y, W: inner.W, H: 1},
				Scope: p.hitScope(), Kind: "row", ID: "item", Index: start + row,
			})
		}
	}

	if rightW >= 18 {
		basketH := max(5, r.H/2)
		p.drawMarkedBasket(s, render.Rect{X: r.X + leftW, Y: r.Y, W: rightW, H: basketH}, pal)
		p.drawRecentRoots(s, render.Rect{X: r.X + leftW, Y: r.Y + basketH, W: rightW, H: r.H - basketH}, pal)
	}
}

func (p *Page) drawMarkedBasket(s *render.Screen, r render.Rect, pal render.Palette) {
	s.AddHit(render.HitZone{Rect: r, Scope: p.hitScope(), Kind: "region", ID: "basket"})
	s.DrawBox(r, pal.Border, pal.Bg, true)
	marked := p.st.markedPaths()
	s.DrawTruncated(r.X+2, r.Y, r.W-4, fmt.Sprintf(" Selected Basket (%d) ", len(marked)), pal.Emerald, pal.Bg, vt.AttrBold)
	inner := render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	if len(marked) == 0 {
		s.DrawTruncated(inner.X, inner.Y, inner.W, "Press space to mark files", pal.Muted, pal.Bg, vt.AttrItalic)
		if inner.H >= 2 {
			s.DrawTruncated(inner.X, inner.Y+1, inner.W, "Marks are tracked in Bright!", pal.TextDim, pal.Bg, 0)
		}
		return
	}
	for row := 0; row < inner.H && row < len(marked); row++ {
		s.DrawTruncated(inner.X, inner.Y+row, inner.W, "✓ "+shortPath(marked[row], p.st.home()), pal.Emerald, pal.Bg, 0)
		s.AddHit(render.HitZone{
			Rect:  render.Rect{X: inner.X, Y: inner.Y + row, W: inner.W, H: 1},
			Scope: p.hitScope(), Kind: "row", ID: "basket", Index: row,
		})
	}
}

func (p *Page) drawRecentRoots(s *render.Screen, r render.Rect, pal render.Palette) {
	s.AddHit(render.HitZone{Rect: r, Scope: p.hitScope(), Kind: "region", ID: "recent"})
	s.DrawBox(r, pal.Border, pal.Surface, true)
	scopeRoots := p.st.scopeRootsList()
	title := " Recent Dirs & Peek "
	if len(scopeRoots) > 0 {
		title = " Scope Roots & Recent "
	}
	s.DrawTruncated(r.X+2, r.Y, r.W-4, title, pal.Text, pal.Surface, vt.AttrBold)
	inner := render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	row := 0
	for _, sr := range scopeRoots {
		if row >= inner.H {
			break
		}
		prefix := "◎ "
		fg := pal.Violet
		if sr.Dir() == p.st.currentDir() {
			prefix = "▸ "
			fg = pal.Cyan
		}
		s.DrawTruncated(inner.X, inner.Y+row, inner.W, prefix+sr.Label()+" · "+shortPath(sr.Dir(), p.st.home()), fg, pal.Surface, vt.AttrBold)
		row++
	}
	recent := p.st.recentDirs()
	for i := 0; row < inner.H && i < len(recent); i++ {
		prefix := "  "
		fg := pal.TextDim
		if recent[i] == p.st.currentDir() {
			prefix = "▸ "
			fg = pal.Cyan
		}
		s.DrawTruncated(inner.X, inner.Y+row, inner.W, prefix+shortPath(recent[i], p.st.home()), fg, pal.Surface, 0)
		s.AddHit(render.HitZone{
			Rect:  render.Rect{X: inner.X, Y: inner.Y + row, W: inner.W, H: 1},
			Scope: p.hitScope(), Kind: "row", ID: "recent", Index: i,
		})
		row++
	}
}

// Prototype 5: Spatial 2D Card Grid + Bottom Preview Strip.
func (p *Page) drawGrid(s *render.Screen, r render.Rect, pal render.Palette, live bool, items []entry) {
	stripH := min(7, max(4, r.H/3))
	gridRect := render.Rect{X: r.X, Y: r.Y, W: r.W, H: max(4, r.H-stripH)}
	stripRect := render.Rect{X: r.X, Y: r.Y + gridRect.H, W: r.W, H: r.H - gridRect.H}
	s.AddHit(render.HitZone{Rect: gridRect, Scope: p.hitScope(), Kind: "region", ID: "list"})

	cols := max(1, p.gridCols)
	cardH := 4
	cardW := max(16, (gridRect.W-4-(cols-1))/cols)

	if len(items) == 0 {
		s.DrawTruncated(gridRect.X+2, gridRect.Y+1, gridRect.W-4, "(no matching items)", pal.Muted, pal.Bg, vt.AttrItalic)
	} else {
		idx := p.st.focusedIndex(items)
		curRow := idx / cols
		totalRows := (len(items) + cols - 1) / cols
		visRows := max(1, gridRect.H/cardH)
		startRow := p.listStart(curRow, totalRows, visRows)

		for vr := 0; vr < visRows && startRow+vr < totalRows; vr++ {
			for col := 0; col < cols; col++ {
				itemIdx := (startRow+vr)*cols + col
				if itemIdx >= len(items) {
					break
				}
				it := items[itemIdx]
				cx := gridRect.X + 2 + col*(cardW+1)
				cy := gridRect.Y + vr*cardH
				focused := itemIdx == idx
				border := pal.Border
				bg := pal.Surface
				if focused {
					border = pal.Accent
					bg = pal.SurfaceHi
					if live {
						border = pal.Focus
						bg = pal.FocusBg
					}
				} else if p.st.isMarked(it.path) {
					border = pal.Emerald
				}
				tile := render.Rect{X: cx, Y: cy, W: cardW, H: cardH}
				s.DrawBox(tile, border, bg, true)
				icon, iconFG := entryIconAndColor(it, pal)
				mark := ""
				if p.st.isMarked(it.path) {
					mark = "✓ "
				}
				s.DrawTruncated(cx+2, cy+1, cardW-4, mark+icon+" "+it.name, pal.Text, bg, vt.AttrBold)
				sub := fmt.Sprintf("%s · %s", formatSize(it), formatAge(it.modTime))
				s.DrawTruncated(cx+2, cy+2, cardW-4, sub, iconFG, bg, 0)
				s.AddHit(render.HitZone{
					Rect:  tile,
					Scope: p.hitScope(), Kind: "row", ID: "item", Index: itemIdx,
				})
			}
		}
	}

	p.drawPreviewPane(s, stripRect, pal, "Focused Peek")
}
