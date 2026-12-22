package app

import (
	"fmt"
	"strings"

	"bright/internal/render"
	"bright/internal/vt"
)

// drawConfigPage renders the live Config Studio for Modes, Bindings, Themes, Settings & Harnesses.
func (a *App) drawConfigPage(r render.Rect, pal render.Palette) {
	if r.W < 30 || r.H < 10 {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	tabs := []string{"Modes", "Bindings", "Themes", "Settings", "Profiles", "Schedules", "Pomodoros"}
	tx := padX
	for i, t := range tabs {
		if i == a.ui.cfgTabIdx%7 {
			tx = a.screen.DrawBadge(tx, y, padX+contentW, t, pal.Bg, pal.Accent, true) + 1
		} else {
			tx = a.screen.DrawText(tx, y, 12, t+" ", pal.Muted, pal.Bg, 0) + 1
		}
	}
	if cfgFilter := strings.TrimSpace(a.ui.cfgSearchBuf.String()); cfgFilter != "" {
		tx = a.screen.DrawBadge(tx+1, y, padX+contentW, fmt.Sprintf("FILTER: %s · esc clear", cfgFilter), pal.Bg, pal.Amber, true) + 1
	}
	a.screen.DrawText(padX+contentW-42, y, 42, "h/l tabs · / filter · enter edit/toggle", pal.Muted, pal.Bg, 0)
	y += 2

	rows := a.configTabRows()
	cur := clampIdx(a.ui.cfgRowIdx, len(rows))
	cfgAvail := max(1, (r.Y+r.H-1)-y)
	cfgStart := a.computeScrollWindow(fmt.Sprintf("cfg_%d", a.ui.cfgTabIdx%7), cur, len(rows), cfgAvail)
	cfgRendered := 0
	for i := cfgStart; i < len(rows); i++ {
		if y >= r.Y+r.H-1 {
			break
		}
		rec := rows[i]
		cfgRendered++
		selected := !a.tasksModalOpen() && i == cur
		bg := pal.Bg
		if selected {
			bg = pal.FocusBg
			a.screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, bg, 0)
			a.screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		starred := a.isRecordStarred(rec)
		gx := a.drawStarGutter(padX, y, starred, bg, pal)
		rIcon, rCol, _ := a.nounStyle(rec.Kind, pal)
		a.screen.DrawText(gx, y, 2, rIcon, rCol, bg, vt.AttrBold)
		titleFG, titleAttr := starredTextStyle(starred, pal.Text, vt.AttrBold, pal)
		a.screen.DrawTruncated(gx+2, y, 20, rec.Title(), titleFG, bg, titleAttr)
		a.screen.DrawTruncated(gx+23, y, 26, rec.ID, pal.Muted, bg, 0)
		summary := rec.StringProp("value")
		if summary == "" {
			summary = rec.StringProp("description")
		}
		switch rec.Kind {
		case "mode":
			en := "OFF"
			if rec.BoolProp("enabled") {
				en = "ON"
			}
			summary = fmt.Sprintf("[%s] target=%s · %s", en, rec.StringProp("targetKind"), rec.StringProp("description"))
		case "binding":
			en := "ON"
			if enabled, ok := rec.Props["enabled"].(bool); ok && !enabled {
				en = "OFF"
			}
			when := rec.StringProp("when")
			if when != "" {
				when = " · " + when
			}
			summary = fmt.Sprintf("[%s] %s · %s · %s%s", en, rec.StringProp("key"), rec.StringProp("mode"), rec.StringProp("action"), when)
		case "profile":
			summary = fmt.Sprintf("harness=%s model=%s effort=%s perm=%s", rec.StringProp("harness"), rec.StringProp("model"), rec.StringProp("effort"), rec.StringProp("permissionMode"))
		case "schedule":
			en := "OFF"
			if rec.BoolProp("enabled") {
				en = "ON"
			}
			summary = fmt.Sprintf("[%s] every %ds · %s · runs=%d · %s", en, rec.IntProp("everySeconds"), rec.StringProp("action"), rec.IntProp("runCount"), rec.StringProp("lastStatus"))
		case "pomodoro":
			rem := rec.IntProp("remainingSec")
			summary = fmt.Sprintf("[%s] %02d:%02d · focus=%dm break=%dm · cycles=%d · bg=%s", strings.ToUpper(rec.StringProp("state")), rem/60, rem%60, rec.IntProp("focusMinutes"), rec.IntProp("breakMinutes"), rec.IntProp("cyclesCompleted"), rec.StringProp("focusBg"))
		case "theme":
			summary = fmt.Sprintf("bg=%s accent=%s focus=%s", rec.StringProp("bg"), rec.StringProp("accent"), rec.StringProp("focus"))
		}
		a.screen.DrawTruncated(gx+50, y, max(8, padX+contentW-(gx+50)), summary, pal.TextDim, bg, 0)
		y++
	}
	a.drawScrollBadge(padX+contentW, r.Y+2, cfgStart, cfgRendered, len(rows), pal, pal.Bg)
}
