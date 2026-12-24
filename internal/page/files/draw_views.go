package files

import (
	"fmt"
	"path/filepath"
	"strings"

	"bright/internal/render"
	"bright/internal/vt"
)

// Prototype 3: Expandable Directory Tree + Split Inspector/Preview.
func (p *Page) drawTree(s *render.Screen, r render.Rect, pal render.Palette, live bool, items []entry) {
	leftW := max(26, r.W*45/100)
	rightW := r.W - leftW

	left := render.Rect{X: r.X, Y: r.Y, W: leftW, H: r.H}
	s.AddHit(render.HitZone{Rect: left, Scope: "page", Kind: "region", ID: "list"})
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
				Scope: "page", Kind: "row", ID: "item", Index: start + row,
			})
		}
	}

	if rightW >= 18 {
		infoH := min(6, max(4, r.H/4))
		p.drawInspectorCard(s, render.Rect{X: r.X + leftW, Y: r.Y, W: rightW, H: infoH}, pal)
		p.drawPreviewPane(s, render.Rect{X: r.X + leftW, Y: r.Y + infoH, W: rightW, H: r.H - infoH}, pal, "Content")
	}
}

func (p *Page) drawInspectorCard(s *render.Screen, r render.Rect, pal render.Palette) {
	s.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: "region", ID: "preview"})
	s.DrawBox(r, pal.Border, pal.Surface, true)
	s.DrawTruncated(r.X+2, r.Y, r.W-4, " Inspector ", pal.Text, pal.Surface, vt.AttrBold)
	inner := render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	fp := p.st.focused()
	if fp == "" {
		s.DrawTruncated(inner.X, inner.Y, inner.W, "Nothing focused", pal.Muted, pal.Surface, vt.AttrItalic)
		return
	}
	s.DrawTruncated(inner.X, inner.Y, inner.W, shortPath(fp, p.st.home()), pal.Text, pal.Surface, vt.AttrBold)
	if inner.H >= 2 {
		pv := p.st.currentPreview()
		s.DrawTruncated(inner.X, inner.Y+1, inner.W,
			fmt.Sprintf("size: %s · modified: %s · marked: %d", formatBytes(pv.Size()), formatAge(pv.ModTime()), p.st.markedCount()),
			pal.Muted, pal.Surface, 0)
	}
	if inner.H >= 3 {
		if picked := p.st.lastPickedPath(); picked != "" {
			s.DrawTruncated(inner.X, inner.Y+2, inner.W, "last picked: "+shortPath(picked, p.st.home()), pal.Emerald, pal.Surface, 0)
		} else {
			s.DrawTruncated(inner.X, inner.Y+2, inner.W, "space marks across expanded folders · enter picks", pal.TextDim, pal.Surface, vt.AttrItalic)
		}
	}
}

// Prototype 4: Dual-Pane Commander — Dense Table | Marked Basket + Recent Roots.
func (p *Page) drawCommander(s *render.Screen, r render.Rect, pal render.Palette, live bool, items []entry) {
	leftW := max(36, r.W*62/100)
	rightW := r.W - leftW

	left := render.Rect{X: r.X, Y: r.Y, W: leftW, H: r.H}
	s.AddHit(render.HitZone{Rect: left, Scope: "page", Kind: "region", ID: "list"})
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
				Scope: "page", Kind: "row", ID: "item", Index: start + row,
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
	s.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: "region", ID: "basket"})
	s.DrawBox(r, pal.Border, pal.Bg, true)
	marked := p.st.markedPaths()
	s.DrawTruncated(r.X+2, r.Y, r.W-4, fmt.Sprintf(" Selected Basket (%d) ", len(marked)), pal.Emerald, pal.Bg, vt.AttrBold)
	inner := render.Rect{X: r.X + 2, Y: r.Y + 1, W: r.W - 4, H: r.H - 2}
	if len(marked) == 0 {
		s.DrawTruncated(inner.X, inner.Y, inner.W, "Press space to mark files", pal.Muted, pal.Bg, vt.AttrItalic)
		if inner.H >= 2 {
			s.DrawTruncated(inner.X, inner.Y+1, inner.W, "Marks carry across prototypes!", pal.TextDim, pal.Bg, 0)
		}
		return
	}
	for row := 0; row < inner.H && row < len(marked); row++ {
		s.DrawTruncated(inner.X, inner.Y+row, inner.W, "✓ "+shortPath(marked[row], p.st.home()), pal.Emerald, pal.Bg, 0)
		s.AddHit(render.HitZone{
			Rect:  render.Rect{X: inner.X, Y: inner.Y + row, W: inner.W, H: 1},
			Scope: "page", Kind: "row", ID: "basket", Index: row,
		})
	}
}

func (p *Page) drawRecentRoots(s *render.Screen, r render.Rect, pal render.Palette) {
	s.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: "region", ID: "recent"})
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
			Scope: "page", Kind: "row", ID: "recent", Index: i,
		})
		row++
	}
}

// Prototype 5: Spatial 2D Card Grid + Bottom Preview Strip.
func (p *Page) drawGrid(s *render.Screen, r render.Rect, pal render.Palette, live bool, items []entry) {
	stripH := min(7, max(4, r.H/3))
	gridRect := render.Rect{X: r.X, Y: r.Y, W: r.W, H: max(4, r.H-stripH)}
	stripRect := render.Rect{X: r.X, Y: r.Y + gridRect.H, W: r.W, H: r.H - gridRect.H}
	s.AddHit(render.HitZone{Rect: gridRect, Scope: "page", Kind: "region", ID: "list"})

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
					Scope: "page", Kind: "row", ID: "item", Index: itemIdx,
				})
			}
		}
	}

	p.drawPreviewPane(s, stripRect, pal, "Focused Peek")
}
