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

type Page struct {
	cursor       list.List
	lastW, lastH int
}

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
	var followed []string
	known := false
	if f, ok := s.(page.RunFollower); ok {
		followed, known = f.FollowedRuns()
	}
	for r := range s.Records("run") {
		if known && domain.RunLeftBehind(r, slices.Contains(followed, r.ID), s.Now()) {
			continue // Pipelines lists it under "needs you"
		}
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

func rowHeight(all []domain.Record, row int, first bool) int {
	if first {
		return 3 // section title + rule + row
	}
	if row > 0 && all[row].Kind != all[row-1].Kind {
		return 4 // blank spacer + section title + rule + row
	}
	return 1
}

func (p *Page) settle(s page.Snapshot) {
	if p.lastW < 24 || p.lastH < 10 {
		return
	}
	all := rows(s)
	avail := max(1, p.lastH-6)
	p.cursor.SettleHeights(len(all), avail, func(row int, first bool) int {
		return rowHeight(all, row, first)
	})
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	all := rows(s)
	at := p.cursor.At(len(all))
	vt, vb := p.cursor.ViewRange(len(all))
	f := page.Facts{
		Cursor: page.Cursor{
			At: at, Size: len(all), Chrome: 8, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true, InHistory: true,
		},
	}
	if len(all) > 0 {
		f.Focused, f.HasFocused = all[at], true
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Select:
		p.cursor.Select(in.Index, len(rows(s)))
		p.settle(s)
	case page.Reveal:
		all := rows(s)
		if at := slices.IndexFunc(all, func(r domain.Record) bool { return r.Ref() == in.Record.Ref() }); at >= 0 {
			p.cursor.Select(at, len(all))
			p.settle(s)
		}
	case page.Click:
		switch in.Kind {
		case "row", "section":
			p.cursor.Select(in.Index, len(rows(s)))
			p.settle(s)
		}
	case page.JumpRoot:
		all := rows(s)
		cur := p.cursor.At(len(all))
		next := list.JumpRootIndex(cur, len(all), in.Delta, func(i int) bool {
			return i == 0 || all[i].Kind != all[i-1].Kind
		})
		p.cursor.Select(next, len(all))
		p.settle(s)
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.settle(s)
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
	c.Screen.AddHit(render.HitZone{
		Rect:  render.Rect{X: r.X, Y: y, W: r.W, H: max(1, r.Y+r.H-y)},
		Scope: "page", Kind: "region", ID: "list",
	})
	if len(all) == 0 {
		c.Screen.DrawText(padX, y+1, contentW, "No schedules or background jobs running. Press n to create a schedule.", pal.Muted, pal.Bg, vt.AttrItalic)
		return
	}
	view := p.cursor
	if p.lastH == 0 {
		view.SettleHeights(len(all), max(1, r.H-6), func(row int, first bool) int {
			return rowHeight(all, row, first)
		})
	}
	cur := view.At(len(all))
	start := view.Top()
	bottom := r.Y + r.H - 2
	lastKind := ""
	rendered := 0
	for i := start; i < len(all); i++ {
		rec := all[i]
		if i > start && y+rowHeight(all, i, false) > bottom {
			break
		}
		if y >= bottom {
			break
		}
		rendered++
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
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1},
				Scope: "page", Kind: "section", ID: rec.Kind, Index: i,
			})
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
		rowEnd := page.DrawRightDots(c.Screen, padX+42, padX+contentW, y, rec, bg, pal, s)
		c.Screen.DrawTruncated(padX+33, y, max(10, rowEnd-(padX+33)), detail, pal.TextDim, bg, 0)
		c.Screen.MarkRecord(rec, render.Rect{X: padX, Y: y, W: contentW, H: 1})
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1},
			Scope: "page", Kind: "row", ID: rec.ID, Index: i,
		})
		y++
	}
	c.Screen.DrawScrollBadge(padX+contentW, r.Y+1, start, rendered, len(all), pal, pal.Bg)
}
