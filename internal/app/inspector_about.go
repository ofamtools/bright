package app

import (
	"cmp"
	"fmt"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

// focusedAbout is what the page (or focused left-rail row) says of a thing with the focus
// that is no record. While the left rail has focus, never leak stale stage About details.
func (a *App) focusedAbout() *page.About {
	if a.sideTabs.HasKeys() && !a.ui.modalCapturesFocus() {
		return a.sideTabAbout()
	}
	return a.focusFacts().About
}

func (a *App) sideTabAbout() *page.About {
	target := a.sideTabs.Row()
	if target == "" {
		return nil
	}
	keys := a.sideTabAboutKeys()
	switch {
	case target == brandTarget:
		return &page.About{
			Title: "Mabuchii",
			Line:  "brand · release & version info",
			Color: "accent",
			Facts: [][2]string{{"Section", "rail"}, {"Row", "brand"}},
			Keys:  keys,
		}
	case target == foldTarget:
		sw, _ := a.screen.Size()
		return &page.About{
			Title: "Navigation Rail",
			Line:  "fold / expand left rail",
			Color: "cyan",
			Facts: [][2]string{{"Section", "rail"}, {"State", a.sideTabsState(sw)}},
			Keys:  keys,
		}
	case target == pagesAccordionTarget:
		state := "collapsed"
		if a.pagesAccordionOpen() {
			state = "open"
		}
		return &page.About{
			Title: "Pages",
			Line:  "accordion section",
			Color: "cyan",
			Facts: [][2]string{{"Section", "pages"}, {"State", state}, {"Pages", fmt.Sprint(len(a.pageRows()))}},
			Keys:  keys,
		}
	case target == hiddenTarget:
		return &page.About{
			Title: "Hidden Pages",
			Line:  "restore hidden pages",
			Color: "muted",
			Facts: [][2]string{{"Section", "pages"}, {"Row", "hidden"}},
			Keys:  keys,
		}
	case strings.HasPrefix(target, sideActionTargetPrefix):
		act, ok := a.sideActionByTarget(target)
		title := strings.TrimPrefix(target, sideActionTargetPrefix)
		facts := [][2]string{{"Section", "rail"}, {"Kind", "action"}}
		if ok {
			title = cmp.Or(act.label, title)
			if act.actionID != "" {
				facts = append(facts, [2]string{"Action", act.actionID})
			}
		}
		return &page.About{Title: title, Line: "quick action", Color: "accent", Facts: facts, Keys: keys}
	case strings.HasPrefix(target, groupTarget):
		groupKey := strings.TrimPrefix(target, groupTarget)
		row, _ := a.sideRowOf(target)
		state := "open"
		if row.closed {
			state = "closed"
		}
		return &page.About{
			Title: cmp.Or(row.page.Title, groupKey),
			Line:  "page group · " + state,
			Color: "cyan",
			Facts: [][2]string{{"Section", groupKey}, {"Rows", fmt.Sprint(row.rows)}, {"State", state}},
			Keys:  keys,
		}
	case target == allPanes:
		return &page.About{
			Title: "All panes",
			Line:  "Agents workspace filter",
			Color: "cyan",
			Facts: [][2]string{{"Section", domain.PagesTask}, {"Active", fmt.Sprint(len(a.alivePanes()))}},
			Keys:  keys,
		}
	case strings.HasPrefix(target, sideNavItemPrefix):
		id := strings.TrimPrefix(target, sideNavItemPrefix)
		sec, item, found := a.sideNavSectionAndItem(id)
		title := id
		line := "navigation item"
		col := "cyan"
		var facts [][2]string
		if found {
			title = cmp.Or(item.Label, id)
			line = cmp.Or(sec.Title, line)
			col = cmp.Or(item.Tone, sec.Tone, col)
			facts = append(facts, [2]string{"Section", cmp.Or(sec.Title, sec.ID)}, [2]string{"ID", item.ID})
			if item.Badge != "" {
				facts = append(facts, [2]string{"Badge", item.Badge})
			}
		} else {
			facts = append(facts, [2]string{"ID", id})
		}
		if modeID := a.sideTabPageMinorMode(target); modeID != "" {
			facts = append(facts, [2]string{"Mode", a.formatModeStatus(modeID)})
		}
		return &page.About{Title: title, Line: line, Color: col, Facts: facts, Keys: keys}
	}

	bp, hasBP := builtinPageMeta(target)
	row, hasRow := a.sideRowOf(target)
	title := cmp.Or(row.page.Title, bp.Title, target)
	if icon := cmp.Or(row.page.Icon, bp.Icon); icon != "" {
		title = icon + " " + title
	}
	var lineParts []string
	lineParts = append(lineParts, "built-in page")
	if key := cmp.Or(row.page.Key, bp.Key); key != "" {
		lineParts = append(lineParts, "#"+key)
	}
	if row.page.Pinned {
		lineParts = append(lineParts, "pinned")
	}
	facts := [][2]string{
		{"ID", cmp.Or(bp.ID, target)},
		{"Kind", "builtin page"},
		{"Section", cmp.Or(row.page.Group, domain.PagesMain)},
	}
	if modeID := a.sideTabPageMinorMode(target); modeID != "" {
		facts = append(facts, [2]string{"Mode", a.formatModeStatus(modeID)})
	}
	if hasBP && bp.Setting != "" {
		facts = append(facts, [2]string{"Setting", bp.Setting})
	}
	if hasRow && (row.page.Working > 0 || row.page.Waiting > 0 || row.page.Status.Done > 0) {
		facts = append(facts, [2]string{
			"Activity",
			fmt.Sprintf("%d active · %d waiting · %d done", row.page.Working, row.page.Waiting, row.page.Status.Done),
		})
	}
	if hasBP && bp.Hint != "" {
		facts = append(facts, [2]string{"About", bp.Hint})
	}
	return &page.About{
		Title: title,
		Line:  strings.Join(lineParts, " · "),
		Color: cmp.Or(bp.Color, "cyan"),
		Facts: facts,
		Keys:  keys,
	}
}

func (a *App) formatModeStatus(modeID string) string {
	if a.ui.isModeDisabled(modeID) {
		return modeID + " (off)"
	}
	return modeID
}

func (a *App) sideTabAboutKeys() [][2]string {
	if a.keymap == nil {
		return nil
	}
	var out [][2]string
	seen := map[string]bool{}
	for _, b := range a.keymap.ActiveBindings(a.baseFacts()) {
		if b.Mode != "minor.side_tabs" || b.Key == "" || seen[b.Key] {
			continue
		}
		seen[b.Key] = true
		out = append(out, [2]string{b.Key, a.bindingLabel(b)})
		if len(out) >= 6 {
			break
		}
	}
	return out
}

func builtinPageMeta(target string) (domain.BuiltinPage, bool) {
	for _, p := range domain.MainPages() {
		if p.ID == target || (p.Token != "" && p.Token == target) {
			return p, true
		}
	}
	for _, p := range domain.MorePages() {
		if p.ID == target || (p.Token != "" && p.Token == target) {
			return p, true
		}
	}
	return domain.BuiltinPage{}, false
}

func isNonPageSideTarget(target string) bool {
	return target == "" ||
		target == brandTarget ||
		target == hiddenTarget ||
		target == foldTarget ||
		target == pagesAccordionTarget ||
		strings.HasPrefix(target, sideActionTargetPrefix) ||
		strings.HasPrefix(target, groupTarget) ||
		strings.HasPrefix(target, sideNavItemPrefix) ||
		strings.HasPrefix(target, taskTarget)
}

func (a *App) pageRecordByIDOrSlug(id string) (domain.Record, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return domain.Record{}, false
	}
	if rec, ok := a.search.pageByID(id); ok {
		return rec, true
	}
	for _, rec := range a.search.findRecords("page", "") {
		if strings.EqualFold(strings.TrimSpace(rec.StringProp("slug")), id) {
			return rec, true
		}
	}
	if a.lib != nil && a.reads != nil {
		if rec, ok := a.lib.storedRecord(domain.Ref{Kind: "page", ID: id}); ok {
			return rec, true
		}
	}
	return domain.Record{}, false
}

func (a *App) sideNavSectionAndItem(id string) (page.SideNavSection, page.SideNavItem, bool) {
	for _, sec := range a.activeSideNav().Sections {
		for _, item := range sec.Items {
			if item.ID == id {
				return sec, item, true
			}
		}
	}
	return page.SideNavSection{}, page.SideNavItem{}, false
}

func (u *uiState) hasMode(modeID string) bool {
	for _, m := range u.listOf("mode") {
		if m.ID == modeID {
			return true
		}
	}
	return false
}

func (a *App) sideTabPageMinorMode(target string) string {
	check := func(slug string) string {
		slug = strings.TrimSpace(slug)
		if slug == "" {
			return ""
		}
		if modeID := "minor.page." + slug; a.ui.hasMode(modeID) {
			return modeID
		}
		return ""
	}
	if id, ok := strings.CutPrefix(target, "page:"); ok {
		if rec, found := a.pageRecordByIDOrSlug(id); found {
			if modeID := check(rec.StringProp("slug")); modeID != "" {
				return modeID
			}
			if rec.StringProp("pageKind") == "extension" {
				return check(string(pageExtension))
			}
		}
		return check(string(pageCustom))
	}
	if id, ok := strings.CutPrefix(target, sideNavItemPrefix); ok {
		if raw, ok := strings.CutPrefix(id, "work:"); ok {
			return check(raw)
		}
		if raw, ok := strings.CutPrefix(id, "pipe:"); ok {
			return check(raw)
		}
		return ""
	}
	if isNonPageSideTarget(target) {
		return ""
	}
	return check(target)
}

// drawAbout shows a thing that is no record in the Inspector: its facts, then its keys.
func (c *chrome) drawAbout(r render.Rect, pal render.Palette, about *page.About) {
	const nameW = 11
	y, end := r.Y, r.Y+r.H-1
	line := func(x, w int, text string, col vt.Color, attr vt.Attr) {
		if y < end {
			c.screen.DrawTruncated(x, y, w, text, col, pal.Surface, attr)
		}
	}
	line(r.X, r.W, about.Title, pal.Text, vt.AttrBold)
	y++
	line(r.X, r.W, about.Line, pal.SemanticColor(about.Color), 0)
	y += 2
	for _, fact := range about.Facts {
		line(r.X, nameW-1, fact[0], pal.Muted, 0)
		for _, text := range render.Wrap(fact[1], r.W-nameW) {
			line(r.X+nameW, r.W-nameW, text, pal.Text, 0)
			y++
		}
	}
	if len(about.Keys) == 0 {
		return
	}
	y++
	line(r.X, r.W, "KEYS", pal.Blue, vt.AttrBold)
	y++
	for _, key := range about.Keys {
		line(r.X, 6, key[0], pal.Amber, vt.AttrBold)
		line(r.X+7, r.W-7, key[1], pal.TextDim, 0)
		y++
	}
}
