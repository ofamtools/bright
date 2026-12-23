package show

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const (
	minW, minH = 24, 10
	maxContent = 104
)

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if r.W < minW || r.H < minH {
		return
	}
	g := p.currentGraph(s)
	root := g.Root

	padX := r.X + 4
	contentW := r.W - 8
	if contentW > maxContent {
		padX = r.X + (r.W-maxContent)/2
		contentW = maxContent
	}
	y := r.Y + 1

	// Breadcrumb trail
	trail := []string{p.prevPage}
	if trail[0] == "" || trail[0] == "show" {
		trail[0] = "focus"
	}
	for _, ref := range p.stack {
		trail = append(trail, s.Label(ref))
	}
	trail = append(trail, root.Title())
	crumb := "← backspace back  ·  " + strings.Join(trail, " › ")
	c.Screen.DrawTruncated(padX, y, contentW, crumb, pal.Muted, pal.Bg, vt.AttrItalic)
	y++

	// Hero Header: Icon + Kind Badge + Record Title + Status
	nIcon, nColName := s.Style(root.Kind)
	nCol := pal.SemanticColor(nColName)
	if customIcon := strings.TrimSpace(root.StringProp("icon")); customIcon != "" {
		nIcon = customIcon
	}
	if customCol := strings.TrimSpace(root.StringProp("color")); customCol != "" {
		nCol = pal.SemanticColor(customCol)
	}
	hx := c.Screen.DrawBadge(padX, y, padX+contentW, nIcon+" "+strings.ToUpper(root.Kind), pal.Bg, nCol, true) + 2
	titleStr := root.Title()
	if titleStr == "" {
		titleStr = root.ID
	}
	hx = c.Screen.DrawTruncated(hx, y, max(12, padX+contentW-hx-18), titleStr, pal.Text, pal.Bg, vt.AttrBold) + 2
	if st := root.StringProp("status"); st != "" {
		hx = c.Screen.DrawBadge(hx, y, padX+contentW, st, pal.Bg, pal.SemanticColor(st), true) + 1
	} else if rst := root.StringProp("runStatus"); rst != "" {
		hx = c.Screen.DrawBadge(hx, y, padX+contentW, rst, pal.Bg, pal.SemanticColor(rst), true) + 1
	}
	y++

	// Subtitle: connection counts + project & tag chips + action hints
	sub := fmt.Sprintf("%d direct · %d 2-hop  │  e edit · @ projects · g c context · # tags · g r relate",
		len(g.Direct), len(g.Indirect))
	sx := c.Screen.DrawTruncated(padX, y, contentW, sub, pal.Muted, pal.Bg, 0) + 2
	sx = drawProjectChips(c.Screen, sx, y, padX+contentW, root.Ref(), pal, s)
	for _, tg := range root.Tags() {
		if sx >= padX+contentW-4 {
			break
		}
		tc := tagColor(tg, pal, s)
		sx = c.Screen.DrawBadge(sx, y, padX+contentW, "#"+tg, pal.Bg, tc, false) + 1
	}
	y++

	rows := inlineDotRows(root, s)
	drawInlineDots(c.Screen, padX, y, contentW, rows, root, pal, s)
	y += rows
	rootInset := c.Inset.Draw(root.Ref(), render.Rect{X: padX, Y: y, W: contentW, H: r.Y + r.H - y - 6})
	y += rootInset + 1

	items := buildItems(g, s)
	if len(items) == 0 {
		c.Screen.DrawText(padX, y, contentW, "Record not found — press backspace to go back.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}

	curIdx := p.cursor.At(len(items))
	avail := max(1, (r.Y+r.H-2)-y)
	start := p.top(c, contentW, avail, rootInset, items, curIdx)

	lastSection := ""
	rendered := 0
	for i := start; i < len(items); i++ {
		it := items[i]
		if y >= r.Y+r.H-1 {
			break
		}
		if it.section != lastSection {
			if lastSection != "" {
				y++
			}
			if y+2 >= r.Y+r.H-1 {
				break
			}
			hdrCol := pal.Blue
			hdrPrefix := ""
			if it.sectionKind != "" {
				sIcon, sColName := s.Style(it.sectionKind)
				hdrPrefix = sIcon + " "
				hdrCol = pal.SemanticColor(sColName)
			} else if strings.HasPrefix(it.section, "CONNECTED VIA") {
				hdrCol = pal.Violet
			} else if strings.HasPrefix(it.section, "CHANGE HISTORY") {
				hdrPrefix = "↺ "
				hdrCol = pal.Amber
			}
			c.Screen.DrawText(padX, y, contentW, hdrPrefix+it.section, hdrCol, pal.Bg, vt.AttrBold)
			y++
			c.Screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
			y++
			lastSection = it.section
		}
		rendered++

		selected := c.Live && i == curIdx
		rowBG := pal.Bg
		if selected {
			rowBG = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, rowBG, 0)
			c.Screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: rowBG, Width: 1})
		}

		switch it.kind {
		case itemProp:
			c.Screen.DrawTruncated(padX+1, y, 20, it.propName, pal.Muted, rowBG, vt.AttrBold)
			valFG := pal.Text
			if it.jumpTarget.Kind != "" {
				valFG = pal.Cyan
			} else if it.propName == "status" || it.propName == "runStatus" || it.propName == "priority" {
				valFG = pal.SemanticColor(it.propValue)
			}
			c.Screen.DrawTruncated(padX+22, y, contentW-23, it.propValue, valFG, rowBG, 0)

		case itemDirect:
			rec := it.node.Record
			cIcon, cColName := s.Style(rec.Kind)
			cCol := pal.SemanticColor(cColName)
			arrow := "→"
			if it.node.Direction == "in" {
				arrow = "←"
			}
			edgeLbl := arrow + " " + it.node.Edge
			c.Screen.DrawText(padX+1, y, 2, cIcon, cCol, rowBG, vt.AttrBold)
			c.Screen.DrawTruncated(padX+3, y, 16, edgeLbl, pal.Muted, rowBG, 0)
			c.Screen.DrawTruncated(padX+20, y, contentW-36, rec.Title(), pal.Text, rowBG, vt.AttrBold)
			detail := recordSummary(rec)
			c.Screen.DrawTruncated(padX+contentW-15, y, 15, detail, pal.SemanticColor(detail), rowBG, 0)

		case itemIndirect:
			rec := it.node.Record
			cIcon, cColName := s.Style(rec.Kind)
			cCol := pal.SemanticColor(cColName)
			viaIcon, _ := s.Style(it.node.ViaRef.Kind)
			c.Screen.DrawText(padX+1, y, 2, cIcon, cCol, rowBG, vt.AttrBold)
			c.Screen.DrawTruncated(padX+3, y, 12, rec.Kind, cCol, rowBG, 0)
			c.Screen.DrawTruncated(padX+16, y, contentW-44, rec.Title(), pal.Text, rowBG, 0)
			viaTxt := fmt.Sprintf("via %s %s", viaIcon, it.node.ViaLabel)
			c.Screen.DrawTruncated(padX+contentW-27, y, 27, viaTxt, pal.Muted, rowBG, vt.AttrItalic)

		case itemChangeSet:
			if cs := it.changeSet; cs != nil {
				fieldNames := make([]string, 0, len(cs.Changes))
				for _, fc := range cs.Changes {
					fieldNames = append(fieldNames, fc.Field)
				}
				fieldsTxt := strings.Join(fieldNames, ", ")
				if fieldsTxt == "" {
					fieldsTxt = cs.Summary
				}
				undoneTag := ""
				if cs.Undone {
					undoneTag = " [UNDONE]"
				}
				kindCol := pal.Amber
				if cs.EventKind == "record.created" {
					kindCol = pal.Emerald
				} else if cs.EventKind == "record.deleted" {
					kindCol = pal.Rose
				}
				line := fmt.Sprintf("#%d · %s · %s · %s%s", cs.Seq, render.Clock(cs.Timestamp), cs.EventKind, fieldsTxt, undoneTag)
				fg := pal.Text
				if cs.Undone {
					fg = pal.Muted
				}
				c.Screen.DrawText(padX+1, y, 2, "↺", kindCol, rowBG, vt.AttrBold)
				c.Screen.DrawTruncated(padX+3, y, contentW-4, line, fg, rowBG, 0)
			}
		}
		y++
		if i == curIdx {
			y += c.Inset.Draw(it.node.Record.Ref(), render.Rect{X: padX, Y: y, W: contentW, H: avail - 3})
		}
	}
	c.Screen.DrawScrollBadge(padX+contentW, r.Y+1, start, rendered, len(items), pal, pal.Bg)
}

func (p *Page) top(c page.Canvas, contentW, avail, rootInset int, items []rowItem, curIdx int) int {
	view := p.cursor
	rowInset := c.Inset.Height(items[curIdx].node.Record.Ref(), contentW, avail-3)
	if rootInset > 0 || rowInset > 0 {
		view.ScrollHeights(len(items), avail, func(row int, first bool) int {
			h := rowHeight(items, row, first)
			if row == curIdx {
				h += rowInset
			}
			return h
		})
	}
	return view.Top()
}

func drawProjectChips(screen *render.Screen, x, y, maxX int, ref domain.Ref, pal render.Palette, s page.Snapshot) int {
	for _, proj := range s.Projects(ref) {
		if x >= maxX-6 {
			break
		}
		icon := cmp.Or(strings.TrimSpace(proj.StringProp("icon")), "◈")
		col := pal.SemanticColor(cmp.Or(strings.TrimSpace(proj.StringProp("color")), "cyan"))
		lbl := icon + " " + render.Truncate(proj.Title(), 16)
		x = screen.DrawBadge(x, y, maxX, lbl, pal.Bg, col, true) + 1
	}
	return x
}

func tagColor(name string, pal render.Palette, s page.Snapshot) vt.Color {
	want := strings.ToLower(domain.NormalizeTagName(name))
	for tg := range s.Records("tag") {
		if strings.ToLower(tg.StringProp("name")) == want {
			return pal.SemanticColor(cmp.Or(tg.StringProp("color"), "pink"))
		}
	}
	return pal.Pink
}

func inlineDotRows(rec domain.Record, s page.Snapshot) int {
	dots, opts := s.Dots(rec)
	if opts.Style == domain.DotStyleOff || opts.ErrMsg != "" {
		return 0
	}
	if opts.FocusIdx >= 0 && opts.FocusIdx < len(dots) && !opts.Loading {
		return 2
	}
	if len(dots) == 0 && !opts.Loading {
		return 0
	}
	return 1
}

func drawInlineDots(screen *render.Screen, x, y, w, rows int, rec domain.Record, pal render.Palette, s page.Snapshot) {
	if rows == 0 {
		return
	}
	dots, opts := s.Dots(rec)
	opts.RowBG, opts.EmptyHint = pal.Bg, ""
	render.DrawDotStrip(screen, x, y, w, dots, pal, opts)
	if rows == 2 {
		if dot, ok := s.FocusedDot(); ok {
			render.DrawDotDetail(screen, x, y+1, w, dot, pal, pal.Bg)
		}
	}
}

func recordSummary(rec domain.Record) string {
	for _, k := range []string{"status", "runStatus", "priority", "key", "harness", "category"} {
		if v := strings.TrimSpace(rec.StringProp(k)); v != "" {
			return v
		}
	}
	return rec.Kind
}
