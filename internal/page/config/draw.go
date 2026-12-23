package config

import (
	"cmp"
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
)

const rowsTop = 3 // lines above the first row

// fits is false when the area is too small to draw.
func fits(w, h int) bool { return w >= 30 && h >= 10 }

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if !fits(r.W, r.H) {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	tx := padX
	for i, t := range tabs() {
		if i == p.tab {
			tx = c.Screen.DrawBadge(tx, y, padX+contentW, t.label, pal.Bg, pal.Accent, true) + 1
		} else {
			tx = c.Screen.DrawText(tx, y, 12, t.label+" ", pal.Muted, pal.Bg, 0) + 1
		}
	}
	if filter := strings.TrimSpace(p.search.Text()); filter != "" {
		tx = c.Screen.DrawBadge(tx+1, y, padX+contentW, fmt.Sprintf("FILTER: %s · esc clear", filter), pal.Bg, pal.Amber, true) + 1
	}
	c.Screen.DrawText(padX+contentW-42, y, 42, "h/l tabs · / filter · enter edit/toggle", pal.Muted, pal.Bg, 0)
	y = r.Y + rowsTop

	rows := p.records(s)
	cur, start, rendered := p.rows.At(len(rows)), p.rows.Top(), 0
	for i := start; i < len(rows); i++ {
		if y >= r.Y+r.H-1 {
			break
		}
		rec := rows[i]
		rendered++
		selected := c.Live && i == cur
		bg := pal.Bg
		if selected {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		starred := s.Starred(rec)
		gx := c.Screen.DrawStarGutter(padX, y, starred, bg, pal)
		icon, col := s.Style(rec.Kind)
		c.Screen.DrawText(gx, y, 2, icon, pal.SemanticColor(col), bg, vt.AttrBold)
		titleFG, titleAttr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
		c.Screen.DrawTruncated(gx+2, y, 20, rec.Title(), titleFG, bg, titleAttr)
		c.Screen.DrawTruncated(gx+23, y, 26, rec.ID, pal.Muted, bg, 0)
		c.Screen.DrawTruncated(gx+50, y, max(8, padX+contentW-(gx+50)), summary(rec), pal.TextDim, bg, 0)
		y++
	}
	c.Screen.DrawScrollBadge(padX+contentW, r.Y+2, start, rendered, len(rows), pal, pal.Bg)
}

// summary is what a row says after the title and ID.
func summary(rec domain.Record) string {
	switch rec.Kind {
	case "mode":
		en := "OFF"
		if rec.BoolProp("enabled") {
			en = "ON"
		}
		return fmt.Sprintf("[%s] target=%s · %s", en, rec.StringProp("targetKind"), rec.StringProp("description"))
	case "binding":
		en := "ON"
		if enabled, ok := rec.Props["enabled"].(bool); ok && !enabled {
			en = "OFF"
		}
		when := rec.StringProp("when")
		if when != "" {
			when = " · " + when
		}
		return fmt.Sprintf("[%s] %s · %s · %s%s", en, rec.StringProp("key"), rec.StringProp("mode"), rec.StringProp("action"), when)
	case "profile":
		return fmt.Sprintf("harness=%s model=%s effort=%s perm=%s", rec.StringProp("harness"), rec.StringProp("model"), rec.StringProp("effort"), rec.StringProp("permissionMode"))
	case "schedule":
		en := "OFF"
		if rec.BoolProp("enabled") {
			en = "ON"
		}
		return fmt.Sprintf("[%s] every %ds · %s · runs=%d · %s", en, rec.IntProp("everySeconds"), rec.StringProp("action"), rec.IntProp("runCount"), rec.StringProp("lastStatus"))
	case "pomodoro":
		rem := rec.IntProp("remainingSec")
		return fmt.Sprintf("[%s] %02d:%02d · focus=%dm break=%dm · cycles=%d · bg=%s", strings.ToUpper(rec.StringProp("state")), rem/60, rem%60, rec.IntProp("focusMinutes"), rec.IntProp("breakMinutes"), rec.IntProp("cyclesCompleted"), rec.StringProp("focusBg"))
	case "theme":
		return fmt.Sprintf("bg=%s accent=%s focus=%s", rec.StringProp("bg"), rec.StringProp("accent"), rec.StringProp("focus"))
	}
	return cmp.Or(rec.StringProp("value"), rec.StringProp("description"))
}
