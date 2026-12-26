package checklists

import (
	"cmp"
	"slices"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
)

func (p *Page) applyEdit(op string, _ page.Snapshot) []page.Effect {
	if p.editing == editNone {
		return nil
	}
	p.editBuf.ApplyReadline(op)
	return nil
}

func (p *Page) startListRename(rec domain.Record, trigger string, created bool) []page.Effect {
	curTitle := strings.TrimSpace(rec.StringProp("title"))
	p.editing = editListTitle
	p.editID = rec.ID
	p.editCreated = created
	p.editSaved = curTitle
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

func (p *Page) insertItem(active domain.Record, items []domain.Record, above bool) []page.Effect {
	states := ParseStates(active)
	firstState := states[0]
	parentID := ""
	anchorID := ""
	level := 1
	if len(items) > 0 {
		cur := items[p.itemCursor.At(len(items))]
		parentID = strings.TrimSpace(cur.StringProp("parentId"))
		anchorID = cur.ID
		level = max(1, cur.IntProp("level"))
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

func (p *Page) startItemEdit(rec domain.Record, trigger string, created bool) []page.Effect {
	text := rec.TaskBody()
	if created {
		text = ""
	}
	p.editing = editItemText
	p.editID = rec.ID
	p.editCreated = created
	p.editSaved = text
	p.editBuf.Set(text)
	if trigger == "i" {
		p.editBuf.SetCursor(0)
	}
	p.listsFocus = false
	return []page.Effect{page.Mode{Insert: true}}
}

func (p *Page) commitItemEdit(items []domain.Record, trimEmpty bool) []page.Effect {
	if p.editing != editItemText {
		return nil
	}
	text := p.editBuf.String()
	id := p.editID
	saved := p.editSaved
	wasCreated := p.editCreated
	p.clearEdit()

	effects := []page.Effect{page.Mode{Insert: false}}
	if trimEmpty && wasCreated && strings.TrimSpace(text) == "" && id != "" {
		if idx := slices.IndexFunc(items, func(r domain.Record) bool { return r.ID == id }); idx > 0 {
			p.itemCursor.Select(idx-1, len(items))
		}
		return append(effects, page.Delete{Ref: domain.Ref{Kind: "checklist_item", ID: id}})
	}
	if id != "" && text != saved {
		patch := map[string]any{"title": text, "body": ""}
		if domain.IsLongTaskTitle(text) {
			patch = map[string]any{"title": domain.CompactTaskTitle(text), "body": text}
		}
		effects = append(effects, page.Patch{
			Ref:    domain.Ref{Kind: "checklist_item", ID: id},
			Props:  patch,
			Status: true,
		})
	}
	return effects
}

func (p *Page) commitCurrentEdit(lists, items []domain.Record, enterPressed bool) []page.Effect {
	switch p.editing {
	case editListTitle:
		return p.commitListTitle(enterPressed)
	case editListStates:
		active, _ := p.activeList(lists)
		return p.commitStatesEdit(active)
	case editItemText:
		return p.commitItemEdit(items, true)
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
		p.settle(s)
		return p.startListRename(rec, "A", true)

	case "checklist_item":
		cid := strings.TrimSpace(rec.StringProp("checklistId"))
		if cid != "" {
			p.selectedListID = cid
		}
		active, hasList := p.activeList(lists)
		if hasList {
			items := p.itemsFor(active, s)
			if i := slices.IndexFunc(items, func(r domain.Record) bool { return r.ID == rec.ID }); i >= 0 {
				p.itemCursor.Select(i, len(items))
			} else {
				p.pendingFocusID = rec.ID
			}
		}
		p.listsFocus = false
		p.settle(s)
		return p.startItemEdit(rec, "A", true)
	}
	return nil
}

func (p *Page) indentItem(items []domain.Record) []page.Effect {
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
	byID := make(map[string]domain.Record, len(items))
	for _, it := range items {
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
	newLevel := min(8, itemDepth(newParent, byID)+1)
	return []page.Effect{
		page.Patch{
			Ref:    cur.Ref(),
			Props:  map[string]any{"parentId": newParent.ID, "level": newLevel},
			Status: true,
		},
	}
}

func (p *Page) outdentItem(items []domain.Record) []page.Effect {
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
	byID := make(map[string]domain.Record, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	grandParent := ""
	newLevel := 1
	if parent, ok := byID[pid]; ok {
		grandParent = strings.TrimSpace(parent.StringProp("parentId"))
		newLevel = max(1, itemDepth(parent, byID))
	}
	return []page.Effect{
		page.Patch{
			Ref:    cur.Ref(),
			Props:  map[string]any{"parentId": grandParent, "level": newLevel},
			Status: true,
		},
	}
}

func (p *Page) clearEdit() {
	p.editing = editNone
	p.editID = ""
	p.editCreated = false
	p.editSaved = ""
	p.editBuf.Clear()
}
