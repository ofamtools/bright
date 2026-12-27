// Package checklists is the Checklists page: multiple named (or unnamed) editable
// checklists, each with its own per-list custom state pipeline and Tasks-style outliner.
package checklists

import (
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/page/list"
	"bright/internal/render"
	"bright/internal/textedit"
)

type editMode int

const (
	editNone editMode = iota
	editListTitle
	editListStates
	editItemText
)

// Page holds the Checklists page's strictly private state.
type Page struct {
	listsFocus     bool
	listCursor     list.List
	itemCursor     list.List
	oScroll        outlineScroll
	collapsed      map[string]bool
	selectedListID string
	lastW, lastH   int
	scrolloff      int

	editing        editMode
	editID         string
	editCreated    bool
	editSaved      string
	keepTitle      bool
	editBuf        *textedit.Buffer
	pendingFocusID string
	pendingKind    string
	pendingAbove   bool
}

// Spec registers the Checklists page and its page-local keys with the shell.
func Spec() page.Spec {
	return page.Spec{
		New: func() page.Page {
			return &Page{
				listsFocus: true,
				collapsed:  map[string]bool{},
				editBuf:    textedit.New(""),
			}
		},
		Keys: pageKeys(),
	}
}

func pageKeys() []page.Key {
	return []page.Key{
		// Normal mode: page-wide checklist actions
		{Name: "N", Mode: "normal", EndsCount: true, Intent: page.Command{Name: "new_list"}},
		{Name: "S", Mode: "normal", When: "hasList", EndsCount: true, Intent: page.Command{Name: "edit_states"}},
		{Name: "E", Mode: "normal", When: "hasList", EndsCount: true, Intent: page.Command{Name: "edit_states"}},

		// Normal mode: Checklists sidebar focused
		{Name: "tab", Mode: "normal", When: "listsFocus && hasList", EndsCount: true, Intent: page.Command{Name: "switch_panel"}},
		{Name: "n", Mode: "normal", When: "listsFocus", EndsCount: true, Intent: page.Command{Name: "new_list"}},
		{Name: "r", Mode: "normal", When: "listsFocus && hasList", EndsCount: true, Intent: page.Command{Name: "rename_list", Arg: "A"}},
		{Name: "i", Mode: "normal", When: "listsFocus && hasList", EndsCount: true, Intent: page.Command{Name: "rename_list", Arg: "i"}},
		{Name: "A", Mode: "normal", When: "listsFocus && hasList", EndsCount: true, Intent: page.Command{Name: "rename_list", Arg: "A"}},
		{Name: "enter", Mode: "normal", When: "listsFocus && hasList", EndsCount: true, Intent: page.Command{Name: "focus_items"}},
		{Name: "d", Mode: "normal", When: "listsFocus && hasList", EndsCount: true, Intent: page.Command{Name: "delete_focused"}},

		// Normal mode: Items outliner focused (matches Tasks tree: tab/backtab indent/outdent!)
		{Name: "o", Mode: "normal", When: "!listsFocus && hasList", EndsCount: true, Intent: page.Command{Name: "insert_item_below"}},
		{Name: "O", Mode: "normal", When: "!listsFocus && hasList", EndsCount: true, Intent: page.Command{Name: "insert_item_above"}},
		{Name: "i", Mode: "normal", When: "!listsFocus && hasList", EndsCount: true, Intent: page.Command{Name: "edit_item", Arg: "i"}},
		{Name: "A", Mode: "normal", When: "!listsFocus && hasList", EndsCount: true, Intent: page.Command{Name: "edit_item", Arg: "A"}},
		{Name: "enter", Mode: "normal", When: "!listsFocus && hasList", EndsCount: true, Intent: page.Command{Name: "edit_item", Arg: "enter"}},
		{Name: "tab", Mode: "normal", When: "!listsFocus && hasItem", EndsCount: true, Intent: page.Command{Name: "indent_item"}},
		{Name: "backtab", Mode: "normal", When: "!listsFocus && hasItem", EndsCount: true, Intent: page.Command{Name: "outdent_item"}},
		{Name: "tab", Mode: "normal", When: "!listsFocus && hasList && !hasItem", EndsCount: true, Intent: page.Command{Name: "switch_panel"}},
		{Name: "space", Mode: "normal", When: "!listsFocus && hasItem", EndsCount: true, Intent: page.Command{Name: "cycle_state", N: 1}},
		{Name: "x", Mode: "normal", When: "!listsFocus && hasItem", EndsCount: true, Intent: page.Command{Name: "cycle_state", N: 1}},
		{Name: "X", Mode: "normal", When: "!listsFocus && hasItem", EndsCount: true, Intent: page.Command{Name: "cycle_state", N: -1}},
		{Name: "s", Mode: "normal", When: "!listsFocus && hasItem", EndsCount: true, Intent: page.Command{Name: "pick_state"}},
		{Name: ">", Mode: "normal", When: "!listsFocus && hasItem", EndsCount: true, Intent: page.Command{Name: "indent_item"}},
		{Name: "<", Mode: "normal", When: "!listsFocus && hasItem", EndsCount: true, Intent: page.Command{Name: "outdent_item"}},

		// Insert mode: inline checklist rename
		{Name: "esc", Mode: "insert", When: "listEditing", Intent: page.Command{Name: "commit_list"}},
		{Name: "enter", Mode: "insert", When: "listEditing", Intent: page.Command{Name: "commit_list_enter"}},

		// Insert mode: inline custom states editor
		{Name: "esc", Mode: "insert", When: "statesEditing", Intent: page.Command{Name: "cancel_states"}},
		{Name: "enter", Mode: "insert", When: "statesEditing", Intent: page.Command{Name: "commit_states"}},

		// Insert mode: inline item text outliner editing (exact Tasks tree parity)
		{Name: "esc", Mode: "insert", When: "itemEditing", Intent: page.Command{Name: "commit_item"}},
		{Name: "enter", Mode: "insert", When: "itemEditing && pasting", Intent: page.Command{Name: "edit_space"}},
		{Name: "enter", Mode: "insert", When: "itemEditing && !pasting", Intent: page.Command{Name: "commit_item_and_new"}},
		{Name: "tab", Mode: "insert", When: "itemEditing", Intent: page.Command{Name: "indent_item"}},
		{Name: "backtab", Mode: "insert", When: "itemEditing", Intent: page.Command{Name: "outdent_item"}},
	}
}

// Facts describes the Checklists page's live state for the shell without mutating p.
func (p *Page) Facts(s page.Snapshot) page.Facts {
	lists := p.visibleLists(s)
	active, hasList := p.activeList(lists)
	items := p.itemsFor(active, s)
	listsFocused := p.isListsFocused(lists)

	extra := map[string]string{}
	if listsFocused {
		extra["listsFocus"] = "true"
	}
	if hasList {
		extra["hasList"] = "true"
		extra["checklistId"] = active.ID
	}
	if len(items) > 0 {
		extra["hasItem"] = "true"
	}
	switch p.editing {
	case editListTitle:
		extra["listEditing"] = "true"
		extra["editText"] = p.editBuf.String()
	case editListStates:
		extra["statesEditing"] = "true"
		extra["editText"] = p.editBuf.String()
	case editItemText:
		extra["itemEditing"] = "true"
		extra["editID"] = p.editID
		extra["editText"] = p.editBuf.String()
	}

	f := page.Facts{
		Editing: p.editing != editNone,
		Badge:   page.Badge{Text: "☑ Checklists", Color: "emerald"},
		NewKind: "checklist",
		Extra:   extra,
	}
	if p.editing != editNone {
		f.Caret, f.TextLen = p.editBuf.Cursor(), p.editBuf.Len()
		f.EditText = p.editBuf.String()
	}

	if listsFocused {
		at := p.listCursor.At(len(lists))
		vt, vb := p.listCursor.ViewRange(len(lists))
		f.Cursor = page.Cursor{
			At: at, Size: len(lists), Chrome: 4, RowHeight: 1,
			ViewTop: vt, ViewBottom: vb, HasViewport: true, InHistory: true,
		}
		if hasList {
			f.Focused, f.HasFocused = active, true
		}
		return f
	}

	f.NewKind = "checklist_item"
	at := p.itemCursor.At(len(items))
	vt, vb := p.oScroll.viewRange(len(items))
	f.Cursor = page.Cursor{
		At: at, Size: len(items), Chrome: 6, RowHeight: 1,
		ViewTop: vt, ViewBottom: vb, HasViewport: true, InHistory: true,
	}
	if len(items) > 0 {
		f.Focused, f.HasFocused = items[at], true
	} else if hasList {
		f.Focused, f.HasFocused = active, true
	}
	return f
}

// Do applies an intent to the Checklists page and returns plain-data Effects.
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		return p.selectRow(in.Index, s)
	case page.JumpRoot:
		return p.jumpRoot(in.Delta, s)
	case page.Column:
		return p.stepPanel(in.Step, s)
	case page.Window:
		if !in.Vertical {
			return p.stepPanel(in.Step, s)
		}
	case page.Click:
		return p.click(in, s)
	case page.Wheel:
		return p.wheel(in, s)
	case page.Show:
		p.show(in.Record, s)
	case page.Reveal:
		p.show(in.Record, s)
	case page.Type:
		if p.editing != editNone {
			p.editBuf.TypeRune(in.Rune)
		}
	case page.Edit:
		return p.applyEdit(in.Op, s)
	case page.ReplaceText:
		if p.editing != editNone {
			p.editBuf.ReplaceBeforeCaret(in.Back, in.Text)
		}
	case page.Created:
		return p.onCreated(in.Record, s)
	case page.Settle:
		p.lastW, p.lastH, p.scrolloff = in.W, in.H, in.Scrolloff
		p.oScroll.setScrolloff(in.Scrolloff)
		p.settle(s)
	}
	return nil
}

func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	lists := p.visibleLists(s)
	active, hasList := p.activeList(lists)
	base := p.baseItemsFor(active, s)
	fv := p.foldViewFor(active, base, s)
	items := fv.rows()

	if state, ok := strings.CutPrefix(c.Name, "fold:"); ok {
		return p.foldAction(state, c.Arg, active, hasList, s)
	}

	switch c.Name {
	case "switch_panel":
		if !hasList {
			return nil
		}
		p.listsFocus = !p.isListsFocused(lists)
		p.settle(s)
		if p.listsFocus {
			return []page.Effect{page.Status{Text: "Checklists sidebar · N new · r rename · S states · enter items"}}
		}
		return []page.Effect{page.Status{Text: ChecklistTitle(active) + " · o item · tab/S-tab indent · space cycle · za fold · S states"}}

	case "focus_items":
		if !hasList {
			return nil
		}
		p.listsFocus = false
		p.settle(s)
		return nil

	case "new_list":
		var effects []page.Effect
		if p.editing != editNone {
			effects = append(effects, p.commitCurrentEdit(lists, items, false, s)...)
		}
		p.pendingKind = "checklist"
		p.pendingAbove = false
		anchorID := ""
		if hasList {
			anchorID = active.ID
		}
		return append(effects, page.Create{
			Kind: "checklist",
			Props: map[string]any{
				"title":  "",
				"states": DefaultStates(),
			},
			AnchorID: anchorID,
		})

	case "rename_list":
		if !hasList {
			return nil
		}
		return p.startListRename(active, c.Arg, false)

	case "edit_states":
		if !hasList {
			return nil
		}
		return p.startStatesEdit(active)

	case "commit_list":
		return p.commitListTitle(false)

	case "commit_list_enter":
		return p.commitListTitle(true)

	case "cancel_states":
		p.clearEdit()
		return []page.Effect{
			page.Mode{Insert: false},
			page.Status{Text: "States unchanged"},
		}

	case "commit_states":
		return p.commitStatesEdit(active)

	case "delete_focused":
		if !hasList {
			return nil
		}
		return []page.Effect{page.Bound{
			Action: "record.delete",
			Args:   map[string]any{"kind": "checklist", "id": active.ID},
		}}

	case "insert_item_below":
		if !hasList {
			return nil
		}
		return p.insertItem(active, p.itemAtCursor(items), false)

	case "insert_item_above":
		if !hasList {
			return nil
		}
		return p.insertItem(active, p.itemAtCursor(items), true)

	case "edit_item":
		if !hasList {
			return nil
		}
		if len(items) == 0 {
			return p.insertItem(active, domain.Record{}, false)
		}
		cur := p.itemCursor.At(len(items))
		return p.startItemEdit(items[cur], c.Arg, false, s)

	case "edit_space":
		if p.editing != editNone {
			p.editBuf.InsertText(" ")
		}
		return nil

	case "commit_item":
		return p.commitItemEdit(items, true, s)

	case "commit_item_and_new":
		if !checklistsKeepSpacersEnabled(s) && p.editing == editItemText && p.editCreated && strings.TrimSpace(p.editBuf.String()) == "" {
			return p.commitItemEdit(items, true, s)
		}
		anchor, ok := itemByID(items, p.editID)
		if !ok {
			anchor = p.itemAtCursor(items)
		}
		effects := p.commitItemEdit(items, false, s)
		if !hasList {
			return effects
		}
		return append(effects, p.insertItem(active, anchor, false)...)

	case "cycle_state":
		if !hasList || len(items) == 0 {
			return nil
		}
		delta := c.N
		if delta == 0 {
			delta = 1
		}
		cur := p.itemCursor.At(len(items))
		it := items[cur]
		states := ParseStates(active)
		next := NextState(EffectiveState(it, states), states, delta)
		return []page.Effect{
			page.Patch{Ref: it.Ref(), Props: map[string]any{"state": next}, Status: true},
			page.Status{Text: fmt.Sprintf("%s → %s", ItemTitle(it), next)},
		}

	case "pick_state":
		if !hasList || len(items) == 0 {
			return nil
		}
		cur := p.itemCursor.At(len(items))
		it := items[cur]
		states := ParseStates(active)
		current := EffectiveState(it, states)
		choices := make([]page.Choice, 0, len(states))
		for i, st := range states {
			badge := fmt.Sprintf("%d/%d", i+1, len(states))
			if strings.EqualFold(st, current) {
				badge = "current"
			}
			choices = append(choices, page.Choice{
				ID:     st,
				Label:  st,
				Detail: ChecklistTitle(active),
				Badge:  badge,
				Color:  StateColorName(st, states),
			})
		}
		return []page.Effect{page.Pick{
			Title:   "State · " + ItemTitle(it),
			Hint:    "Choose any state from " + ChecklistTitle(active),
			Choices: choices,
			Arg:     "set_state",
		}}

	case "set_state":
		if !hasList || len(items) == 0 || strings.TrimSpace(c.Arg) == "" {
			return nil
		}
		cur := p.itemCursor.At(len(items))
		it := items[cur]
		next := strings.TrimSpace(c.Arg)
		return []page.Effect{
			page.Patch{Ref: it.Ref(), Props: map[string]any{"state": next}, Status: true},
			page.Status{Text: fmt.Sprintf("%s → %s", ItemTitle(it), next)},
		}

	case "indent_item":
		if !hasList || len(items) == 0 {
			return nil
		}
		return p.indentItem(p.allItemsFor(active, s), items)

	case "outdent_item":
		if !hasList || len(items) == 0 {
			return nil
		}
		return p.outdentItem(p.allItemsFor(active, s), items)
	}
	return nil
}

func (p *Page) selectRow(index int, s page.Snapshot) []page.Effect {
	lists := p.visibleLists(s)
	if p.isListsFocused(lists) {
		p.listCursor.Select(index, len(lists))
		if len(lists) > 0 {
			p.selectedListID = lists[p.listCursor.At(len(lists))].ID
			p.itemCursor.Reset()
			p.oScroll.reset()
		}
		p.settle(s)
		return nil
	}
	active, hasList := p.activeList(lists)
	if !hasList {
		return nil
	}
	base := p.baseItemsFor(active, s)
	fv := p.foldViewFor(active, base, s)
	items := fv.rows()
	if len(items) > 0 && p.lastW > 0 && p.lastH > 0 {
		cur := p.itemCursor.At(len(items))
		ir := p.itemsListRect(s)
		if ir.W > 0 && ir.H > 0 {
			spans, total, _ := p.measureItemOutline(ir, active, items, cur, fv, checklistsFoldingEnabled(s), true, s)
			if p.oScroll.trySubScroll(spans, total, cur, items[cur].ID, index, ir.H, ir.W) {
				return nil
			}
		}
	}
	p.itemCursor.Select(index, len(items))
	p.settle(s)
	return nil
}

func (p *Page) jumpRoot(delta int, s page.Snapshot) []page.Effect {
	if delta == 0 {
		return nil
	}
	lists := p.visibleLists(s)
	if p.isListsFocused(lists) {
		return nil
	}
	active, hasList := p.activeList(lists)
	if !hasList {
		return nil
	}
	base := p.baseItemsFor(active, s)
	fv := p.foldViewFor(active, base, s)
	items := fv.rows()
	if len(items) == 0 {
		return nil
	}
	cur := p.itemCursor.At(len(items))
	isRoot := func(i int) bool { return itemTreeDepth(items[i], fv) == 0 }
	if delta > 0 {
		for i := cur + 1; i < len(items); i++ {
			if isRoot(i) {
				p.itemCursor.Select(i, len(items))
				p.settle(s)
				return nil
			}
		}
	} else {
		for i := cur - 1; i >= 0; i-- {
			if isRoot(i) {
				p.itemCursor.Select(i, len(items))
				p.settle(s)
				return nil
			}
		}
	}
	return nil
}

func (p *Page) stepPanel(step int, s page.Snapshot) []page.Effect {
	lists := p.visibleLists(s)
	if len(lists) == 0 {
		p.listsFocus = true
		return nil
	}
	if step < 0 {
		p.listsFocus = true
		p.settle(s)
		return []page.Effect{page.Status{Text: "Checklists sidebar"}}
	}
	if step > 0 {
		p.listsFocus = false
		p.settle(s)
		active, _ := p.activeList(lists)
		return []page.Effect{page.Status{Text: ChecklistTitle(active) + " items"}}
	}
	return nil
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	lists := p.visibleLists(s)
	switch in.Kind {
	case "list_row":
		p.listsFocus = true
		p.listCursor.Select(in.Index, len(lists))
		if len(lists) > 0 {
			p.selectedListID = lists[p.listCursor.At(len(lists))].ID
			p.itemCursor.Reset()
			p.oScroll.reset()
		}
		p.settle(s)
		if in.Double && len(lists) > 0 {
			p.listsFocus = false
		}
	case "item_row":
		if len(lists) == 0 {
			return nil
		}
		p.listsFocus = false
		active, _ := p.activeList(lists)
		items := p.itemsFor(active, s)
		p.itemCursor.Select(in.Index, len(items))
		p.settle(s)
		if in.Double && len(items) > 0 {
			return p.command(page.Command{Name: "cycle_state", N: 1}, s)
		}
	case "region":
		if in.ID == "lists" {
			p.listsFocus = true
		} else if in.ID == "items" && len(lists) > 0 {
			p.listsFocus = false
		}
	}
	return nil
}

func (p *Page) wheel(in page.Wheel, s page.Snapshot) []page.Effect {
	lists := p.visibleLists(s)
	if in.ID == "lists" || (in.ID == "" && p.isListsFocused(lists)) {
		p.listCursor.Move(in.Delta, len(lists))
		if len(lists) > 0 {
			p.selectedListID = lists[p.listCursor.At(len(lists))].ID
			p.itemCursor.Reset()
			p.oScroll.reset()
		}
		p.settle(s)
		return nil
	}
	active, hasList := p.activeList(lists)
	if !hasList {
		return nil
	}
	items := p.itemsFor(active, s)
	p.itemCursor.Move(in.Delta, len(items))
	p.settle(s)
	return nil
}

func (p *Page) show(rec domain.Record, s page.Snapshot) {
	if rec.Ref().IsZero() {
		return
	}
	lists := p.visibleLists(s)
	switch rec.Kind {
	case "checklist":
		if i := slices.IndexFunc(lists, func(r domain.Record) bool { return r.ID == rec.ID }); i >= 0 {
			p.listCursor.Select(i, len(lists))
			p.selectedListID = rec.ID
			p.listsFocus = true
			p.itemCursor.Reset()
			p.oScroll.reset()
		}
	case "checklist_item":
		cid := strings.TrimSpace(rec.StringProp("checklistId"))
		if i := slices.IndexFunc(lists, func(r domain.Record) bool { return r.ID == cid }); i >= 0 {
			p.listCursor.Select(i, len(lists))
			p.selectedListID = cid
			base := p.baseItemsFor(lists[i], s)
			p.expandAncestors(rec.ID, base)
			items := p.foldViewFor(lists[i], base, s).rows()
			if j := slices.IndexFunc(items, func(r domain.Record) bool { return r.ID == rec.ID }); j >= 0 {
				p.itemCursor.Select(j, len(items))
				p.listsFocus = false
			}
		}
	}
	p.settle(s)
}

func (p *Page) isListsFocused(lists []domain.Record) bool {
	if len(lists) == 0 {
		return true
	}
	return p.listsFocus
}

func (p *Page) canSplit(s page.Snapshot, w int) bool {
	if w < 64 {
		return false
	}
	if s == nil {
		return true
	}
	return s.Flag("ui.checklists_split", true)
}

func (p *Page) visibleLists(s page.Snapshot) []domain.Record {
	if s == nil {
		return nil
	}
	all := orderChecklists(slices.Collect(s.Records("checklist")))
	q := strings.ToLower(strings.TrimSpace(s.Search()))
	if q == "" {
		return all
	}
	allItems := slices.Collect(s.Records("checklist_item"))
	listMatchesItem := make(map[string]bool)
	for _, it := range allItems {
		if itemMatchesSearch(it, q) {
			listMatchesItem[strings.TrimSpace(it.StringProp("checklistId"))] = true
		}
	}
	out := make([]domain.Record, 0, len(all))
	for _, cl := range all {
		if listMatchesSearch(cl, q) || listMatchesItem[cl.ID] {
			out = append(out, cl)
		}
	}
	return out
}

func listMatchesSearch(cl domain.Record, q string) bool {
	if strings.Contains(strings.ToLower(ChecklistTitle(cl)), q) {
		return true
	}
	if strings.Contains(strings.ToLower(cl.StringProp("description")), q) {
		return true
	}
	for _, st := range ParseStates(cl) {
		if strings.Contains(strings.ToLower(st), q) {
			return true
		}
	}
	return false
}

func itemMatchesSearch(it domain.Record, q string) bool {
	if strings.Contains(strings.ToLower(ItemTitle(it)), q) {
		return true
	}
	if strings.Contains(strings.ToLower(it.StringProp("state")), q) {
		return true
	}
	return false
}

func (p *Page) activeList(lists []domain.Record) (domain.Record, bool) {
	if len(lists) == 0 {
		return domain.Record{}, false
	}
	if p.selectedListID != "" {
		if i := slices.IndexFunc(lists, func(r domain.Record) bool { return r.ID == p.selectedListID }); i >= 0 {
			return lists[i], true
		}
	}
	at := p.listCursor.At(len(lists))
	return lists[at], true
}

// itemAtCursor is the item under the cursor, or an empty record when there is none.
func (p *Page) itemAtCursor(items []domain.Record) domain.Record {
	if len(items) == 0 {
		return domain.Record{}
	}
	return items[p.itemCursor.At(len(items))]
}

// allItemsFor returns the complete checklist in depth-first tree order, whatever the search
// or the folds hide.
func (p *Page) allItemsFor(active domain.Record, s page.Snapshot) []domain.Record {
	if s == nil || active.ID == "" {
		return nil
	}
	var raw []domain.Record
	for it := range s.Records("checklist_item") {
		if strings.TrimSpace(it.StringProp("checklistId")) == active.ID {
			raw = append(raw, it)
		}
	}
	return orderItemTree(raw)
}

// baseItemsFor returns the items of active in depth-first tree order, applying search
// filtering with insert-mode immunity so an edited/created item and its ancestors stay visible.
func (p *Page) baseItemsFor(active domain.Record, s page.Snapshot) []domain.Record {
	if s == nil || active.ID == "" {
		return nil
	}
	ordered := p.allItemsFor(active, s)
	q := strings.ToLower(strings.TrimSpace(s.Search()))
	if q == "" || listMatchesSearch(active, q) {
		return ordered
	}
	if p.editing == editItemText && p.editID != "" {
		matcher := domain.CompileFilterMode(s.FilterMode("*"), q)
		return domain.FilterRecordsWithImmunity(
			ordered,
			matcher,
			"title",
			"parentId",
			domain.FilterImmunity{Editing: true, ActiveID: p.editID},
		)
	}
	filtered := make([]domain.Record, 0, len(ordered))
	for _, it := range ordered {
		if itemMatchesSearch(it, q) {
			filtered = append(filtered, it)
		}
	}
	return filtered
}

func (p *Page) itemsFor(active domain.Record, s page.Snapshot) []domain.Record {
	base := p.baseItemsFor(active, s)
	return p.foldViewFor(active, base, s).rows()
}

func (p *Page) progressFor(listRec domain.Record, s page.Snapshot) (done, total int) {
	if s == nil || listRec.ID == "" {
		return 0, 0
	}
	states := ParseStates(listRec)
	keepSpacers := checklistsKeepSpacersEnabled(s)
	for it := range s.Records("checklist_item") {
		if strings.TrimSpace(it.StringProp("checklistId")) != listRec.ID {
			continue
		}
		if keepSpacers && isBlankSpacerItem(it) {
			continue
		}
		total++
		if IsFinalState(EffectiveState(it, states), states) {
			done++
		}
	}
	return done, total
}

func (p *Page) itemsListRect(s page.Snapshot) render.Rect {
	w, h := p.lastW, p.lastH
	if w < 20 || h < 6 {
		return render.Rect{}
	}
	body := render.Rect{X: 1, Y: 2, W: max(1, w-2), H: max(1, h-2)}
	panel := body
	if p.canSplit(s, w) {
		leftW := max(24, min(38, body.W*34/100))
		panel = render.Rect{X: body.X + leftW + 2, Y: body.Y, W: max(20, body.W-leftW-2), H: body.H}
	}
	hdrH := 3 // title + state pipeline + hline
	if p.editing == editListStates {
		hdrH = 4
	}
	return render.Rect{X: panel.X, Y: panel.Y + hdrH, W: panel.W, H: max(1, panel.H-hdrH)}
}

func (p *Page) settle(s page.Snapshot) {
	lists := p.visibleLists(s)
	if p.pendingFocusID != "" {
		if i := slices.IndexFunc(lists, func(r domain.Record) bool { return r.ID == p.pendingFocusID }); i >= 0 {
			p.listCursor.Select(i, len(lists))
			p.selectedListID = p.pendingFocusID
			p.pendingFocusID = ""
		}
	}
	if len(lists) > 0 {
		if p.selectedListID != "" {
			if i := slices.IndexFunc(lists, func(r domain.Record) bool { return r.ID == p.selectedListID }); i >= 0 {
				p.listCursor.Select(i, len(lists))
			} else {
				p.selectedListID = lists[p.listCursor.At(len(lists))].ID
			}
		} else {
			p.selectedListID = lists[p.listCursor.At(len(lists))].ID
		}
	} else {
		p.selectedListID = ""
		p.listsFocus = true
	}

	active, hasList := p.activeList(lists)
	base := p.baseItemsFor(active, s)
	fv := p.foldViewFor(active, base, s)
	items := fv.rows()
	if p.pendingFocusID != "" && hasList {
		p.expandAncestors(p.pendingFocusID, base)
		fv = p.foldViewFor(active, base, s)
		items = fv.rows()
		if j := slices.IndexFunc(items, func(r domain.Record) bool { return r.ID == p.pendingFocusID }); j >= 0 {
			p.itemCursor.Select(j, len(items))
			p.pendingFocusID = ""
		}
	}

	listVis := max(1, p.lastH-5)
	p.listCursor.SettleWithScrolloff(len(lists), listVis, p.scrolloff)

	cur := p.itemCursor.At(len(items))
	p.itemCursor.Select(cur, len(items))
	if len(items) == 0 {
		p.oScroll.reset()
		return
	}
	ir := p.itemsListRect(s)
	if ir.W <= 0 || ir.H <= 0 {
		p.oScroll.settle(make([]outlineSpan, len(items)), len(items), cur, items[cur].ID, max(1, p.lastH-7), max(1, p.lastW), p.editing == editItemText, 0, nil, nil)
		return
	}
	spans, total, caretRow := p.measureItemOutline(ir, active, items, cur, fv, checklistsFoldingEnabled(s), !p.listsFocus, s)
	reserve, pinned := stickyCallbacks(items, spans, fv, cur, ir.H, checklistsStickyAncestors(s))
	p.oScroll.settle(spans, total, cur, items[cur].ID, ir.H, ir.W, p.editing == editItemText, caretRow, reserve, pinned)
}
