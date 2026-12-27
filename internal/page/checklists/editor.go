package checklists

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/textedit"
)

func (p *Page) applyEdit(op string, s page.Snapshot) []page.Effect {
	if p.editing == editNone {
		return nil
	}
	if p.editing == editItemText {
		if op == "previous" || op == "next" {
			return nil
		}
		if op == "backspace" && p.editBuf.Len() == 0 {
			lists := p.visibleLists(s)
			active, hasList := p.activeList(lists)
			if hasList {
				return p.mergeBlankItem(active, p.itemsFor(active, s), s)
			}
			return nil
		}
	}
	p.configureEditWrap(s)
	p.editBuf.ApplyReadline(op)
	return nil
}

// configureEditWrap gives the buffer the width at which the edited text is drawn, so that
// line operations follow the visible lines. Checklist titles and states do not wrap.
func (p *Page) configureEditWrap(s page.Snapshot) {
	p.editBuf.SetWrapMode(textedit.WrapCells)
	p.editBuf.SetWrapWidth(p.editTextWidth(s))
	p.editBuf.SetVisualLines(readlineVisualLines(s))
}

// editTextWidth is the text width of the edited item's row, or 0 when nothing wraps.
func (p *Page) editTextWidth(s page.Snapshot) int {
	if p.editing != editItemText {
		return 0
	}
	active, hasList := p.activeList(p.visibleLists(s))
	r := p.itemsListRect(s)
	if !hasList || r.W <= 0 {
		return 0
	}
	fv := p.foldViewFor(active, p.baseItemsFor(active, s), s)
	it, ok := itemByID(fv.rows(), p.editID)
	if !ok {
		return 0
	}
	lay, end := itemRowGeometry(r, it, fv, isOutlineLayout(s), checklistsFoldingEnabled(s))
	return max(1, end-lay.textX)
}

// anchorItem puts the cursor on item id in the rows that show now. gone is an item that is
// about to be deleted and no longer counts as a row, or "".
func (p *Page) anchorItem(id, gone string, s page.Snapshot) {
	active, hasList := p.activeList(p.visibleLists(s))
	if !hasList || id == "" {
		return
	}
	items := slices.DeleteFunc(slices.Clone(p.itemsFor(active, s)), func(r domain.Record) bool { return r.ID == gone })
	if i := slices.IndexFunc(items, func(r domain.Record) bool { return r.ID == id }); i >= 0 {
		p.itemCursor.Select(i, len(items))
	}
}

func (p *Page) startListRename(rec domain.Record, trigger string, created bool) []page.Effect {
	curTitle := strings.TrimSpace(rec.StringProp("title"))
	p.editing = editListTitle
	p.editID = rec.ID
	p.editCreated = created
	p.editSaved = curTitle
	p.keepTitle = false
	p.editBuf.Set(curTitle)
	if trigger == "i" {
		p.editBuf.SetCursor(0)
	}
	p.listsFocus = true
	return []page.Effect{page.Mode{Insert: true}}
}

func (p *Page) commitListTitle(enterPressed bool) []page.Effect {
	if p.editing != editListTitle {
		return nil
	}
	title := strings.TrimSpace(p.editBuf.String())
	id := p.editID
	saved := p.editSaved
	wasCreated := p.editCreated
	p.clearEdit()

	effects := []page.Effect{page.Mode{Insert: false}}
	if id != "" && title != saved {
		effects = append(effects, page.Patch{
			Ref:    domain.Ref{Kind: "checklist", ID: id},
			Props:  map[string]any{"title": title},
			Status: true,
		})
	}
	if enterPressed && wasCreated {
		p.listsFocus = false
	}
	label := cmp.Or(title, untitledChecklistLabel)
	return append(effects, page.Status{Text: "Checklist: " + label})
}

func (p *Page) startStatesEdit(rec domain.Record) []page.Effect {
	formatted := FormatStatesInput(ParseStates(rec))
	p.editing = editListStates
	p.editID = rec.ID
	p.editCreated = false
	p.editSaved = formatted
	p.keepTitle = false
	p.editBuf.Set(formatted)
	return []page.Effect{
		page.Mode{Insert: true},
		page.Status{Text: "Edit states (comma-separated, e.g. todo, doing, blocked, done) · enter save · esc cancel"},
	}
}

func (p *Page) commitStatesEdit(active domain.Record) []page.Effect {
	if p.editing != editListStates {
		return nil
	}
	id := cmp.Or(p.editID, active.ID)
	parsed := ParseStatesInput(p.editBuf.String())
	p.clearEdit()
	effects := []page.Effect{page.Mode{Insert: false}}
	if id == "" || len(parsed) == 0 {
		return append(effects, page.Status{Text: "States unchanged (enter at least one state name)", IsErr: true})
	}
	return append(effects,
		page.Patch{
			Ref:    domain.Ref{Kind: "checklist", ID: id},
			Props:  map[string]any{"states": parsed},
			Status: true,
		},
		page.Status{Text: "States updated: " + strings.Join(parsed, " → ")},
	)
}

// insertItem creates an item beside anchor, or the first item when anchor is empty.
func (p *Page) insertItem(active, anchor domain.Record, above bool) []page.Effect {
	states := ParseStates(active)
	firstState := states[0]
	parentID := ""
	anchorID := ""
	level := 1
	if anchor.ID != "" {
		parentID = strings.TrimSpace(anchor.StringProp("parentId"))
		anchorID = anchor.ID
		level = max(1, anchor.IntProp("level"))
	}
	p.pendingKind = "checklist_item"
	p.pendingAbove = above
	p.listsFocus = false
	return []page.Effect{page.Create{
		Kind: "checklist_item",
		Props: map[string]any{
			"title":       "",
			"body":        "",
			"checklistId": active.ID,
			"parentId":    parentID,
			"level":       level,
			"state":       firstState,
		},
		AnchorID:  anchorID,
		Above:     above,
		GroupProp: "checklistId",
		ParentID:  parentID,
	}}
}

func (p *Page) openItemEditor(rec domain.Record, created bool) {
	title, body := rec.StringProp("title"), rec.StringProp("body")
	text := rec.TaskBody()
	if created {
		text = ""
	}
	p.editing = editItemText
	p.editID = rec.ID
	p.editCreated = created
	p.editSaved = text
	p.keepTitle = !created && strings.TrimSpace(title) != "" && strings.TrimSpace(body) != "" && title != domain.CompactTaskTitle(body)
	p.editBuf.Set(text)
	p.listsFocus = false
}

func (p *Page) startItemEdit(rec domain.Record, trigger string, created bool, s page.Snapshot) []page.Effect {
	p.openItemEditor(rec, created)
	p.anchorItem(rec.ID, "", s) // while searching, the editor also shows the ancestors
	if trigger == "i" {
		p.editBuf.SetCursor(0)
	}
	return []page.Effect{page.Mode{Insert: true}}
}

func (p *Page) saveItemEditText() []page.Effect {
	if p.editing != editItemText || p.editID == "" {
		return nil
	}
	text := p.editBuf.String()
	if text == p.editSaved {
		return nil
	}
	p.editSaved = text
	p.keepTitle = p.keepTitle && strings.TrimSpace(text) != ""
	var patch map[string]any
	switch {
	case p.keepTitle:
		patch = map[string]any{"body": text}
	case domain.IsLongTaskTitle(text):
		patch = map[string]any{"title": domain.CompactTaskTitle(text), "body": text}
	default:
		patch = map[string]any{"title": text, "body": ""}
	}
	return []page.Effect{page.Patch{
		Ref:    domain.Ref{Kind: "checklist_item", ID: p.editID},
		Props:  patch,
		Status: true,
	}}
}

func (p *Page) commitItemEdit(items []domain.Record, trimEmpty bool, s page.Snapshot) []page.Effect {
	if p.editing != editItemText {
		return nil
	}
	text := p.editBuf.String()
	id := p.editID
	wasCreated := p.editCreated
	wasAbove := p.pendingAbove

	effects := []page.Effect{page.Mode{Insert: false}}
	if trimEmpty && wasCreated && strings.TrimSpace(text) == "" && id != "" {
		neighbor := ""
		if idx := slices.IndexFunc(items, func(r domain.Record) bool { return r.ID == id }); idx >= 0 {
			if wasAbove && idx < len(items)-1 {
				neighbor = items[idx+1].ID
			} else if idx > 0 {
				neighbor = items[idx-1].ID
			} else {
				p.itemCursor.Select(0, len(items))
			}
		}
		p.clearEdit()
		p.anchorItem(neighbor, id, s)
		return append(effects, page.Delete{Ref: domain.Ref{Kind: "checklist_item", ID: id}})
	}
	effects = append(effects, p.saveItemEditText()...)
	p.clearEdit()
	p.anchorItem(id, "", s)
	return effects
}

// mergeBlankItem mirrors Tasks board.mergeBlank: pressing backspace on an empty
// item in insert mode removes it and continues editing at the end of the previous item.
// An item with nested items stays, also when a fold or the search hides them.
func (p *Page) mergeBlankItem(active domain.Record, items []domain.Record, s page.Snapshot) []page.Effect {
	if p.editing != editItemText || p.editBuf.Len() != 0 {
		return nil
	}
	idx := p.itemCursor.At(len(items))
	if p.editID != "" {
		if found := slices.IndexFunc(items, func(r domain.Record) bool { return r.ID == p.editID }); found >= 0 {
			idx = found
		}
	}
	if idx <= 0 || idx >= len(items) {
		return nil
	}
	delID := p.editID
	nested := 0
	for _, it := range p.allItemsFor(active, s) {
		if delID != "" && it.ID != delID && strings.TrimSpace(it.StringProp("parentId")) == delID {
			nested++
		}
	}
	if nested > 0 {
		return []page.Effect{page.Status{Text: fmt.Sprintf("Kept this item: it has %d nested %s", nested, subitemWord(nested))}}
	}
	prev := items[idx-1]
	p.itemCursor.Select(idx-1, len(items))
	p.openItemEditor(prev, false)
	p.anchorItem(prev.ID, delID, s)
	var effects []page.Effect
	if delID != "" {
		effects = append(effects, page.Delete{Ref: domain.Ref{Kind: "checklist_item", ID: delID}})
	}
	return append(effects, page.Mode{Insert: true})
}

func (p *Page) commitCurrentEdit(lists, items []domain.Record, enterPressed bool, s page.Snapshot) []page.Effect {
	switch p.editing {
	case editListTitle:
		return p.commitListTitle(enterPressed)
	case editListStates:
		active, _ := p.activeList(lists)
		return p.commitStatesEdit(active)
	case editItemText:
		return p.commitItemEdit(items, true, s)
	default:
		return nil
	}
}

func (p *Page) onCreated(rec domain.Record, s page.Snapshot) []page.Effect {
	lists := p.visibleLists(s)
	switch rec.Kind {
	case "checklist":
		p.selectedListID = rec.ID
		if i := slices.IndexFunc(lists, func(r domain.Record) bool { return r.ID == rec.ID }); i >= 0 {
			p.listCursor.Select(i, len(lists))
		} else {
			p.pendingFocusID = rec.ID
		}
		p.itemCursor.Reset()
		p.oScroll.reset()
		p.settle(s)
		return p.startListRename(rec, "A", true)

	case "checklist_item":
		cid := strings.TrimSpace(rec.StringProp("checklistId"))
		if cid != "" {
			p.selectedListID = cid
		}
		active, hasList := p.activeList(lists)
		if hasList {
			base := p.baseItemsFor(active, s)
			p.expandAncestors(rec.ID, base)
			items := p.foldViewFor(active, base, s).rows()
			if i := slices.IndexFunc(items, func(r domain.Record) bool { return r.ID == rec.ID }); i >= 0 {
				p.itemCursor.Select(i, len(items))
			} else {
				p.pendingFocusID = rec.ID
			}
		}
		p.listsFocus = false
		p.settle(s)
		return p.startItemEdit(rec, "A", true, s)
	}
	return nil
}

// descendantLevelPatches recursively computes level updates for all descendants of rootID
// when rootID moves to rootLevel, keeping subtree nesting depth consistent with Tasks tree.
func descendantLevelPatches(base []domain.Record, rootID string, rootLevel int) []page.Effect {
	children := make(map[string][]domain.Record)
	for _, it := range base {
		if pid := strings.TrimSpace(it.StringProp("parentId")); pid != "" && pid != it.ID {
			children[pid] = append(children[pid], it)
		}
	}
	var out []page.Effect
	seen := map[string]bool{rootID: true}
	var walk func(pid string, parentLevel int)
	walk = func(pid string, parentLevel int) {
		for _, ch := range children[pid] {
			if seen[ch.ID] {
				continue
			}
			seen[ch.ID] = true
			lvl := min(8, parentLevel+1)
			if ch.IntProp("level") != lvl {
				out = append(out, page.Patch{
					Ref:   ch.Ref(),
					Props: map[string]any{"level": lvl},
				})
			}
			walk(ch.ID, lvl)
		}
	}
	walk(rootID, rootLevel)
	return out
}

// indentItem nests the item under its previous visible sibling. all is the complete
// checklist, so that ancestors and descendants hidden by the search count too.
func (p *Page) indentItem(all, items []domain.Record) []page.Effect {
	idx := p.itemCursor.At(len(items))
	if p.editing == editItemText && p.editID != "" {
		if found := slices.IndexFunc(items, func(r domain.Record) bool { return r.ID == p.editID }); found >= 0 {
			idx = found
		}
	}
	if idx <= 0 || idx >= len(items) {
		return nil
	}
	cur := items[idx]
	curParent := strings.TrimSpace(cur.StringProp("parentId"))
	byID := make(map[string]domain.Record, len(all))
	for _, it := range all {
		byID[it.ID] = it
	}
	// Find the nearest preceding sibling sharing curParent so indenting nests cleanly.
	var newParent domain.Record
	found := false
	for i := idx - 1; i >= 0; i-- {
		if strings.TrimSpace(items[i].StringProp("parentId")) == curParent {
			newParent = items[i]
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	// Auto-expand the new parent so the indented item never vanishes into a collapsed branch.
	p.setCollapsed(newParent.ID, false)
	p.pendingFocusID = cur.ID

	newLevel := min(8, itemDepth(newParent, byID)+1)
	effects := p.saveItemEditText()
	effects = append(effects, page.Patch{
		Ref:    cur.Ref(),
		Props:  map[string]any{"parentId": newParent.ID, "level": newLevel},
		Status: true,
	})
	effects = append(effects, descendantLevelPatches(all, cur.ID, newLevel)...)
	return effects
}

// outdentItem moves the item one level up. all is the complete checklist, as in indentItem.
func (p *Page) outdentItem(all, items []domain.Record) []page.Effect {
	idx := p.itemCursor.At(len(items))
	if p.editing == editItemText && p.editID != "" {
		if found := slices.IndexFunc(items, func(r domain.Record) bool { return r.ID == p.editID }); found >= 0 {
			idx = found
		}
	}
	if idx < 0 || idx >= len(items) {
		return nil
	}
	cur := items[idx]
	pid := strings.TrimSpace(cur.StringProp("parentId"))
	if pid == "" {
		return nil
	}
	byID := make(map[string]domain.Record, len(all))
	for _, it := range all {
		byID[it.ID] = it
	}
	grandParent := ""
	newLevel := 1
	if parent, ok := byID[pid]; ok {
		grandParent = strings.TrimSpace(parent.StringProp("parentId"))
		newLevel = max(1, itemDepth(parent, byID))
	}
	if grandParent != "" {
		p.setCollapsed(grandParent, false)
	}
	p.pendingFocusID = cur.ID

	effects := p.saveItemEditText()
	effects = append(effects, page.Patch{
		Ref:    cur.Ref(),
		Props:  map[string]any{"parentId": grandParent, "level": newLevel},
		Status: true,
	})
	effects = append(effects, descendantLevelPatches(all, cur.ID, newLevel)...)
	return effects
}

func (p *Page) clearEdit() {
	p.editing = editNone
	p.editID = ""
	p.editCreated = false
	p.editSaved = ""
	p.keepTitle = false
	p.editBuf.Clear()
}
