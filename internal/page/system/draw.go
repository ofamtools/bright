package system

import (
	"cmp"
	"fmt"
	"math"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

const (
	partLines = 3 // of one part on a wide page: number and meter, note, space
	partsW    = 34
	sizeW     = 6
	ageW      = 4
	safetyW   = 7
	gap       = 2
)

// layout is where everything is, counted from the corner of the page.
type layout struct {
	wide               bool
	x, w               int // the list
	headY, topY, rows  int
	detailY, detailRow int
	footY              int
}

func (p *Page) layout() layout {
	lay := layout{wide: p.w >= 110, footY: p.h - 1, detailRow: 5}
	lay.x, lay.w, lay.headY = 2, p.w-4, 7
	if lay.wide {
		lay.x, lay.w, lay.headY = partsW+5, p.w-partsW-7, 3
	}
	if p.h < 24 {
		lay.detailRow = 3
	}
	lay.topY = lay.headY + 1
	lay.detailY = lay.footY - 1 - lay.detailRow
	lay.rows = max(1, lay.detailY-1-lay.topY)
	return lay
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	c.Screen.FillRect(r, ' ', pal.Text, pal.Bg, 0)
	if r.W < 40 || r.H < 14 {
		c.Screen.DrawTruncated(r.X+1, r.Y+1, r.W-2, "This page needs more room", pal.Muted, pal.Bg, 0)
		return
	}
	lay := p.layout()
	end := r.X + 2
	if !c.Tabbed {
		end = c.Screen.DrawText(end, r.Y+1, r.W, "System", pal.Text, pal.Bg, vt.AttrBold) + 3
	}
	note, noteCol := "what uses the computer, the biggest first", pal.Muted
	switch {
	case p.err != "":
		note, noteCol = "It could not be read: "+p.err, pal.Rose
	case !p.loaded:
		note = "Measuring…"
	case p.view.Sizing:
		note += " · measuring the disk…"
	}
	c.Screen.DrawTruncated(end, r.Y+1, r.X+r.W-end-2, note, noteCol, pal.Bg, 0)
	p.drawParts(c, lay)
	p.drawRows(c, s, lay)
	p.drawDetail(c, s, lay)
	c.Screen.DrawTruncated(r.X+2, r.Y+lay.footY, r.W-4, p.hints(), pal.Muted, pal.Bg, 0)
}

func (p *Page) hints() string {
	if p.side == sideParts {
		return "j/k part · l list · r measure again · f " + p.filterHint()
	}
	out := []string{"j/k row"}
	row, ok := p.row()
	if ok && len(row.Children) > 0 {
		out = append(out, "enter open, close")
	}
	switch {
	case row.Offers(domain.SystemKill):
		out = append(out, "x end by force")
	case row.Offers(domain.SystemStop):
		out = append(out, "x stop")
	case row.Offers(domain.SystemAllow):
		out = append(out, "x look at its commands")
	case row.Offers(domain.SystemFree):
		out = append(out, "x free")
	}
	if row.Offers(domain.SystemRevoke) {
		out = append(out, "t take back your yes")
	}
	if row.Offers(domain.SystemTrim) {
		out = append(out, "t trim")
	}
	if row.PaneID != "" {
		out = append(out, "a pane")
	}
	return strings.Join(append(out, "f "+p.filterHint(), "h parts", "r measure again"), " · ")
}

func (p *Page) filterHint() string {
	if p.canOnly {
		return "show all"
	}
	return "only what can go"
}

func (p *Page) meter(part string) domain.SystemMeter {
	for _, m := range p.view.Meters {
		if m.Part == part {
			return m
		}
	}
	return domain.SystemMeter{Part: part, Name: map[string]string{domain.PartCPU: "CPU", domain.PartMemory: "Memory", domain.PartDisk: "Disk"}[part]}
}

func levelColor(level string, pal render.Palette) vt.Color {
	switch level {
	case "error":
		return pal.Rose
	case "warn":
		return pal.Amber
	}
	return pal.Sky
}

func (p *Page) drawParts(c page.Canvas, lay layout) {
	r, pal := c.Area, c.Palette
	w, lines := partsW, partLines
	if !lay.wide {
		w, lines = r.W-4, 1
	}
	for i, part := range parts {
		m := p.meter(part)
		x, y := r.X+2, r.Y+3+i*lines
		bg, attr := pal.Bg, vt.Attr(0)
		if i == p.part {
			bg, attr = pal.SurfaceHi, vt.AttrBold
			if p.side == sideParts && c.Live {
				bg = pal.FocusBg
			}
		}
		height := min(lines, 2)
		c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: height}, ' ', pal.Text, bg, 0)
		for dy := range height {
			if bg == pal.FocusBg {
				c.Screen.SetCell(x, y+dy, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		number, note, col := "–", "not known yet", levelColor(m.Level, pal)
		if m.Known {
			number, note = fmt.Sprintf("%.0f%%", m.Percent), m.Note
		}
		c.Screen.DrawText(x+2, y, 7, m.Name, pal.Text, bg, attr)
		c.Screen.DrawText(x+10, y, 4, fmt.Sprintf("%4s", number), col, bg, vt.AttrBold)
		barX, barW := x+16, 16
		if !lay.wide {
			barW = 20
			c.Screen.DrawTruncated(barX+barW+2, y, w-barW-18, note, pal.TextDim, bg, 0)
		} else {
			c.Screen.DrawTruncated(x+2, y+1, w-3, note, pal.TextDim, bg, 0)
		}
		full := 0
		if m.Known {
			full = int(math.Round(max(0, min(100, m.Percent)) / 100 * float64(barW)))
		}
		for j := range barW {
			mark, fg := '█', col
			if j >= full {
				mark, fg = '░', pal.Border
			}
			c.Screen.SetCell(barX+j, y, vt.Cell{Rune: mark, FG: fg, BG: bg, Width: 1})
		}
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: y, W: w, H: height}, Scope: "page", Kind: "part", ID: part, Index: i})
	}
}

// columns are the places of the texts in a row of this width. A column without room has width 0.
type columns struct{ name, purpose, belongs, purposeX, belongsX, numberX, ageX, safetyX int }

func placeColumns(w int) columns {
	var col columns
	col.safetyX = w - safetyW
	col.ageX = col.safetyX - gap - ageW
	col.numberX = col.ageX - gap - sizeW
	room := col.numberX - gap - 2 // after the bar
	switch {
	case room >= 64:
		col.name, col.purpose = room*30/100, room*36/100
		col.belongs = room - col.name - col.purpose - 2*gap
	case room >= 44:
		col.name = room * 45 / 100
		col.purpose = room - col.name - gap
	default:
		col.name = room
	}
	col.purposeX = 2 + col.name + gap
	col.belongsX = col.purposeX + col.purpose + gap
	return col
}

func (p *Page) drawRows(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal := c.Area, c.Palette
	x, w, col := r.X+lay.x, lay.w, placeColumns(lay.w)
	part := parts[p.part]
	disk := part == domain.PartDisk
	first, number, age := "PROGRAM", "SIZE", "RUNS"
	if part == domain.PartCPU {
		number = "SHARE"
	}
	if disk {
		first, age = "PLACE", "USED"
	}
	y := r.Y + lay.headY
	head := func(at, width int, text string) { c.Screen.DrawTruncated(x+at, y, width, text, pal.Cyan, pal.Bg, 0) }
	c.Screen.DrawText(x+2, y, col.name, first, pal.Cyan, pal.Bg, vt.AttrBold)
	head(col.purposeX, col.purpose, "WHAT IT IS")
	head(col.belongsX, col.belongs, map[bool]string{true: "KNOWN BY", false: "BELONGS TO"}[disk])
	head(col.numberX, sizeW, fmt.Sprintf("%*s", sizeW, number))
	head(col.ageX, ageW, age)
	head(col.safetyX, safetyW, "SAFE?")
	if len(p.lines) == 0 && p.loaded {
		text := "Nothing to show here."
		if p.canOnly {
			text = "Nothing here can go. f shows everything."
		}
		c.Screen.DrawTruncated(x+2, r.Y+lay.topY, w-2, text, pal.Muted, pal.Bg, 0)
	}
	cur, top := p.lists[p.part].At(len(p.lines)), p.lists[p.part].Top()
	shown := min(lay.rows, len(p.lines)-top)
	for i := range shown {
		l := p.lines[top+i]
		ly := r.Y + lay.topY + i
		bg, attr := pal.Bg, vt.Attr(0)
		if top+i == cur {
			bg, attr = pal.SurfaceHi, vt.AttrBold
			if p.side == sideRows && c.Live {
				bg = pal.FocusBg
			}
			c.Screen.FillRect(render.Rect{X: x, Y: ly, W: w, H: 1}, ' ', pal.Text, bg, 0)
			if bg == pal.FocusBg {
				c.Screen.SetCell(x, ly, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
			}
		}
		name := strings.Repeat("  ", l.depth)
		switch {
		case l.open:
			name += "▾ "
		case len(l.row.Children) > 0:
			name += "▸ "
		default:
			name += "  "
		}
		name += l.row.Name
		if n := l.row.Count(); n > 0 && !l.open {
			name += fmt.Sprintf(" +%d", n)
		}
		c.Screen.DrawTruncated(x+2, ly, col.name, name, pal.Text, bg, attr)
		c.Screen.DrawTruncated(x+col.purposeX, ly, col.purpose, l.row.Purpose, pal.TextDim, bg, 0)
		c.Screen.DrawTruncated(x+col.belongsX, ly, col.belongs, l.row.Belongs, belongsColor(l.row, pal), bg, 0)
		value, since := domain.SystemSize(l.row.Bytes), l.row.Started
		if part == domain.PartCPU {
			value = domain.SystemPercent(l.row.CPU)
		}
		if disk {
			since = l.row.Used
			if l.row.Measured.IsZero() {
				value = "?"
			}
		}
		c.Screen.DrawText(x+col.numberX, ly, sizeW, fmt.Sprintf("%*s", sizeW, value), pal.Text, bg, attr)
		c.Screen.DrawText(x+col.ageX, ly, ageW, fmt.Sprintf("%*s", ageW, domain.AgeSince(since, s.Now())), pal.TextDim, bg, 0)
		c.Screen.DrawText(x+col.safetyX, ly, safetyW, l.row.Safety, safetyColor(l.row.Safety, pal), bg, attr)
		c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: x, Y: ly, W: w, H: 1}, Scope: "page", Kind: "row", ID: l.row.ID, Index: top + i})
	}
	c.Screen.DrawScrollBadge(x+w, r.Y+1, top, shown, len(p.lines), pal, pal.Bg)
}

func safetyColor(safety string, pal render.Palette) vt.Color {
	switch safety {
	case domain.SystemSafe:
		return pal.Emerald
	case domain.SystemCareful:
		return pal.Amber
	}
	return pal.Slate
}

func belongsColor(row domain.SystemRow, pal render.Palette) vt.Color {
	switch row.Group {
	case "pane":
		return pal.Violet
	case "bright":
		return pal.Sky
	case "leftover":
		return pal.Emerald
	}
	return pal.TextDim
}

// drawDetail says everything about the chosen row, and what the tools could not say.
func (p *Page) drawDetail(c page.Canvas, s page.Snapshot, lay layout) {
	r, pal := c.Area, c.Palette
	x, w, y := r.X+lay.x+2, lay.w-2, r.Y+lay.detailY
	c.Screen.DrawHLine(r.X+lay.x, y-1, lay.w, pal.Border, pal.Bg)
	bottom := y + lay.detailRow
	put := func(text string, fg vt.Color) {
		if text != "" && y < bottom {
			c.Screen.DrawTruncated(x, y, w, text, fg, pal.Bg, 0)
			y++
		}
	}
	if row, ok := p.row(); ok {
		end := c.Screen.DrawText(x, y, w, row.Safety, safetyColor(row.Safety, pal), pal.Bg, vt.AttrBold)
		c.Screen.DrawTruncated(end+2, y, x+w-end-2, row.Reason, pal.Text, pal.Bg, 0)
		y++
		facts := row.Name
		if row.PID > 0 {
			facts += fmt.Sprintf(" · pid %d · runs %s · CPU %s · memory %s", row.PID, cmp.Or(domain.AgeSince(row.Started, s.Now()), "?"), domain.SystemPercent(row.CPU), domain.SystemSize(row.Bytes))
			if n := row.Count(); n > 0 {
				facts += fmt.Sprintf(" (%s its own, %d below it)", domain.SystemSize(row.OwnBytes), n)
			}
		} else if age := domain.AgeSince(row.Measured, s.Now()); age != "" {
			facts += " · measured " + strings.Replace(age+" ago", "now ago", "just now", 1)
		}
		put(facts, pal.TextDim)
		put(row.Loses, pal.TextDim)
		if n := len(row.Paths); n > 0 {
			where := domain.ShortCwd(row.Paths[0])
			if n > 1 {
				where += fmt.Sprintf(" and %d more", n-1)
			}
			put(where, pal.TextDim)
		} else {
			whose := " · belongs to "
			if row.Group == "tool" {
				whose = " · "
			}
			put(row.Purpose+whose+row.Belongs, pal.TextDim)
		}
	}
	if len(p.view.Problems) > 0 {
		y = min(y, bottom-1)
		c.Screen.FillRect(render.Rect{X: x, Y: y, W: w, H: 1}, ' ', pal.Text, pal.Bg, 0)
		text := strings.Join(p.view.Problems, " · ")
		if runewidth.StringWidth(text) > w && len(p.view.Problems) > 1 {
			text = fmt.Sprintf("%s · and %d more", p.view.Problems[0], len(p.view.Problems)-1)
		}
		c.Screen.DrawTruncated(x, y, w, text, pal.Amber, pal.Bg, 0)
	}
}
