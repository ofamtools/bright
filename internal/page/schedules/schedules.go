// Package schedules is the Schedules page: the configured schedules, and everything that is
// running in the background.
package schedules

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/render"
	"bright/internal/vt"
)

type Page struct{ cursor list.List }

// Spec registers the page.
func Spec() page.Spec {
	return page.Spec{
		New:  func() page.Page { return &Page{} },
		Keys: []page.Key{{Name: "enter", Mode: "normal", Intent: page.Command{Name: "edit"}}},
	}
}

func rows(s page.Snapshot) []domain.Record {
	out := slices.Collect(s.Records("schedule"))
	out = append(out, domain.RunningServices(s.Records("service"))...)
	for r := range s.Records("run") {
		if st := r.StringProp("status"); st == "running" || st == "needs_input" {
			out = append(out, r)
		}
	}
	for r := range s.Records("pomodoro") {
		if st := r.StringProp("state"); st == "focus" || st == "break" || st == "paused" {
			out = append(out, r)
		}
	}
	return out
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	all := rows(s)
	at := p.cursor.At(len(all))
	f := page.Facts{Cursor: page.Cursor{At: at, Size: len(all), Chrome: 8, RowHeight: 1, InHistory: true}}
	if len(all) > 0 {
		f.Focused, f.HasFocused = all[at], true
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Select:
		p.cursor.Select(in.Index, len(rows(s)))
	case page.Command: // "edit"
		return []page.Effect{page.Form{Record: p.Facts(s).Focused}}
	}
	return nil
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	r, pal := c.Area, c.Palette
	if r.W < 24 || r.H < 10 {
		return
	}
	padX := r.X + 3
	contentW := r.W - 6
	y := r.Y + 1

	enabledScheds, scheds := 0, 0
	for sc := range s.Records("schedule") {
		scheds++
		if sc.BoolProp("enabled") {
			enabledScheds++
		}
	}
	livePanes := 0
	for pane := range s.LivePanes() {
		if pane.BoolProp("alive") {
			livePanes++
		}
	}

	c.Screen.DrawText(padX, y, contentW, "Schedules & Background Monitor", pal.Text, pal.Bg, vt.AttrBold)
	y++
	c.Screen.DrawTruncated(padX, y, contentW,
		fmt.Sprintf("%d/%d schedules active · %d running services · %d live panes · space toggle · r run now · n new · x stop svc · enter edit",
			enabledScheds, scheds, len(domain.RunningServices(s.Records("service"))), livePanes),
		pal.Muted, pal.Bg, 0)
	y += 2

	all := rows(s)
	if len(all) == 0 {
		c.Screen.DrawText(padX, y+1, contentW, "No schedules or background jobs running. Press n to create a schedule.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	cur := p.cursor.At(len(all))
	lastKind := ""
	for i, rec := range all {
		if y >= r.Y+r.H-2 {
			break
		}
		if rec.Kind != lastKind {
			if lastKind != "" {
				y++
			}
			secTitle := strings.ToUpper(rec.Kind) + "S"
			secCol := pal.Blue
			switch rec.Kind {
			case "schedule":
				secTitle = "CONFIGURED SCHEDULES"
				secCol = pal.Cyan
			case "service":
				secTitle = "RUNNING BACKGROUND SERVICES"
				secCol = pal.Emerald
			case "run":
				secTitle = "ACTIVE PIPELINE RUNS"
				secCol = pal.Amber
			case "pomodoro":
				secTitle = "ACTIVE TIMERS"
				secCol = pal.Violet
			}
			c.Screen.DrawText(padX, y, contentW, secTitle, secCol, pal.Bg, vt.AttrBold)
			y++
			c.Screen.DrawHLine(padX, y, contentW, pal.Border, pal.Bg)
			y++
			lastKind = rec.Kind
		}
		sel := i == cur && c.Live
		bg := pal.Bg
		if sel {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		starred := s.Starred(rec)
		gx := c.Screen.DrawStarGutter(padX, y, starred, bg, pal)
		icon, col := s.Style(rec.Kind)
		c.Screen.DrawText(gx, y, 2, icon, pal.SemanticColor(col), bg, vt.AttrBold)
		titleFG, titleAttr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)
		c.Screen.DrawTruncated(gx+2, y, 28, rec.Title(), titleFG, bg, titleAttr)

		var detail string
		switch rec.Kind {
		case "schedule":
			en := "OFF"
			if rec.BoolProp("enabled") {
				en = "ON"
			}
			detail = fmt.Sprintf("[%s] every %ds · %s · runs=%d · last=%s",
				en, rec.IntProp("everySeconds"), rec.StringProp("action"), rec.IntProp("runCount"), cmp.Or(rec.StringProp("lastStatus"), "idle"))
		case "service":
			detail = fmt.Sprintf("[%s] %s · pane=%s · o open · x stop · X ask",
				strings.ToUpper(rec.StringProp("status")), cmp.Or(rec.StringProp("url"), rec.StringProp("command")), s.PaneTitle(rec.StringProp("paneId")))
		case "run":
			detail = fmt.Sprintf("[%s] step=%s · %s", rec.StringProp("status"), rec.StringProp("currentStep"), rec.StringProp("summary"))
		case "pomodoro":
			rem := rec.IntProp("remainingSec")
			detail = fmt.Sprintf("[%s] %02d:%02d remaining", strings.ToUpper(rec.StringProp("state")), rem/60, rem%60)
		}
		c.Screen.DrawTruncated(padX+33, y, max(10, contentW-34), detail, pal.TextDim, bg, 0)
		y++
	}
}
