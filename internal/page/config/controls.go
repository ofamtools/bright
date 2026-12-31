package config

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/mabuchii/internal/page/value"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

func settingValueView(s page.Snapshot, rec domain.Record) (domain.PropertySpec, domain.ValueView) {
	spec, view := value.OfSetting(s, rec)
	if !view.HasDefault {
		if def, ok := rec.Props["default"]; ok && def != nil {
			view = domain.ViewValue(spec, rec.Props["value"], def)
		}
	}
	return spec, view
}

func settingSetEffect(rec domain.Record, val any) []page.Effect {
	return []page.Effect{
		page.Run{
			Action: "record.set",
			Args:   map[string]any{"kind": "setting", "id": rec.ID, "key": "value", "value": val},
		},
	}
}

func settingResetEffect(rec domain.Record) []page.Effect {
	return []page.Effect{
		page.Run{
			Action: "setting.reset",
			Args:   map[string]any{"id": rec.ID},
		},
	}
}

func intStepSize(spec domain.PropertySpec, cur int) int {
	if spec.Min != nil && spec.Max != nil {
		span := *spec.Max - *spec.Min
		switch {
		case span >= 200:
			return 10
		case span >= 40:
			return 5
		default:
			return 1
		}
	}
	if cur >= 100 && cur%10 == 0 {
		return 10
	}
	if cur >= 30 && cur%5 == 0 {
		return 5
	}
	return 1
}

func clampIntSpec(spec domain.PropertySpec, val int) int {
	if spec.Min != nil && val < *spec.Min {
		val = *spec.Min
	}
	if spec.Max != nil && val > *spec.Max {
		val = *spec.Max
	}
	return val
}

func intSettingBounds(spec domain.PropertySpec, cur, def int) (lo, hi int) {
	if spec.Min != nil && spec.Max != nil && *spec.Max > *spec.Min {
		return *spec.Min, *spec.Max
	}
	lo = 0
	if spec.Min != nil {
		lo = *spec.Min
	}
	hi = max(lo+10, max(cur, def)*2)
	if spec.Max != nil && *spec.Max > lo {
		hi = *spec.Max
	}
	return lo, hi
}

func intValueOf(rec domain.Record, view domain.ValueView) int {
	if n, err := strconv.Atoi(strings.TrimSpace(view.Now)); err == nil {
		return n
	}
	return rec.IntProp("value")
}

// activateAtlasRecord handles Enter or Space on a focused Atlas card.
func (p *Page) activateAtlasRecord(s page.Snapshot, rec domain.Record, fromSpace bool) []page.Effect {
	if rec.Kind == "harness" {
		return switchOffLimits(rec)
	}
	if rec.Kind != "setting" {
		return activate(rec)
	}
	spec, view := settingValueView(s, rec)
	switch domain.ResolveControl(spec, view) {
	case domain.ControlToggle:
		return settingSetEffect(rec, view.Now != "on")
	case domain.ControlChoice:
		if len(view.Choices) > 0 {
			idx := slices.Index(view.Choices, view.Now)
			next := view.Choices[(idx+1)%len(view.Choices)]
			return settingSetEffect(rec, next)
		}
	}
	if fromSpace && spec.Type == domain.PropInt {
		cur := intValueOf(rec, view)
		step := intStepSize(spec, cur)
		return settingSetEffect(rec, clampIntSpec(spec, cur+step))
	}
	return []page.Effect{page.Form{Record: rec}}
}

func (p *Page) stepFocusedInt(s page.Snapshot, dir int) []page.Effect {
	f := p.host.Facts(s)
	if !f.HasFocused || f.Focused.Kind != "setting" {
		return nil
	}
	rec := f.Focused
	spec, view := settingValueView(s, rec)
	if spec.Type != domain.PropInt {
		return nil
	}
	cur := intValueOf(rec, view)
	step := intStepSize(spec, cur)
	next := clampIntSpec(spec, cur+dir*step)
	return settingSetEffect(rec, next)
}

func (p *Page) paintSettingCard(c page.Canvas, s page.Snapshot, idx int, rec domain.Record, r render.Rect, focused bool) {
	pal := c.Palette
	spec, view := settingValueView(s, rec)
	shown := value.Shown(s, view)
	modified := view.Changed()

	liveFocused := c.Live && focused
	borderFG := pal.Border
	cardBG := pal.Surface
	titleFG, titleAttr := render.StarredText(s.Starred(rec), pal.Text, vt.AttrBold, pal)
	if liveFocused {
		borderFG = pal.Focus
		cardBG = pal.FocusBg
		titleFG = pal.Focus
		titleAttr = vt.AttrBold
	}

	c.Screen.DrawCardBoxHit(r, borderFG, cardBG, true, render.HitZone{
		Scope: "page", Kind: hitAtlasCard, ID: rec.ID, Index: idx,
	})
	c.Screen.MarkRecord(rec, r)

	// Top border: [Category Label] on left, ≠ modified pill on right.
	catTag := "[" + domain.SettingCategoryLabel(rec.StringProp("category")) + "]"
	maxCatW := max(4, r.W-6)
	if modified {
		maxCatW = max(4, r.W-13)
	}
	catTag = truncateRunes(catTag, maxCatW)
	catFG := pal.Cyan
	if liveFocused {
		catFG = pal.Focus
	}
	c.Screen.DrawTruncated(r.X+2, r.Y, maxCatW, catTag, catFG, pal.Bg, vt.AttrBold)
	if modified {
		modBadge := "≠ MOD"
		bx := r.X + r.W - utf8.RuneCountInString(modBadge) - 4
		if bx > r.X+2+utf8.RuneCountInString(catTag)+1 {
			c.Screen.DrawBadge(bx, r.Y, r.X+r.W-1, modBadge, pal.Bg, pal.Amber, true)
		}
	}

	innerX := r.X + 2
	innerRight := r.X + r.W - 2
	innerW := max(8, innerRight-innerX)

	// Row 1 (y = r.Y+1): Focus chevron + Title + Primary Tactile Control.
	row1Y := r.Y + 1
	x := innerX
	if liveFocused {
		c.Screen.DrawTruncated(x, row1Y, 2, "▸ ", pal.Focus, cardBG, vt.AttrBold)
		x += 2
	} else if s.Starred(rec) {
		x += c.Screen.DrawStarGutter(x, row1Y, true, cardBG, pal)
	}

	titleText := cmp.Or(rec.Title(), rec.ID)
	minCtrlW := minControlWidth(spec, view)
	availTitleW := max(6, innerRight-x-minCtrlW-1)
	titleW := min(utf8.RuneCountInString(titleText), availTitleW)
	titleSpans := titleMatchSpans("title", titleText, p.matcher)
	searchbox.DrawHighlighted(c.Screen, x, row1Y, titleW, titleText, titleFG, cardBG, titleAttr, titleSpans, pal, p.highlight)

	ctrlX := x + titleW + 2
	var overflowOpts []string
	var overflowStart int
	if ctrlX < innerRight {
		overflowOpts, overflowStart = p.paintPrimaryControl(c, s, idx, rec, spec, shown, ctrlX, row1Y, innerRight, cardBG)
	}

	// Row 2 (y = r.Y+2): Setting Key subtitle + Description line 1.
	row2Y := r.Y + 2
	keyText := rec.ID
	desc := strings.TrimSpace(rec.StringProp("description"))
	keySpans := p.matcher.SpansForField("id", keyText)
	keyW := min(utf8.RuneCountInString(keyText), max(8, innerW/2))
	searchbox.DrawHighlighted(c.Screen, innerX, row2Y, keyW, keyText, pal.Muted, cardBG, 0, keySpans, pal, p.highlight)

	descLine2 := ""
	descX := innerX + keyW + 2
	if desc != "" && descX+6 < innerRight {
		c.Screen.DrawTruncated(innerX+keyW, row2Y, 2, "· ", pal.Border, cardBG, 0)
		d1, d2 := splitTwoLines(desc, innerRight-descX, innerW-18)
		descLine2 = d2
		dSpans := p.matcher.SpansForField("description", d1)
		searchbox.DrawHighlighted(c.Screen, descX, row2Y, innerRight-descX, d1, pal.TextDim, cardBG, 0, dSpans, pal, p.highlight)
	} else if desc != "" {
		descLine2 = desc
	}

	// Row 3 (y = r.Y+3): Overflow enum pills / Theme color swatches / Desc line 2 + right-aligned [✎ Edit] [↺ Reset].
	row3Y := r.Y + 3
	actRight := innerRight
	if modified {
		resetLbl := "↺ Reset"
		rw := utf8.RuneCountInString(resetLbl) + 2
		if actRight-rw > innerX+8 {
			c.Screen.DrawBadgeHit(actRight-rw, row3Y, actRight, resetLbl, pal.Bg, pal.Amber, true, render.HitZone{
				Scope: "page", Kind: hitAtlasReset, ID: rec.ID, Index: idx,
			})
			actRight -= rw + 1
		}
	}
	editLbl := "✎ Edit"
	ew := utf8.RuneCountInString(editLbl) + 2
	if actRight-ew > innerX+6 {
		c.Screen.DrawBadgeHit(actRight-ew, row3Y, actRight, editLbl, pal.TextDim, pal.SurfaceHi, false, render.HitZone{
			Scope: "page", Kind: hitAtlasEdit, ID: rec.ID, Index: idx,
		})
		actRight -= ew + 1
	}

	leftLimit := max(innerX, actRight)
	switch {
	case len(overflowOpts) > 0:
		p.paintEnumPillRow(c, idx, rec, overflowOpts, overflowStart, shown.Now, innerX, row3Y, leftLimit, cardBG)
	case p.isThemeOrColorSetting(rec, spec):
		p.paintColorSwatches(c, s, rec, innerX, row3Y, leftLimit, cardBG)
	case modified && spec.Type == domain.PropInt && view.HasDefault:
		defTxt := "default: " + view.Default
		if spec.Unit != "" {
			defTxt += " " + spec.Unit
		}
		if descLine2 != "" {
			defTxt += " · " + descLine2
		}
		c.Screen.DrawTruncated(innerX, row3Y, max(0, leftLimit-innerX), defTxt, pal.TextDim, cardBG, 0)
	case descLine2 != "":
		c.Screen.DrawTruncated(innerX, row3Y, max(0, leftLimit-innerX), descLine2, pal.TextDim, cardBG, 0)
	}
}

func minControlWidth(spec domain.PropertySpec, view domain.ValueView) int {
	switch {
	case spec.Type == domain.PropBool:
		return 8
	case view.Kind == domain.ValueChoice && len(view.Choices) > 0:
		return 20
	case spec.Type == domain.PropInt:
		return 22
	default:
		return 14
	}
}

func (p *Page) paintPrimaryControl(
	c page.Canvas, s page.Snapshot, idx int, rec domain.Record,
	spec domain.PropertySpec, view domain.ValueView,
	x, y, right int, cardBG vt.Color,
) (overflowOpts []string, overflowStart int) {
	pal := c.Palette
	avail := right - x
	if avail < 4 {
		return nil, 0
	}

	switch {
	case spec.Type == domain.PropBool:
		on := view.Now == "on"
		glyph, word := "○ ", "off"
		fg, bg := pal.Muted, pal.SurfaceHi
		if on {
			glyph, word = "● ", "on"
			fg, bg = pal.Bg, pal.Emerald
		}
		pillW := 1 + utf8.RuneCountInString(glyph) + utf8.RuneCountInString(word) + 1
		if x+pillW > right {
			pillW = max(4, right-x)
		}
		pillRect := render.Rect{X: x, Y: y, W: pillW, H: 1}
		c.Screen.FillRect(pillRect, ' ', fg, bg, vt.AttrBold)
		c.Screen.DrawTruncated(x+1, y, 2, glyph, fg, bg, vt.AttrBold)
		wordSpans := []domain.Span(nil)
		if p.highlight && !p.matcher.IsEmpty() {
			if len(p.matcher.SpansForField("value", domain.FormatValue(rec.Props["value"]))) > 0 ||
				len(p.matcher.SpansForField("value", word)) > 0 {
				wordSpans = []domain.Span{{Start: 0, End: len(word)}}
			}
		}
		searchbox.DrawHighlighted(c.Screen, x+3, y, max(1, pillW-4), word, fg, bg, vt.AttrBold, wordSpans, pal, p.highlight)
		c.Screen.AddHit(render.HitZone{Rect: pillRect, Scope: "page", Kind: hitAtlasBool, ID: rec.ID, Index: idx})
		return nil, 0

	case view.Kind == domain.ValueChoice && len(view.Choices) > 0:
		drawn := p.paintEnumPillRow(c, idx, rec, view.Choices, 0, view.Now, x, y, right, cardBG)
		if drawn < len(view.Choices) {
			return view.Choices[drawn:], drawn
		}
		return nil, 0

	case spec.Type == domain.PropInt:
		p.paintIntControl(c, idx, rec, spec, view, x, y, right, cardBG)
		return nil, 0

	case view.Kind == domain.ValueSeveral && len(view.Picked) > 0:
		cx := x
		for _, item := range view.Picked {
			pw := utf8.RuneCountInString(item) + 2
			if cx+pw > right {
				break
			}
			pillRect := render.Rect{X: cx, Y: y, W: pw, H: 1}
			c.Screen.FillRect(pillRect, ' ', pal.Cyan, pal.SurfaceHi, vt.AttrBold)
			spans := p.matcher.SpansForField("value", item)
			searchbox.DrawHighlighted(c.Screen, cx+1, y, pw-2, item, pal.Cyan, pal.SurfaceHi, vt.AttrBold, spans, pal, p.highlight)
			cx += pw + 1
		}
		return nil, 0

	default:
		valTxt := cmp.Or(view.Now, "(unset)")
		maxW := max(4, right-x-2)
		valTxt = truncateRunes(valTxt, maxW)
		pw := utf8.RuneCountInString(valTxt) + 2
		pillRect := render.Rect{X: x, Y: y, W: pw, H: 1}
		fg := pal.Cyan
		if view.Now == "" {
			fg = pal.Muted
		}
		c.Screen.FillRect(pillRect, ' ', fg, pal.SurfaceHi, 0)
		spans := p.matcher.SpansForField("value", valTxt)
		searchbox.DrawHighlighted(c.Screen, x+1, y, pw-2, valTxt, fg, pal.SurfaceHi, 0, spans, pal, p.highlight)
		c.Screen.AddHit(render.HitZone{Rect: pillRect, Scope: "page", Kind: hitAtlasEdit, ID: rec.ID, Index: idx})
		return nil, 0
	}
}

func (p *Page) paintEnumPillRow(
	c page.Canvas, idx int, rec domain.Record,
	opts []string, baseIdx int, current string,
	x, y, right int, cardBG vt.Color,
) int {
	pal := c.Palette
	cx := x
	drawn := 0
	for i, opt := range opts {
		active := opt == current
		pw := utf8.RuneCountInString(opt) + 2
		if drawn > 0 && cx+pw > right {
			break
		}
		if cx+pw > right {
			opt = truncateRunes(opt, max(2, right-cx-2))
			pw = utf8.RuneCountInString(opt) + 2
		}
		fg, bg, attr := pal.TextDim, pal.SurfaceHi, vt.Attr(0)
		if active {
			fg, bg, attr = pal.Bg, pal.Cyan, vt.AttrBold
		}
		pillRect := render.Rect{X: cx, Y: y, W: pw, H: 1}
		c.Screen.FillRect(pillRect, ' ', fg, bg, attr)
		spans := p.matcher.SpansForField("value", opt)
		searchbox.DrawHighlighted(c.Screen, cx+1, y, pw-2, opt, fg, bg, attr, spans, pal, p.highlight)
		c.Screen.AddHit(render.HitZone{
			Rect: pillRect, Scope: "page", Kind: hitAtlasEnum, ID: rec.ID, Index: idx, Sub: baseIdx + i,
		})
		cx += pw + 1
		drawn++
	}
	_ = cardBG
	return drawn
}

func (p *Page) paintIntControl(
	c page.Canvas, idx int, rec domain.Record,
	spec domain.PropertySpec, view domain.ValueView,
	x, y, right int, cardBG vt.Color,
) {
	pal := c.Palette
	cur := intValueOf(rec, view)
	def := cur
	if n, err := strconv.Atoi(strings.TrimSpace(view.Default)); err == nil {
		def = n
	}
	step := intStepSize(spec, cur)
	lo, hi := intSettingBounds(spec, cur, def)

	// [ − ] button
	decRect := render.Rect{X: x, Y: y, W: 3, H: 1}
	c.Screen.FillRect(decRect, ' ', pal.Text, pal.SurfaceHi, vt.AttrBold)
	c.Screen.DrawTruncated(x+1, y, 1, "−", pal.Text, pal.SurfaceHi, vt.AttrBold)
	c.Screen.AddHit(render.HitZone{Rect: decRect, Scope: "page", Kind: hitAtlasIntStep, ID: rec.ID, Index: idx, Sub: -step})
	cx := x + 4

	valTxt := strconv.Itoa(cur)
	if spec.Unit != "" {
		valTxt += " " + spec.Unit
	}
	valW := utf8.RuneCountInString(valTxt) + 2

	// Proportional slider track if space allows.
	trackW := min(12, right-cx-4-valW-1)
	if trackW >= 5 {
		span := max(1, hi-lo)
		pos := ((cur - lo) * (trackW - 1)) / span
		pos = max(0, min(trackW-1, pos))
		for i := 0; i < trackW; i++ {
			ch := '─'
			fg := pal.Border
			attr := vt.Attr(0)
			if i < pos {
				ch = '━'
				fg = pal.Cyan
			} else if i == pos {
				ch = '●'
				fg = pal.Amber
				attr = vt.AttrBold
			}
			c.Screen.SetCell(cx+i, y, vt.Cell{Rune: ch, FG: fg, BG: cardBG, Attrs: attr, Width: 1})
		}
		cx += trackW + 1
	}

	// [ + ] button
	if cx+3 <= right {
		incRect := render.Rect{X: cx, Y: y, W: 3, H: 1}
		c.Screen.FillRect(incRect, ' ', pal.Text, pal.SurfaceHi, vt.AttrBold)
		c.Screen.DrawTruncated(cx+1, y, 1, "+", pal.Text, pal.SurfaceHi, vt.AttrBold)
		c.Screen.AddHit(render.HitZone{Rect: incRect, Scope: "page", Kind: hitAtlasIntStep, ID: rec.ID, Index: idx, Sub: step})
		cx += 4
	}

	// Numeric value badge.
	if cx+2 < right {
		pw := min(valW, right-cx)
		valRect := render.Rect{X: cx, Y: y, W: pw, H: 1}
		valFG := pal.Cyan
		if view.Changed() {
			valFG = pal.Amber
		}
		c.Screen.FillRect(valRect, ' ', valFG, pal.SurfaceHi, vt.AttrBold)
		spans := p.matcher.SpansForField("value", valTxt)
		searchbox.DrawHighlighted(c.Screen, cx+1, y, max(1, pw-2), valTxt, valFG, pal.SurfaceHi, vt.AttrBold, spans, pal, p.highlight)
	}
}

func (p *Page) isThemeOrColorSetting(rec domain.Record, spec domain.PropertySpec) bool {
	if rec.ID == "ui.theme" || spec.TargetKind == "theme" || spec.Type == domain.PropColor {
		return true
	}
	v := strings.TrimSpace(rec.StringProp("value"))
	if strings.HasPrefix(v, "#") && (len(v) == 7 || len(v) == 4) {
		return true
	}
	return strings.Contains(strings.ToLower(rec.ID), "color")
}

func (p *Page) paintColorSwatches(c page.Canvas, s page.Snapshot, rec domain.Record, x, y, right int, cardBG vt.Color) {
	pal := c.Palette
	val := strings.TrimSpace(rec.StringProp("value"))

	// If hex color value, render direct swatch + hex code.
	if strings.HasPrefix(val, "#") && len(val) == 7 {
		col := render.Hex(val)
		if col == pal.Focus {
			col = pal.Accent
		}
		c.Screen.DrawTruncated(x, y, 2, "██", col, cardBG, 0)
		c.Screen.DrawTruncated(x+3, y, max(0, right-(x+3)), val, pal.TextDim, cardBG, 0)
		return
	}

	// Look up referenced theme record in Snapshot to draw live palette swatches.
	var swatches []vt.Color
	if s != nil && val != "" {
		for themeRec := range s.Records("theme") {
			if themeRec.ID == val {
				tp := render.PaletteFromRecord(themeRec)
				swatches = []vt.Color{tp.Bg, tp.Surface, tp.Accent, tp.Cyan, tp.Emerald, tp.Amber}
				break
			}
		}
	}
	if len(swatches) == 0 {
		swatches = []vt.Color{pal.Bg, pal.Surface, pal.Accent, pal.Cyan, pal.Emerald, pal.Amber}
	}

	cx := x
	lbl := "Palette "
	if cx+utf8.RuneCountInString(lbl) < right {
		c.Screen.DrawTruncated(cx, y, utf8.RuneCountInString(lbl), lbl, pal.Muted, cardBG, 0)
		cx += utf8.RuneCountInString(lbl)
	}
	for _, sw := range swatches {
		if cx+3 > right {
			break
		}
		if sw == pal.Focus {
			sw = pal.Accent
		}
		c.Screen.DrawTruncated(cx, y, 2, "██", sw, cardBG, 0)
		cx += 3
	}
}

func (p *Page) paintOffLimitsCard(c page.Canvas, s page.Snapshot, idx int, rec domain.Record, r render.Rect, focused bool) {
	pal := c.Palette
	blocked := p.offLimits.Mark(rec) != ""
	liveFocused := c.Live && focused

	borderFG := pal.Border
	cardBG := pal.Surface
	titleFG := pal.Text
	if blocked {
		borderFG = pal.Rose
	}
	if liveFocused {
		borderFG = pal.Focus
		cardBG = pal.FocusBg
		titleFG = pal.Focus
	}

	c.Screen.DrawCardBoxHit(r, borderFG, cardBG, true, render.HitZone{
		Scope: "page", Kind: hitAtlasCard, ID: rec.ID, Index: idx,
	})
	c.Screen.MarkRecord(rec, r)

	brand := cmp.Or(rec.StringProp("brand"), "Program")
	c.Screen.DrawTruncated(r.X+2, r.Y, max(4, r.W-6), "["+brand+"]", pal.Cyan, pal.Bg, vt.AttrBold)

	innerX := r.X + 2
	innerRight := r.X + r.W - 2
	innerW := max(8, innerRight-innerX)

	// Row 1: Title + clickable Off-Limits / Allowed toggle pill.
	row1Y := r.Y + 1
	x := innerX
	if liveFocused {
		c.Screen.DrawTruncated(x, row1Y, 2, "▸ ", pal.Focus, cardBG, vt.AttrBold)
		x += 2
	}
	pillLbl := "○ allowed"
	pillFG, pillBG := pal.Bg, pal.Emerald
	if blocked {
		pillLbl = "⊘ off limits"
		pillFG, pillBG = pal.Bg, pal.Rose
	}
	pillW := utf8.RuneCountInString(pillLbl) + 2
	titleW := max(6, innerRight-x-pillW-2)
	titleText := cmp.Or(rec.Title(), rec.ID)
	searchbox.DrawHighlighted(c.Screen, x, row1Y, titleW, titleText, titleFG, cardBG, vt.AttrBold, titleMatchSpans("title", titleText, p.matcher), pal, p.highlight)

	pillX := max(x+min(titleW, utf8.RuneCountInString(titleText))+2, innerRight-pillW)
	if pillX < innerRight {
		c.Screen.DrawBadgeHit(pillX, row1Y, innerRight, pillLbl, pillFG, pillBG, true, render.HitZone{
			Scope: "page", Kind: hitAtlasOffLimits, ID: rec.ID, Index: idx,
		})
	}

	// Row 2: Program metadata (binary, model, online).
	row2Y := r.Y + 2
	c.Screen.DrawTruncated(innerX, row2Y, innerW, programFacts(rec), pal.TextDim, cardBG, 0)

	// Row 3: Blocked reason or missing facts + [✎ Edit].
	row3Y := r.Y + 3
	editLbl := "✎ Edit"
	ew := utf8.RuneCountInString(editLbl) + 2
	actRight := innerRight
	if actRight-ew > innerX+6 {
		c.Screen.DrawBadgeHit(actRight-ew, row3Y, actRight, editLbl, pal.TextDim, pal.SurfaceHi, false, render.HitZone{
			Scope: "page", Kind: hitAtlasEdit, ID: rec.ID, Index: idx,
		})
		actRight -= ew + 1
	}
	detail := "Allowed to launch"
	detailFG := pal.Muted
	if by := p.offLimits.BlockedBy(rec); by != "" {
		detail = fmt.Sprintf("Blocked by %q", by)
		detailFG = pal.Rose
	} else if missing := p.offLimits.FactsMissing(rec); len(missing) > 0 {
		detail = strings.Join(missing, " and ") + " not known"
		detailFG = pal.Amber
	}
	c.Screen.DrawTruncated(innerX, row3Y, max(0, actRight-innerX), detail, detailFG, cardBG, 0)
	_ = s
}

func truncateRunes(s string, maxW int) string {
	if maxW <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxW {
		return s
	}
	if maxW == 1 {
		return "…"
	}
	return string(runes[:maxW-1]) + "…"
}

func splitTwoLines(s string, w1, w2 int) (string, string) {
	if w1 <= 0 {
		return "", truncateRunes(s, max(0, w2))
	}
	runes := []rune(s)
	if len(runes) <= w1 {
		return s, ""
	}
	cut := w1
	for i := w1; i > w1/2; i-- {
		if runes[i-1] == ' ' {
			cut = i - 1
			break
		}
	}
	first := strings.TrimSpace(string(runes[:cut]))
	rest := strings.TrimSpace(string(runes[cut:]))
	return first, truncateRunes(rest, max(0, w2))
}
