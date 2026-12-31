package usage

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

var (
	text, toned, flag, words = declarative.Text, declarative.Toned, declarative.Flag, declarative.Words
	viewParts                = func() map[string]json.RawMessage {
		var parts map[string]json.RawMessage
		if err := json.Unmarshal(viewRaw, &parts); err != nil {
			panic("usage view.json: " + err.Error())
		}
		return parts
	}()
)

func newPage() *Page {
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p := &Page{cols: 1, statusFilter: "all", sortBy: "provider"}
	p.host = declarative.New(declarative.Spec{
		View: viewParts["page"], Arrange: presenter.NewList, MinW: 20, MinH: 10, Stamp: p.stampPage, Read: p.readPage, Do: noop,
		Painters: map[string]declarative.Painter{"cards": p.paintCards, "inspector": p.paintInspector},
	})
	p.cardHost = declarative.New(declarative.Spec{View: viewParts["card"], Arrange: presenter.NewList, Stamp: p.stampCard, Read: p.readCard, Do: noop})
	p.inspHost = declarative.New(declarative.Spec{View: viewParts["inspector"], Arrange: presenter.NewList, Stamp: p.stampInspector, Read: p.readInspector, Do: noop})
	return p
}

func (p *Page) stampPage(s page.Snapshot) string {
	ver := int64(0)
	if s != nil {
		ver = page.Version(s, "provider_usage", "binding", "setting")
	}
	k := p.kpis
	return fmt.Sprintf("%d|%d|%d|%d|%d|%d|%d|%d|%d|%s|%s|%q|%d|%d",
		ver, k.Total, k.OKCount, k.WarnCount, k.ExhaustCount, k.UnknownCount, k.TotalTokens, k.TotalTurns,
		k.LastChecked.Unix(), p.statusFilter, p.sortBy, p.drawSearch, p.drawW, p.drawNow.Unix()/30)
}

func (p *Page) stampCard(_ page.Snapshot) string {
	item := p.drawCard
	return fmt.Sprintf("%s|%d|%s|%s|%.2f|%.2f|%.2f|%d|%d|%d|%.4f|%s|%d|%t|%t|%t|%d",
		item.ID, item.Rec.Epoch, item.Status, item.Plan, item.SessionPct, item.WeeklyPct, item.DailyPct,
		item.Tokens, item.Turns, item.TurnsToday, item.Cost, item.CheckedAt, p.drawCardW,
		p.drawStar, p.drawCardSel, p.drawCardFocus, p.drawNow.Unix()/30)
}

func (p *Page) stampInspector(_ page.Snapshot) string {
	item, ok := p.focused()
	if !ok {
		return fmt.Sprintf("none|%d|%t|%d|%d", p.pane, p.drawLiv, p.drawInspW, p.drawInspH)
	}
	return fmt.Sprintf("%s|%d|%s|%d|%t|%d|%d|%d",
		item.ID, item.Rec.Epoch, item.CheckedAt, p.pane, p.drawLiv, p.drawInspW, p.drawInspH, p.drawNow.Unix()/30)
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	if c.Area.W < 20 || c.Area.H < 10 {
		return
	}
	p.sync(s)
	p.layout(c.Area.W, c.Area.H)
	p.drawW, p.drawNow, p.drawSearch = c.Area.W, time.Now().UTC(), ""
	if s != nil {
		if !s.Now().IsZero() {
			p.drawNow = s.Now()
		}
		p.drawSearch = strings.TrimSpace(s.Search())
	}
	p.host.Do(page.Settle{W: c.Area.W, H: c.Area.H}, s)
	p.host.Draw(c, s)
}

func (p *Page) readPage(s page.Snapshot) declarative.Reading {
	return declarative.Reading{Values: func() []value.Field {
		k := p.kpis
		statusVal, statusTone := fmt.Sprintf("%d OK", k.OKCount), "emerald"
		switch {
		case k.ExhaustCount > 0:
			statusVal, statusTone = fmt.Sprintf("%d Exhausted", k.ExhaustCount), "rose"
		case k.WarnCount > 0:
			statusVal, statusTone = fmt.Sprintf("%d Warn · %d OK", k.WarnCount, k.OKCount), "amber"
		case k.OKCount == 0:
			statusVal, statusTone = fmt.Sprintf("%d Unsynced", k.UnknownCount), "muted"
		}
		searchBadge := ""
		if p.drawSearch != "" {
			searchBadge = " / " + p.drawSearch + " "
		}
		return []value.Field{
			text("kpi0Val", domain.FormatUsageTokens(k.TotalTokens)),
			text("kpi1Val", domain.FormatUsageCommas(int64(k.TotalTurns))),
			toned("kpi2Val", statusVal, statusTone),
			text("kpi3Val", domain.FormatUsageAgeTime(k.LastChecked, p.drawNow)),
			flag("showRefreshAll", (p.drawW-3)/4-4 >= 22),
			flag("empty", len(p.items) == 0),
			text("statusFilter", p.statusFilter), text("sortBy", p.sortBy),
			text("st0", fmt.Sprintf(" All %d ", k.Total)), text("st1", fmt.Sprintf(" OK %d ", k.OKCount)),
			text("st2", fmt.Sprintf(" Warning %d ", k.WarnCount)), text("st3", fmt.Sprintf(" Exhausted %d ", k.ExhaustCount)),
			text("st4", fmt.Sprintf(" Unknown %d ", k.UnknownCount)), text("searchBadge", searchBadge),
			text("hints", page.JoinHints(
				page.Hint("grid",
					page.MotionKey(s, "col", -1, "h"),
					page.MotionKey(s, "line", 1, "j"),
					page.MotionKey(s, "line", -1, "k"),
					page.MotionKey(s, "col", 1, "l"),
				),
				page.Hint("inspector", page.ActionKeyIn(s, "ui.split.cycle", "minor.trait.split", "tab")),
				page.Hint("refresh",
					page.CommandKey(s, "usage", "refresh_one", 0, "r"),
					page.CommandKey(s, "usage", "refresh_all", 0, "R"),
				),
				page.Hint("filter", page.CommandKey(s, "usage", "cycle_status", 0, "f")),
				page.Hint("sort", page.CommandKey(s, "usage", "cycle_sort", 0, "s")),
				page.Hint("search", page.ActionKey(s, "ui.search.open", "/")),
			)),
		}
	}}
}

func (p *Page) paintCards(at declarative.Place) {
	r, cols := at.Rect, max(1, p.cols)
	visRows, colW, startIdx, rendered := max(1, r.H/cardHeight), max(22, (r.W-(cols-1))/cols), p.cardScroll*cols, 0
	for rowOff := 0; rowOff < visRows && r.Y+(rowOff+1)*cardHeight <= r.Y+r.H; rowOff++ {
		for col := 0; col < cols; col++ {
			idx := startIdx + rowOff*cols + col
			if idx >= len(p.items) {
				break
			}
			cx, cw := r.X+col*(colW+1), colW
			if col == cols-1 {
				cw = max(20, r.X+r.W-cx)
			}
			box, item := render.Rect{X: cx, Y: r.Y + rowOff*cardHeight, W: cw, H: cardHeight}, p.items[idx]
			at.Canvas.Screen.PushOwner(item.Rec.Ref(), item.Title, box)
			at.Canvas.Screen.MarkRecord(item.Rec, box)
			p.drawCard, p.drawCardW, p.drawStar = item, cw, p.starred[item.ID]
			p.drawCardSel, p.drawCardFocus = idx == p.cursor, idx == p.cursor && p.pane == paneCards && at.Canvas.Live
			p.cardHost.Draw(page.Canvas{Screen: at.Canvas.Screen, Area: box, Palette: at.Canvas.Palette, Live: at.Canvas.Live}, nil)
			at.Canvas.Screen.PopOwner()
			rendered++
		}
	}
	if len(p.items) > rendered {
		at.Canvas.Screen.DrawScrollBadge(r.X+r.W, r.Y, startIdx, rendered, len(p.items), at.Canvas.Palette, at.Canvas.Palette.Bg)
	}
}

func (p *Page) readCard(_ page.Snapshot) declarative.Reading {
	return declarative.Reading{Values: func() []value.Field {
		item := p.drawCard
		stBadge, stTone := statusBadge(item.Status)
		planBadge := ""
		if item.Plan != "" {
			planBadge = " " + item.Plan + " "
		}
		barW := max(6, p.drawCardW-15)
		statLine := fmt.Sprintf("%s tok · %s turns", domain.FormatUsageTokens(item.Tokens), domain.FormatUsageCommas(int64(item.Turns)))
		if item.TurnsToday > 0 {
			statLine += fmt.Sprintf(" (%d today)", item.TurnsToday)
		}
		if item.Cost > 0 {
			statLine += " · " + domain.FormatUsageCost(item.Cost)
		}
		return []value.Field{
			flag("cardFocus", p.drawCardFocus), flag("cardSel", p.drawCardSel), text("cardID", item.ID), flag("starred", p.drawStar),
			text("title", item.Title), text("statusBadge", stBadge), text("stTone", stTone), text("planBadge", planBadge),
			text("meta", cmp.Or(strings.Trim(strings.Join([]string{item.Account, item.Source}, " · "), " ·"), "uninitialized")),
			words("barSess", barWords(barW, item.SessionPct)...), toned("pctSess", fmt.Sprintf("%5s", domain.FormatUsagePct(item.SessionPct)), quotaToneName(item.SessionPct)),
			words("barWeek", barWords(barW, item.WeeklyPct)...), toned("pctWeek", fmt.Sprintf("%5s", domain.FormatUsagePct(item.WeeklyPct)), quotaToneName(item.WeeklyPct)),
			words("barDay", barWords(barW, item.DailyPct)...), toned("pctDay", fmt.Sprintf("%5s", domain.FormatUsagePct(item.DailyPct)), quotaToneName(item.DailyPct)),
			text("stats", statLine),
			text("resetSync", fmt.Sprintf("Reset: %s · Synced: %s", domain.FormatUsageReset(item.ResetAt, p.drawNow), domain.FormatUsageAge(item.CheckedAt, p.drawNow))),
			text("actRefresh", "refresh:"+item.ID), text("actEdit", "edit:"+item.ID), text("actOpen", "open:"+item.ID),
		}
	}}
}

func (p *Page) paintInspector(at declarative.Place) {
	r := at.Rect
	p.drawInspW, p.drawInspH, p.drawLiv = max(12, r.W-4), max(1, r.H-5), at.Canvas.Live
	p.inspHost.Do(page.Settle{W: r.W, H: r.H}, nil)
	p.inspHost.ScrollTop(p.inspScroll)
	p.inspHost.Draw(page.Canvas{Screen: at.Canvas.Screen, Area: r, Palette: at.Canvas.Palette, Live: at.Canvas.Live}, nil)
}

func (p *Page) readInspector(_ page.Snapshot) declarative.Reading {
	item, ok := p.focused()
	if !ok {
		p.inspMax = 0
		return declarative.Reading{Values: func() []value.Field {
			return []value.Field{flag("inspFocus", p.pane == paneInspector && p.drawLiv), flag("hasItem", false)}
		}}
	}
	w, barW := max(12, p.drawInspW), max(8, max(12, p.drawInspW)-28)
	var lines []declarative.Line
	add := func(fields ...value.Field) {
		lines = append(lines, declarative.Line{Key: strconv.Itoa(len(lines)), Values: func() []value.Field { return fields }})
	}
	for _, r := range domain.BuildUsageInspectorRows(item, p.drawNow) {
		switch {
		case r.Section:
			if len(lines) > 0 {
				add(text("line", ""))
			}
			add(toned("line", r.Label, "cyan"), flag("bold", true))
		case r.Bar:
			add(flag("isBar", true), text("label", r.Label), words("bar", barWords(barW, r.Pct)...), toned("right", r.Value, quotaToneName(r.Pct)))
		default:
			lineText := r.Value
			if r.Label != "" {
				lineText = r.Label + ": " + r.Value
			}
			for i, wl := range render.Wrap(lineText, w) {
				if i > 0 && r.Label != "" {
					wl = "  " + wl
				}
				add(toned("line", wl, cmp.Or(r.Tone, "text")))
			}
		}
	}
	p.inspMax = max(0, len(lines)-max(1, p.drawInspH))
	p.inspScroll = max(0, min(p.inspScroll, p.inspMax))
	stBadge, stTone := statusBadge(item.Status)
	return declarative.Reading{
		Lines: lines,
		Values: func() []value.Field {
			return []value.Field{flag("inspFocus", p.pane == paneInspector && p.drawLiv), flag("hasItem", true), text("inspTitle", "◔ "+item.Title), text("statusBadge", stBadge), text("stTone", stTone)}
		},
	}
}

func statusBadge(status string) (badge, tone string) {
	if spec, ok := domain.LookupStatusIndicator(status); ok {
		return " " + spec.Glyph + " " + cmp.Or(spec.Status, spec.Label) + " ", cmp.Or(spec.ColorToken, "muted")
	}
	return " " + status + " ", status
}

func barWords(width int, pct float64) []declarative.Word {
	if width <= 0 {
		return nil
	}
	if pct < 0 || math.IsNaN(pct) || math.IsInf(pct, 0) {
		track := strings.Repeat("─ ", width/2)
		if width%2 == 1 {
			track += "─"
		}
		return []declarative.Word{{Text: track, Tone: "border", Cut: true}}
	}
	clamped := math.Max(0, math.Min(100, pct))
	filled := int(math.Round(clamped / 100.0 * float64(width)))
	if clamped > 0 && filled == 0 {
		filled = 1
	}
	return []declarative.Word{
		{Text: strings.Repeat("━", filled), Tone: quotaToneName(pct), Bold: true, Cut: true},
		{Text: strings.Repeat("─", width-filled), Tone: "border", Cut: true},
	}
}

func quotaToneName(pct float64) string {
	switch {
	case pct < 0:
		return "muted"
	case pct >= 95:
		return "rose"
	case pct >= 80:
		return "amber"
	default:
		return "emerald"
	}
}
