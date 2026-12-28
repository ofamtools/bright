package app

import (
	"fmt"
	"slices"
	"strings"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page"
	"bright/internal/page/searchbox"
	"bright/internal/render"
	"bright/internal/vt"
)

// A text typed after / filters: it hides the rows that do not match. Or it searches: all rows
// stay, the matches are marked, and n and N go from one to the next. alt+/ changes between the
// two. The style and what enter does are the same in every list, page and dialog that filters by
// the app's mode, because only this file knows them.
const (
	styleFilter = "filter"
	styleSearch = "search"

	stepAction = "ui.search.step"
)

func parseSearchStyle(raw string) filterMode {
	if strings.EqualFold(strings.TrimSpace(raw), styleSearch) {
		return styleSearch
	}
	return styleFilter
}

func (u *uiState) searchStyleSetting() filterMode {
	return parseSearchStyle(u.settingString("ui.search_style", styleFilter))
}

// keepsRows is true while a typed text searches and hides nothing.
func (q *searching) keepsRows() bool {
	return q.chosenStyle.current(q.ui.searchStyleSetting()) == styleSearch
}

// runSearchStyle changes how a typed text works, until the setting changes: to the given style,
// or to the other one.
func (a *App) runSearchStyle(args map[string]any) dispatch.Result {
	style := filterMode(styleSearch)
	if raw := strings.TrimSpace(domain.FormatValue(args["style"])); raw != "" {
		style = parseSearchStyle(raw)
	} else if a.search.keepsRows() {
		style = styleFilter
	}
	a.chosenStyle.choose(style, a.ui.searchStyleSetting())
	a.filterChanged()
	if style == styleSearch {
		return dispatch.Result{Message: "Search: all rows stay, n and N go to the next and previous match"}
	}
	return dispatch.Result{Message: "Filter: only the rows that match show"}
}

func (u *uiState) paletteText() (text string, typing bool) {
	return u.overlayBuf.String(), u.overlayInsert
}

func (u *uiState) enterPaletteText() {
	u.overlayBuf.ApplyReadline("end")
	u.overlayInsert = true
}

func (u *uiState) leavePaletteText() {
	u.overlayInsert = false
}

func (u *uiState) leaveSearch() { u.searchEditing = false }

// typedFilter is the text of the filter that is open, and whether keys go into it now. It is
// off where nothing is open that filters, such as in a form.
func (a *App) typedFilter() (text string, typing, on bool) {
	if f, open := a.dialogFacts(); open {
		text = f.EditText
		if text == "" && f.Search != nil {
			text = f.Search.Text // the files window has a search box of its own
		}
		return text, f.Editing, f.ModeFor != ""
	}
	switch a.ui.currentOverlay() {
	case overlayPalette, overlayActions:
		text, typing = a.ui.paletteText()
		return text, typing, true
	case overlayFiles:
		if f, ok := a.modalFacts(overlayFiles); ok && f.Search != nil {
			return f.Search.Text, f.Editing, true
		}
		return "", false, false
	case overlayNone, overlayTasks:
		return a.searchBox().Text, a.ui.isSearchEditing(), true
	}
	return "", false, false
}

// leaveFilter is what enter does wherever a filter is typed: the text, the rows and the cursor
// stay, and the keys are those of normal mode again. It never picks, submits or closes, so that
// enter can do that in normal mode. False means that no filter is being typed.
func (a *App) leaveFilter(k keymap.Key) bool {
	if k.Name != "enter" || a.ui.isPasting() || a.replyFocused() {
		return false
	}
	if _, typing, on := a.typedFilter(); !on || !typing {
		return false
	}
	a.resetPrefixes()
	switch {
	case a.over.dialogOpen():
		a.tellOpenModal(page.Command{Name: "normal"})
	case a.ui.currentOverlay() == overlayPalette, a.ui.currentOverlay() == overlayActions:
		a.ui.leavePaletteText()
	case a.ui.currentOverlay() == overlayFiles:
		a.tellModal(overlayFiles, page.Command{Name: "exit_search"})
	default:
		a.ui.leaveSearch()
	}
	return true
}

// finding is true when n and N have matches to go to: a text was typed as a search, and the keys
// are those of normal mode.
func (a *App) finding() bool {
	if !a.search.keepsRows() || a.sideTabsFocused() || a.inputMode() == "insert" {
		return false
	}
	text, typing, on := a.typedFilter()
	if !on || typing || strings.TrimSpace(text) == "" {
		return false
	}
	_, on = a.filterKind()
	return on
}

// stepKey runs the keys of the search before those of the page, where they often mean "new".
// A key that the user gave another action keeps it.
func (a *App) stepKey(k keymap.Key) bool {
	if a.keymap.Pending() != "" || a.ui.isWinPrefixPending() || !a.finding() {
		return false
	}
	facts := a.currentFacts()
	steps := func(b keymap.Binding) bool { return b.Key == k.Name && b.Action == stepAction }
	if !slices.ContainsFunc(a.keymap.ActiveBindings(facts), steps) {
		return false
	}
	return a.resolveKey(k)
}

// stepMatch goes to the next row that matches, or with a negative delta to the previous one, and
// round at the ends.
func (a *App) stepMatch(args map[string]any) dispatch.Result {
	given := domain.Record{Props: args}
	delta := given.IntProp("delta") * max(1, min(given.IntProp("count"), maxCount))
	if delta == 0 {
		delta = 1
	}
	text, _, on := a.typedFilter()
	kind, byMode := a.filterKind()
	if !on || !byMode || strings.TrimSpace(text) == "" {
		return dispatch.Result{Message: "Nothing is searched here: type a text after / first"}
	}
	t := a.motionTarget(a.baseFacts())
	if !motionTargetHasCursor(t) || t.size <= 0 {
		return dispatch.Result{Message: "No rows to search here"}
	}
	matcher := domain.CompileFilterMode(a.search.filterModeFor(kind).Narrowing(), text)
	rows, known := a.matchingRows(matcher)
	if !known {
		return a.stepByRecord(t, matcher, delta)
	}
	if len(rows) == 0 {
		return dispatch.Result{Message: "No match for " + text}
	}
	at := nextMatch(rows, clampIdx(motionTargetPos(t), t.size), delta)
	a.selectIndex(t, rows[at])
	return dispatch.Result{Message: fmt.Sprintf("Match %d of %d", at+1, len(rows))}
}

// nextMatch is which of the sorted rows is delta matches away from the row pos.
func nextMatch(rows []int, pos, delta int) int {
	at, onMatch := slices.BinarySearch(rows, pos)
	if delta > 0 && !onMatch {
		delta-- // the match after pos is already one step away
	}
	return cycle(at, delta, len(rows))
}

// matchingRows are the rows under the cursor's keys that match. It is false for a page that
// cannot say so at once.
func (a *App) matchingRows(matcher domain.FilterMatcher) (rows []int, known bool) {
	over := a.ui.currentOverlay()
	if !a.over.dialogOpen() && (over == overlayPalette || over == overlayActions) {
		for i, e := range a.overlayActionItems(a.currentFacts()) {
			if _, ok := matcher.MatchFields(e.spec.Title, e.spec.ID, actionHaystack(e.spec, e.key)); ok {
				rows = append(rows, i)
			}
		}
		return rows, true
	}
	p, ok := a.hosted.modal(over)
	if !ok {
		p, ok = a.hosted.page(a.ui.currentPage())
	}
	if finder, can := p.(page.Finder); ok && can {
		return finder.Found(newPageSnapshot(a), matcher)
	}
	return nil, false
}

// stepByRecord goes row by row and asks each time whether the record there matches. The cursor
// comes back when none does.
func (a *App) stepByRecord(t motionTarget, matcher domain.FilterMatcher, delta int) dispatch.Result {
	pos, dir, left := clampIdx(motionTargetPos(t), t.size), 1, delta
	if delta < 0 {
		dir, left = -1, -delta
	}
	found := pos
	for i := 1; i <= t.size && left > 0; i++ {
		at := cycle(pos, dir*i, t.size)
		a.selectIndex(t, at)
		if a.focusedMatches(matcher) {
			found = at
			left--
		}
	}
	a.selectIndex(t, found)
	if found == pos && !a.focusedMatches(matcher) {
		return dispatch.Result{Message: "No match here"}
	}
	return dispatch.Result{Message: fmt.Sprintf("Match in row %d of %d", found+1, t.size)}
}

func (a *App) focusedMatches(matcher domain.FilterMatcher) bool {
	rec, ok := a.focusedRecord()
	if !ok {
		return false
	}
	if _, ok := matcher.MatchRecord(rec, "title"); ok {
		return true
	}
	if id := rec.StringProp("paneId"); id != "" {
		_, ok = matcher.MatchText(newPageSnapshot(a).PaneTitle(id))
		return ok
	}
	return false
}

// markMatches marks what was typed wherever it stands on a page that does not mark its own
// matches. It works on the finished picture, so each page has it, also one that is new.
func (c *chrome) markMatches(area render.Rect, f page.Facts, terminals []render.Rect, pal render.Palette) {
	if f.MarksMatches || f.ModeFor == "" || !c.ui.settingBool("ui.filter_highlight", true) {
		return
	}
	text := c.ui.pageSearch()
	if f.Search != nil {
		text = f.Search.Text
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	matcher := domain.CompileFilterMode(c.search.filterModeFor(f.ModeFor), text)
	searchbox.MarkArea(c.screen, area, terminals, matcher.LiteralSpans, pal)
}

// leftOut remembers where a page draws terminals: what stands in them was not searched.
func leftOut(into *[]render.Rect, draw func(page.Terminal)) func(page.Terminal) {
	return func(t page.Terminal) {
		*into = append(*into, t.Area)
		draw(t)
	}
}

// paletteMatcher marks what was typed in the palette.
func (q *searching) paletteMatcher() domain.FilterMatcher {
	text, _ := q.ui.paletteText()
	return domain.CompileFilterMode(q.filterModeFor("*"), text)
}

// drawFound draws a text of the shell's own lists with its matches marked.
func (c *chrome) drawFound(x, y, w int, text string, fg, bg vt.Color, attrs vt.Attr, match domain.FilterMatcher, pal render.Palette) {
	searchbox.DrawHighlighted(c.screen, x, y, w, text, fg, bg, attrs, match.Spans(text), pal, c.ui.settingBool("ui.filter_highlight", true))
}
