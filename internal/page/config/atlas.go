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
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/value"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

const (
	atlasSectionAll       = ""
	atlasSectionModified  = "modified"
	atlasSectionOffLimits = "off_limits"

	atlasRailMinWidth   = 76
	atlasTwoColMinWidth = 96
	atlasCardHeight     = 5
	atlasCardGapY       = 1
	atlasCardGapX       = 2

	hitAtlasRail        = "atlas_rail"
	hitAtlasFilterMod   = "atlas_filter_mod"
	hitAtlasResetGroup  = "atlas_reset_group"
	hitAtlasSearchClear = "atlas_search_clear"
	hitAtlasCard        = "atlas_card"
	hitAtlasBool        = "atlas_bool"
	hitAtlasEnum        = "atlas_enum"
	hitAtlasIntStep     = "atlas_int_step"
	hitAtlasEdit        = "atlas_edit"
	hitAtlasReset       = "atlas_reset"
	hitAtlasOffLimits   = "atlas_offlimits"
	hitAtlasShowAll     = "atlas_show_all"
)

type railItem struct {
	id       string
	label    string
	icon     string
	count    int
	modified int
	divider  bool
}

func (p *Page) atlasActive(s page.Snapshot) bool {
	if tabs()[p.tab].kind != "setting" {
		return false
	}
	return s == nil || s.Flag(domain.ConfigSpatialAtlasSetting, true)
}

func (p *Page) railVisible(w int) bool {
	return w >= atlasRailMinWidth
}

func (p *Page) atlasRailWidth(w int) int {
	if !p.railVisible(w) {
		return 0
	}
	return min(27, max(22, w/5))
}

func (p *Page) atlasGridCols(w int) int {
	canvasW := w
	if rw := p.atlasRailWidth(w); rw > 0 {
		canvasW = w - rw - 3
	} else {
		canvasW = w - 4
	}
	if canvasW >= atlasTwoColMinWidth {
		return 2
	}
	return 1
}

// buildRailItems constructs the Left Navigation Rail dynamically from real setting
// and harness records in the Snapshot (never hardcoded setting lists).
func (p *Page) buildRailItems(s page.Snapshot) ([]railItem, int) {
	catCounts := make([]int, len(domain.SettingCategories))
	catMods := make([]int, len(domain.SettingCategories))
	totalSettings := 0
	totalMods := 0
	harnessCount := 0
	offLimitsCount := 0

	if s != nil {
		for rec := range s.Records("setting") {
			totalSettings++
			_, vv := settingValueView(s, rec)
			mod := vv.Changed()
			if mod {
				totalMods++
			}
			if idx := domain.SettingCategoryOrder(rec.StringProp("category")); idx < len(domain.SettingCategories) {
				catCounts[idx]++
				if mod {
					catMods[idx]++
				}
			}
		}
		ol := page.OffLimits(s)
		for rec := range s.Records("harness") {
			harnessCount++
			if ol.Mark(rec) != "" {
				offLimitsCount++
			}
		}
	}

	items := make([]railItem, 0, len(domain.SettingCategories)+3)
	items = append(items,
		railItem{id: atlasSectionAll, label: "All Settings", icon: "◈", count: totalSettings, modified: totalMods},
		railItem{id: atlasSectionModified, label: "Modified", icon: "≠", count: totalMods, modified: totalMods},
		railItem{id: atlasSectionOffLimits, label: "Off-Limits", icon: "⊘", count: harnessCount, modified: offLimitsCount, divider: true},
	)
	for i, sc := range domain.SettingCategories {
		items = append(items, railItem{
			id:       sc.ID,
			label:    sc.Label,
			icon:     categoryIcon(sc.ID),
			count:    catCounts[i],
			modified: catMods[i],
		})
	}
	return items, totalMods
}

func categoryIcon(id string) string {
	switch id {
	case "appearance":
		return "◐"
	case "navigation":
		return "⊞"
	case "input":
		return "⌨"
	case "tasks":
		return "✓"
	case "feed":
		return "▤"
	case "agents":
		return "⚡"
	case "git":
		return "⎇"
	case "pipelines":
		return "▸"
	case "automation":
		return "↻"
	case "system":
		return "⚙"
	default:
		return "·"
	}
}

func (p *Page) railIndexForSection(items []railItem, sec string) int {
	for i, it := range items {
		if it.id == sec {
			return i
		}
	}
	return 0
}

func (p *Page) selectAtlasSection(sec string, s page.Snapshot) {
	p.atlasSection = sec
	switch sec {
	case atlasSectionAll:
		p.categoryFilter = ""
		p.modifiedOnly = false
	case atlasSectionModified:
		p.categoryFilter = ""
		p.modifiedOnly = true
	case atlasSectionOffLimits:
		p.categoryFilter = ""
		p.modifiedOnly = false
	default:
		p.categoryFilter = sec
	}
	items, _ := p.buildRailItems(s)
	p.railIdx = p.railIndexForSection(items, sec)
	p.atlasScroll = 0
	p.host.Reset()
}

func (p *Page) toggleModifiedFilter(s page.Snapshot) []page.Effect {
	if p.atlasSection == atlasSectionOffLimits {
		p.atlasSection = atlasSectionAll
	}
	p.modifiedOnly = !p.modifiedOnly
	if p.modifiedOnly && p.atlasSection == atlasSectionAll {
		p.atlasSection = atlasSectionModified
	} else if !p.modifiedOnly && p.atlasSection == atlasSectionModified {
		p.atlasSection = atlasSectionAll
	}
	items, _ := p.buildRailItems(s)
	p.railIdx = p.railIndexForSection(items, p.atlasSection)
	p.atlasScroll = 0
	p.host.Reset()
	if p.modifiedOnly {
		return []page.Effect{page.Status{Text: "Showing modified settings only"}}
	}
	return []page.Effect{page.Status{Text: "Showing all settings"}}
}

func (p *Page) resetGroupEffect(s page.Snapshot) []page.Effect {
	args := map[string]any{}
	label := "all settings"
	if p.categoryFilter != "" {
		args["category"] = p.categoryFilter
		label = domain.SettingCategoryLabel(p.categoryFilter)
	}
	return []page.Effect{
		page.Run{Action: "setting.reset_all", Args: args},
		page.Status{Text: "Reset " + label + " to defaults"},
	}
}

func (p *Page) atlasRecords(s page.Snapshot) []domain.Record {
	var rows []domain.Record
	if s == nil {
		return nil
	}
	if p.atlasSection == atlasSectionOffLimits {
		rows = slices.Collect(s.Records("harness"))
		slices.SortFunc(rows, func(a, b domain.Record) int {
			ta, tb := strings.ToLower(strings.TrimSpace(a.Title())), strings.ToLower(strings.TrimSpace(b.Title()))
			if ta != tb {
				return cmp.Compare(ta, tb)
			}
			return cmp.Compare(a.ID, b.ID)
		})
	} else {
		rows = slices.Collect(s.Records("setting"))
		if p.categoryFilter != "" {
			wantOrder := domain.SettingCategoryOrder(p.categoryFilter)
			rows = slices.DeleteFunc(rows, func(r domain.Record) bool {
				return domain.SettingCategoryOrder(r.StringProp("category")) != wantOrder
			})
		}
		if p.modifiedOnly || p.atlasSection == atlasSectionModified {
			rows = slices.DeleteFunc(rows, func(r domain.Record) bool {
				_, vv := settingValueView(s, r)
				return !vv.Changed()
			})
		}
		slices.SortStableFunc(rows, func(a, b domain.Record) int {
			oa, ob := domain.SettingCategoryOrder(a.StringProp("category")), domain.SettingCategoryOrder(b.StringProp("category"))
			if oa != ob {
				return cmp.Compare(oa, ob)
			}
			ta, tb := strings.ToLower(strings.TrimSpace(a.Title())), strings.ToLower(strings.TrimSpace(b.Title()))
			if ta != tb {
				return cmp.Compare(ta, tb)
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}

	kind := "setting"
	if p.atlasSection == atlasSectionOffLimits {
		kind = "harness"
	}
	matcher := p.search.Matcher(s, kind)
	if matcher.IsEmpty() {
		return rows
	}
	type scored struct {
		rec   domain.Record
		score int
	}
	hits := make([]scored, 0, len(rows))
	for _, rec := range rows {
		if sc, ok := matcher.MatchRecord(rec, "title"); ok || rec.Ref() == p.shown {
			hits = append(hits, scored{rec: rec, score: sc})
		}
	}
	slices.SortStableFunc(hits, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	out := make([]domain.Record, len(hits))
	for i, h := range hits {
		out[i] = h.rec
	}
	return out
}

func (p *Page) handleAtlasColumn(step int, s page.Snapshot) {
	if step == 0 {
		return
	}
	hasRail := p.railVisible(p.lastW)
	if p.railFocused {
		if step > 0 {
			p.railFocused = false
			return
		}
		p.railFocused = false
		p.show(p.tab + step)
		return
	}
	cols := p.atlasGridCols(p.lastW)
	at := p.host.At()
	if cols == 2 && len(p.rows) > 0 {
		col := at % 2
		if step < 0 && col == 1 {
			p.host.Select(at - 1)
			return
		}
		if step > 0 && col == 0 && at+1 < len(p.rows) {
			p.host.Select(at + 1)
			return
		}
	}
	if step < 0 && hasRail {
		p.railFocused = true
		items, _ := p.buildRailItems(s)
		p.railIdx = p.railIndexForSection(items, p.atlasSection)
		return
	}
	p.show(p.tab + step)
}

func (p *Page) handleAtlasSelect(idx int, s page.Snapshot) bool {
	if !p.railFocused {
		return false
	}
	items, _ := p.buildRailItems(s)
	if len(items) == 0 {
		return true
	}
	idx = max(0, min(idx, len(items)-1))
	p.railIdx = idx
	p.selectAtlasSection(items[idx].id, s)
	return true
}

func (p *Page) handleAtlasWheel(delta int) {
	if delta == 0 {
		return
	}
	cols := max(1, p.atlasGridCols(p.lastW))
	totalRows := (len(p.rows) + cols - 1) / cols
	visRows := max(1, p.atlasVisRows)
	maxScroll := max(0, totalRows-visRows)
	p.atlasScroll = max(0, min(maxScroll, p.atlasScroll+delta))
}

func (p *Page) clampedAtlasScroll(focusedIdx, totalCards, cols, visRows int) int {
	if totalCards == 0 || cols <= 0 {
		return 0
	}
	totalRows := (totalCards + cols - 1) / cols
	maxScroll := max(0, totalRows-max(1, visRows))
	scroll := max(0, min(maxScroll, p.atlasScroll))
	if focusedIdx >= 0 && focusedIdx < totalCards {
		fRow := focusedIdx / cols
		if fRow < scroll {
			scroll = fRow
		}
		if fRow >= scroll+max(1, visRows) {
			scroll = fRow - max(1, visRows) + 1
		}
	}
	return max(0, min(maxScroll, scroll))
}

// paintTopBar draws the Spatial Atlas top toolbar on row 0 (blank when in compact table mode).
func (p *Page) paintTopBar(at declarative.Place) {
	if !p.atlasActive(at.Snapshot) {
		return
	}
	c, s, pal := at.Canvas, at.Snapshot, at.Canvas.Palette
	y, x, right := at.Rect.Y, at.Rect.X+2, at.Rect.X+at.Rect.W-2
	if right <= x {
		return
	}
	c.Screen.FillRect(at.Rect, ' ', pal.Text, pal.Surface, 0)

	x = c.Screen.DrawBadge(x, y, right, "◈ CONFIG ATLAS", pal.Bg, pal.Accent, true) + 2

	// Live search status pill.
	query := strings.TrimSpace(p.search.Text())
	searchKey := page.ActionKey(s, "ui.search.open", "/")
	if query != "" {
		lbl := fmt.Sprintf("%s %s (%d)", cmp.Or(searchKey, "/"), query, len(p.rows))
		x = c.Screen.DrawBadge(x, y, right, lbl, pal.Bg, pal.Amber, true) + 1
		x = c.Screen.DrawBadgeHit(x, y, right, "×", pal.Bg, pal.Rose, true, render.HitZone{
			Scope: "page", Kind: hitAtlasSearchClear, ID: "clear",
		}) + 2
	} else {
		lbl := cmp.Or(page.Hint("search", searchKey), "search")
		x = c.Screen.DrawBadge(x, y, right, lbl, pal.Muted, pal.SurfaceHi, false) + 2
	}

	// Clickable [ ≠ Modified only ] filter chip.
	_, totalMods := p.buildRailItems(s)
	modLabel := fmt.Sprintf("≠ Modified (%d)", totalMods)
	if p.modifiedOnly || p.atlasSection == atlasSectionModified {
		x = c.Screen.DrawBadgeHit(x, y, right, modLabel, pal.Bg, pal.Amber, true, render.HitZone{
			Scope: "page", Kind: hitAtlasFilterMod, ID: "modified",
		}) + 1
	} else {
		modFG := pal.Muted
		if totalMods > 0 {
			modFG = pal.Amber
		}
		x = c.Screen.DrawBadgeHit(x, y, right, modLabel, modFG, pal.SurfaceHi, false, render.HitZone{
			Scope: "page", Kind: hitAtlasFilterMod, ID: "modified",
		}) + 1
	}

	// Clickable [ ↺ Reset group ] affordance when modified settings exist in current scope.
	scopeMods := p.modifiedCountInScope(s)
	if scopeMods > 0 && p.atlasSection != atlasSectionOffLimits {
		resetLbl := fmt.Sprintf("↺ Reset group (%d)", scopeMods)
		if p.categoryFilter == "" {
			resetLbl = fmt.Sprintf("↺ Reset all (%d)", scopeMods)
		}
		x = c.Screen.DrawBadgeHit(x+1, y, right, resetLbl, pal.Rose, pal.SurfaceHi, true, render.HitZone{
			Scope: "page", Kind: hitAtlasResetGroup, ID: p.categoryFilter,
		}) + 1
	}

	// Right-aligned live key hints.
	ck := func(cmd, fb string) string { return page.CommandKey(s, "config", cmd, 0, fb) }
	hints := page.JoinHints(
		page.Hint("toggle", ck("atlas_toggle", "space")),
		page.Hint("modified", ck("toggle_modified", "f")),
		page.Hint("reset", ck("reset_setting", "R")),
		page.Hint("rail", page.MotionKey(s, "col", -1, "h"), page.MotionKey(s, "col", 1, "l")),
	)
	if hw := utf8.RuneCountInString(hints); hw > 0 && right-hw > x+1 {
		c.Screen.DrawTruncated(right-hw, y, hw, hints, pal.Muted, pal.Surface, 0)
	}
}

func (p *Page) modifiedCountInScope(s page.Snapshot) int {
	if s == nil {
		return 0
	}
	wantOrder := -1
	if p.categoryFilter != "" {
		wantOrder = domain.SettingCategoryOrder(p.categoryFilter)
	}
	n := 0
	for rec := range s.Records("setting") {
		if wantOrder >= 0 && domain.SettingCategoryOrder(rec.StringProp("category")) != wantOrder {
			continue
		}
		if _, vv := settingValueView(s, rec); vv.Changed() {
			n++
		}
	}
	return n
}

// paintAtlas renders the Spatial Atlas Left Navigation Rail + Adaptive Control Card Grid.
func (p *Page) paintAtlas(at declarative.Place) {
	c, s, pal := at.Canvas, at.Snapshot, at.Canvas.Palette
	area := at.Rect
	if area.W < 10 || area.H < 4 {
		return
	}

	items, _ := p.buildRailItems(s)
	railW := p.atlasRailWidth(area.W)

	canvasArea := area
	if railW > 0 {
		railRect := render.Rect{X: area.X, Y: area.Y, W: railW, H: area.H}
		p.paintAtlasRail(c, s, railRect, items)
		divFG := pal.Border
		if c.Live && p.railFocused {
			divFG = pal.Focus
		}
		c.Screen.DrawVLine(area.X+railW, area.Y, area.H, divFG, pal.Bg)
		canvasArea = render.Rect{X: area.X + railW + 2, Y: area.Y, W: area.W - railW - 3, H: area.H}
	} else {
		// Narrow terminal fallback: collapse Left Nav Rail into a 1-row clickable category chip strip.
		chipRect := render.Rect{X: area.X + 1, Y: area.Y, W: area.W - 2, H: 1}
		p.paintNarrowCategoryChips(c, chipRect, items)
		canvasArea = render.Rect{X: area.X + 1, Y: area.Y + 1, W: area.W - 2, H: area.H - 1}
	}

	p.paintAtlasCards(c, s, canvasArea)
}

func (p *Page) paintAtlasRail(c page.Canvas, s page.Snapshot, r render.Rect, items []railItem) {
	pal := c.Palette
	c.Screen.FillRect(r, ' ', pal.Text, pal.Surface, 0)
	c.Screen.AddHit(render.HitZone{Rect: r, Scope: "page", Kind: "region", ID: "atlas_rail"})

	hdrFG := pal.Muted
	hdrLabel := "CATEGORIES"
	if c.Live && p.railFocused {
		hdrFG = pal.Focus
		hdrLabel = "CATEGORIES · FOCUSED"
	}
	c.Screen.DrawTruncated(r.X+2, r.Y, max(1, r.W-3), hdrLabel, hdrFG, pal.Surface, vt.AttrBold)

	rowY := r.Y + 1
	maxY := r.Y + r.H
	for i, it := range items {
		if rowY >= maxY {
			break
		}
		isSelected := it.id == p.atlasSection
		if p.railFocused {
			isSelected = i == p.railIdx
		}
		rowBG := pal.Surface
		barCh := ' '
		barFG := pal.Border
		iconFG := pal.Cyan
		lblFG := pal.TextDim
		lblAttr := vt.Attr(0)

		if isSelected {
			barCh = '┃'
			lblAttr = vt.AttrBold
			if c.Live && p.railFocused {
				rowBG = pal.FocusBg
				barFG = pal.Focus
				iconFG = pal.Focus
				lblFG = pal.Focus
			} else {
				rowBG = pal.SurfaceHi
				barFG = pal.Accent
				iconFG = pal.Accent
				lblFG = pal.Text
			}
		}
		if it.id == atlasSectionOffLimits && it.modified > 0 && !(c.Live && p.railFocused && isSelected) {
			iconFG = pal.Rose
		}
		if it.id == atlasSectionModified && it.count > 0 && !(c.Live && p.railFocused && isSelected) {
			iconFG = pal.Amber
		}

		rowRect := render.Rect{X: r.X, Y: rowY, W: r.W, H: 1}
		c.Screen.FillRect(rowRect, ' ', lblFG, rowBG, 0)
		c.Screen.SetCell(r.X, rowY, vt.Cell{Rune: barCh, FG: barFG, BG: rowBG, Width: 1})

		// Right-side count and ≠N modified badge.
		rightEdge := r.X + r.W - 1
		badgeRight := rightEdge
		if it.modified > 0 && it.id != atlasSectionOffLimits {
			modTxt := "≠" + strconv.Itoa(it.modified)
			mw := utf8.RuneCountInString(modTxt) + 2
			bx := badgeRight - mw
			if bx > r.X+8 {
				c.Screen.DrawBadge(bx, rowY, badgeRight, modTxt, pal.Bg, pal.Amber, true)
				badgeRight = bx - 1
			}
		} else if it.id == atlasSectionOffLimits && it.modified > 0 {
			modTxt := "⊘" + strconv.Itoa(it.modified)
			mw := utf8.RuneCountInString(modTxt) + 2
			bx := badgeRight - mw
			if bx > r.X+8 {
				c.Screen.DrawBadge(bx, rowY, badgeRight, modTxt, pal.Bg, pal.Rose, true)
				badgeRight = bx - 1
			}
		}
		cntTxt := strconv.Itoa(it.count)
		cw := utf8.RuneCountInString(cntTxt)
		if badgeRight-cw > r.X+8 {
			c.Screen.DrawTruncated(badgeRight-cw, rowY, cw, cntTxt, pal.Muted, rowBG, 0)
			badgeRight = badgeRight - cw - 1
		}

		c.Screen.DrawTruncated(r.X+2, rowY, 2, it.icon, iconFG, rowBG, vt.AttrBold)
		lblW := max(1, badgeRight-(r.X+4))
		c.Screen.DrawTruncated(r.X+4, rowY, lblW, it.label, lblFG, rowBG, lblAttr)

		c.Screen.AddHit(render.HitZone{
			Rect:  rowRect,
			Scope: "page",
			Kind:  hitAtlasRail,
			ID:    it.id,
			Index: i,
		})
		rowY++

		if it.divider && rowY < maxY {
			c.Screen.DrawHLine(r.X+1, rowY, max(1, r.W-2), pal.Border, pal.Surface)
			rowY++
		}
	}
	_ = s
}

func (p *Page) paintNarrowCategoryChips(c page.Canvas, r render.Rect, items []railItem) {
	pal := c.Palette
	x, right := r.X, r.X+r.W
	for i, it := range items {
		label := it.label
		if it.id == atlasSectionAll {
			label = "All"
		} else if it.modified > 0 && it.id != atlasSectionOffLimits {
			label += " ≠" + strconv.Itoa(it.modified)
		}
		active := it.id == p.atlasSection
		fg, bg := pal.TextDim, pal.SurfaceHi
		if active {
			fg, bg = pal.Bg, pal.Accent
		}
		if x+utf8.RuneCountInString(label)+3 > right {
			break
		}
		x = c.Screen.DrawBadgeHit(x, r.Y, right, label, fg, bg, active, render.HitZone{
			Scope: "page", Kind: hitAtlasRail, ID: it.id, Index: i,
		}) + 1
	}
}

func (p *Page) paintAtlasCards(c page.Canvas, s page.Snapshot, r render.Rect) {
	pal := c.Palette
	if r.W < 16 || r.H < atlasCardHeight {
		return
	}
	if len(p.rows) == 0 {
		p.paintAtlasEmpty(c, r)
		return
	}

	cols := 1
	if r.W >= atlasTwoColMinWidth {
		cols = 2
	}
	cardW := r.W
	if cols == 2 {
		cardW = (r.W - atlasCardGapX) / 2
	}
	strideY := atlasCardHeight + atlasCardGapY
	visRows := max(1, (r.H+atlasCardGapY)/strideY)
	p.atlasCols = cols
	p.atlasCardH = strideY
	p.atlasVisRows = visRows

	focusedIdx := p.host.At()
	scrollRow := p.clampedAtlasScroll(focusedIdx, len(p.rows), cols, visRows)
	p.atlasScroll = scrollRow

	startIdx := scrollRow * cols
	for row := 0; row < visRows; row++ {
		cy := r.Y + row*strideY
		if cy+atlasCardHeight > r.Y+r.H {
			break
		}
		for col := 0; col < cols; col++ {
			idx := startIdx + row*cols + col
			if idx >= len(p.rows) {
				break
			}
			cx := r.X + col*(cardW+atlasCardGapX)
			cardRect := render.Rect{X: cx, Y: cy, W: cardW, H: atlasCardHeight}
			isFocused := !p.railFocused && idx == focusedIdx
			rec := p.rows[idx]
			if p.atlasSection == atlasSectionOffLimits {
				p.paintOffLimitsCard(c, s, idx, rec, cardRect, isFocused)
			} else {
				p.paintSettingCard(c, s, idx, rec, cardRect, isFocused)
			}
		}
	}

	totalRows := (len(p.rows) + cols - 1) / cols
	if totalRows > visRows {
		c.Screen.DrawScrollBadge(r.X+r.W-1, r.Y+r.H-1, scrollRow, visRows, totalRows, pal, pal.Bg)
	}
}

func (p *Page) paintAtlasEmpty(c page.Canvas, r render.Rect) {
	pal := c.Palette
	boxW := min(r.W, 56)
	boxH := min(r.H, 5)
	box := render.Rect{X: r.X, Y: r.Y, W: boxW, H: boxH}
	c.Screen.DrawBox(box, pal.Border, pal.Surface, true)
	msg := "No settings in this section."
	switch {
	case strings.TrimSpace(p.search.Text()) != "":
		msg = "No settings match your current search."
	case p.modifiedOnly || p.atlasSection == atlasSectionModified:
		msg = "All settings are at their defaults."
	case p.atlasSection == atlasSectionOffLimits:
		msg = "No programs registered."
	}
	c.Screen.DrawTruncated(box.X+2, box.Y+1, box.W-4, msg, pal.TextDim, pal.Surface, vt.AttrItalic)
	if box.H >= 4 {
		c.Screen.DrawBadgeHit(box.X+2, box.Y+3, box.X+box.W-2, "◈ Show All Settings", pal.Bg, pal.Accent, true, render.HitZone{
			Scope: "page", Kind: hitAtlasShowAll, ID: "all",
		})
	}
}

// atlasAbout builds rich Setting DNA or Category DNA for Mabuchii's normal right-hand Inspector.
func (p *Page) atlasAbout(s page.Snapshot) *page.About {
	ck := func(cmd, fb string) string { return page.CommandKey(s, "config", cmd, 0, fb) }
	if p.railFocused {
		items, totalMods := p.buildRailItems(s)
		if p.railIdx < 0 || p.railIdx >= len(items) {
			return nil
		}
		it := items[p.railIdx]
		facts := [][2]string{
			{"Section", it.label},
			{"Items", strconv.Itoa(it.count)},
			{"Modified", strconv.Itoa(it.modified)},
			{"Total Modified", strconv.Itoa(totalMods)},
		}
		keys := [][2]string{
			{page.MotionKey(s, "col", 1, "l"), "focus cards"},
			{ck("toggle_modified", "f"), "modified only"},
			{page.ActionKey(s, "ui.search.open", "/"), "search"},
		}
		return &page.About{
			Title: it.icon + " " + it.label,
			Line:  "Config Spatial Atlas category",
			Color: "accent",
			Facts: facts,
			Keys:  keys,
		}
	}

	f := p.host.Facts(s)
	if !f.HasFocused {
		return nil
	}
	rec := f.Focused
	if rec.Kind == "harness" {
		ol := page.OffLimits(s)
		status := "allowed"
		col := "emerald"
		if ol.Mark(rec) != "" {
			status = "off limits"
			col = "rose"
		}
		facts := [][2]string{
			{"Program ID", rec.ID},
			{"Status", status},
			{"Brand", cmp.Or(rec.StringProp("brand"), "unknown")},
			{"Binary", cmp.Or(rec.StringProp("binary"), rec.ID)},
		}
		if by := ol.BlockedBy(rec); by != "" {
			facts = append(facts, [2]string{"Blocked By", by})
		}
		keys := [][2]string{
			{page.ActionKey(s, "record.toggle_off_limits", "x"), "toggle off-limits"},
			{ck("atlas_toggle", "space"), "toggle off-limits"},
			{page.ActionKey(s, "record.edit", "e"), "edit program"},
		}
		return &page.About{
			Title: cmp.Or(rec.Title(), rec.ID),
			Line:  "Program off-limits control",
			Color: col,
			Facts: facts,
			Keys:  keys,
		}
	}

	spec, view := settingValueView(s, rec)
	shown := value.Shown(s, view)
	catLabel := domain.SettingCategoryLabel(rec.StringProp("category"))
	valLine := cmp.Or(shown.Now, "(unset)")
	tone := "cyan"
	if view.Changed() {
		valLine += " (default: " + cmp.Or(view.Default, "(unset)") + ")"
		tone = "amber"
	}
	facts := [][2]string{
		{"Key", rec.ID},
		{"Current", cmp.Or(shown.Now, "(unset)")},
		{"Category", catLabel},
		{"Type", cmp.Or(string(spec.Type), string(view.Kind))},
	}
	if view.HasDefault {
		facts = append(facts, [2]string{"Default", cmp.Or(view.Default, "(unset)")})
	}
	if pages := domain.Strings(rec.Props["pages"]); len(pages) > 0 {
		facts = append(facts, [2]string{"Pages", strings.Join(pages, ", ")})
	}
	if desc := strings.TrimSpace(rec.StringProp("description")); desc != "" {
		facts = append(facts, [2]string{"Description", desc})
	}
	keys := [][2]string{
		{ck("atlas_toggle", "space"), "toggle / cycle"},
		{ck("activate", "enter"), "activate / edit"},
		{ck("reset_setting", "R"), "reset to default"},
		{ck("toggle_modified", "f"), "modified only"},
	}
	return &page.About{
		Title: cmp.Or(rec.Title(), rec.ID),
		Line:  valLine,
		Color: tone,
		Facts: facts,
		Keys:  keys,
	}
}
