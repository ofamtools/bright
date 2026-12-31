package config

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/grid"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/page/value"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func addPageHit(sc *render.Screen, z render.HitZone) {
	z.Scope = "page"
	sc.AddHit(z)
}

func (p *Page) colX(bodyX int) [numCols]int {
	return [numCols]int{bodyX, bodyX + p.widths[colTitle], bodyX + p.widths[colTitle] + p.widths[colID]}
}

func (p *Page) paintTabs(at declarative.Place) {
	c, pal := at.Canvas, at.Canvas.Palette
	t, y, tx, right := tabs()[p.tab], at.Rect.Y, at.Rect.X, at.Rect.X+at.Rect.W
	for i, tb := range tabs() {
		startX := tx
		if i == p.tab {
			tx = c.Screen.DrawBadge(tx, y, right, tb.label, pal.Bg, pal.Accent, true) + 1
		} else {
			tx = c.Screen.DrawTruncated(tx, y, max(12, len(tb.label)+1), tb.label+" ", pal.Muted, pal.Bg, 0) + 1
		}
		if endX := min(right, tx-1); endX > startX {
			addPageHit(c.Screen, render.HitZone{Rect: render.Rect{X: startX, Y: y, W: endX - startX, H: 1}, Kind: "tab", ID: tb.kind, Index: i})
		}
	}
	if at.Snapshot != nil && at.Snapshot.Flag(domain.ChromeKeyHintsSetting, true) {
		if tabKey := page.CompactKey(cmp.Or(
			page.KeyForMode(at.Snapshot, "ui.subtab.cycle", "minor.trait.tabs"),
			page.KeyFor(at.Snapshot, "ui.subtab.cycle"),
		)); tabKey != "" && tx+utf8.RuneCountInString(tabKey)+2 < right {
			tx = c.Screen.DrawBadge(tx, y, right, tabKey, pal.Muted, pal.SurfaceHi, false) + 1
		}
	}
	if t.kind == "setting" && p.categoryFilter != "" {
		tx = c.Screen.DrawBadge(tx+1, y, right, domain.SettingCategoryLabel(p.categoryFilter), pal.Bg, pal.Violet, true) + 1
	}
	filter := strings.TrimSpace(p.search.Text())
	unified := at.Snapshot == nil || at.Snapshot.Flag(domain.UnifiedFilterModesSetting, true)
	if filter != "" || p.matcher.Spec().ID != "fuzzy" {
		bLabel, bCol := p.matcher.Badge()
		if unified {
			bLabel, bCol = p.matcher.PillBadge(page.FilterModeKey(at.Snapshot, "normal"))
		}
		tx = c.Screen.DrawBadgeHit(tx+1, y, right, bLabel, pal.Bg, pal.SemanticColor(bCol), true, render.HitZone{
			Scope: "page", Kind: "filter_mode", ID: "cycle",
		}) + 1
	}
	if unified && filter != "" {
		for _, pill := range p.matcher.FacetPills() {
			if tx+len(pill.Label)+4 >= right {
				break
			}
			tx = c.Screen.DrawBadge(tx, y, right, pill.Label, pal.Bg, pal.SemanticColor(pill.Color), true) + 1
		}
	}
	if filter != "" {
		hints := []page.KeyHint{{Label: "FILTER: " + filter}, {Label: strconv.Itoa(len(p.rows))}}
		if !unified { // the mode pill names the key otherwise
			hints = append(hints, page.KeyHint{Action: "ui.filter_mode.cycle", Mode: "normal", Label: "mode", Compact: true})
		}
		hints = append(hints, page.KeyHint{Key: "esc", Label: "clear"})
		tx = c.Screen.DrawBadge(tx, y, right, page.FormatKeyHint(at.Snapshot, " · ", hints...), pal.Bg, pal.Amber, true) + 1
	}
	s := at.Snapshot
	if !p.atlasActive(s) {
		ck := func(cmd, fb string) string { return page.CommandKey(s, "config", cmd, 0, fb) }
		parts := make([]string, 0, 7)
		if marksOffLimits(t.kind) {
			parts = append(parts, page.Hint("off limits", page.ActionKey(s, "record.toggle_off_limits", "x")))
		}
		parts = append(parts,
			page.Hint("tabs", page.MotionKey(s, "col", -1, "h"), page.MotionKey(s, "col", 1, "l")),
			page.Hint("cell", ck("cell_left", "<"), ck("cell_right", ">")),
			page.Hint("mode", ck("cycle_scope", "m")),
			page.Hint("edit", ck("edit_cell", "O")),
			page.Hint("expand", ck("toggle_expand_col", "E")),
			page.Hint("filter", page.ActionKey(s, "ui.search.open", "/")),
		)
		hint := page.JoinHints(parts...)
		if hintX := right - utf8.RuneCountInString(hint); hintX > tx+1 {
			c.Screen.DrawTruncated(hintX, y, len(hint), hint, pal.Muted, pal.Bg, 0)
		}
	}
}

func (p *Page) paintHeader(at declarative.Place) {
	c, s, pal := at.Canvas, at.Snapshot, at.Canvas.Palette
	t, scope, y := tabs()[p.tab], p.activeScope(s), at.Rect.Y
	colX := p.colX(at.Rect.X + 1 + render.StarGutterWidth + 2)
	for ci := range numCols {
		hw := max(1, p.widths[ci]-1)
		hFG, hBG, hAttr := pal.Blue, pal.Surface, vt.AttrBold
		if p.expandedCols[t.kind][ci] {
			hFG = pal.Amber
		}
		if c.Live && ci == p.colIdx && scope != grid.Row {
			hFG, hBG, hAttr = pal.Focus, pal.FocusBg, hAttr|vt.AttrUnderline
			if scope == grid.Column {
				hFG, hBG, hAttr = pal.Bg, pal.Focus, vt.AttrBold
			}
			c.Screen.FillRect(render.Rect{X: colX[ci], Y: y, W: hw, H: 1}, ' ', hFG, hBG, hAttr)
		}
		hdr := p.colHeader(t, ci)
		if p.expandedCols[t.kind][ci] {
			hdr += " ↔"
		}
		c.Screen.DrawTruncated(colX[ci], y, hw, hdr, hFG, hBG, hAttr)
	}
	cur, rendered := p.host.Facts(s).Cursor, 0
	if cur.Size > 0 {
		rendered = cur.ViewBottom - cur.ViewTop + 1
	}
	c.Screen.DrawScrollBadge(at.Rect.X+at.Rect.W-1, y, cur.ViewTop, rendered, cur.Size, pal, pal.Surface)
}

func (p *Page) paintCells(at declarative.Place) {
	if at.Line < 0 || at.Line >= len(p.rows) {
		return
	}
	c, s, pal := at.Canvas, at.Snapshot, at.Canvas.Palette
	t, rec, y, bg := tabs()[p.tab], p.rows[at.Line], at.Rect.Y, at.Back
	scope, selected := p.activeScope(s), c.Live && at.Focused
	bodyX, right, colX := at.Rect.X, at.Rect.X+at.Rect.W, p.colX(at.Rect.X)
	cellBG := func(ci int) (vt.Color, vt.Attr) {
		inCol := c.Live && ci == p.colIdx
		focusedCell := inCol && selected && scope != grid.Row
		if !focusedCell && (!inCol || scope != grid.Column) {
			return bg, 0
		}
		c.Screen.FillRect(render.Rect{X: colX[ci], Y: y, W: max(1, p.widths[ci]-1), H: 1}, ' ', pal.Text, pal.FocusBg, 0)
		if focusedCell && ci > 0 && colX[ci] > bodyX {
			c.Screen.SetCell(colX[ci]-1, y, vt.Cell{Rune: '▏', FG: pal.Focus, BG: bg, Width: 1})
		}
		if focusedCell {
			return pal.FocusBg, vt.AttrBold | vt.AttrUnderline
		}
		return pal.FocusBg, 0
	}

	titleFG, titleAttr := render.StarredText(s.Starred(rec), pal.Text, vt.AttrBold, pal)
	titleText := rec.Title()
	tBG, tExtra := cellBG(colTitle)
	searchbox.DrawHighlighted(c.Screen, colX[colTitle], y, max(1, p.widths[colTitle]-1), titleText, titleFG, tBG, titleAttr|tExtra, titleMatchSpans(t.title, titleText, p.matcher), pal, p.highlight)

	idBG, idExtra := cellBG(colID)
	searchbox.DrawHighlighted(c.Screen, colX[colID], y, max(1, p.widths[colID]-1), rec.ID, pal.Muted, idBG, idExtra, p.matcher.SpansForField("id", rec.ID), pal, p.highlight)

	detBG, detExtra := cellBG(colDetails)
	sumX, sumText, sumSpans := colX[colDetails], "", []domain.Span(nil)
	sumText, sumSpans = summaryWithSpans(rec, p.matcher)
	mark := render.Rect{X: sumX, Y: y, W: markWidth, H: 1}
	if marksOffLimits(rec.Kind) {
		sumX = drawOffLimitsMark(c, p.offLimits, rec, mark, detBG)
		sumText, sumSpans = offLimitsSummary(p.offLimits, rec, sumText, sumSpans)
	}
	if rec.Kind == "setting" {
		st := value.Style{BG: detBG, Palette: pal, Marked: -1}
		if p.highlight && !p.matcher.IsEmpty() {
			st.Find = func(text string) []domain.Span { return p.matcher.SpansForField("value", text) }
			st.Found = len(st.Find(domain.FormatValue(rec.Props["value"]))) > 0
		}
		sumX = drawSettingValue(c, s, rec, sumX, y, right, st)
		desc := rec.StringProp("description")
		sumText, sumSpans = desc, p.matcher.SpansForField("description", desc)
		if cat := strings.TrimSpace(rec.StringProp("category")); cat != "" {
			prefix := "[" + domain.SettingCategoryLabel(cat) + "] "
			sumText = prefix + desc
			sumSpans = shiftSpans(sumSpans, utf8.RuneCountInString(prefix))
		}
	}
	if rec.Kind != "setting" || sumX+8 <= right {
		searchbox.DrawHighlighted(c.Screen, sumX, y, max(8, right-sumX), sumText, pal.TextDim, detBG, detExtra, sumSpans, pal, p.highlight)
	}
	for ci := range numCols {
		addPageHit(c.Screen, render.HitZone{Rect: render.Rect{X: colX[ci], Y: y, W: max(1, p.widths[ci]-1), H: 1}, Kind: "row", ID: rec.ID, Index: at.Line, Sub: ci})
	}
	if marksOffLimits(rec.Kind) {
		addPageHit(c.Screen, render.HitZone{Rect: mark, Kind: offLimitsMark, ID: rec.ID, Index: at.Line})
	}
}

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

func onOff(rec domain.Record, def bool) string {
	en, ok := rec.Props["enabled"].(bool)
	if !ok {
		en = def
	}
	if en {
		return "ON"
	}
	return "OFF"
}

func summaryWithSpans(rec domain.Record, matcher domain.FilterMatcher) (string, []domain.Span) {
	if rec.Kind == "binding" {
		var b strings.Builder
		var spans []domain.Span
		add := func(field, val string) {
			off := utf8.RuneCountInString(b.String())
			b.WriteString(val)
			if !matcher.IsEmpty() && field != "" {
				spans = append(spans, shiftSpans(matcher.SpansForField(field, val), off)...)
			}
		}
		b.WriteString("[" + onOff(rec, true) + "] ")
		add("key", rec.StringProp("key"))
		b.WriteString(" · ")
		add("mode", rec.StringProp("mode"))
		b.WriteString(" · ")
		add("action", rec.StringProp("action"))
		if w := rec.StringProp("when"); w != "" {
			b.WriteString(" · ")
			add("when", w)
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
	for _, f := range matcher.Spec().Fields {
		if !strings.EqualFold(f, "id") && !strings.EqualFold(f, "title") && !strings.EqualFold(f, "name") && !strings.EqualFold(f, "label") {
			return text, matcher.Spans(text)
		}
	}
	return text, nil
}

func summary(rec domain.Record) string {
	switch rec.Kind {
	case "mode":
		return fmt.Sprintf("[%s] target=%s · %s", onOff(rec, false), rec.StringProp("targetKind"), rec.StringProp("description"))
	case "profile":
		return fmt.Sprintf("harness=%s model=%s effort=%s perm=%s", rec.StringProp("harness"), rec.StringProp("model"), rec.StringProp("effort"), rec.StringProp("permissionMode"))
	case "harness":
		return programFacts(rec)
	case "schedule":
		return fmt.Sprintf("[%s] every %ds · %s · runs=%d · %s", onOff(rec, false), rec.IntProp("everySeconds"), rec.StringProp("action"), rec.IntProp("runCount"), rec.StringProp("lastStatus"))
	case "pomodoro":
		rem := rec.IntProp("remainingSec")
		return fmt.Sprintf("[%s] %02d:%02d · focus=%dm break=%dm · cycles=%d · bg=%s", strings.ToUpper(rec.StringProp("state")), rem/60, rem%60, rec.IntProp("focusMinutes"), rec.IntProp("breakMinutes"), rec.IntProp("cyclesCompleted"), rec.StringProp("focusBg"))
	case "theme":
		return fmt.Sprintf("bg=%s accent=%s focus=%s", rec.StringProp("bg"), rec.StringProp("accent"), rec.StringProp("focus"))
	case "filter_mode":
		return fmt.Sprintf("[%s] target=%s · %s · fields=%s · %s", onOff(rec, true), cmp.Or(rec.StringProp("targetKind"), "*"), domain.NormalizeMatchType(rec.StringProp("matchType")), cmp.Or(strings.Join(domain.Strings(rec.Props["fields"]), ","), "*"), rec.StringProp("description"))
	}
	return cmp.Or(rec.StringProp("value"), rec.StringProp("description"))
}
