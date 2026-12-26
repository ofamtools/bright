// Package nouns is the Nouns page, modeled on By pane: every noun on the left,
// and on the right everything you can see and change about the chosen noun —
// icon, color, where enter goes, pages it shows up on, actions & bindings
// (sorted by keys or unbound first, and filtered by mode), its minor mode,
// and its missing actions.
package nouns

import (
	"cmp"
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
		Search: p.search.Facts(),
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
		p.selectRecord(in.Record, s)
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

func (p *Page) selectRecord(rec domain.Record, s page.Snapshot) {
	if rec.Kind != "noun" || rec.ID == "" {
		return
	}
	p.stamp = ""
	p.refresh(s)
	if i := slices.IndexFunc(p.data.nouns(), func(r nounRow) bool { return r.kind == rec.ID }); i >= 0 {
		p.choose(i)
	}
}

func (p *Page) refresh(s page.Snapshot) {
	if s == nil {
		return
	}
	stamp := fmt.Sprintf("%d %d %q", s.Epoch(), s.Version(), p.search.Text())
	if stamp == p.stamp {
		return
	}
	p.data, p.stamp = load(s, p.search.Text()), stamp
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
			page.Patch{Ref: domain.Ref{Kind: "noun", ID: p.kind}, Props: map[string]any{domain.NounOpensOnKey: home}, Status: true, Action: "noun.set_opens_on"},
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
			if cid, ok := strings.CutPrefix(pg.id, domain.NounHomeCustomPrefix); ok {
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

func (p *Page) pickColor() []page.Effect {
	row := p.det.noun()
	choices := make([]page.Choice, 0, len(semanticColors()))
	for _, c := range semanticColors() {
		badge := "color"
		if c == row.colorName {
			badge = "current"
		}
		choices = append(choices, page.Choice{
			ID: c, Label: "● " + c, Badge: badge, Detail: "Apply " + c + " to " + row.plural, Color: c,
		})
	}
	return []page.Effect{page.Pick{
		Title:   "Color for " + row.plural,
		Hint:    "Enter applies semantic color · / filter",
		Choices: choices,
		Arg:     "set_color",
	}}
}

func (p *Page) pickOpensOn() []page.Effect {
	row := p.det.noun()
	current := strings.Fields(row.opensOn)
	var choices []page.Choice
	add := func(id, label, detail, color string) {
		badge := id
		if slices.Contains(current, id) {
			badge = "current"
		}
		choices = append(choices, page.Choice{ID: id, Label: label, Detail: detail, Badge: badge, Color: color})
	}
	for _, pt := range p.data.pageTargets() {
		add(pt.ID, cmp.Or(pt.Icon, "◈")+" "+pt.Label, "Open "+row.plural+" focused on "+pt.Label, cmp.Or(pt.Color, "cyan"))
	}
	for _, cp := range p.data.customPageList() {
		id := domain.NounHomeCustomPrefix + cp.ID
		add(id, "▤ "+cmp.Or(cp.Title(), cp.ID), "Open on custom page "+cp.ID, "violet")
	}
	add(domain.NounHomeSelf, "▤ Self", "Record is a page — open it directly", "violet")
	add(domain.NounHomeSource, "↗ Source record", "Follow the record this one summarizes", "sky")
	add(domain.NounHomeShow, "◇ Show page (last resort)", "Fall back to the generic record page", "amber")
	return []page.Effect{page.Pick{
		Title:    "Where enter goes for " + row.plural,
		Hint:     "Space checks/unchecks pages without losing others · Enter saves · Show is last resort",
		Choices:  choices,
		Arg:      "set_opens_on",
		Many:     true,
		Selected: current,
	}}
}

// mergeOpensOnChoice parses comma- or space-separated home IDs returned from the multi-picker
// or command, keeping existing home order first so other configured homes are never lost.
func mergeOpensOnChoice(existing, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return domain.NounHomeShow
	}
	tokens := strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	if len(tokens) == 0 {
		return domain.NounHomeShow
	}
	chosen := map[string]bool{}
	for _, tok := range tokens {
		if tok != "" {
			chosen[tok] = true
		}
	}
	// If concrete pages are selected alongside "show", drop "show" because show is the last resort.
	if len(chosen) > 1 {
		delete(chosen, domain.NounHomeShow)
	}
	var out []string
	seen := map[string]bool{}
	for _, prev := range strings.Fields(existing) {
		if chosen[prev] && !seen[prev] {
			seen[prev] = true
			out = append(out, prev)
		}
	}
	for _, tok := range tokens {
		if chosen[tok] && !seen[tok] {
			seen[tok] = true
			out = append(out, tok)
		}
	}
	if len(out) == 0 {
		return domain.NounHomeShow
	}
	return strings.Join(out, " ")
}

func (p *Page) toggleMinorMode() []page.Effect {
	row := p.det.noun()
	modeID := cmp.Or(row.minorMode, "minor."+p.kind)
	if m, ok := p.det.mode(); ok {
		return []page.Effect{page.Run{Action: "ui.minor_mode.toggle", Args: map[string]any{"mode": m.ID}}}
	}
	// Create the minor mode record with its exact ID and attach it to the noun.
	p.pendingStatus = "Created & enabled " + modeID
	return []page.Effect{
		page.Run{
			Action: "record.create",
			Args: map[string]any{
				"kind":  "mode",
				"id":    modeID,
				"title": row.plural + " Mode",
				"props": map[string]any{
					"targetKind":  p.kind,
					"enabled":     true,
					"priority":    60,
					"description": "Minor mode for " + row.plural,
				},
			},
		},
		page.Patch{Ref: domain.Ref{Kind: "noun", ID: p.kind}, Props: map[string]any{"minorMode": modeID}, Status: true, Action: "noun.set_mode"},
	}
}

func (p *Page) selectedAction() (actionEntry, bool) {
	acts := p.shownActions()
	if len(acts) == 0 {
		return actionEntry{}, false
	}
	return acts[p.actions.At(len(acts))], true
}

func (p *Page) rebindSelected() []page.Effect {
	e, ok := p.selectedAction()
	if !ok {
		return p.pickActionToBind()
	}
	mode := p.targetModeForEntry(e)
	hint := fmt.Sprintf("Mode: %s · e.g. s, g t, ctrl+r · empty disables · Enter saves", mode)
	return []page.Effect{page.Prompt{
		Title:   "Key for " + e.title + " (" + e.actionID + ")",
		Hint:    hint,
		Initial: e.key,
		Arg:     "apply_rebind",
	}}
}

func (p *Page) targetModeForEntry(e actionEntry) string {
	if e.hasBinding && e.mode != "" {
		return e.mode
	}
	switch p.modeFilter {
	case modeNormal:
		return "normal"
	case modeInsert:
		return "insert"
	case modeFilter:
		return "picker"
	case modeOwn:
		return cmp.Or(p.det.noun().minorMode, "minor."+p.kind)
	default:
		return cmp.Or(e.mode, p.det.noun().minorMode, "minor."+p.kind)
	}
}

func (p *Page) applyRebind(rawKey string) []page.Effect {
	e, ok := p.selectedAction()
	if !ok {
		return nil
	}
	key := strings.TrimSpace(rawKey)
	if e.hasBinding {
		if key == "" {
			p.pendingStatus = "Disabled binding for " + e.actionID
			return []page.Effect{
				page.Patch{Ref: e.binding.Ref(), Props: map[string]any{"enabled": false}, Status: true, Action: "binding.disable"},
			}
		}
		if clash, hasClash := p.data.findKeyConflict(e.mode, key, e.binding.ID); hasClash {
			return []page.Effect{page.Status{
				Text:  fmt.Sprintf("Key %q is already bound to %s in %s — unbind it first or pick another key", key, cmp.Or(clash.StringProp("action"), clash.ID), e.mode),
				IsErr: true,
			}}
		}
		p.pendingStatus = fmt.Sprintf("Bound %s -> %s (%s)", key, e.actionID, e.mode)
		return []page.Effect{
			page.Patch{Ref: e.binding.Ref(), Props: map[string]any{"key": key, "enabled": true}, Status: true, Action: "binding.rebind"},
		}
	}
	if key == "" {
		return nil
	}
	mode := p.targetModeForEntry(e)
	if clash, hasClash := p.data.findKeyConflict(mode, key, ""); hasClash {
		return []page.Effect{page.Status{
			Text:  fmt.Sprintf("Key %q is already bound to %s in %s — unbind it first or pick another key", key, cmp.Or(clash.StringProp("action"), clash.ID), mode),
			IsErr: true,
		}}
	}
	prio := 10
	if strings.HasPrefix(mode, "minor.") {
		prio = 60
	}
	when := e.when
	if when == "" && strings.HasPrefix(mode, "minor.") {
		when = "focusedKind==" + p.kind
	}
	p.pendingStatus = fmt.Sprintf("Bound %s -> %s (%s)", key, e.actionID, mode)
	return []page.Effect{
		page.Create{
			Kind: "binding",
			Props: map[string]any{
				"key":      key,
				"mode":     mode,
				"action":   e.actionID,
				"label":    e.title,
				"when":     when,
				"priority": prio,
				"enabled":  true,
			},
		},
	}
}

func (p *Page) toggleSelectedBinding() []page.Effect {
	e, ok := p.selectedAction()
	if !ok {
		return nil
	}
	if !e.hasBinding {
		return p.rebindSelected()
	}
	next := !e.enabled
	if next {
		if clash, hasClash := p.data.findKeyConflict(e.mode, e.key, e.binding.ID); hasClash {
			return []page.Effect{page.Status{
				Text:  fmt.Sprintf("Cannot enable: key %q is already bound to %s in %s", e.key, cmp.Or(clash.StringProp("action"), clash.ID), e.mode),
				IsErr: true,
			}}
		}
	}
	state := "off"
	if next {
		state = "on"
	}
	p.pendingStatus = fmt.Sprintf("Binding %s (%s) -> %s", e.key, e.actionID, state)
	return []page.Effect{
		page.Patch{Ref: e.binding.Ref(), Props: map[string]any{"enabled": next}, Status: true, Action: "binding.toggle"},
	}
}

func (p *Page) removeSelectedBinding() []page.Effect {
	e, ok := p.selectedAction()
	if !ok || !e.hasBinding {
		return []page.Effect{page.Status{Text: "This action has no binding to remove", IsErr: true}}
	}
	if e.binding.BoolProp("builtin") {
		p.pendingStatus = "Disabled built-in binding " + e.key + " (space re-enables)"
		return []page.Effect{
			page.Patch{Ref: e.binding.Ref(), Props: map[string]any{"enabled": false}, Status: true, Action: "binding.disable"},
		}
	}
	return []page.Effect{
		page.Delete{Ref: e.binding.Ref()},
		page.Status{Text: "Removed binding " + e.key + " -> " + e.actionID},
	}
}

func (p *Page) runSelectedAction() []page.Effect {
	e, ok := p.selectedAction()
	if !ok {
		return nil
	}
	return []page.Effect{page.Ask{Action: e.actionID}}
}

func (p *Page) pickActionToBind() []page.Effect {
	row := p.det.noun()
	var choices []page.Choice
	for _, a := range p.data.catalogActions() {
		col := "cyan"
		if a.Noun == p.kind {
			col = "emerald"
		}
		choices = append(choices, page.Choice{
			ID: a.ID, Label: cmp.Or(a.Title, a.ID), Detail: a.ID + " · " + a.Description, Badge: a.Mode, Color: col,
		})
	}
	return []page.Effect{page.Pick{
		Title:   "Bind an action for " + row.plural,
		Hint:    "Pick an action to give it a keybinding on " + row.plural,
		Choices: choices,
		Arg:     "pick_bind_action",
	}}
}

func (p *Page) promptKeyForAction(actionID string) []page.Effect {
	actionID = strings.TrimSpace(actionID)
	if actionID == "" {
		return nil
	}
	p.pendingAction = actionID
	mode := p.targetModeForEntry(actionEntry{actionID: actionID})
	return []page.Effect{page.Prompt{
		Title: "Key for " + actionID,
		Hint:  fmt.Sprintf("Will bind in %s mode · Enter saves", mode),
		Arg:   "create_binding",
	}}
}

func (p *Page) applyCreateBinding(raw string) []page.Effect {
	actID := strings.TrimSpace(p.pendingAction)
	p.pendingAction = ""
	key := strings.TrimSpace(raw)
	if key == "" || actID == "" {
		return nil
	}
	mode := p.targetModeForEntry(actionEntry{actionID: actID})
	if clash, hasClash := p.data.findKeyConflict(mode, key, ""); hasClash {
		return []page.Effect{page.Status{
			Text:  fmt.Sprintf("Key %q is already bound to %s in %s — unbind it first or pick another key", key, cmp.Or(clash.StringProp("action"), clash.ID), mode),
			IsErr: true,
		}}
	}
	prio := 10
	when := ""
	if strings.HasPrefix(mode, "minor.") {
		prio = 60
		when = "focusedKind==" + p.kind
	}
	label := actID
	if spec, has := p.data.actionSpec(actID); has {
		label = cmp.Or(spec.ShortLabel, spec.Title, actID)
	}
	p.pendingStatus = fmt.Sprintf("Bound %s -> %s (%s)", key, actID, mode)
	return []page.Effect{
		page.Create{
			Kind: "binding",
			Props: map[string]any{
				"key":      key,
				"mode":     mode,
				"action":   actID,
				"label":    label,
				"when":     when,
				"priority": prio,
				"enabled":  true,
			},
		},
	}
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
