// Package nouns is the Nouns page: every noun on the left, and on the right
// everything you can see and change about the chosen noun. How it looks is in view.json.
package nouns

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-tui/presenter"
	"ofam.dev/o-tui/value"
)

//go:embed view.json
var viewRaw []byte

const (
	sideNouns, sideContent                                            = "nouns", "content"
	stopProps, stopPages, stopActions, stopMissing                    = "props", "pages", "actions", "missing"
	packedSetting                                                     = "ui.nouns_packed_sections"
	propIcon, propColor, propOpensOn, propMode, propTailor, propCount = 0, 1, 2, 3, 4, 5
)

// Page keeps the indexed noun data, the chosen noun, and where the focus sits.
type Page struct {
	host, propsHost, pagesHost, actionsHost, missingHost *declarative.Host
	search                                               *searchbox.Box
	data                                                 snapshotData
	det                                                  detail
	kind, side, stop                                     string
	propIdx, pageIdx                                     int
	reloadSeq, dataGen                                   int // reloads asked for, and readings of data so far
	sortMode, modeFilter, actSort, actMode               string
	pendingAct, pendingMsg                               string
	packed                                               bool
	now                                                  time.Time
}

// Spec registers the Nouns page. Keys claimed by minor.task on wish rows stay here; the others
// (including w and b) are in minor.page.nouns.
func Spec() page.Spec {
	return page.Spec{
		New:    func() page.Page { return newPage() },
		Cycles: cycles.All(cycles.SteppingWhen(cycles.Subtab, "side==content", "cycle_mode")),
		Keys: []page.Key{
			{Name: "c", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "edit_color"}},
			{Name: "s", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "toggle_sort"}},
			{Name: "a", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "add_binding"}},
		},
	}
}

func newPage() *Page {
	var parts map[string]json.RawMessage
	if err := json.Unmarshal(viewRaw, &parts); err != nil {
		panic("nouns view.json: " + err.Error())
	}
	noop := func(page.Intent, page.Snapshot) ([]page.Effect, bool) { return nil, false }
	p := &Page{
		search: searchbox.New(), side: sideNouns, stop: stopProps,
		sortMode: sortWithKeysFirst, modeFilter: modeAll, actSort: sortWithKeysFirst, actMode: modeAll, packed: true,
	}
	sub := func(name string, read func(page.Snapshot) declarative.Reading, stamp func(page.Snapshot) string) *declarative.Host {
		return declarative.New(declarative.Spec{View: parts[name], Arrange: presenter.NewList, Chrome: 1, Stamp: stamp, Read: read, Do: noop})
	}
	p.host = declarative.New(declarative.Spec{
		View: parts["page"], Arrange: presenter.NewList, HeadingLines: 1, Gap: 1, Sticky: true,
		MinW: 32, MinH: 14, Chrome: 5, Margin: true, Read: p.readNouns, Do: p.do,
		Stamp: func(s page.Snapshot) string { return p.stampFor(s, true, "") },
		Moved: func() { p.syncChosen(true) }, Painters: map[string]declarative.Painter{"sections": p.drawSections},
	})
	p.propsHost, p.pagesHost = sub("props", p.readProps, nil), sub("pages", p.readPages, nil)
	p.actionsHost = sub("actions", p.readActions, func(s page.Snapshot) string { return p.stampFor(s, false, p.modeFilter+" "+p.sortMode) })
	p.missingHost = sub("missing", p.readMissing, func(s page.Snapshot) string { return p.stampFor(s, false, "") })
	return p
}

func (p *Page) Draw(c page.Canvas, s page.Snapshot) { p.sync(s); p.host.Draw(c, s) }
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	p.sync(s) // the host reads only the nouns again, and a command needs the chosen one and its rows too
	out := p.host.Do(in, s)
	p.sync(s)
	return out
}

func (p *Page) subHost() (*declarative.Host, int) {
	switch p.stop {
	case stopActions:
		return p.actionsHost, len(p.shownActions())
	case stopMissing:
		return p.missingHost, len(p.det.missingList()) + 1
	}
	return nil, 0
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	p.sync(s)
	f := p.host.Facts(s)
	f.Badge, f.Search, f.ModeFor, f.NewKind = page.Badge{Text: "◈ Nouns", Color: "cyan"}, p.search.Facts(), "*", "noun"
	f.Extra = map[string]string{"side": p.side, "stop": p.stop, "sortMode": p.sortMode, "modeFilter": p.modeFilter}
	f.Guards = map[string]string{"side": p.side, "stop": p.stop}
	if p.det.known() {
		f.Focused, f.HasFocused = p.det.noun().rec, true
		f.Extra["noun"] = p.kind
	}
	if p.side == sideNouns {
		return f
	}
	f.Extra["nestedNav"] = "true" // esc goes back to the nouns list
	f.Cursor = page.Cursor{}
	switch p.stop {
	case stopPages:
		f.SetAcross(p.pageIdx)
		if pages := p.det.pageList(); p.pageIdx >= 0 && p.pageIdx < len(pages) {
			if rec, ok := p.data.pageRecord(s, pages[p.pageIdx], p.kind); ok {
				f.Focused, f.HasFocused = rec, true
			}
		}
	case stopProps:
		if p.propIdx == propMode {
			if m, ok := p.det.mode(); ok {
				f.Focused, f.HasFocused = m, true
			}
		} else if p.propIdx == propTailor {
			if t, ok := p.det.tailor(); ok {
				f.Focused, f.HasFocused = t, true
			}
		}
	case stopActions:
		if acts := p.shownActions(); len(acts) > 0 {
			at, _ := p.actionsHost.Current()
			at = min(at, len(acts)-1)
			entry := acts[at]
			f.Extra["action"] = entry.actionID
			if entry.hasBinding {
				f.Focused, f.HasFocused = entry.binding, true
			} else if rec, ok := p.data.actionRecord(s, entry, p.kind); ok {
				f.Focused, f.HasFocused = rec, true
			}
			f.Cursor = page.Cursor{At: at, Size: len(acts), Chrome: 1, RowHeight: 1}
		}
	case stopMissing:
		if missing := p.det.missingList(); len(missing) > 0 {
			if idx, _ := p.missingHost.Current(); idx < len(missing) {
				f.Focused, f.HasFocused = missing[idx].rec, true
			}
		}
	}
	return f
}

func (p *Page) do(in page.Intent, s page.Snapshot) ([]page.Effect, bool) {
	switch in := in.(type) {
	case page.Settle:
		p.packed = s == nil || s.Flag(packedSetting, true)
		return nil, false
	case page.Select:
		if p.side == sideNouns {
			return nil, false
		}
		if h, _ := p.subHost(); h != nil {
			h.Do(in, s)
		}
	case page.JumpRoot:
		return nil, p.side != sideNouns
	case page.Column:
		p.column(in.Step)
	case page.Window:
		if !in.Vertical {
			p.toSide(in.Step > 0)
		}
	case page.Show:
		p.selectRecord(in.Record, s, false)
	case page.Reveal:
		p.selectRecord(in.Record, s, true)
	case page.Search:
		if p.search.Do(in) {
			p.reloadSeq++
		}
	case page.Click:
		return p.click(in, s), true
	case page.Wheel:
		if in.Kind == "noun" || in.Kind == "row" {
			return nil, false
		}
		if h, _ := p.subHost(); h != nil {
			h.Do(in, s)
		}
	case page.Command:
		return p.command(in, s), true
	case page.Finished:
		return p.finish(in.Err), true
	case page.Created:
		return p.finish(nil), true
	default:
		return nil, false
	}
	return nil, true
}

func (p *Page) finish(err error) []page.Effect {
	p.reloadSeq++
	msg := p.pendingMsg
	p.pendingMsg = ""
	if err != nil {
		return status(err.Error(), true)
	}
	if msg != "" {
		return status(msg, false)
	}
	return nil
}

func (p *Page) Keep(s page.Snapshot) any {
	p.sync(s)
	return p.host.Keep(s,
		text("kind", p.kind), text("search", p.search.Text()), text("side", p.side), text("stop", p.stop),
		value.Field{Name: "prop", Value: value.IntOf(p.propIdx)}, value.Field{Name: "page", Value: value.IntOf(p.pageIdx)},
		text("sort", p.sortMode), text("mode", p.modeFilter),
		value.Field{Name: "action", Value: value.ObjectOf(p.actionsHost.Keep(s)...)},
		value.Field{Name: "missing", Value: value.ObjectOf(p.missingHost.Keep(s)...)},
	)
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k struct {
		Kind, Search, Side, Stop, Sort, Mode string
		Prop, Page                           int
		Action, Missing                      json.RawMessage
	}
	if !page.ReadKept(raw, &k) {
		return
	}
	p.search.Return(k.Search)
	p.kind, p.sortMode, p.modeFilter = k.Kind, cmp.Or(k.Sort, p.sortMode), cmp.Or(k.Mode, p.modeFilter)
	p.actSort, p.actMode = p.sortMode, p.modeFilter
	p.host.Resume(raw, s)
	p.sync(s)
	if p.kind != k.Kind || !p.det.known() {
		return
	}
	if k.Side == sideContent && k.Stop != "" {
		p.side, p.stop = sideContent, k.Stop
	}
	p.propIdx, p.pageIdx = max(0, k.Prop), max(0, k.Page)
	p.actionsHost.Resume(k.Action, s)
	p.missingHost.Resume(k.Missing, s)
	p.sync(s) // the noun may have other sections or pages than when this was kept
}

func (p *Page) stampFor(s page.Snapshot, main bool, extra string) string {
	if !main { // these rows come from data alone
		return fmt.Sprintf("%d %s %s", p.dataGen, p.kind, extra)
	}
	if s == nil {
		return fmt.Sprintf("%d %s", p.reloadSeq, p.kind)
	}
	return fmt.Sprintf("%d %d %q %s", p.reloadSeq, page.Version(s), p.search.Text(), searchbox.Mode(s, "*").ID)
}

func (p *Page) sync(s page.Snapshot) {
	if s != nil {
		p.now = s.Now()
		p.host.Refresh(s)
	}
	p.syncChosen(false)
	if p.actSort != p.sortMode || p.actMode != p.modeFilter {
		p.actSort, p.actMode = p.sortMode, p.modeFilter
		p.actionsHost.Reset()
	}
	if s != nil {
		p.actionsHost.Refresh(s)
		p.missingHost.Refresh(s)
	}
	if !p.det.known() {
		p.side = sideNouns
	} else if secs := p.det.sections(); !slices.Contains(secs, p.stop) {
		p.stop = secs[0]
	}
	p.pageIdx = max(0, min(p.pageIdx, len(p.det.pageList())-1))
}

func (p *Page) syncChosen(resetStop bool) {
	rows := p.data.nouns()
	i, ok := p.host.Current()
	if !ok || i >= len(rows) {
		p.det = detail{}
		return
	}
	row := rows[i]
	if row.kind != p.kind {
		p.kind, p.pageIdx = row.kind, 0
		if resetStop {
			p.stop, p.propIdx = stopProps, 0
		}
		p.actionsHost.Reset()
		p.missingHost.Reset()
	}
	p.det = p.data.detail(row)
}

func (p *Page) selectRecord(rec domain.Record, s page.Snapshot, clearFilter bool) {
	if rec.Kind != "noun" || rec.ID == "" {
		return
	}
	p.reloadSeq++
	p.host.Refresh(s)
	found := p.host.Focus(rec.ID)
	if !found && clearFilter && strings.TrimSpace(p.search.Text()) != "" {
		p.search.Do(page.Search{Op: "clear"})
		p.reloadSeq++
		p.host.Refresh(s)
		found = p.host.Focus(rec.ID)
	}
	if found {
		p.side = sideNouns
		p.syncChosen(true)
	}
}

func (p *Page) shownActions() []actionEntry {
	if !p.det.known() {
		return nil
	}
	return p.det.filteredActions(p.modeFilter, p.sortMode)
}

func (p *Page) toSide(content bool) {
	if content && p.det.known() && p.side == sideNouns {
		p.side = sideContent
	} else if !content {
		p.side = sideNouns
		if w, _ := p.host.Size(); w < 60 && p.kind != "" {
			p.host.Focus(p.kind)
		}
	}
}

func (p *Page) column(step int) {
	switch {
	case p.side == sideNouns:
		p.toSide(step > 0)
	case p.stop == stopPages:
		if next := p.pageIdx + step; next >= 0 && next < len(p.det.pageList()) {
			p.pageIdx = next
		} else if next < 0 {
			p.toSide(false)
		}
	case p.stop == stopActions:
		if next := max(0, slices.Index(modeFilterOrder, p.modeFilter)) + step; next < 0 {
			p.toSide(false)
		} else if next < len(modeFilterOrder) {
			p.modeFilter, p.actMode = modeFilterOrder[next], modeFilterOrder[next]
			p.actionsHost.Reset()
		}
	case step < 0:
		p.toSide(false)
	}
}

func (p *Page) move(step int, s page.Snapshot) {
	if p.stop == stopProps {
		if next := p.propIdx + step; next >= 0 && next < propCount {
			p.propIdx = next
			return
		}
	} else if h, n := p.subHost(); h != nil {
		if cur, _ := h.Current(); n > 0 && cur+step >= 0 && cur+step < n {
			h.Do(page.Select{Index: cur + step}, s)
			return
		}
	}
	sections := p.det.sections()
	nextIdx := max(0, slices.Index(sections, p.stop)) + step
	if nextIdx < 0 || nextIdx >= len(sections) {
		return
	}
	p.stop = sections[nextIdx]
	end := func(n int) int { return pick(step < 0, max(0, n-1), 0) }
	if p.stop == stopProps {
		p.propIdx = end(propCount)
	} else if h, n := p.subHost(); h != nil && n > 0 {
		h.Do(page.Select{Index: end(n)}, s)
	}
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	focusSub := func(stop string, h *declarative.Host) {
		p.side, p.stop = sideContent, stop
		if in.ID == "" || !h.Focus(in.ID) {
			h.Do(page.Select{Index: in.Index}, s)
		}
	}
	switch in.Kind {
	case "noun", "row":
		p.side = sideNouns
		if in.ID != "" && p.host.Focus(in.ID) {
			p.syncChosen(true)
		} else {
			p.host.Do(page.Select{Index: in.Index}, s)
		}
		if in.Double {
			p.toSide(true)
		}
	case "prop":
		p.side, p.stop, p.propIdx = sideContent, stopProps, in.Index
		if n, err := strconv.Atoi(in.ID); err == nil {
			p.propIdx = n
		}
		if in.Double {
			return p.open(s)
		}
	case "page":
		p.side, p.stop, p.pageIdx = sideContent, stopPages, in.Index
		if i := slices.IndexFunc(p.det.pageList(), func(b pageBadge) bool { return b.id == in.ID }); i >= 0 {
			p.pageIdx = i
		}
		if in.Double {
			return p.open(s)
		}
	case "mode_tab":
		p.side, p.stop, p.modeFilter, p.actMode = sideContent, stopActions, in.ID, in.ID
		p.actionsHost.Reset()
	case "sort_pill":
		p.side, p.stop = sideContent, stopActions
		return p.command(page.Command{Name: "toggle_sort"}, s)
	case "action":
		focusSub(stopActions, p.actionsHost)
		if in.Double {
			return p.rebindSelected()
		}
	case "missing":
		focusSub(stopMissing, p.missingHost)
		if in.Double {
			return p.open(s)
		}
	case "stop":
		p.side, p.stop = sideContent, in.ID
	}
	return nil
}

// Found are the nouns that match. The search does not look at what is beside them.
func (p *Page) Found(_ page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	if p.side != sideNouns {
		return nil, true
	}
	var found []int
	for i, r := range p.data.nouns() {
		if matchesNounSearch(r, p.search.Text(), match) {
			found = append(found, i)
		}
	}
	return found, true
}

func (p *Page) modeTabLabel(m string) string {
	if m != modeOwn {
		return m
	}
	if p.det.known() {
		return cmp.Or(p.det.noun().minorMode, "minor."+p.det.noun().kind)
	}
	return "noun mode"
}

func nounsKey(s page.Snapshot, cmd string, step int, fb string) string {
	return page.CommandKey(s, "nouns", cmd, step, fb)
}

func (p *Page) hint(s page.Snapshot) string {
	open := nounsKey(s, "open", 0, "enter")
	tailorTail := page.JoinHints(
		page.Hint("icon", nounsKey(s, "edit_icon", 0, "i")),
		page.Hint("color", nounsKey(s, "edit_color", 0, "c")),
		page.Hint("opens on", nounsKey(s, "edit_opens_on", 0, "o")),
		page.Hint("sort", nounsKey(s, "toggle_sort", 0, "s")),
		page.Hint("modes", nounsKey(s, "cycle_mode", 0, "m")),
		page.Hint("wish", nounsKey(s, "add_wish", 0, "w")),
	)
	if p.side == sideNouns {
		return page.JoinHints(
			page.Hint("noun", page.MotionKey(s, "row", 1, "j"), page.MotionKey(s, "row", -1, "k")),
			page.Hint("filter", page.ActionKey(s, "ui.search.open", "/")),
			page.Hint("tailor", open),
			tailorTail,
		)
	}
	esc := page.Hint("nouns", "esc")
	down, up := nounsKey(s, "move", 1, "j"), nounsKey(s, "move", -1, "k")
	left, right := nounsKey(s, "column", -1, "h"), nounsKey(s, "column", 1, "l")
	switch p.stop {
	case stopProps:
		return page.JoinHints(page.Hint("row", down, up), page.Hint("change", open), page.Hint("form", page.ActionKey(s, "record.set", "e")), esc, tailorTail)
	case stopPages:
		return page.JoinHints(page.Hint("page", left, right), page.Hint("open", open), page.Hint("up, down", down, up), esc, tailorTail)
	case stopActions:
		return page.JoinHints(
			page.Hint("action", down, up),
			page.Hint("mode", left, right),
			page.Hint("rebind", open),
			page.Hint("on/off", nounsKey(s, "toggle_binding", 0, "space")),
			page.Hint("bind", nounsKey(s, "add_binding", 0, "a")),
			page.Hint("unbind", nounsKey(s, "remove_binding", 0, "x")),
			esc,
		)
	case stopMissing:
		return page.JoinHints(page.Hint("wish", down, up), page.Hint("open or add", open), page.Hint("add wish", nounsKey(s, "add_wish", 0, "w")), esc)
	}
	return page.JoinHints(esc, tailorTail)
}

// rightWidth is how wide the text of the right side is, by the tracks of view.json. 0 is not known yet.
func (p *Page) rightWidth() int {
	w, _ := p.host.Size()
	switch {
	case w <= 0:
		return 0
	case w < 60:
		return max(1, w-4)
	case w < 84:
		return w - 7 - 24
	case w < 110:
		return w - 7 - 30
	case w < 150:
		return w - 7 - 36
	}
	return w - 7 - 44
}

// drawSections stacks the noun's configured right-side sections and delegates each to its declarative host.
func (p *Page) drawSections(at declarative.Place) {
	if !p.det.known() {
		return
	}
	sections := p.det.sections()
	pLines := countPageLines(p.det.pageList(), max(1, at.Rect.W-2))
	actRows, wishRows := p.sectionHeights(sections, at.Rect.H-1, pLines)
	y, limit := at.Rect.Y, at.Rect.Y+at.Rect.H
	drawSub := func(h *declarative.Host, height int) {
		sub := at.Canvas
		sub.Area = at.Rect
		sub.Area.Y, sub.Area.H = y, max(1, min(height, limit-y))
		h.Draw(sub, at.Snapshot)
	}
	drawList := func(h *declarative.Host, head, rows, total int) {
		h.Do(page.Settle{W: at.Rect.W, H: head + rows}, at.Snapshot)
		vis := min(rows, max(1, total-h.Facts(at.Snapshot).Cursor.ViewTop))
		drawSub(h, head+vis)
		y += head + rows + 1
	}
	for _, sec := range sections {
		if y >= limit {
			break
		}
		switch sec {
		case stopProps:
			drawSub(p.propsHost, 1+propCount)
			y += 2 + propCount
		case stopPages:
			drawSub(p.pagesHost, 1+pLines)
			y += 2 + pLines
		case stopActions:
			drawList(p.actionsHost, 2, actRows, len(p.shownActions()))
		case stopMissing:
			drawList(p.missingHost, 1, wishRows, len(p.det.missingList())+1)
		}
	}
}

func (p *Page) sectionHeights(sections []string, availH, pLines int) (actRows, wishRows int) {
	has := func(s string) bool { return slices.Contains(sections, s) }
	avail := availH - pick(has(stopProps), 2+propCount, 0) - pick(has(stopPages), 2+pLines, 0)
	avail = max(4, avail)
	hasAct, hasMiss := has(stopActions), has(stopMissing)
	switch {
	case hasAct && hasMiss:
		actRows = max(2, avail-min(max(3, len(p.det.missingList())+2), max(3, avail/3))-3)
		wishRows = max(1, avail-actRows-3)
	case hasAct:
		actRows = max(2, avail-2)
	case hasMiss:
		wishRows = max(2, avail-1)
	}
	if p.packed {
		if hasAct {
			actRows = min(actRows, max(1, len(p.shownActions())))
			if hasMiss {
				wishRows = max(1, avail-actRows-3)
			}
		}
		if hasMiss {
			wishRows = min(wishRows, len(p.det.missingList())+1)
		}
	}
	return actRows, wishRows
}

func countPageLines(badges []pageBadge, w int) int {
	x, lines := 0, 1
	for _, b := range badges {
		if bw := runewidth.StringWidth(b.label) + 2; x > 0 && x+bw > w {
			x, lines = bw+2, lines+1
		} else {
			x += bw + 2
		}
	}
	return lines
}
