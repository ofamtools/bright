// Package nouns is the Nouns page, modeled on By pane: every noun on the left,
// and on the right everything you can see and change about the chosen noun —
// icon, color, where enter goes, pages it shows up on, actions & bindings
// (sorted by keys or unbound first, and filtered by mode), its minor mode,
// and its missing actions.
package nouns

import (
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/page/searchbox"
)

const (
	sideNouns   = "nouns"
	sideContent = "content"

	stopProps   = "props"
	stopPages   = "pages"
	stopActions = "actions"
	stopMissing = "missing"
)

const (
	propIcon = iota
	propColor
	propOpensOn
	propMode
	propTailor
	propCount
)

// packedSetting off keeps the missing actions at the bottom of the page.
const packedSetting = "ui.nouns_packed_sections"

// Page keeps the indexed noun data, the chosen noun, and where the focus sits.
type Page struct {
	nouns   list.List
	actions list.List
	missing list.List
	search  *searchbox.Box

	data  snapshotData
	det   detail
	stamp string

	kind          string // chosen noun kind, preserved across refreshes
	side          string
	stop          string
	propIdx       int
	pageIdx       int
	sortMode      string
	modeFilter    string
	pendingAction string
	pendingStatus string

	lastW, lastH int
	packed       bool // sections follow each other without empty rows between (packedSetting)
}

// Spec registers the Nouns page. KeysFirst lets esc return from the right side to the nouns list
// and gives the page clean single-key in-place controls.
func Spec() page.Spec {
	key := func(name, when string, in page.Intent) page.Key {
		return page.Key{Name: name, Mode: "normal", When: when, EndsCount: true, Intent: in}
	}
	inside := "side==content && !counting"
	keys := []page.Key{
		key("enter", "", page.Command{Name: "open"}),
		key("esc", "side==content", page.Command{Name: "nouns"}),
		key("l", "side==nouns", page.Command{Name: "inside"}),
		key("right", "side==nouns", page.Command{Name: "inside"}),
		key("i", "", page.Command{Name: "edit_icon"}),
		key("c", "", page.Command{Name: "edit_color"}),
		key("o", "", page.Command{Name: "edit_opens_on"}),
		key("s", "", page.Command{Name: "toggle_sort"}),
		key("m", "", page.Command{Name: "cycle_mode"}),
		key("tab", "side==content", page.Command{Name: "cycle_mode"}),
		key("w", "", page.Command{Name: "add_wish"}),
		key("a", "", page.Command{Name: "add_binding"}),
		key("b", "side==content && stop==actions", page.Command{Name: "rebind"}),
		key("space", "side==content && stop==actions", page.Command{Name: "toggle_binding"}),
		key("x", "side==content && stop==actions", page.Command{Name: "remove_binding"}),
		key("r", "side==content && stop==actions", page.Command{Name: "run_action"}),
	}
	for name, step := range map[string]int{"j": 1, "down": 1, "k": -1, "up": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: inside, Intent: page.Command{Name: "move", N: step}})
	}
	for name, step := range map[string]int{"l": 1, "right": 1, "h": -1, "left": -1} {
		keys = append(keys, page.Key{Name: name, Mode: "normal", When: inside, Intent: page.Column{Step: step}})
	}
	return page.Spec{
		New: func() page.Page {
			return &Page{
				search:     searchbox.New(),
				side:       sideNouns,
				stop:       stopProps,
				sortMode:   sortWithKeysFirst,
				modeFilter: modeAll,
			}
		},
		Keys:      keys,
		KeysFirst: true,
	}
}

func (p *Page) Facts(s page.Snapshot) page.Facts {
	rows := p.data.nouns()
	f := page.Facts{
		Badge:  page.Badge{Text: "◈ Nouns", Color: "cyan"},
		Search: p.search.Facts(), ModeFor: "*",
		Extra: map[string]string{
			"side":       p.side,
			"stop":       p.stop,
			"sortMode":   p.sortMode,
			"modeFilter": p.modeFilter,
		},
	}
	if p.det.known() {
		f.Focused, f.HasFocused = p.det.noun().rec, true
	}
	if p.side == sideNouns {
		top, bottom := p.nouns.ViewRange(len(rows))
		f.Cursor = page.Cursor{
			At: p.nouns.At(len(rows)), Size: len(rows), Chrome: 5, RowHeight: 1,
			ViewTop: top, ViewBottom: bottom, HasViewport: true, InHistory: true,
		}
		return f
	}
	switch p.stop {
	case stopProps:
		switch p.propIdx {
		case propMode:
			if m, ok := p.det.mode(); ok {
				f.Focused, f.HasFocused = m, true
			}
		case propTailor:
			if t, ok := p.det.tailor(); ok {
				f.Focused, f.HasFocused = t, true
			}
		}
	case stopActions:
		acts := p.shownActions()
		if len(acts) > 0 {
			at := p.actions.At(len(acts))
			if acts[at].hasBinding {
				f.Focused, f.HasFocused = acts[at].binding, true
			}
			f.Cursor = page.Cursor{At: at, Size: len(acts), Chrome: 1, RowHeight: 1}
		}
	case stopMissing:
		missing := p.det.missingList()
		if idx := p.missing.At(len(missing) + 1); idx < len(missing) {
			f.Focused, f.HasFocused = missing[idx].rec, true
		}
	}
	return f
}

func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	var out []page.Effect
	switch in := in.(type) {
	case page.Settle:
		p.lastW, p.lastH = in.W, in.H
		p.packed = s == nil || s.Flag(packedSetting, true)
		p.nouns.SetScrolloff(in.Scrolloff)
		p.refresh(s)
	case page.Select:
		if p.side == sideNouns {
			p.choose(in.Index)
		} else if p.stop == stopActions {
			p.actions.Select(in.Index, len(p.shownActions()))
		} else if p.stop == stopMissing {
			p.missing.Select(in.Index, len(p.det.missingList())+1)
		}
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
			p.stamp = ""
			p.refresh(s)
		}
	case page.Click:
		out = p.click(in, s)
	case page.Wheel:
		if in.Kind == "noun" {
			p.choose(p.nouns.At(len(p.data.nouns())) + in.Delta)
		} else if p.stop == stopActions {
			p.actions.Select(p.actions.At(len(p.shownActions()))+in.Delta, len(p.shownActions()))
		} else if p.stop == stopMissing {
			n := len(p.det.missingList()) + 1
			p.missing.Select(p.missing.At(n)+in.Delta, n)
		}
	case page.Command:
		out = p.command(in, s)
	case page.Finished:
		p.stamp = ""
		p.refresh(s)
		msg := p.pendingStatus
		p.pendingStatus = ""
		if in.Err != nil {
			out = []page.Effect{page.Status{Text: in.Err.Error(), IsErr: true}}
		} else if msg != "" {
			out = []page.Effect{page.Status{Text: msg}}
		}
	case page.Created:
		p.stamp = ""
		p.refresh(s)
		if msg := p.pendingStatus; msg != "" {
			p.pendingStatus = ""
			out = []page.Effect{page.Status{Text: msg}}
		}
	}
	p.settle()
	return out
}

func (p *Page) selectRecord(rec domain.Record, s page.Snapshot, clearFilter bool) {
	if rec.Kind != "noun" || rec.ID == "" {
		return
	}
	p.stamp = ""
	p.refresh(s)
	i := slices.IndexFunc(p.data.nouns(), func(r nounRow) bool { return r.kind == rec.ID })
	if i < 0 && clearFilter && strings.TrimSpace(p.search.Text()) != "" {
		p.search.Do(page.Search{Op: "clear"})
		p.stamp = ""
		p.refresh(s)
		i = slices.IndexFunc(p.data.nouns(), func(r nounRow) bool { return r.kind == rec.ID })
	}
	if i >= 0 {
		p.side = sideNouns
		p.choose(i)
	}
}

func (p *Page) refresh(s page.Snapshot) {
	if s == nil {
		return
	}
	stamp := fmt.Sprintf("%d %d %q %s", s.Epoch(), s.Version(), p.search.Text(), searchbox.Mode(s, "*").ID)
	if stamp == p.stamp {
		return
	}
	was, had := p.selectedAction()
	p.data, p.stamp = load(s, p.search.Text(), p.search.Matcher(s, "*")), stamp
	defer func() {
		// Stay on the same action when the change sorted it elsewhere, as turning a binding off does.
		acts := p.shownActions()
		if i := slices.IndexFunc(acts, func(e actionEntry) bool {
			return had && e.actionID == was.actionID && e.binding.ID == was.binding.ID
		}); i >= 0 {
			p.actions.Select(i, len(acts))
		}
	}()
	rows := p.data.nouns()
	if i := slices.IndexFunc(rows, func(r nounRow) bool { return r.kind == p.kind }); i >= 0 {
		p.nouns.Select(i, len(rows))
	}
	p.det = detail{}
	if len(rows) > 0 {
		row := rows[p.nouns.At(len(rows))]
		if row.kind != p.kind {
			p.kind = row.kind
			p.pageIdx = 0
			p.actions.Reset()
			p.missing.Reset()
		}
		p.det = p.data.detail(row)
	}
}

func (p *Page) choose(i int) {
	rows := p.data.nouns()
	if len(rows) == 0 {
		return
	}
	p.nouns.Select(i, len(rows))
	row := rows[p.nouns.At(len(rows))]
	if row.kind == p.kind && p.det.known() {
		return
	}
	p.kind = row.kind
	p.stop = stopProps
	p.propIdx = 0
	p.pageIdx = 0
	p.actions.Reset()
	p.missing.Reset()
	p.det = p.data.detail(row)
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
	}
}

func (p *Page) column(step int) {
	switch {
	case p.side == sideNouns:
		p.toSide(step > 0)
	case p.stop == stopPages:
		next := p.pageIdx + step
		if next >= 0 && next < len(p.det.pageList()) {
			p.pageIdx = next
		} else if next < 0 {
			p.side = sideNouns
		}
	case p.stop == stopActions:
		i := slices.Index(modeFilterOrder, p.modeFilter)
		if i < 0 {
			i = 0
		}
		next := i + step
		if next < 0 {
			p.side = sideNouns
			return
		}
		if next < len(modeFilterOrder) {
			p.modeFilter = modeFilterOrder[next]
			p.actions.Reset()
		}
	case step < 0:
		p.side = sideNouns
	}
}

func (p *Page) move(step int) {
	sections := p.det.sections()
	stepSection := func(dir int) {
		idx := slices.Index(sections, p.stop)
		if idx < 0 {
			idx = 0
		}
		nextIdx := idx + dir
		if nextIdx < 0 || nextIdx >= len(sections) {
			return
		}
		p.stop = sections[nextIdx]
		switch p.stop {
		case stopProps:
			if dir < 0 {
				p.propIdx = propCount - 1
			} else {
				p.propIdx = 0
			}
		case stopActions:
			if n := len(p.shownActions()); n > 0 {
				if dir < 0 {
					p.actions.Select(n-1, n)
				} else {
					p.actions.Select(0, n)
				}
			}
		case stopMissing:
			n := len(p.det.missingList()) + 1
			if dir < 0 {
				p.missing.Select(n-1, n)
			} else {
				p.missing.Select(0, n)
			}
		}
	}

	switch p.stop {
	case stopProps:
		next := p.propIdx + step
		if next >= 0 && next < propCount {
			p.propIdx = next
			return
		}
		stepSection(step)
	case stopPages:
		stepSection(step)
	case stopActions:
		n := len(p.shownActions())
		if n > 0 {
			cur := p.actions.At(n)
			if next := cur + step; next >= 0 && next < n {
				p.actions.Select(next, n)
				return
			}
		}
		stepSection(step)
	case stopMissing:
		n := len(p.det.missingList()) + 1
		cur := p.missing.At(n)
		if next := cur + step; next >= 0 && next < n {
			p.missing.Select(next, n)
			return
		}
		stepSection(step)
	}
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	switch in.Kind {
	case "noun":
		p.side = sideNouns
		p.choose(in.Index)
		if in.Double {
			p.toSide(true)
		}
	case "prop":
		p.side, p.stop, p.propIdx = sideContent, stopProps, in.Index
		if in.Double {
			return p.open(s)
		}
	case "page":
		p.side, p.stop, p.pageIdx = sideContent, stopPages, in.Index
		if in.Double {
			return p.open(s)
		}
	case "mode_tab":
		p.side, p.stop, p.modeFilter = sideContent, stopActions, in.ID
		p.actions.Reset()
	case "sort_pill":
		p.side, p.stop = sideContent, stopActions
		return p.command(page.Command{Name: "toggle_sort"}, s)
	case "action":
		p.side, p.stop = sideContent, stopActions
		p.actions.Select(in.Index, len(p.shownActions()))
		if in.Double {
			return p.rebindSelected()
		}
	case "missing":
		p.side, p.stop = sideContent, stopMissing
		p.missing.Select(in.Index, len(p.det.missingList())+1)
		if in.Double {
			return p.open(s)
		}
	case "stop":
		p.side, p.stop = sideContent, in.ID
	}
	return nil
}

func (p *Page) command(in page.Command, s page.Snapshot) []page.Effect {
	switch in.Name {
	case "open":
		return p.open(s)
	case "inside":
		p.toSide(true)
		return nil
	case "nouns":
		p.side = sideNouns
		return nil
	case "move":
		p.move(in.N)
		return nil
	case "toggle_sort":
		if p.sortMode == sortWithKeysFirst {
			p.sortMode = sortWithoutKeysFirst
			return []page.Effect{page.Status{Text: "Actions sorted: without keys first"}}
		}
		p.sortMode = sortWithKeysFirst
		return []page.Effect{page.Status{Text: "Actions sorted: with keys first"}}
	case "cycle_mode":
		i := slices.Index(modeFilterOrder, p.modeFilter)
		p.modeFilter = modeFilterOrder[(i+1)%len(modeFilterOrder)]
		p.actions.Reset()
		return []page.Effect{page.Status{Text: "Showing mode: " + p.modeTabLabel(p.modeFilter)}}
	}
	if !p.det.known() {
		return nil
	}
	row := p.det.noun()
	switch in.Name {
	case "edit_icon":
		return []page.Effect{page.Prompt{
			Title:   "Icon for " + row.plural,
			Hint:    "Enter a symbol or glyph (e.g. ▸, ⎇, ◈, ✦) · Enter saves · Esc cancels",
			Initial: row.icon,
			Arg:     "set_icon",
		}}
	case "set_icon":
		val := strings.TrimSpace(in.Arg)
		if val == "" {
			return []page.Effect{page.Status{Text: "Icon cannot be empty", IsErr: true}}
		}
		p.pendingStatus = fmt.Sprintf("%s icon -> %s", row.plural, val)
		return []page.Effect{
			page.Patch{Ref: domain.Ref{Kind: "noun", ID: p.kind}, Props: map[string]any{"icon": val}, Status: true, Action: "noun.set_icon"},
		}
	case "edit_color":
		return p.pickColor()
	case "set_color":
		col := strings.TrimSpace(in.Arg)
		if col == "" {
			return nil
		}
		p.pendingStatus = fmt.Sprintf("%s color -> %s", row.plural, col)
		return []page.Effect{
			page.Patch{Ref: domain.Ref{Kind: "noun", ID: p.kind}, Props: map[string]any{"color": col}, Status: true, Action: "noun.set_color"},
		}
	case "edit_opens_on":
		return p.pickOpensOn()
	case "set_opens_on":
		home := mergeOpensOnChoice(row.opensOn, in.Arg)
		if home == "" {
			return nil
		}
		p.pendingStatus = fmt.Sprintf("%s now opens on %s", row.plural, home)
		return []page.Effect{
			page.Patch{Ref: domain.Ref{Kind: "noun", ID: p.kind}, Props: map[string]any{domain.OpensOnProp: home}, Status: true, Action: "noun.set_opens_on"},
		}
	case "toggle_mode":
		return p.toggleMinorMode()
	case "rebind":
		return p.rebindSelected()
	case "apply_rebind":
		return p.applyRebind(in.Arg)
	case "toggle_binding":
		return p.toggleSelectedBinding()
	case "remove_binding":
		return p.removeSelectedBinding()
	case "run_action":
		return p.runSelectedAction()
	case "add_binding":
		return p.pickActionToBind()
	case "pick_bind_action":
		return p.promptKeyForAction(in.Arg)
	case "create_binding":
		return p.applyCreateBinding(in.Arg)
	case "add_wish":
		return []page.Effect{page.Prompt{
			Title: "Missing action for " + row.plural,
			Body:  "Write down an action you wish " + row.plural + " had. It becomes a task under Tailor " + row.plural + " (even when done).",
			Hint:  "Enter saves task · Esc cancels",
			Arg:   "create_wish",
		}}
	case "create_wish":
		title := strings.TrimSpace(in.Arg)
		if title == "" {
			return nil
		}
		return []page.Effect{page.Run{
			Action: "noun.missing_action",
			Args:   map[string]any{"kind": p.kind, "title": title},
		}}
	}
	return nil
}

func (p *Page) open(s page.Snapshot) []page.Effect {
	if !p.det.known() {
		return nil
	}
	if p.side == sideNouns {
		p.toSide(true)
		return nil
	}
	switch p.stop {
	case stopProps:
		switch p.propIdx {
		case propIcon:
			return p.command(page.Command{Name: "edit_icon"}, s)
		case propColor:
			return p.pickColor()
		case propOpensOn:
			return p.pickOpensOn()
		case propMode:
			return p.toggleMinorMode()
		case propTailor:
			if t, ok := p.det.tailor(); ok {
				return []page.Effect{page.Follow{Record: t}}
			}
			return []page.Effect{page.Run{Action: "noun.sync_tailors", Args: map[string]any{}}}
		}
	case stopPages:
		pages := p.det.pageList()
		if p.pageIdx >= 0 && p.pageIdx < len(pages) {
			pg := pages[p.pageIdx]
			if cid, ok := strings.CutPrefix(pg.id, domain.HomeCustomPrefix); ok {
				return []page.Effect{page.Open{Ref: domain.Ref{Kind: "page", ID: cid}}}
			}
			return []page.Effect{page.GoTo{Page: pg.id}}
		}
	case stopActions:
		return p.rebindSelected()
	case stopMissing:
		missing := p.det.missingList()
		idx := p.missing.At(len(missing) + 1)
		if idx < len(missing) {
			return []page.Effect{page.Follow{Record: missing[idx].rec}}
		}
		return p.command(page.Command{Name: "add_wish"}, s)
	}
	return nil
}

func (p *Page) modeTabLabel(m string) string {
	switch m {
	case modeAll:
		return "all"
	case modeNormal:
		return "normal"
	case modeInsert:
		return "insert"
	case modeFilter:
		return "filter"
	case modeOwn:
		if p.det.known() {
			row := p.det.noun()
			if row.minorMode != "" {
				return row.minorMode
			}
			return "minor." + row.kind
		}
		return "noun mode"
	default:
		return m
	}
}

func (p *Page) settle() {
	if !p.det.known() {
		p.side = sideNouns
	} else if secs := p.det.sections(); !slices.Contains(secs, p.stop) {
		p.stop = secs[0]
	}
	pages := p.det.pageList()
	if len(pages) == 0 {
		p.pageIdx = 0
	} else {
		p.pageIdx = max(0, min(p.pageIdx, len(pages)-1))
	}
	lay := p.layout()
	if !lay.ok {
		return
	}
	rows := p.data.nouns()
	p.nouns.SettleHeightsWithScrolloff(len(rows), lay.listRows, p.nouns.Scrolloff(), func(row int, first bool) int {
		return rowHeight(rows, row, first)
	})
	p.actions.Settle(len(p.shownActions()), max(1, lay.actRows))
	p.missing.Settle(len(p.det.missingList())+1, max(1, lay.wishRows))
}

func rowHeight(rows []nounRow, row int, first bool) int {
	switch {
	case first:
		return 2
	case row > 0 && row < len(rows) && rows[row].group != rows[row-1].group:
		return 3
	}
	return 1
}

// Found are the nouns that match. The search does not look at what is beside them.
func (p *Page) Found(_ page.Snapshot, match domain.FilterMatcher) ([]int, bool) {
	var found []int
	if p.side != sideNouns {
		return nil, true
	}
	for i, r := range p.data.nouns() {
		if matchesNounSearch(r, p.search.Text(), match) {
			found = append(found, i)
		}
	}
	return found, true
}
