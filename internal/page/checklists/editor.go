package checklists

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/o-edit/textedit"
)

func (p *Page) applyEdit(op string, s page.Snapshot) []page.Effect {
	if p.editing == editNone {
		return nil
	}
	if p.editing == editItemText {
		if op == "previous" || op == "next" {
			return nil
		}
		if op == "backspace" && p.editBuf.Cursor() == 0 {
			lists := p.visibleLists(s)
			active, hasList := p.activeList(lists)
			if hasList {
				return p.mergeItemAbove(active, p.visibleItems(s), s)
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
	p.editBuf.SetVisualLines(s.Flag("ui.readline_visual_lines", true))
}

// editTextWidth is the text width of the edited item's row, or 0 when nothing wraps.
func (p *Page) editTextWidth(s page.Snapshot) int {
	if p.editing != editItemText {
		return 0
	}
	l, rows := p.tree(s)
	at := rowOf(rows, p.editID)
	if at < 0 || l.width <= 0 {
		return 0
	}
	return rows[at].editW
}

// anchorItem puts the cursor on item id in the rows that show now. gone is an item that is
// about to be deleted and no longer counts as a row, or "".
func (p *Page) anchorItem(id, gone string, s page.Snapshot) {
	items := slices.DeleteFunc(p.visibleItems(s), func(r domain.Record) bool { return r.ID == gone })
	if i := indexOf(items, id); i >= 0 {
		p.items.Select(i)
	}
}

func (p *Page) startListRename(rec domain.Record, trigger string, created bool) []page.Effect {
	curTitle := strings.TrimSpace(rec.StringProp("title"))
	p.editing, p.editID, p.editSaved = editListTitle, rec.ID, curTitle
	p.editCreated, p.keepTitle = created, false
	p.editBuf.Set(curTitle)
	if trigger == "i" {
		p.editBuf.SetCursor(0)
	}
	p.listsFocus = !p.modal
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
	p.editing, p.editID, p.editSaved = editListStates, rec.ID, formatted
	p.editCreated, p.keepTitle = false, false
	p.editBuf.Set(formatted)
	return []page.Effect{
		page.Mode{Insert: true},
		page.Status{Text: page.JoinHints(
			"Edit states (comma-separated, e.g. todo, doing, blocked, done)",
			page.Hint("save", "enter"),
			page.Hint("cancel", "esc"),
		)},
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
	p.pendingAbove, p.listsFocus = above, false
	parent := parentID(anchor)
	return []page.Effect{page.Create{
		Kind: "checklist_item",
		Props: map[string]any{
			"title": "", "body": "", "checklistId": active.ID, "parentId": parent, "level": max(1, anchor.IntProp("level")), "state": ParseStates(active)[0],
		},
		AnchorID: anchor.ID, Above: above, GroupProp: "checklistId", ParentID: parent,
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
		if idx := indexOf(items, id); idx >= 0 {
			if wasAbove && idx < len(items)-1 {
				neighbor = items[idx+1].ID
			} else if idx > 0 {
				neighbor = items[idx-1].ID
			} else {
				p.items.Select(0)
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

// editedRow is the row of the item that is edited, or else the one with the cursor.
func (p *Page) editedRow(items []domain.Record) int {
	if i := indexOf(items, p.editID); i >= 0 && p.editing == editItemText {
		return i
	}
	return p.items.At()
}

// mergeItemAbove mirrors Tasks board.mergeIntoAbove: pressing backspace at caret 0
// appends the current item's text onto the previous item, deletes the merged item,
// and moves focus/caret to the exact join point.
// An item with nested items stays, also when a fold or the search hides them.
func (p *Page) mergeItemAbove(active domain.Record, items []domain.Record, s page.Snapshot) []page.Effect {
	if p.editing != editItemText || p.editBuf.Cursor() != 0 {
		return nil
	}
	idx := p.editedRow(items)
	if idx <= 0 || idx >= len(items) {
		return nil
	}
	delID := p.editID
	nested := 0
	for _, it := range p.allItemsFor(active, s) {
		if delID != "" && it.ID != delID && parentID(it) == delID {
			nested++
		}
	}
	if nested > 0 {
		return []page.Effect{page.Status{Text: fmt.Sprintf("Kept this item: it has %d nested %s", nested, subitemWord(nested))}}
	}
	movedText := p.editBuf.String()
	prev := items[idx-1]
	prevText := prev.TaskBody()
	joinCaret := len([]rune(prevText))

	p.items.Select(idx - 1)
	p.openItemEditor(prev, false)
	var effects []page.Effect
	if movedText != "" {
		p.editBuf.Set(prevText + movedText)
		p.editBuf.SetCursor(joinCaret)
		effects = append(effects, p.saveItemEditText()...)
	} else {
		p.editBuf.SetCursor(joinCaret)
	}
	p.anchorItem(prev.ID, delID, s)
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
		if i := indexOf(lists, rec.ID); i >= 0 {
			p.lists.Refresh(s)
			p.lists.Select(i)
		} else {
			p.pendingFocusID = rec.ID
		}
		p.selectedListID = rec.ID
		p.items.Reset()
		p.settle(s)
		return p.startListRename(rec, "A", true)

	case "checklist_item":
		if cid := strings.TrimSpace(rec.StringProp("checklistId")); cid != "" {
			p.selectedListID = cid
		}
		p.expandAncestors(rec.ID, s)
		if i := indexOf(p.visibleItems(s), rec.ID); i >= 0 {
			p.items.Select(i)
		} else if len(lists) > 0 {
			p.pendingFocusID = rec.ID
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
	children := childrenOf(base)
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

// nest saves the text and puts an item with all below it into another one.
func (p *Page) nest(it domain.Record, parent string, level int, all []domain.Record) []page.Effect {
	effects := append(p.saveItemEditText(), page.Patch{Ref: it.Ref(), Props: map[string]any{"parentId": parent, "level": level}, Status: true})
	return append(effects, descendantLevelPatches(all, it.ID, level)...)
}

// indentItem nests the item under its previous visible sibling. all is the complete
// checklist, so that ancestors and descendants hidden by the search count too.
func (p *Page) indentItem(all, items []domain.Record) []page.Effect {
	idx := p.editedRow(items)
	if idx <= 0 || idx >= len(items) {
		return nil
	}
	cur := items[idx]
	curParent := parentID(cur)
	byID := recordsByID(all)
	// Find the nearest preceding sibling sharing curParent so indenting nests cleanly.
	i := idx - 1
	for i >= 0 && parentID(items[i]) != curParent {
		i--
	}
	if i < 0 {
		return nil
	}
	newParent := items[i]
	// Auto-expand the new parent so the indented item never vanishes into a collapsed branch.
	p.setCollapsed(newParent.ID, false)
	p.pendingFocusID = cur.ID

	newLevel := min(8, itemDepth(newParent, byID)+1)
	return p.nest(cur, newParent.ID, newLevel, all)
}

// outdentItem moves the item one level up. all is the complete checklist, as in indentItem.
func (p *Page) outdentItem(all, items []domain.Record) []page.Effect {
	idx := p.editedRow(items)
	if idx < 0 || idx >= len(items) {
		return nil
	}
	cur := items[idx]
	pid := parentID(cur)
	if pid == "" {
		return nil
	}
	byID := recordsByID(all)
	grandParent := ""
	newLevel := 1
	if parent, ok := byID[pid]; ok {
		grandParent = parentID(parent)
		newLevel = max(1, itemDepth(parent, byID))
	}
	if grandParent != "" {
		p.setCollapsed(grandParent, false)
	}
	p.pendingFocusID = cur.ID

	return p.nest(cur, grandParent, newLevel, all)
}

func (p *Page) clearEdit() {
	p.editing, p.editID, p.editSaved = editNone, "", ""
	p.editCreated, p.keepTitle = false, false
	p.editBuf.Clear()
}
