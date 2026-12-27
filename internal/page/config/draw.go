package config

import (
	"cmp"
	"fmt"
	"strings"
	"unicode/utf8"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/grid"
	"bright/internal/page/searchbox"
	"bright/internal/page/value"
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

	t := tabs()[p.tab]
	matcher := p.search.Matcher(s, t.kind)
	highlight := p.search.HighlightEnabled(s)

	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: r.Y + 1, W: r.W, H: 1}, Scope: "page", Kind: "region", ID: "tabs"})
	c.Screen.AddHit(render.HitZone{Rect: render.Rect{X: r.X, Y: r.Y + rowsTop, W: r.W, H: max(1, r.H-rowsTop)}, Scope: "page", Kind: "region", ID: "list"})

	tx := padX
	for i, tb := range tabs() {
		startX := tx
		if i == p.tab {
			tx = c.Screen.DrawBadge(tx, y, padX+contentW, tb.label, pal.Bg, pal.Accent, true) + 1
		} else {
			tx = c.Screen.DrawText(tx, y, max(12, len(tb.label)+1), tb.label+" ", pal.Muted, pal.Bg, 0) + 1
		}
		if endX := min(padX+contentW, tx-1); endX > startX {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: startX, Y: y, W: endX - startX, H: 1},
				Scope: "page", Kind: "tab", ID: tb.kind, Index: i,
			})
		}
	}
	filter := strings.TrimSpace(p.search.Text())
	mode := matcher.Spec()
	if filter != "" || mode.ID != "fuzzy" {
		bLabel, bCol := matcher.Badge()
		tx = c.Screen.DrawBadge(tx+1, y, padX+contentW, bLabel, pal.Bg, pal.SemanticColor(bCol), true) + 1
	}
	if filter != "" {
		tx = c.Screen.DrawBadge(tx, y, padX+contentW, fmt.Sprintf("FILTER: %s · ctrl+r mode · esc clear", filter), pal.Bg, pal.Amber, true) + 1
	}
	hint := "h/l tabs · </> cell · m mode · O edit · E expand · / filter"
	if marksOffLimits(t.kind) {
		hint = "x off limits · " + hint
	}
	if hintX := padX + contentW - utf8.RuneCountInString(hint); hintX > tx+1 {
		c.Screen.DrawText(hintX, y, len(hint), hint, pal.Muted, pal.Bg, 0)
	}

	rows := p.records(s)
	scope := p.activeScope(s)
	bodyX := padX + render.StarGutterWidth + 2 // star gutter (2) + icon (2)
	right := padX + contentW
	availW := max(24, right-bodyX)
	widths := p.computeWidths(s, t, rows, availW)
	colX := [numCols]int{bodyX, bodyX + widths[colTitle], bodyX + widths[colTitle] + widths[colID]}

	// Column header bar on r.Y + 2 (uses existing space above rowsTop without shifting rows).
	hdrY := r.Y + 2
	c.Screen.FillRect(render.Rect{X: padX - 1, Y: hdrY, W: contentW + 2, H: 1}, ' ', pal.Muted, pal.Surface, 0)
	for ci := range numCols {
		hw := max(1, widths[ci]-1)
		hFG, hBG, hAttr := pal.Blue, pal.Surface, vt.AttrBold
		if p.expandedCols[t.kind][ci] {
			hFG = pal.Amber
		}
		if c.Live && ci == p.colIdx && scope != grid.Row {
			if scope == grid.Column {
				hFG, hBG = pal.Bg, pal.Focus
			} else {
				hFG, hBG, hAttr = pal.Focus, pal.FocusBg, hAttr|vt.AttrUnderline
			}
			c.Screen.FillRect(render.Rect{X: colX[ci], Y: hdrY, W: hw, H: 1}, ' ', hFG, hBG, hAttr)
		}
		hdrText := p.colHeader(t, ci)
		if p.expandedCols[t.kind][ci] {
			hdrText += " ↔"
		}
		c.Screen.DrawTruncated(colX[ci], hdrY, hw, hdrText, hFG, hBG, hAttr)
	}

	y = r.Y + rowsTop
	var list domain.OffLimits
	if marksOffLimits(t.kind) {
		list = page.OffLimits(s)
	}
	cur, start, rendered := p.rows.At(len(rows)), p.rows.Top(), 0
	for i := start; i < len(rows); i++ {
		if y >= r.Y+r.H-1 {
			break
		}
		rec := rows[i]
		rendered++
		selected := c.Live && i == cur
		bg := pal.Bg
		switch {
		case selected && scope == grid.Row:
			bg = pal.FocusBg
		case selected:
			bg = pal.SurfaceHi
		case i%2 == 1:
			bg = pal.Surface
		}
		if bg != pal.Bg {
			c.Screen.FillRect(render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1}, ' ', pal.Text, bg, 0)
		}
		if selected {
			c.Screen.SetCell(padX-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		starred := s.Starred(rec)
		gx := c.Screen.DrawStarGutter(padX, y, starred, bg, pal)
		icon, col := s.Style(rec.Kind)
		c.Screen.DrawText(gx, y, 2, icon, pal.SemanticColor(col), bg, vt.AttrBold)
		titleFG, titleAttr := render.StarredText(starred, pal.Text, vt.AttrBold, pal)

		cellBG := func(ci int) (vt.Color, vt.Attr, bool) {
			inCol := c.Live && ci == p.colIdx
			focusedCell := inCol && selected && scope != grid.Row
			if focusedCell || (inCol && scope == grid.Column) {
				at := render.Rect{X: colX[ci], Y: y, W: max(1, widths[ci]-1), H: 1}
				c.Screen.FillRect(at, ' ', pal.Text, pal.FocusBg, 0)
				if focusedCell && ci > 0 && colX[ci] > bodyX {
					c.Screen.SetCell(colX[ci]-1, y, vt.Cell{Rune: '▏', FG: pal.Focus, BG: bg, Width: 1})
				}
				if focusedCell {
					return pal.FocusBg, vt.AttrBold | vt.AttrUnderline, true
				}
				return pal.FocusBg, 0, false
			}
			return bg, 0, false
		}

		titleText := rec.Title()
		titleSpans := titleMatchSpans(t.title, titleText, matcher)
		idSpans := matcher.SpansForField("id", rec.ID)
		sumText, sumSpans := summaryWithSpans(rec, matcher)

		tBG, tExtra, _ := cellBG(colTitle)
		searchbox.DrawHighlighted(c.Screen, colX[colTitle], y, max(1, widths[colTitle]-1), titleText, titleFG, tBG, titleAttr|tExtra, titleSpans, pal, highlight)

		idBG, idExtra, _ := cellBG(colID)
		searchbox.DrawHighlighted(c.Screen, colX[colID], y, max(1, widths[colID]-1), rec.ID, pal.Muted, idBG, idExtra, idSpans, pal, highlight)

		detBG, detExtra, _ := cellBG(colDetails)
		sumX := colX[colDetails]
		mark := render.Rect{X: sumX, Y: y, W: markWidth, H: 1}
		if marksOffLimits(rec.Kind) {
			sumX = drawOffLimitsMark(c, list, rec, mark, detBG)
			sumText, sumSpans = offLimitsSummary(list, rec, sumText, sumSpans)
		}
		if rec.Kind == "setting" {
			st := value.Style{BG: detBG, Palette: pal, Marked: -1}
			if highlight && !matcher.IsEmpty() {
				st.Find = func(text string) []domain.Span { return matcher.SpansForField("value", text) }
				st.Found = len(st.Find(domain.FormatValue(rec.Props["value"]))) > 0
			}
			sumX = drawSettingValue(c, s, rec, sumX, y, right, st)
			sumText = rec.StringProp("description")
			sumSpans = matcher.SpansForField("description", sumText)
		}
		if rec.Kind != "setting" || sumX+8 <= right {
			searchbox.DrawHighlighted(c.Screen, sumX, y, max(8, right-sumX), sumText, pal.TextDim, detBG, detExtra, sumSpans, pal, highlight)
		}
		c.Screen.MarkRecord(rec, render.Rect{X: padX, Y: y, W: contentW, H: 1})
		c.Screen.AddHit(render.HitZone{
			Rect:  render.Rect{X: padX - 1, Y: y, W: contentW + 2, H: 1},
			Scope: "page", Kind: "row", ID: rec.ID, Index: i, Sub: -1,
		})
		for ci := range numCols {
			c.Screen.AddHit(render.HitZone{
				Rect:  render.Rect{X: colX[ci], Y: y, W: max(1, widths[ci]-1), H: 1},
				Scope: "page", Kind: "row", ID: rec.ID, Index: i, Sub: ci,
			})
		}
		if marksOffLimits(rec.Kind) {
			c.Screen.AddHit(render.HitZone{Rect: mark, Scope: "page", Kind: offLimitsMark, ID: rec.ID, Index: i})
		}
		y++
	}
	c.Screen.DrawScrollBadge(padX+contentW, r.Y+2, start, rendered, len(rows), pal, pal.Surface)
}

// drawSettingValue shows a setting as the page of a release does, and returns where the
// description starts.
func drawSettingValue(c page.Canvas, s page.Snapshot, rec domain.Record, x, y, right int, st value.Style) int {
	w := min(40, right-x)
	if w < 4 {
		return x
	}
	_, view := value.OfSetting(s, rec)
	if view.Changed() {
		c.Screen.SetCell(x-2, y, vt.Cell{Rune: '≠', FG: c.Palette.Amber, BG: st.BG, Width: 1})
	}
	value.Draw(c.Screen, x, y, w, value.Shown(s, view), st)
	return x + w + 2
}

func titleMatchSpans(titleProp, titleText string, matcher domain.FilterMatcher) []domain.Span {
	if matcher.IsEmpty() {
		return nil
	}
	if spans := matcher.SpansForField(titleProp, titleText); len(spans) > 0 {
		return spans
	}
	if titleProp != "title" {
		return matcher.SpansForField("title", titleText)
	}
	return nil
}

func shiftSpans(spans []domain.Span, offset int) []domain.Span {
	if len(spans) == 0 {
		return nil
	}
	out := make([]domain.Span, len(spans))
	for i, sp := range spans {
		out[i] = domain.Span{Start: sp.Start + offset, End: sp.End + offset}
	}
	return out
}

// summaryWithSpans formats a row's summary column and computes field-accurate
// highlight spans so field-scoped modes (e.g. binding.key, binding.action) only
// highlight matching segments.
func summaryWithSpans(rec domain.Record, matcher domain.FilterMatcher) (string, []domain.Span) {
	if rec.Kind == "binding" {
		en := "ON"
		if enabled, ok := rec.Props["enabled"].(bool); ok && !enabled {
			en = "OFF"
		}
		keyStr := rec.StringProp("key")
		modeStr := rec.StringProp("mode")
		actionStr := rec.StringProp("action")
		whenStr := rec.StringProp("when")

		var b strings.Builder
		var spans []domain.Span
		appendPart := func(fieldName, val string) {
			off := utf8.RuneCountInString(b.String())
			b.WriteString(val)
			if !matcher.IsEmpty() && fieldName != "" {
				spans = append(spans, shiftSpans(matcher.SpansForField(fieldName, val), off)...)
			}
		}
		b.WriteString("[")
		b.WriteString(en)
		b.WriteString("] ")
		appendPart("key", keyStr)
		b.WriteString(" · ")
		appendPart("mode", modeStr)
		b.WriteString(" · ")
		appendPart("action", actionStr)
		if whenStr != "" {
			b.WriteString(" · ")
			appendPart("when", whenStr)
		}
		return b.String(), domain.MergeSpans(spans)
	}

	text := summary(rec)
	if matcher.IsEmpty() {
		return text, nil
	}
	if len(matcher.Spec().Fields) == 0 {
		return text, matcher.Spans(text)
	}
	// Field-scoped mode on non-binding records: highlight when any non-title/non-id field is active.
	for _, f := range matcher.Spec().Fields {
		if !strings.EqualFold(f, "id") && !strings.EqualFold(f, "title") && !strings.EqualFold(f, "name") && !strings.EqualFold(f, "label") {
			return text, matcher.Spans(text)
		}
	}
	return text, nil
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
	case "harness":
		return programFacts(rec)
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
	case "filter_mode":
		en := "ON"
		if enabled, ok := rec.Props["enabled"].(bool); ok && !enabled {
			en = "OFF"
		}
		fields := domain.Strings(rec.Props["fields"])
		fieldStr := "*"
		if len(fields) > 0 {
			fieldStr = strings.Join(fields, ",")
		}
		return fmt.Sprintf("[%s] target=%s · %s · fields=%s · %s", en, cmp.Or(rec.StringProp("targetKind"), "*"), domain.NormalizeMatchType(rec.StringProp("matchType")), fieldStr, rec.StringProp("description"))
	}
	return cmp.Or(rec.StringProp("value"), rec.StringProp("description"))
}
