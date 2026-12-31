package tasks

import (
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/tasks/lists"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"

	"github.com/mattn/go-runewidth"
)

// hubList is every line of the open tab, for drawing and for scrolling.
type hubList struct {
	lines       []hubLine
	sections    []hubSection
	rows        []domain.Record
	at          int // the focused row, and its first and last line
	first, last int
	columns     hubColumns
}

func newHubList(sections []hubSection, lines []hubLine, at, w int) hubList {
	l := hubList{lines: lines, sections: sections, rows: sectionRows(sections), at: at, columns: columnsOf(lines, w)}
	l.first = max(0, slices.IndexFunc(lines, func(ln hubLine) bool { return ln.owner == at }))
	for l.last = l.first; l.last+1 < len(lines) && lines[l.last+1].owner == at; {
		l.last++
	}
	return l
}

// focused is the focused record, and section the section it is in.
func (l hubList) focused() (domain.Record, bool) {
	if len(l.rows) == 0 {
		return domain.Record{}, false
	}
	return l.rows[l.at], true
}

func (l hubList) records() []domain.Record { return l.rows }

func (l hubList) section() (hubSection, bool) { return sectionAt(l.sections, l.at) }

// withRoom leaves n blank lines below the focused row.
func (l hubList) withRoom(n int) hubList {
	l.lines = slices.Insert(slices.Clone(l.lines), min(l.last+1, len(l.lines)), slices.Repeat([]hubLine{{owner: -1}}, n)...)
	l.last += n
	return l
}

// scroll is the first line to show of avail lines, coming from start.
func (l hubList) scroll(start, avail int) int {
	if l.at == 0 && l.first <= 2 {
		start = 0
	} else {
		if l.first < start {
			start = l.first
		}
		if l.last >= start+avail {
			start = min(l.first, l.last-avail+1)
		}
	}
	return max(0, min(start, len(l.lines)-avail))
}

// scrollToEnd is scroll, but the last line of the focused row is always in view.
func (l hubList) scrollToEnd(start, avail int) int {
	start = max(l.scroll(start, avail), l.last-avail+1)
	return max(0, min(start, len(l.lines)-avail))
}

// viewRange returns the inclusive [firstRow, lastRow] row indices whose lines intersect
// the visible line window [start, start+avail).
func (l hubList) viewRange(start, avail int) (int, int) {
	if len(l.rows) == 0 {
		return 0, 0
	}
	start = max(0, min(start, len(l.lines)))
	end := min(len(l.lines), start+max(1, avail))
	first, last := -1, -1
	for _, ln := range l.lines[start:end] {
		if ln.owner < 0 {
			continue
		}
		if first < 0 || ln.owner < first {
			first = ln.owner
		}
		if ln.owner > last {
			last = ln.owner
		}
	}
	if first < 0 {
		at := clamp(l.at, len(l.rows))
		return at, at
	}
	return first, last
}

// shownFrom are the lines in sight, and which of them the inset starts at, or -1.
func (l hubList) shownFrom(start, h, insetH int) (lines []hubLine, inset int) {
	lines, inset = l.lines[start:min(len(l.lines), start+max(0, h))], l.last+1-insetH-start
	if insetH <= 0 || inset < 0 || inset >= len(lines) {
		inset = -1
	}
	return lines, inset
}

func (l hubList) isAt(row int) bool { return row == l.at }

// columnsFor are the columns in w cells, and how much of them is not for the dots at the right.
func (l hubList) columnsFor(w, dotsW int) (hubColumns, int) {
	if dotsW == 0 {
		return l.columns, w
	}
	w -= dotsW + 2
	return columnsOf(l.lines, w-render.StarGutterWidth), w
}

// drawBadge shows which lines are in view, if some are not.
func (l hubList) drawBadge(c page.Canvas, rightX, y, start, drawn int) {
	if drawn < len(l.lines) {
		c.Screen.DrawScrollBadge(rightX, y, start, drawn, len(l.lines), c.Palette, c.Palette.Bg)
	}
}

// hubColumns is where the status and meta of every row start, counted from the star gutter.
type hubColumns struct{ tag, meta int }

// columnsOf fits the widest title, status and meta in w cells. The title gives way last.
func columnsOf(lines []hubLine, w int) hubColumns {
	title, tag, meta := 24, 0, 0
	for _, ln := range lines {
		if ln.columns {
			title = max(title, runewidth.StringWidth(ln.prefix)+runewidth.StringWidth(firstLine(ln.text)))
			tag = max(tag, runewidth.StringWidth(ln.tag))
			meta = max(meta, runewidth.StringWidth(ln.meta))
		}
	}
	const gap = 2
	tag = min(tag, 12)
	room := w - tag - gap
	if room < 12 {
		return hubColumns{tag: w + gap, meta: w + gap}
	}
	if meta > 0 {
		space := max(room-gap-title, min(meta, room/3))
		if space >= 6 {
			room -= gap + min(space, meta)
		} else {
			meta = 0
		}
	}
	cols := hubColumns{tag: min(title, room) + gap, meta: w + gap}
	if meta > 0 {
		cols.meta = cols.tag + tag + gap
	}
	return cols
}

func (p *Page) buildHubList(taskID string, w, avail int, groups hubGroups, pal render.Palette, s page.Snapshot) hubList {
	classic := classicHub(s)
	trees := p.index.worktrees()
	heads := []struct {
		sym, title string
		col        vt.Color
	}{
		{"∥ ", "LANES & RUNS", pal.Cyan},
		{"▸ ", "AGENT PANES", pal.Blue},
		{"▤ ", "ARTIFACTS & QUESTIONS", pal.Emerald},
		{"≡ ", "AGENT THREAD", pal.Accent},
		{"! ", "NEEDS YOU", pal.Amber},
	}
	composeKey := page.ActionKeyIn(s, "task.hub_compose", "minor.page.tasks", "m")
	runPipeHint := page.Hint("run pipeline", page.ActionKeyIn(s, "task.run_pipeline", "minor.task", "r"))
	paneHints := page.JoinHints(
		page.Hint("dispatch", page.ActionKeyIn(s, "task.dispatch_agent", "minor.task", "a")),
		page.Hint("prompt", composeKey),
	)
	composeHint := page.Hint("compose", composeKey)
	withDash := func(base, h string) string {
		if h == "" {
			return base
		}
		return base + " — " + h
	}
	emptyHints := []string{
		withDash("No lanes or runs yet", runPipeHint),
		withDash("No panes attached", paneHints),
		"No artifacts captured yet",
		withDash("No agent messages yet", composeHint),
	}
	if !classic { // the line above the composer has the keys
		emptyHints = []string{"No lanes or runs yet", "No panes attached", "No artifacts captured yet", "No agent messages yet"}
	}
	expandKey := page.CommandKey(s, "tasks", "toggle_expand", 0, "E")
	sections := p.sections(taskID, groups, s)
	totalRows := len(sectionRows(sections))
	focusAt := clamp(p.hubIdx, totalRows)
	open := p.pageOf(taskID, groups, s)
	var lines []hubLine
	add := func(ln hubLine) { lines = append(lines, ln) }
	spaced := avail >= 14
	row := 0
	for _, sec := range sections {
		if len(lines) > 0 && spaced && (p.hubTab == 0 || sec.kind != "") {
			add(hubLine{owner: -1})
		}
		if len(sec.rows) == 0 {
			hint := emptyHints[sec.group]
			if p.hubTab == threadTab && sec.total > 0 {
				hint = "No threads from these panes — f change panes"
			}
			add(hubLine{owner: -1, text: hint, textCol: pal.Muted, textAttr: vt.AttrItalic})
			continue
		}
		secStart := row
		secFocused := focusAt >= secStart && focusAt < secStart+len(sec.rows)
		if sec.kind != "" {
			icon, colName := s.Style(sec.kind)
			col := pal.SemanticColor(colName)
			title := strings.ToUpper(nounPlural(sec.kind, s))
			shown := len(sec.rows)
			count := fmt.Sprintf("%d", sec.total)
			fold := ""
			if p.hubTab == 0 {
				fold = "▾ "
				if shown < sec.total {
					fold, count = "▸ ", fmt.Sprintf("%d/%d", shown, sec.total)
					if classic {
						count = page.JoinHints(count, page.Hint("expand", expandKey))
					}
				} else if classic && p.hubExpandedKind[sec.kind] && sec.total > 4 {
					count = page.JoinHints(count, page.Hint("collapse", expandKey))
				}
			}
			add(hubLine{
				owner: -1, prefix: fold + icon + " ", prefixCol: col, prefixB: true,
				text: fmt.Sprintf("%s (%s)", title, count), textCol: col, textAttr: vt.AttrBold,
			})
		} else if p.hubTab == 0 {
			h, fold, shown := heads[sec.group], "▾ ", len(sec.rows)
			count := fmt.Sprintf("%d", sec.total)
			if shown < sec.total {
				fold, count = "▸ ", fmt.Sprintf("%d/%d", shown, sec.total)
				if classic {
					count = page.JoinHints(count, page.Hint("expand", expandKey))
				}
			} else if classic && p.hubExpandedSec[sec.group] && sec.total > 4 {
				count = page.JoinHints(count, page.Hint("collapse", expandKey))
			}
			add(hubLine{
				owner: -1, prefix: fold + h.sym, prefixCol: h.col, prefixB: true,
				text: fmt.Sprintf("%s (%s)", h.title, count), textCol: h.col, textAttr: vt.AttrBold,
			})
		}
		depths := map[string]int{}
		if sec.group == 0 {
			depths = laneDepths(sec.rows)
		}
		// Rows of several lines need air between them. A thread is always a block.
		apart := p.hubTab == threadTab && (spaced || !classic && avail >= 8) || p.hubTab == 2 && !classic && avail >= 20
		for i, rec := range sec.rows {
			var head hubLine
			var headed bool
			if sec.kind != "" {
				head, headed = sec.paged.sectionHeading(i, true, pal, s)
			} else {
				head, headed = open.heading(row, pal, s)
			}
			if i > 0 && (apart || headed && !classic && spaced) {
				add(hubLine{owner: -1})
			}
			if headed {
				add(head)
			}
			dimmed := sec.group == 0 && p.hubTab == 1 && !classic && !p.index.ownsLane(taskID, rec)
			view := rowView{
				s: s, pal: pal, w: max(8, w-render.StarGutterWidth), classic: classic, detailed: p.hubTab != 0,
				expanded: p.expanded[rec.Ref()], dimmed: dimmed, depth: depths[rec.ID], trees: trees[rec.Ref()],
			}
			for li, ln := range view.lines(rec) {
				ln.owner = row
				if li == 0 && s.Starred(rec) {
					ln.starred = true
					if !dimmed {
						ln.textCol, ln.textAttr = render.StarredText(true, ln.textCol, ln.textAttr, pal)
					}
				}
				add(ln)
			}
			row++
		}
		// Each broken-out artifact/question type gets its own inline pager when it spans >1 page.
		if sec.kind != "" && sec.hasPager {
			add(sec.paged.inlinePager(secFocused, pal, w))
		}
	}
	return newHubList(sections, lines, clamp(p.hubIdx, row), w-render.StarGutterWidth)
}

func (p *Page) scrollKey(taskID string) string { return fmt.Sprintf("hub:%s:%d", taskID, p.hubTab) }

// settleHub scrolls the open tab to the focused row, with the layout that drawHub uses.
func (p *Page) settleHub(r render.Rect, t domain.Record, groups hubGroups, s page.Snapshot) {
	p.followHubRow(sectionRows(p.sections(t.ID, groups, s)), s)
	open, _, _, _ := p.activeSectionPager(t.ID, groups, s)
	bottomPages := open.count()
	if p.hubTab != threadTab && artifactsByKind(s) && p.jumping == "" {
		bottomPages = 1
	}
	lay, ok := p.hubMetrics(r, t, bottomPages, s)
	if !ok {
		return
	}
	if p.hubTab == threadTab && threadCardsEnabled(s) {
		cards, _ := p.buildThreadCardList(t.ID, lay.w, groups[threadTab-1], render.Palette{}, s)
		p.hubScrolls[p.scrollKey(t.ID)] = cards.scroll(p.hubScrolls[p.scrollKey(t.ID)], lay.avail)
		return
	}
	list := p.buildHubList(t.ID, lay.w, lay.avail, groups, render.Palette{}, s)
	p.hubScrolls[p.scrollKey(t.ID)] = list.scroll(p.hubScrolls[p.scrollKey(t.ID)], lay.avail)
}

// hubViewRange computes the inclusive [firstRow, lastRow] in the active page's sectionRows
// whose lines intersect the visible line window of the Hub list.
func (p *Page) hubViewRange(t domain.Record, groups hubGroups, n int, s page.Snapshot) (int, int) {
	if n <= 0 {
		return 0, 0
	}
	r := p.hubRect
	if r.W < 6 || r.H < 3 {
		w, h, _ := s.MainSize()
		if w >= 88 && h >= 7 {
			left := max(36, w*42/100)
			body := p.mainBody(s)
			r = render.Rect{X: left, Y: body.Y, W: w - left, H: body.H}
		}
	}
	open, _, _, _ := p.activeSectionPager(t.ID, groups, s)
	bottomPages := open.count()
	if p.hubTab != threadTab && artifactsByKind(s) && p.jumping == "" {
		bottomPages = 1
	}
	lay, ok := p.hubMetrics(r, t, bottomPages, s)
	if !ok {
		return 0, n - 1
	}
	if p.hubTab == threadTab && threadCardsEnabled(s) {
		cards, _ := p.buildThreadCardList(t.ID, lay.w, groups[threadTab-1], render.Palette{}, s)
		start := cards.scroll(p.hubScrolls[p.scrollKey(t.ID)], lay.avail)
		return cards.viewRange(start, lay.avail)
	}
	hl := p.buildHubList(t.ID, lay.w, lay.avail, groups, render.Palette{}, s)
	start := hl.scroll(p.hubScrolls[p.scrollKey(t.ID)], lay.avail)
	return hl.viewRange(start, lay.avail)
}

func (p *Page) jumpRoot(delta int, s page.Snapshot) {
	if p.listsFocused(s) {
		entries := p.listsEntries(s)
		cur := lists.IndexOf(entries, p.selectedListID())
		split := lists.PinnedSplitIndex(entries)
		next := list.JumpRootIndex(cur, len(entries), delta, func(i int) bool {
			return i == 0 || i == split
		})
		if next != cur {
			p.selectListAt(next, s)
		}
		return
	}
	if p.dockFocused(s) {
		rows := p.activePaneRows(s)
		p.dockIdx = list.JumpRootIndex(p.dockIdx, len(rows), delta, func(i int) bool {
			return i == 0 || dockStatusPriority(rows[i].status) != dockStatusPriority(rows[i-1].status)
		})
		p.settleDock(p.mainBody(s).H, s)
		return
	}
	if !p.modal && p.hubFocused(s) {
		tk, ok := p.hubTask(s)
		if !ok {
			return
		}
		sections := p.sections(tk.ID, p.index.of(s)[tk.ID], s)
		rows := sectionRows(sections)
		if len(rows) == 0 {
			return
		}
		isRoot := make([]bool, len(rows))
		offset := 0
		for _, sec := range sections {
			if len(sec.rows) == 0 {
				continue
			}
			if sec.group == 0 {
				depths := laneDepths(sec.rows)
				for i, rec := range sec.rows {
					if depths[rec.ID] == 0 {
						isRoot[offset+i] = true
					}
				}
			} else {
				isRoot[offset] = true
			}
			offset += len(sec.rows)
		}
		cur := clamp(p.hubIdx, len(rows))
		next := list.JumpRootIndex(cur, len(rows), delta, func(i int) bool {
			return isRoot[i]
		})
		if next != cur {
			p.selectInDrawer(tk, p.drawerSkipMax(tk, s)+next, len(rows), s)
			p.followHubRow(rows, s)
		}
		return
	}
	fv := p.foldView(s)
	rows := fv.rows()
	if len(rows) == 0 {
		return
	}
	cur := p.at(len(rows))
	next := list.JumpRootIndex(cur, len(rows), delta, func(i int) bool {
		return fv.atTop(rows[i].ID)
	})
	p.b.selectAt(next, len(rows))
}
