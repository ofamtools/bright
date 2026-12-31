// Package checklists is the Checklists page: multiple named (or unnamed) editable
// checklists, each with its own per-list custom state pipeline and Tasks-style outliner.
// Its look is in the views folder; this package says what there is to show and what the keys do.
package checklists

import (
	"cmp"
	_ "embed"
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/checklisttree"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/declarative"
	"ofam.dev/mabuchii/internal/page/list"
	"ofam.dev/mabuchii/internal/page/searchbox"
	"ofam.dev/o-edit/textedit"
	"ofam.dev/o-tui/presenter"
)

var (
	//go:embed views/frame.json
	frameView []byte
	//go:embed views/modal.json
	modalView []byte
	//go:embed views/lists.json
	listsView []byte
	//go:embed views/items.json
	itemsView []byte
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
	frame, lists, items *declarative.Host // the page around the two panels, the sidebar, and the items
	modal, listsFocus   bool
	selectedListID      string
	scrolloff           int
	texts               []declarative.Painter // of the last reading of items, one for each line

	editing        editMode
	editID         string
	editCreated    bool
	editSaved      string
	keepTitle      bool
	editBuf        *textedit.Buffer
	pendingFocusID string
	pendingAbove   bool
}

// Spec registers the full Checklists page with the shell.
func Spec() page.Spec { full, _ := Specs(); return full }

// Specs returns the full Checklists page and the noise-free Checklist modal.
// All normal-mode keys for the full page live in minor.page.checklists* in bindings.json;
// only inline insert-mode keys remain on the full page spec, and modalKeys serves overlayChecklist.
func Specs() (full, modal page.Spec) {
	return page.Spec{
			New:    func() page.Page { return newPage(false) },
			Cycles: cycles.All(cycles.Pair(cycles.Split, "hasList==true && listsFocus==true || hasList==true && !hasItem", "switch_panel", "switch_panel")),
			Keys:   insertKeys(),
		},
		page.Spec{New: func() page.Page { return newPage(true) }, Keys: modalKeys()}
}

func newPage(modal bool) page.Page {
	p := &Page{modal: modal, listsFocus: !modal, editBuf: textedit.New("")}
	p.assemble()
	return p
}

func (p *Page) assemble() {
	view, painters := frameView, map[string]declarative.Painter{"lists": p.inside(&p.lists), "items": p.inside(&p.items), "hints": p.drawHints}
	if p.modal {
		view, painters = modalView, map[string]declarative.Painter{"items": p.inside(&p.items), "field": p.drawField}
	}
	p.frame = declarative.New(declarative.Spec{View: view, Arrange: presenter.NewList, Stamp: p.stampFrame, Read: p.readFrame, Painters: painters})
	p.lists = declarative.New(declarative.Spec{
		View: listsView, Arrange: presenter.NewList, Stamp: p.stampLists, Read: p.readLists, Chrome: 4, Margin: true, Stays: true,
		Painters: map[string]declarative.Painter{"title": p.drawTitle},
	})
	p.items = declarative.New(declarative.Spec{
		View: itemsView, Arrange: presenter.NewOutline, Stamp: p.stampItems, Read: p.readItems, Chrome: 6, Margin: true, Stays: true, Tall: true,
		Outline:  presenter.OutlineRules{Pinned: "pinned"},
		Painters: map[string]declarative.Painter{"text": func(at declarative.Place) { p.texts[at.Line](at) }, "field": p.drawStates},
	})
}

var checklistNouns = append([]string{"checklist", "checklist_item", "setting", "binding", "filter_mode", "scope", "tag"}, page.ProjectNouns...)

func (p *Page) stampBase(s page.Snapshot) string {
	ver, search, mode := int64(0), "", ""
	if s != nil {
		ver = page.Version(s, checklistNouns...)
		search = p.search(s)
		if !p.modal {
			mode = s.FilterMode("*").ID
		}
	}
	editText, editCur := "", 0
	if p.editing != editNone && p.editBuf != nil {
		editText, editCur = p.editBuf.String(), p.editBuf.Cursor()
	}
	return fmt.Sprintf("%d|%t|%t|%s|%d|%s|%q|%d|%q|%s",
		ver, p.modal, p.listsFocus, p.selectedListID, p.editing, p.editID, editText, editCur, search, mode)
}

func (p *Page) stampFrame(s page.Snapshot) string {
	w, h := p.frame.Size()
	return fmt.Sprintf("%s|%d|%d|%d", p.stampBase(s), w, h, p.lists.At())
}

func (p *Page) stampLists(s page.Snapshot) string {
	w, h := p.lists.Size()
	return fmt.Sprintf("%s|%d|%d|%d", p.stampBase(s), w, h, p.lists.At())
}

func (p *Page) stampItems(s page.Snapshot) string {
	w, h := p.items.Size()
	return fmt.Sprintf("%s|%d|%d|%d", p.stampBase(s), w, h, p.lists.At())
}

func cmd(name, mode, when, act, arg string) page.Key {
	return page.Key{Name: name, Mode: mode, When: when, EndsCount: mode == "normal", Intent: page.Command{Name: act, Arg: arg}}
}

func insertKeys() []page.Key {
	return []page.Key{
		cmd("esc", "insert", "listEditing", "commit_list", ""),
		cmd("esc", "insert", "statesEditing", "cancel_states", ""),
		cmd("esc", "insert", "itemEditing", "commit_item", ""),
		cmd("tab", "insert", "itemEditing", "indent_item", ""), cmd("backtab", "insert", "itemEditing", "outdent_item", ""),
	}
}

func modalKeys() []page.Key {
	bound := func(name, act string) page.Key {
		return page.Key{Name: name, Mode: "normal", Intent: page.Command{Name: "bound", Arg: act}}
	}
	return append([]page.Key{
		{Name: "esc", Mode: "normal", Intent: page.Command{Name: "close"}}, {Name: "q", Mode: "normal", Intent: page.Command{Name: "close"}},
		{Name: "alt+c", Mode: "normal", Intent: page.Command{Name: "close"}},
		{Name: "r", Mode: "normal", When: "hasList", EndsCount: true, Intent: page.Command{Name: "rename_list", Arg: "A"}},
		bound("e", "record.set"), bound("d", "record.delete"), bound("*", "record.toggle_star"),
		bound(";", "ui.actions.open"), bound(":", "ui.palette.open"), bound("?", "ui.help.open"),
		cmd("S", "normal", "hasList", "edit_states", ""), cmd("E", "normal", "hasList", "edit_states", ""),
		cmd("o", "normal", "!listsFocus && hasList", "insert_item_below", ""), cmd("O", "normal", "!listsFocus && hasList", "insert_item_above", ""),
		cmd("i", "normal", "!listsFocus && hasList", "edit_item", "i"), cmd("A", "normal", "!listsFocus && hasList", "edit_item", "A"),
		cmd("tab", "normal", "!listsFocus && hasItem", "indent_item", ""), cmd("backtab", "normal", "!listsFocus && hasItem", "outdent_item", ""),
		{Name: "space", Mode: "normal", When: "!listsFocus && hasItem", EndsCount: true, Intent: page.Command{Name: "cycle_state", N: 1}},
		{Name: "x", Mode: "normal", When: "!listsFocus && hasItem", EndsCount: true, Intent: page.Command{Name: "cycle_state", N: 1}},
		{Name: "X", Mode: "normal", When: "!listsFocus && hasItem", EndsCount: true, Intent: page.Command{Name: "cycle_state", N: -1}},
		cmd("s", "normal", "!listsFocus && hasItem", "pick_state", ""),
		cmd(">", "normal", "!listsFocus && hasItem", "indent_item", ""), cmd("<", "normal", "!listsFocus && hasItem", "outdent_item", ""),
	}, insertKeys()...)
}

// Facts describes the Checklists page's live state for the shell.
func (p *Page) Facts(s page.Snapshot) page.Facts {
	lists := p.visibleLists(s)
	active, hasList := p.activeList(lists)
	f := page.Facts{
		Editing: p.editing != editNone, Badge: page.Badge{Text: "☑ Checklists", Color: "emerald"}, ModeFor: "*", Extra: map[string]string{},
	}
	if p.modal {
		f.ModeFor = "" // nothing filters here, so no match of the page below is marked either
	}
	of, panel := p.items, "checklist_item"
	if p.isListsFocused(lists) {
		of, panel = p.lists, "checklist"
		f.Extra["listsFocus"] = "true"
	}
	f.NewKind = panel
	if hasList {
		f.Extra["hasList"], f.Extra["checklistId"] = "true", active.ID
		f.Focused, f.HasFocused = active, true
	}
	if len(p.visibleItems(s)) > 0 {
		f.Extra["hasItem"] = "true"
	}
	f.Guards = maps.Clone(f.Extra)
	delete(f.Guards, "checklistId")
	if p.modal {
		f.Guards["checklistModal"] = "true"
	}
	shown := of.Facts(s)
	if f.Cursor = shown.Cursor; shown.HasFocused && panel == "checklist_item" {
		f.Focused = shown.Focused
	}
	switch p.editing {
	case editNone:
		return f
	case editListTitle:
		f.Extra["listEditing"], f.Guards["listEditing"] = "true", "true"
	case editListStates:
		f.Extra["statesEditing"], f.Guards["statesEditing"] = "true", "true"
	case editItemText:
		f.Extra["itemEditing"], f.Guards["itemEditing"], f.Extra["editID"] = "true", "true", p.editID
	}
	f.Caret, f.TextLen, f.EditText = p.editBuf.Cursor(), p.editBuf.Len(), p.editBuf.String()
	f.Extra["editText"] = f.EditText
	return f
}

// Draw is for page.Page.
func (p *Page) Draw(c page.Canvas, s page.Snapshot) {
	if c.Area.W >= 20 && c.Area.H >= 6 {
		p.frame.Draw(c, s)
	}
}

// Do applies an intent to the Checklists page and returns plain-data Effects.
func (p *Page) Do(in page.Intent, s page.Snapshot) []page.Effect {
	switch in := in.(type) {
	case page.Command:
		return p.command(in, s)
	case page.Select:
		p.move(in, p.isListsFocused(p.visibleLists(s)), s)
	case page.Wheel:
		p.move(in, in.ID == "lists" || in.ID == "" && p.isListsFocused(p.visibleLists(s)), s)
	case page.JumpRoot:
		p.jumpRoot(in.Delta, s)
	case page.Column:
		return p.stepPanel(in.Step, s)
	case page.Window:
		if !in.Vertical {
			return p.stepPanel(in.Step, s)
		}
	case page.Click:
		return p.click(in, s)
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
		p.scrolloff = in.Scrolloff
		p.frame.Do(in, s)
		p.settle(s)
	}
	return nil
}

// command runs a key of the page. Most need a list, and the last ones an item.
func (p *Page) command(c page.Command, s page.Snapshot) []page.Effect {
	lists := p.visibleLists(s)
	active, hasList := p.activeList(lists)
	items := p.visibleItems(s)
	switch c.Name {
	case "close":
		return append(p.commitCurrentEdit(lists, items, false, s), page.Close{})
	case "bound":
		return []page.Effect{page.Bound{Action: c.Arg}}
	case "new_list":
		p.pendingAbove = false
		return append(p.commitCurrentEdit(lists, items, false, s), page.Create{Kind: "checklist", Props: map[string]any{"title": "", "states": DefaultStates()}, AnchorID: active.ID})
	case "commit_list":
		return p.commitListTitle(false)
	case "commit_list_enter":
		return p.commitListTitle(true)
	case "cancel_states":
		p.clearEdit()
		return []page.Effect{page.Mode{Insert: false}, page.Status{Text: "States unchanged"}}
	case "commit_states":
		return p.commitStatesEdit(active)
	case "edit_space":
		if p.editing != editNone {
			p.editBuf.InsertText(" ")
		}
		return nil
	case "commit_item":
		return p.commitItemEdit(items, c.Arg != "keep", s)
	case "commit_item_and_new":
		if !s.Flag("ui.checklists_keep_spacers", true) && p.editing == editItemText && p.editCreated && strings.TrimSpace(p.editBuf.String()) == "" {
			return p.commitItemEdit(items, true, s)
		}
		anchor := p.itemAtCursor(items)
		if i := indexOf(items, p.editID); i >= 0 {
			anchor = items[i]
		}
		effects := p.commitItemEdit(items, false, s)
		if !hasList {
			return effects
		}
		return append(effects, p.insertItem(active, anchor, false)...)
	}
	if !hasList {
		return nil
	}
	if state, ok := strings.CutPrefix(c.Name, "fold:"); ok {
		return p.fold(state, c.Arg, active, s)
	}
	switch c.Name {
	case "switch_panel":
		p.listsFocus = !p.listsFocus
		p.settle(s)
		if p.listsFocus {
			return status("%s", page.JoinHints("Checklists sidebar", checklistsSidebarHints(s, false)))
		}
		return status("%s", page.JoinHints(ChecklistTitle(active), checklistsItemsHints(s, false)))
	case "focus_items":
		p.listsFocus = false
		p.settle(s)
		return nil
	case "rename_list":
		return p.startListRename(active, c.Arg, false)
	case "edit_states":
		return p.startStatesEdit(active)
	case "delete_focused":
		return []page.Effect{page.Bound{Action: "record.delete", Args: map[string]any{"kind": "checklist", "id": active.ID}}}
	case "insert_item_below", "insert_item_above":
		return p.insertItem(active, p.itemAtCursor(items), c.Name == "insert_item_above")
	}
	if len(items) == 0 {
		if c.Name == "edit_item" {
			return p.insertItem(active, domain.Record{}, false)
		}
		return nil
	}
	it, states := p.itemAtCursor(items), ParseStates(active)
	switch c.Name {
	case "edit_item":
		return p.startItemEdit(it, c.Arg, false, s)
	case "cycle_state":
		if s.Flag("ui.empty_record_notice", true) && (it.BoolProp("spacer") || isBlank(it)) {
			return []page.Effect{page.Status{Text: "Editing an empty record — skipped on blank row", IsErr: true}}
		}
		return setState(it, NextState(EffectiveState(it, states), states, cmp.Or(c.N, 1)))
	case "set_state":
		if next := strings.TrimSpace(c.Arg); next != "" {
			return setState(it, next)
		}
	case "pick_state":
		choices := make([]page.Choice, len(states))
		for i, st := range states {
			choices[i] = page.Choice{ID: st, Label: st, Detail: ChecklistTitle(active), Badge: fmt.Sprintf("%d/%d", i+1, len(states)), Color: StateColorName(st, states)}
			if strings.EqualFold(st, EffectiveState(it, states)) {
				choices[i].Badge = "current"
			}
		}
		pick := page.Pick{Title: "State · " + ItemTitle(it), Hint: "Choose any state from " + ChecklistTitle(active), Choices: choices, Arg: "set_state"}
		if s.Flag("ui.empty_record_notice", true) && (it.BoolProp("spacer") || isBlank(it)) {
			pick.Notice, pick.NoticeTone = "Editing an empty record", "rose"
		}
		return []page.Effect{pick}
	case "indent_item":
		return p.indentItem(p.allItemsFor(active, s), items)
	case "outdent_item":
		return p.outdentItem(p.allItemsFor(active, s), items)
	}
	return nil
}

func status(text string, args ...any) []page.Effect {
	return []page.Effect{page.Status{Text: fmt.Sprintf(text, args...)}}
}
func setState(it domain.Record, next string) []page.Effect {
	return append([]page.Effect{page.Patch{Ref: it.Ref(), Props: map[string]any{"state": next}, Status: true}}, status("%s → %s", ItemTitle(it), next)...)
}

// move hands a step to the panel that it is for. Another list begins at its first item.
func (p *Page) move(in page.Intent, inLists bool, s page.Snapshot) {
	if inLists {
		p.lists.Do(in, s)
		p.turnTo(p.lists.At(), s)
	} else if len(p.visibleLists(s)) > 0 {
		p.items.Do(in, s)
	}
	p.settle(s)
}

// turnTo shows a list from its first item on.
func (p *Page) turnTo(at int, s page.Snapshot) {
	p.lists.Refresh(s)
	p.lists.Select(at)
	if lists := p.visibleLists(s); at < len(lists) {
		p.selectedListID = lists[at].ID
		p.items.Reset()
	}
}

func (p *Page) jumpRoot(delta int, s page.Snapshot) {
	if p.isListsFocused(p.visibleLists(s)) || delta == 0 {
		return
	}
	step := 1
	if delta < 0 {
		step = -1
	}
	p.items.Refresh(s)
	_, rows := p.tree(s)
	listed := p.items.Listed()
	for i := p.items.At() + step; i >= 0 && i < len(listed); i += step {
		if rows[listed[i]].depth == 0 {
			p.items.Select(i)
			break
		}
	}
	p.settle(s)
}

func (p *Page) stepPanel(step int, s page.Snapshot) []page.Effect {
	lists := p.visibleLists(s)
	if p.modal || len(lists) == 0 || step == 0 {
		p.listsFocus = !p.modal && (p.listsFocus || len(lists) == 0)
		return nil
	}
	p.listsFocus = step < 0
	p.settle(s)
	if p.listsFocus {
		return status("Checklists sidebar")
	}
	active, _ := p.activeList(lists)
	return status("%s items", ChecklistTitle(active))
}

func (p *Page) click(in page.Click, s page.Snapshot) []page.Effect {
	lists := p.visibleLists(s)
	switch {
	case !p.modal && in.Kind == "list_row":
		p.listsFocus = true
		p.turnTo(max(0, min(in.Index, len(lists)-1)), s)
		p.settle(s)
		p.listsFocus = !in.Double || len(lists) == 0
	case in.Kind == "item_row" && len(lists) > 0:
		p.listsFocus = false
		p.visibleItems(s)
		p.items.Select(in.Index)
		p.settle(s)
		if in.Double {
			return p.command(page.Command{Name: "cycle_state", N: 1}, s)
		}
	case !p.modal && in.Kind == "region" && in.ID == "lists":
		p.listsFocus = true
	case in.Kind == "region" && in.ID == "items" && len(lists) > 0:
		p.listsFocus = false
	}
	return nil
}

func (p *Page) show(rec domain.Record, s page.Snapshot) {
	if rec.Ref().IsZero() {
		return
	}
	p.clearEdit()
	lists := p.visibleLists(s)
	if i := indexOf(lists, rec.ID); rec.Kind == "checklist" && i >= 0 {
		p.listsFocus = !p.modal
		p.turnTo(i, s)
	}
	cid := strings.TrimSpace(rec.StringProp("checklistId"))
	if i := indexOf(lists, cid); rec.Kind == "checklist_item" && i >= 0 {
		p.lists.Refresh(s)
		p.lists.Select(i)
		p.selectedListID = cid
		p.expandAncestors(rec.ID, s)
		if j := indexOf(p.visibleItems(s), rec.ID); j >= 0 {
			p.items.Select(j)
			p.listsFocus = false
		}
	}
	p.settle(s)
}

func (p *Page) isListsFocused(lists []domain.Record) bool {
	return !p.modal && (len(lists) == 0 || p.listsFocus)
}

// records are those of a noun that the page is about. The search, the tag and the project are
// filters of the page below the modal, so the modal shows its checklist whatever they say.
func (p *Page) records(kind string, s page.Snapshot) iter.Seq[domain.Record] {
	if p.modal {
		return slices.Values(s.Find(kind, ""))
	}
	return s.Records(kind)
}

// search is the text that filters the page. The modal has none, see records.
func (p *Page) search(s page.Snapshot) string {
	if p.modal {
		return ""
	}
	return strings.TrimSpace(s.Search())
}

func (p *Page) visibleLists(s page.Snapshot) []domain.Record {
	all := slices.SortedStableFunc(p.records("checklist", s), byOrder)
	if p.search(s) == "" {
		return all
	}
	listMatchesItem := make(map[string]bool)
	for it := range p.records("checklist_item", s) {
		if itemMatchesSearch(it, s) {
			listMatchesItem[strings.TrimSpace(it.StringProp("checklistId"))] = true
		}
	}
	return slices.DeleteFunc(all, func(cl domain.Record) bool {
		// What is being typed or made stays, whatever it says so far.
		typed := p.editing != editNone && cl.ID == p.selectedListID
		return !typed && !listMatchesItem[cl.ID] && !listMatchesSearch(cl, s)
	})
}

func listMatchesSearch(cl domain.Record, s page.Snapshot) bool {
	return searchbox.Shared(s, ChecklistTitle(cl), append([]string{cl.StringProp("description")}, ParseStates(cl)...)...)
}

func itemMatchesSearch(it domain.Record, s page.Snapshot) bool {
	return searchbox.Shared(s, ItemTitle(it), it.StringProp("state"))
}

func (p *Page) activeList(lists []domain.Record) (domain.Record, bool) {
	if i := indexOf(lists, p.selectedListID); i >= 0 {
		return lists[i], true
	}
	if len(lists) == 0 {
		return domain.Record{}, false
	}
	return lists[max(0, min(p.lists.At(), len(lists)-1))], true
}

func indexOf(records []domain.Record, id string) int {
	return slices.IndexFunc(records, func(r domain.Record) bool { return id != "" && r.ID == id })
}

// itemAtCursor is the item under the cursor, or an empty record when there is none.
func (p *Page) itemAtCursor(items []domain.Record) domain.Record {
	if len(items) == 0 {
		return domain.Record{}
	}
	return items[p.items.At()]
}

// visibleItems are the items of the active list that no fold hides, in the order of the page.
func (p *Page) visibleItems(s page.Snapshot) []domain.Record {
	p.items.Refresh(s)
	var out []domain.Record
	for _, line := range p.items.Listed() {
		out = append(out, p.items.Record(line))
	}
	return out
}

// allItemsFor returns the complete checklist in depth-first tree order, whatever the search
// or the folds hide.
func (p *Page) allItemsFor(active domain.Record, s page.Snapshot) []domain.Record {
	if active.ID == "" {
		return nil
	}
	var raw []domain.Record
	for it := range p.records("checklist_item", s) {
		if strings.TrimSpace(it.StringProp("checklistId")) == active.ID {
			raw = append(raw, it)
		}
	}
	return orderItemTree(raw)
}

// baseItemsFor returns the items of active in depth-first tree order, applying search
// filtering with insert-mode immunity so an edited/created item and its ancestors stay visible.
func (p *Page) baseItemsFor(active domain.Record, s page.Snapshot) []domain.Record {
	if active.ID == "" {
		return nil
	}
	ordered := p.allItemsFor(active, s)
	q := p.search(s)
	if q == "" || listMatchesSearch(active, s) {
		return ordered
	}
	if p.editing == editItemText && p.editID != "" {
		matcher := domain.CompileFilterMode(s.FilterMode("*"), q)
		return domain.FilterRecordsWithImmunity(ordered, matcher, "title", "parentId", domain.FilterImmunity{Editing: true, ActiveID: p.editID})
	}
	return slices.DeleteFunc(ordered, func(it domain.Record) bool { return !itemMatchesSearch(it, s) })
}

func (p *Page) progressFor(listRec domain.Record, s page.Snapshot) (done, total int) {
	if listRec.ID == "" {
		return 0, 0
	}
	var items []domain.Record
	for it := range p.records("checklist_item", s) {
		if strings.TrimSpace(it.StringProp("checklistId")) == listRec.ID {
			items = append(items, it)
		}
	}
	return checklisttree.Progress(items, ParseStates(listRec), s.Flag("ui.checklists_keep_spacers", true))
}

// settle finds the list and the item that are waited for, and scrolls both panels.
func (p *Page) settle(s page.Snapshot) {
	lists := p.visibleLists(s)
	p.lists.Refresh(s)
	if i := indexOf(lists, p.pendingFocusID); i >= 0 {
		p.selectedListID, p.pendingFocusID = p.pendingFocusID, ""
	}
	if i := indexOf(lists, p.selectedListID); i >= 0 {
		p.lists.Select(i)
	} else if len(lists) > 0 {
		p.selectedListID = lists[p.lists.At()].ID
	} else {
		p.selectedListID, p.listsFocus = "", !p.modal
	}
	if p.pendingFocusID != "" && len(lists) > 0 {
		p.expandAncestors(p.pendingFocusID, s)
		if j := indexOf(p.visibleItems(s), p.pendingFocusID); j >= 0 {
			p.items.Select(j)
			p.pendingFocusID = ""
		}
	}
	p.frame.Refresh(s)
	left, onLists := p.frame.Area("lists")
	right, onItems := p.frame.Area("items")
	if !onLists { // a narrow page shows one of them, in the same place
		left = right
	} else if !onItems {
		right = left
	}
	p.lists.Do(page.Settle{W: left.W, H: left.H, Scrolloff: p.scrolloff}, s)
	p.items.Do(page.Settle{W: right.W, H: right.H, Scrolloff: p.scrolloff}, s)
	if len(p.items.Listed()) == 0 {
		p.items.Reset()
	}
}

type keptEdit struct {
	What    editMode `json:"what"`
	ID      string   `json:"id"`
	Created bool     `json:"created,omitempty"`
	Saved   string   `json:"saved,omitempty"`
	Title   bool     `json:"title,omitempty"` // the item has a title of its own, which stays
	Text    string   `json:"text"`
	Caret   int      `json:"caret"`
}

type kept struct {
	OnLists bool      `json:"onLists,omitempty"`
	Folded  []string  `json:"folded,omitempty"`
	List    string    `json:"list,omitempty"`
	Lists   list.Kept `json:"lists"`
	Item    list.Kept `json:"item"`
	Edit    *keptEdit `json:"edit,omitempty"`
}

func (p *Page) Keep(s page.Snapshot) any {
	k := kept{OnLists: p.listsFocus, Folded: p.items.Folded(), List: p.selectedListID, Lists: p.lists.Place(s), Item: p.items.Place(s)}
	k.Item.Top = 0 // the view of the items comes back around the cursor
	if p.editing != editNone {
		k.Edit = &keptEdit{p.editing, p.editID, p.editCreated, p.editSaved, p.keepTitle, p.editBuf.String(), p.editBuf.Cursor()}
	}
	return k
}

func (p *Page) Resume(raw json.RawMessage, s page.Snapshot) {
	var k kept
	if !page.ReadKept(raw, &k) {
		return
	}
	for _, id := range k.Folded {
		p.setCollapsed(id, true)
	}
	p.listsFocus, p.selectedListID = k.OnLists, k.List
	p.lists.Return(k.Lists, s)
	if e := k.Edit; e != nil && e.What > editNone && e.What <= editItemText {
		p.editing, p.editID, p.editCreated, p.editSaved, p.keepTitle = e.What, e.ID, e.Created, e.Saved, e.Title
		p.editBuf.Set(e.Text)
		p.editBuf.SetCursor(e.Caret)
	}
	p.items.Return(k.Item, s) // an open editor has a say in which rows show
}
