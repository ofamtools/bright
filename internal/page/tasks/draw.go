package tasks

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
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
	views := taskViews(all, idx)
	modalOpen := !c.Live
	base := p.baseTasks(s)
	if modalOpen {
		base = all
	}
	fv := p.foldViewFor(base, s)
	folding := p.foldingEnabled(s)
	tasks := fv.rows()
	curIdx := p.b.at(len(tasks))
	split := p.canSplit(s)

	c.Screen.FillRect(render.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, ' ', pal.Text, pal.Surface, 0)
	tx := c.Screen.DrawText(r.X+1, r.Y, min(7, r.W), "Tasks ", pal.Text, pal.Surface, vt.AttrBold) + 1
	maxX := r.X + r.W - 1
	for i, v := range views {
		if tx >= maxX {
			break
		}
		label := fmt.Sprintf("%s (%d)", viewLabels[i], len(v))
		if i == p.view {
			tx = c.Screen.DrawBadge(tx, r.Y, maxX, "["+label+"]", pal.Bg, pal.Accent, true) + 1
		} else {
			fg := pal.TextDim
			var attr vt.Attr
			if i == 2 && len(v) > 0 {
				fg = pal.Amber
				attr = vt.AttrBold
			}
			tx = c.Screen.DrawTruncated(tx, r.Y, max(0, maxX-tx), label, fg, pal.Surface, attr) + 2
		}
	}
	today := todayISO(s)
	todayCnt := len(domain.TasksOnDate(all, all, today))
	if tx < maxX {
		tLbl := fmt.Sprintf("☀ Today (%d)", todayCnt)
		if p.todayOnly {
			d := cmp.Or(p.todayDate, today)
			if d != today {
				tLbl = fmt.Sprintf("☀ %s (%d)", d, len(tasks))
			}
			tx = c.Screen.DrawBadge(tx, r.Y, maxX, "["+tLbl+"]", pal.Bg, pal.Amber, true) + 1
		} else {
			tx = c.Screen.DrawTruncated(tx, r.Y, max(0, maxX-tx), tLbl, pal.Amber, pal.Surface, 0) + 2
		}
	}
	if tx+6 < maxX {
		c.Screen.DrawTruncated(tx, r.Y, maxX-tx, "· alt+v view · Y today · space fold · zM/zR all · E expand · m msg", pal.Muted, pal.Surface, 0)
	}
	r.Y++
	r.H--
	if split {
		left := max(36, r.W*42/100)
		right := render.Rect{X: r.X + left, Y: r.Y, W: r.W - left, H: r.H}
		r.W = left
		if len(tasks) == 0 {
			c.Screen.DrawVLine(right.X, right.Y, right.H, pal.Border, pal.Bg)
			c.Screen.DrawTruncated(right.X+3, right.Y+1, max(0, right.W-4), "Select or create a task to inspect its lanes, panes, artifacts and thread.", pal.Muted, pal.Bg, vt.AttrItalic)
		} else {
			t := tasks[curIdx]
			p.drawHub(c, right, t, idx[t.ID], s)
		}
	}
	if len(tasks) == 0 {
		msg := "No tasks yet. Press o or n to create your first task."
		if p.view != 0 || s.Search() != "" || len(all) > 0 {
			msg = "No tasks in " + viewLabels[p.view] + " view — alt+v switch · esc clear"
		}
		c.Screen.DrawTruncated(r.X+1, r.Y, r.W-2, msg, pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	p.drawTaskOutline(c, r, tasks, curIdx, idx, fv, folding, split, modalOpen, s)
}

type outlineBadge struct {
	text string
	col  vt.Color
	bold bool
}

type outlineLayout struct {
	foldX   int
	glyphX  int
	textX   int
	textW   int
	right   int
	hasTags bool
	badges  []outlineBadge
	badgeW  int
	lines   []string
	curRow  int
	curCol  int
}

func (p *Page) layoutOutlineRow(r render.Rect, pal render.Palette, t domain.Record, g hubGroups, fv taskFoldView, folding, selected, editing bool) outlineLayout {
	level := max(1, t.IntProp("level"))
	foldW := 0
	if folding && fv.hasTree() {
		foldW = 2
	}
	foldX := r.X + 1 + render.StarGutterWidth + min(3*(level-1), max(0, r.W-42))
	glyphX := foldX + foldW
	textX := glyphX + 2
	if t.StringProp("todayDate") != "" || p.todayOnly {
		textX += 2
	}
	end := r.X + r.W - 1
	if editing {
		textW := max(1, end-textX)
		caret, _ := p.b.editCaret()
		lines, curRow, curCol := render.WrapCells(p.b.editText(), caret, textW)
		return outlineLayout{
			foldX:  foldX,
			glyphX: glyphX,
			textX:  textX,
			textW:  textW,
			right:  end,
			lines:  lines,
			curRow: curRow,
			curCol: curCol,
		}
	}
	right := end
	if r.W >= 66 {
		right -= 12
	}
	var badges []outlineBadge
	badgeW := 0
	if folding && p.b.isCollapsed(t.ID) {
		if hidden := fv.descendantCount(t.ID); hidden > 0 {
			lbl := fmt.Sprintf("+%d", hidden)
			badges = append(badges, outlineBadge{lbl, pal.Cyan, true})
			badgeW += len([]rune(lbl)) + 1
		}
	}
	if r.W >= 43 {
		open := 0
		for _, rec := range g[2] {
			if rec.Kind == "question" && rec.StringProp("status") == "open" {
				open++
			}
		}
		specs := []struct {
			n    int
			sym  string
			col  vt.Color
			bold bool
		}{
			{len(g[1]), "▸", pal.Cyan, false},
			{len(g[0]), "⟳", pal.Blue, false},
			{len(g[2]), "▤", pal.Emerald, false},
			{len(g[3]), "≡", pal.TextDim, false},
			{open, "?", pal.Amber, true},
		}
		for _, sp := range specs {
			if sp.n > 0 {
				lbl := fmt.Sprintf("%s%d", sp.sym, sp.n)
				badges = append(badges, outlineBadge{lbl, sp.col, sp.bold})
				badgeW += len([]rune(lbl)) + 1
			}
		}
	}
	if badgeW > 0 && right-badgeW-4 > textX+8 {
		right -= badgeW
	} else {
		badges = nil
		badgeW = 0
	}
	right -= 4
	textW := max(1, right-textX)
	hasTags := len(t.Tags()) > 0 && textW > 33
	if hasTags {
		textW -= 16
	}
	title := cmp.Or(t.StringProp("title"), "(empty task)")
	lines := []string{title}
	if selected {
		full := cmp.Or(t.TaskBody(), title)
		lines, _, _ = render.WrapCells(full, 0, textW)
	}
	return outlineLayout{
		foldX:   foldX,
		glyphX:  glyphX,
		textX:   textX,
		textW:   textW,
		right:   right,
		hasTags: hasTags,
		badges:  badges,
		badgeW:  badgeW,
		lines:   lines,
	}
}

func (p *Page) drawTaskOutline(c page.Canvas, r render.Rect, tasks []domain.Record, curIdx int, idx map[string]hubGroups, fv taskFoldView, folding, split, modalOpen bool, s page.Snapshot) {
	pal := c.Palette
	strips := p.index.laneStrips(s)
	today := todayISO(s)
	start := p.outline.Top()
	rendered := 0
	y, end := r.Y, r.X+r.W-1
	taskIcon, taskColorName := s.Style("task")
	for i := start; i < len(tasks); i++ {
		t := tasks[i]
		level := max(1, t.IntProp("level"))
		if level == 1 && i > start {
			y++
		}
		if y >= r.Y+r.H {
			break
		}
		rendered++
		bg := pal.Bg
		selected := i == curIdx && !modalOpen
		editing := p.b.editingTask(t.ID) && !modalOpen
		if selected {
			bg = pal.SurfaceHi
			if !p.hubFocus {
				bg = pal.FocusBg
			}
		}
		lay := p.layoutOutlineRow(r, pal, t, idx[t.ID], fv, folding, selected, editing)
		avail := (r.Y + r.H) - y
		lineStart := 0
		if len(lay.lines) > avail && editing && lay.curRow >= avail {
			lineStart = lay.curRow - avail + 1
		}
		lineEnd := min(len(lay.lines), lineStart+avail)

		status := t.StringProp("status")
		starred := t.BoolProp("starred")
		glyph, col := taskIcon, pal.SemanticColor(taskColorName)
		titleFG := pal.Text
		titleAttr := vt.AttrBold
		if status == "done" {
			glyph = "✓"
			col = pal.Muted
			titleFG = pal.Muted
		} else {
			if status == "in_progress" {
				glyph = "●"
			}
			titleFG, titleAttr = render.StarredText(starred, titleFG, titleAttr, pal)
		}

		for li := lineStart; li < lineEnd; li++ {
			ry := y + (li - lineStart)
			if selected {
				if !p.hubFocus {
					c.Screen.DrawText(r.X, ry, 1, "▌", pal.Focus, bg, vt.AttrBold)
				}
				c.Screen.FillRect(render.Rect{X: r.X + 1, Y: ry, W: r.W - 2, H: 1}, ' ', pal.Text, bg, 0)
			}
			c.Screen.DrawStarGutter(r.X+1, ry, starred && li == 0, bg, pal)
			if li == 0 {
				if folding && fv.hasTree() && fv.hasChildren(t.ID) {
					if p.b.isCollapsed(t.ID) {
						c.Screen.DrawText(lay.foldX, ry, 2, "▸", pal.Cyan, bg, vt.AttrBold)
					} else {
						c.Screen.DrawText(lay.foldX, ry, 2, "▾", pal.Muted, bg, 0)
					}
				}
				c.Screen.DrawText(lay.glyphX, ry, 2, glyph, col, bg, 0)
				if td := t.StringProp("todayDate"); td != "" {
					if td == today {
						c.Screen.DrawText(lay.glyphX+2, ry, 2, "☀", pal.Amber, bg, vt.AttrBold)
					} else {
						c.Screen.DrawText(lay.glyphX+2, ry, 2, "◌", pal.Muted, bg, 0)
					}
				} else if p.todayOnly {
					c.Screen.DrawText(lay.glyphX+2, ry, 2, "◌", pal.Muted, bg, 0)
				}
				if !editing {
					rx := end
					if r.W >= 66 {
						rx -= 12
						c.Screen.DrawTruncated(rx+1, ry, 11, status, pal.SemanticColor(status), bg, 0)
					}
					if lay.badgeW > 0 {
						rx -= lay.badgeW
						bx := rx + 1
						for _, b := range lay.badges {
							var attr vt.Attr
							if b.bold {
								attr = vt.AttrBold
							}
							bx = c.Screen.DrawText(bx, ry, len([]rune(b.text)), b.text, b.col, bg, attr) + 1
						}
					}
					rx -= 4
					c.Screen.DrawText(rx+1, ry, 3, t.StringProp("priority"), pal.SemanticColor(t.StringProp("priority")), bg, vt.AttrBold)
					if lay.hasTags {
						drawTagChips(c.Screen, lay.right-15, ry, lay.right-1, t.Tags(), pal, s)
					}
				}
			}
			if editing {
				c.Screen.DrawText(lay.textX, ry, lay.textW, lay.lines[li], pal.Emerald, bg, vt.AttrBold)
				if li == lay.curRow {
					c.Screen.SetCursor(lay.textX+min(lay.curCol, max(lay.textW-1, 0)), ry, true)
				}
			} else if selected {
				c.Screen.DrawText(lay.textX, ry, lay.textW, lay.lines[li], titleFG, bg, titleAttr)
			} else {
				c.Screen.DrawTruncated(lay.textX, ry, lay.textW, lay.lines[li], titleFG, bg, titleAttr)
			}
		}
		y += lineEnd - lineStart
		if len(strips[t.ID]) > 0 && y < r.Y+r.H {
			sx := lay.textX
			for _, chip := range strips[t.ID] {
				for j, spot := range chip {
					if sx >= end {
						break
					}
					mark, color := spot.cell(j == 0, pal)
					c.Screen.DrawText(sx, y, 1, mark, color, pal.Bg, 0)
					sx++
				}
				sx += 2
			}
			y++
		}
		if !split && selected {
			if dotRows := inlineDotRows(t, s); dotRows > 0 && y+dotRows <= r.Y+r.H {
				drawInlineDots(c.Screen, r.X+2, y, r.W-3, dotRows, t, pal.Bg, pal, s)
				y += dotRows
			}
		}
	}
	if r.W >= 86 {
		c.Screen.DrawScrollBadge(end, r.Y-1, start, rendered, len(tasks), pal, pal.Surface)
	}
}

func tagColor(tagName string, pal render.Palette, s page.Snapshot) vt.Color {
	want := strings.ToLower(domain.NormalizeTagName(tagName))
	for tg := range s.Records("tag") {
		if strings.ToLower(tg.StringProp("name")) == want {
			return pal.SemanticColor(cmp.Or(tg.StringProp("color"), "pink"))
		}
	}
	return pal.Pink
}

func drawTagChips(scr *render.Screen, x, y, maxX int, tags []string, pal render.Palette, s page.Snapshot) {
	for _, tg := range tags {
		if x >= maxX-5 {
			break
		}
		x = scr.DrawBadge(x, y, maxX, "#"+tg, pal.Bg, tagColor(tg, pal, s), true) + 1
	}
}

func inlineDotRows(rec domain.Record, s page.Snapshot) int {
	dots, opts := s.Dots(rec)
	if opts.Style == domain.DotStyleOff || opts.ErrMsg != "" {
		return 0
	}
	if opts.FocusIdx >= 0 {
		return 2
	}
	if len(dots) == 0 && !opts.Loading {
		return 0
	}
	return 1
}

func drawInlineDots(scr *render.Screen, x, y, w, rows int, rec domain.Record, bg vt.Color, pal render.Palette, s page.Snapshot) {
	if rows == 0 {
		return
	}
	dots, opts := s.Dots(rec)
	opts.RowBG = bg
	render.DrawDotStrip(scr, x, y, w, dots, pal, opts)
	if rows == 2 {
		if dot, ok := s.FocusedDot(); ok {
			render.DrawDotDetail(scr, x, y+1, w, dot, pal, bg)
		}
	}
}
