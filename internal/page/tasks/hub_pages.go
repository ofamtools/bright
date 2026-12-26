package tasks

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"

	"github.com/mattn/go-runewidth"
)

// The Artifacts and Thread tabs list their pinned rows, then one page of the others. The
// first page of threads is the newest, and it reads from old to new like the conversation.
// Artifacts are grouped by noun and can be narrowed to one; threads can be narrowed to panes.

const (
	artifactTab = 3
	threadTab   = 4
	everything  = "all"
	noPane      = "none"
)

// hubPage is what a paged tab shows of a task's rows.
type hubPage struct {
	pinned, paged []domain.Record
	page, pages   int
	from, to      int // which of the rows that are not pinned, counted from 1
	total         int
	newestFirst   bool
}

// newHubPage takes page at of rows, which are in order. A size of 0 puts them all on one.
func newHubPage(rows []domain.Record, at, size int, newestFirst bool) hubPage {
	l := hubPage{newestFirst: newestFirst}
	var rest []domain.Record
	for _, rec := range rows {
		if rec.BoolProp("pinned") {
			l.pinned = append(l.pinned, rec)
		} else {
			rest = append(rest, rec)
		}
	}
	if !newestFirst && len(rest) > 1 {
		slices.SortStableFunc(rest, func(a, b domain.Record) int {
			return cmp.Compare(artifactTier(a), artifactTier(b))
		})
	}
	l.total = len(rest)
	if size == 0 {
		size = max(1, l.total)
	}
	l.pages = max(1, (l.total+size-1)/size)
	l.page = clamp(at, l.pages)
	first := l.page * size
	last := min(l.total, first+size)
	l.from, l.to = min(first+1, last), last
	if newestFirst {
		first, last = l.total-last, l.total-first
	}
	l.paged = rest[first:last]
	return l
}

func (l hubPage) rows() []domain.Record { return slices.Concat(l.pinned, l.paged) }
func (l hubPage) at() int               { return l.page }
func (l hubPage) count() int            { return l.pages }

func (l hubPage) has(ref domain.Ref) bool {
	return slices.ContainsFunc(l.rows(), func(r domain.Record) bool { return r.Ref() == ref })
}

// label says which page is open, shorter when there is little room.
func (l hubPage) label(room int) string {
	text := fmt.Sprintf("= Page %d of %d", l.page+1, l.pages)
	if long := fmt.Sprintf("%s · %d–%d of %d", text, l.from, l.to, l.total); runewidth.StringWidth(long) <= room {
		return long
	}
	return text
}

// heading is the line above a row that starts the pinned rows, the artifacts of a noun or
// the threads below the pinned ones.
func (l hubPage) heading(row int, pal render.Palette, s page.Snapshot) (hubLine, bool) {
	return l.sectionHeading(row, false, pal, s)
}

func (l hubPage) sectionHeading(row int, skipKind bool, pal render.Palette, s page.Snapshot) (hubLine, bool) {
	head := func(icon, text string, col vt.Color) (hubLine, bool) {
		return hubLine{owner: -1, prefix: icon + " ", prefixCol: col, prefixB: true, text: text, textCol: col, textAttr: vt.AttrBold}, true
	}
	at := row - len(l.pinned)
	switch {
	case row == 0 && len(l.pinned) > 0:
		return head("◆", fmt.Sprintf("PINNED (%d)", len(l.pinned)), pal.Violet)
	case at < 0 || at >= len(l.paged):
	case l.newestFirst && at == 0 && len(l.pinned) > 0:
		return head("≡", fmt.Sprintf("THREADS (%d)", l.total), pal.Accent)
	case !l.newestFirst && !skipKind && (at == 0 || l.paged[at-1].Kind != l.paged[at].Kind):
		icon, col := s.Style(l.paged[at].Kind)
		return head(icon, strings.ToUpper(nounPlural(l.paged[at].Kind, s)), pal.SemanticColor(col))
	}
	return hubLine{}, false
}

// inlinePager formats a compact per-section pager bar rendered directly below a paged section.
func (l hubPage) inlinePager(focused bool, pal render.Palette, room int) hubLine {
	prevCol, nextCol := pal.Muted, pal.Muted
	if l.page > 0 {
		prevCol = pal.Cyan
	}
	if l.page < l.pages-1 {
		nextCol = pal.Cyan
	}
	lblCol := pal.Muted
	if focused {
		lblCol = pal.Text
	}
	lbl := l.label(max(16, room-18))
	return hubLine{
		owner: -1,
		spans: []hubSpan{
			{"< Prev", prevCol, vt.AttrBold},
			{"  ·  ", pal.Border, 0},
			{lbl, lblCol, 0},
			{"  ·  ", pal.Border, 0},
			{"Next >", nextCol, vt.AttrBold},
		},
	}
}

func (p *Page) hasPages() bool { return p.hubTab == artifactTab || p.hubTab == threadTab }

func pageSize(s page.Snapshot) int {
	if n, err := strconv.Atoi(settingText(s, "ui.tasks_hub_page_size")); err == nil {
		return max(0, n)
	}
	return 10
}

func settingText(s page.Snapshot, id string) string {
	for rec := range s.Records("setting") {
		if rec.ID == id {
			return strings.TrimSpace(domain.FormatValue(rec.Props["value"]))
		}
	}
	return ""
}

// pageKey is the list whose page is remembered: a tab of a task, and its noun on Artifacts.
func (p *Page) pageKey(taskID string) string {
	key := fmt.Sprintf("%s:%d", taskID, p.hubTab)
	if p.hubTab == artifactTab {
		key += ":" + p.artifactNoun[taskID]
	}
	return key
}

func (p *Page) kindPageKey(taskID string, tab int, kind string) string {
	return fmt.Sprintf("%s:%d:%s", taskID, tab, kind)
}

// activeSectionPager returns the focused section's pager, its page-map key, and the row
// index where that section begins.
func (p *Page) activeSectionPager(taskID string, groups hubGroups, s page.Snapshot) (hubPage, string, int, bool) {
	sections := p.sections(taskID, groups, s)
	rows := sectionRows(sections)
	if len(sections) == 0 {
		return newHubPage(nil, 0, 0, false), "", 0, false
	}
	sec, start, ok := sectionAtWithStart(sections, clamp(p.hubIdx, len(rows)))
	if !ok {
		sec, start = sections[0], 0
	}
	if sec.kind != "" {
		return sec.paged, p.kindPageKey(taskID, p.hubTab, sec.kind), start, true
	}
	if p.hasPages() {
		return p.openPage(taskID, groups[p.hubTab-1], s), p.pageKey(taskID), start, true
	}
	return newHubPage(nil, 0, 0, false), "", 0, false
}

func threadPane(turn domain.Record) string { return cmp.Or(turn.StringProp("paneId"), noPane) }

// passes reports whether the filter of the open tab keeps a row.
func (p *Page) passes(taskID string, rec domain.Record) bool {
	if p.hubTab == threadTab {
		panes := p.threadPanes[taskID]
		return len(panes) == 0 || slices.Contains(panes, threadPane(rec))
	}
	noun := p.artifactNoun[taskID]
	return noun == "" || noun == rec.Kind
}

// openPage is the open page of the open tab, given all rows of that tab in order.
func (p *Page) openPage(taskID string, rows []domain.Record, s page.Snapshot) hubPage {
	if p.hubTab == threadTab && threadCardsEnabled(s) {
		pg, _ := p.threadCardPage(taskID, rows, s)
		return pg
	}
	kept := slices.DeleteFunc(slices.Clone(rows), func(rec domain.Record) bool { return !p.passes(taskID, rec) })
	kept = p.filterHubRecords(kept, p.hubFilterTargetKind(), s)
	return newHubPage(kept, p.pages[p.pageKey(taskID)], pageSize(s), p.hubTab == threadTab)
}

func (p *Page) pageOf(taskID string, groups hubGroups, s page.Snapshot) hubPage {
	if !p.hasPages() {
		return newHubPage(nil, 0, 0, true)
	}
	return p.openPage(taskID, groups[p.hubTab-1], s)
}

func (p *Page) turnTo(taskID string, n int) {
	p.pages[p.pageKey(taskID)] = n
	p.focusHubRow(0)
}

// goToPage opens the next page, the prev one or a page number for the focused section's
// pager, and without any it asks for the number in the pager.
func (p *Page) goToPage(to string, s page.Snapshot) []page.Effect {
	t, ok := p.hubTask(s)
	if !ok || !p.canSplit(s) {
		return []page.Effect{page.Status{Text: "Open a task's Artifacts or Thread tab first"}}
	}
	l, key, startRow, paged := p.activeSectionPager(t.ID, p.index.of(s)[t.ID], s)
	if !paged {
		return []page.Effect{page.Status{Text: "Open a paged section (Artifacts, Questions, or Thread) first"}}
	}
	n := l.at()
	switch to {
	case "next":
		n++
	case "prev":
		n--
	case "":
		if l.count() == 1 {
			return []page.Effect{page.Status{Text: "There is only one page"}}
		}
		p.jumping = key
		p.jumpBuf.Clear()
		p.hubFocus = true
		return []page.Effect{page.Mode{Insert: true}}
	default:
		number, err := strconv.Atoi(strings.TrimSpace(to))
		if err != nil || number < 1 || number > l.count() {
			return []page.Effect{page.Status{Text: fmt.Sprintf("Type a page from 1 to %d", l.count()), IsErr: true}}
		}
		n = number - 1
	}
	switch {
	case n < 0:
		return []page.Effect{page.Status{Text: "This is the first page"}}
	case n >= l.count():
		return []page.Effect{page.Status{Text: "This is the last page"}}
	}
	p.pages[key] = n
	p.focusHubRow(startRow)
	return p.stopJump()
}

func (p *Page) stopJump() []page.Effect {
	if p.jumping == "" {
		return nil
	}
	p.jumping = ""
	return []page.Effect{page.Mode{Insert: false}}
}

// sendJump opens the typed page. Without a number it only closes the box.
func (p *Page) sendJump(s page.Snapshot) []page.Effect {
	if text := strings.TrimSpace(p.jumpBuf.String()); text != "" {
		return p.goToPage(text, s)
	}
	return p.stopJump()
}

// turnToRow opens the page that has a record, unless a filter leaves it out.
func (p *Page) turnToRow(t, rec domain.Record, s page.Snapshot) {
	groups := p.index.of(s)[t.ID]
	if p.hubTab == artifactTab && artifactsByKind(s) {
		key := p.kindPageKey(t.ID, artifactTab, artifactKind(rec))
		var ofKind []domain.Record
		for _, r := range groups[artifactTab-1] {
			if artifactKind(r) == artifactKind(rec) {
				ofKind = append(ofKind, r)
			}
		}
		was := p.pages[key]
		pg0 := newHubPage(ofKind, 0, pageSize(s), false)
		for n := range pg0.count() {
			if newHubPage(ofKind, n, pageSize(s), false).has(rec.Ref()) {
				p.pages[key] = n
				return
			}
		}
		p.pages[key] = was
		return
	}
	if !p.hasPages() {
		return
	}
	key := p.pageKey(t.ID)
	was := p.pages[key]
	for n := range p.pageOf(t.ID, groups, s).count() {
		p.pages[key] = n
		if p.pageOf(t.ID, groups, s).has(rec.Ref()) {
			return
		}
	}
	p.pages[key] = was
}

// nounCount is how many artifacts of one noun a task has.
type nounCount struct {
	kind, label string
	n           int
}

// artifactNouns lists all artifacts first, then each noun that has some.
func artifactNouns(artifacts []domain.Record, s page.Snapshot) []nounCount {
	out := []nounCount{{label: "All", n: len(artifacts)}}
	for _, rec := range artifacts {
		i := slices.IndexFunc(out, func(c nounCount) bool { return c.kind == artifactKind(rec) })
		if i < 0 {
			i = len(out)
			out = append(out, nounCount{kind: artifactKind(rec), label: nounPlural(artifactKind(rec), s)})
		}
		out[i].n++
	}
	return out
}

func nounPlural(kind string, s page.Snapshot) string {
	if kind == domain.AskOffScreen {
		return "Read off the screen"
	}
	for _, sc := range s.Schemas() {
		if sc.Kind == kind {
			return cmp.Or(sc.Plural, kind)
		}
	}
	return kind
}

// filterArtifacts narrows the Artifacts tab to a noun, to all, or to the next or prev noun.
func (p *Page) filterArtifacts(to string, s page.Snapshot) []page.Effect {
	t, ok := p.hubTask(s)
	if !ok {
		return []page.Effect{page.Status{Text: "Select a task to filter its artifacts"}}
	}
	nouns := artifactNouns(p.index.of(s)[t.ID][artifactTab-1], s)
	at := max(0, slices.IndexFunc(nouns, func(c nounCount) bool { return c.kind == p.artifactNoun[t.ID] }))
	switch to {
	case "", "next":
		at = cycle(at, 1, len(nouns))
	case "prev":
		at = cycle(at, -1, len(nouns))
	case everything:
		at = 0
	default:
		if at = slices.IndexFunc(nouns, func(c nounCount) bool { return c.kind == to }); at < 0 {
			return []page.Effect{page.Status{Text: "This task has no " + nounPlural(to, s)}}
		}
	}
	p.hubTab = artifactTab
	p.artifactNoun[t.ID] = nouns[at].kind
	p.turnTo(t.ID, 0)
	return nil
}

// filterThreads keeps the threads of the panes in arg, comma-separated. "all" keeps every
// thread, and without arg it asks which panes.
func (p *Page) filterThreads(arg string, s page.Snapshot) []page.Effect {
	t, ok := p.hubTask(s)
	if !ok {
		return []page.Effect{page.Status{Text: "Select a task to filter its threads"}}
	}
	if arg == "" {
		return []page.Effect{p.pickThreadPanes(t, s)}
	}
	var panes []string
	for _, id := range strings.Split(arg, ",") {
		if id = strings.TrimSpace(id); id != "" {
			panes = append(panes, id)
		}
	}
	if slices.Contains(panes, everything) {
		panes = nil
	}
	p.threadPanes[t.ID] = panes
	p.hubTab = threadTab
	p.turnTo(t.ID, 0)
	return []page.Effect{page.Status{Text: "Threads: " + p.threadPanesLabel(t.ID, s)}}
}

func (p *Page) pickThreadPanes(t domain.Record, s page.Snapshot) page.Pick {
	turns := p.index.of(s)[t.ID][threadTab-1]
	count := map[string]int{}
	ids := []string{}
	for _, turn := range slices.Backward(turns) {
		id := threadPane(turn)
		if count[id] == 0 {
			ids = append(ids, id)
		}
		count[id]++
	}
	selected := p.threadPanes[t.ID]
	for _, id := range selected {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(selected) == 0 {
		selected = []string{everything}
	}
	threads := func(n int) string {
		if n == 1 {
			return "1 thread"
		}
		return fmt.Sprintf("%d threads", n)
	}
	choices := []page.Choice{{ID: everything, Label: "All Panes", Detail: threads(len(turns))}}
	for _, id := range ids {
		detail := threads(count[id])
		if lp, ok := livePaneByID(id, s); ok && lp.BoolProp("alive") {
			detail += " · " + lp.StringProp("runStatus")
		} else if id != noPane {
			detail += " · exited"
		}
		choices = append(choices, page.Choice{ID: id, Label: threadPaneTitle(id, s), Detail: detail})
	}
	return page.Pick{
		Title: "Show threads from", Choices: choices, Arg: "task.hub_filter_threads",
		Many: true, Selected: selected, Everything: everything,
	}
}

func threadPaneTitle(id string, s page.Snapshot) string {
	if id == noPane {
		return "No pane"
	}
	return cmp.Or(s.PaneTitle(id), id)
}

func (p *Page) threadPanesLabel(taskID string, s page.Snapshot) string {
	var names []string
	for _, id := range p.threadPanes[taskID] {
		names = append(names, threadPaneTitle(id, s))
	}
	if len(names) > 2 {
		return fmt.Sprintf("%s + %d more", names[0], len(names)-1)
	}
	return cmp.Or(strings.Join(names, ", "), "All Panes")
}

// drawFilterBar shows what the open tab is narrowed to.
func (p *Page) drawFilterBar(c page.Canvas, x, y, w int, taskID string, artifacts []domain.Record, active bool, s page.Snapshot) {
	pal, end := c.Palette, x+w
	classic, cx := classicHub(s), x
	if p.hubTab == threadTab {
		focused := active && p.paneFilterFocus && p.canFocusPaneFilter(s)
		bg := pal.Bg
		if focused {
			bg = pal.FocusBg
			c.Screen.FillRect(render.Rect{X: x - 1, Y: y, W: w + 1, H: 1}, ' ', pal.Text, bg, 0)
			c.Screen.SetCell(x-1, y, vt.Cell{Rune: '▌', FG: pal.Focus, BG: bg, Width: 1})
		}
		if classic { // the key is in the hints otherwise
			cx = c.Screen.DrawText(x, y, w, "f ", pal.Cyan, bg, vt.AttrBold)
		}
		lblCol := pal.Muted
		if focused {
			lblCol = pal.Text
		}
		cx = c.Screen.DrawText(cx, y, max(0, end-cx), "Panes: ", lblCol, bg, 0)
		ddLabel := "[" + p.threadPanesLabel(taskID, s) + " ▾]"
		if focused {
			cx = c.Screen.DrawBadge(cx, y, end, ddLabel, pal.Bg, pal.Focus, true) + 1
		} else {
			col := pal.TextDim
			if len(p.threadPanes[taskID]) > 0 {
				col = pal.Amber
			}
			cx = c.Screen.DrawTruncated(cx, y, max(0, end-cx), ddLabel, col, bg, vt.AttrBold) + 1
		}
		if q := strings.TrimSpace(p.hubSearchText()); q != "" && cx+4 < end {
			chip := "/ " + render.Truncate(q, 18)
			cx = c.Screen.DrawBadge(cx, y, end, chip, pal.Amber, pal.SurfaceHi, true) + 1
		}
		if focused && cx+6 < end {
			c.Screen.DrawTruncated(cx, y, end-cx, "enter choose · l/j threads · h tasks · esc leave", pal.Focus, bg, 0)
		}
		return
	}
	if classic { // the key is in the hints otherwise
		cx = c.Screen.DrawText(x, y, w, "f ", pal.Cyan, pal.Bg, vt.AttrBold)
	}
	nouns := artifactNouns(artifacts, s)
	open := max(0, slices.IndexFunc(nouns, func(c nounCount) bool { return c.kind == p.artifactNoun[taskID] }))
	label := func(i int) string { return fmt.Sprintf("%s %d", nouns[i].label, nouns[i].n) }
	// Start far enough along that the open noun fits.
	start := 0
	for used, i := 0, open; i >= 0; i-- {
		if used += runewidth.StringWidth(label(i)) + 3; used > end-cx {
			start = min(i+1, open)
			break
		}
	}
	for i := start; i < len(nouns) && cx < end; i++ {
		if i == open && classic {
			cx = c.Screen.DrawBadge(cx, y, end, "["+label(i)+"]", pal.Bg, pal.Cyan, true) + 1
		} else if i == open {
			cx = c.Screen.DrawBadge(cx, y, end, label(i), pal.Cyan, pal.SurfaceHi, true) + 1
		} else {
			cx = c.Screen.DrawTruncated(cx, y, end-cx, label(i), pal.TextDim, pal.Bg, 0) + 2
		}
	}
	if q := strings.TrimSpace(p.hubSearchText()); q != "" && cx+4 < end {
		chip := "/ " + render.Truncate(q, 18)
		c.Screen.DrawBadge(cx, y, end, chip, pal.Amber, pal.SurfaceHi, true)
	}
}

// drawPager shows the page buttons with their keys, and between them where the page is or
// the box to type another one.
func (p *Page) drawPager(c page.Canvas, x, y, w int, l hubPage) {
	pal := c.Palette
	button := func(x int, text string, on bool) {
		fg, bg := pal.Text, pal.SurfaceHi
		if !on {
			fg, bg = pal.Muted, pal.Bg
		}
		c.Screen.DrawText(x, y, len(text), text, fg, bg, vt.AttrBold)
	}
	prev, next := " < Prev ", " Next > "
	if w < 40 {
		prev, next = " < ", " > "
	}
	button(x, prev, l.at() > 0)
	button(x+w-len(next), next, l.at() < l.count()-1)
	room := w - len(prev) - len(next) - 2
	if p.jumping != "" {
		typed, tail := p.jumpBuf.String(), fmt.Sprintf(" of %d", l.count())
		if room >= 40 {
			tail += " · enter go · esc cancel"
		}
		boxW := max(5, len(typed)+2)
		cx := x + len(prev) + 1 + max(0, (room-5-boxW-runewidth.StringWidth(tail))/2)
		cx = c.Screen.DrawText(cx, y, 5, "Page ", pal.Text, pal.Bg, 0)
		c.Screen.FillRect(render.Rect{X: cx, Y: y, W: boxW, H: 1}, ' ', pal.Text, pal.FocusBg, 0)
		c.Screen.DrawText(cx+1, y, boxW-1, typed, pal.Text, pal.FocusBg, vt.AttrBold)
		c.Screen.SetCursor(cx+1+p.jumpBuf.Cursor(), y, true)
		cx += boxW
		c.Screen.DrawTruncated(cx, y, max(0, x+w-len(next)-1-cx), tail, pal.Muted, pal.Bg, 0)
		return
	}
	text := l.label(room)
	c.Screen.DrawTruncated(x+len(prev)+1+max(0, (room-runewidth.StringWidth(text))/2), y, max(0, room), text, pal.TextDim, pal.Bg, 0)
}
