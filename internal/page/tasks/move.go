package tasks

import (
	"cmp"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

// Move dispatches a task reorder/move catalog action with visible-sibling context.
func Move(actionID string, count int) page.Intent {
	return page.Command{Name: actionID, N: count}
}

// indentInPlace indents or outdents the focused (or currently edited) task using
// the exact visible row ordering on screen — across All, Today, Scoped, Filtered,
// and Done-partitioned views — so indenting always nests under the immediately
// preceding visible sibling at the same depth/level.
func (p *Page) indentInPlace(outdent bool, s page.Snapshot) []page.Effect {
	var effects []page.Effect
	targetKind, targetID := "task", ""
	if p.b.isEditing() && p.b.editingID() != "" {
		targetKind, targetID = p.b.editRefKind(), p.b.editingID()
		effects = p.b.saveText()
	} else if f := p.Facts(s); f.HasFocused && (f.Focused.Kind == "task" || f.Focused.Kind == "checklist_item") {
		targetKind, targetID = f.Focused.Kind, f.Focused.ID
	}
	if targetID == "" {
		return nil
	}

	fv := p.foldView(s)
	vis := fv.rows()
	curIdx := -1
	for i, r := range vis {
		if r.ID == targetID {
			curIdx = i
			break
		}
	}

	if !outdent {
		prevSibID := ""
		if curIdx > 0 {
			curParent := fv.parent(targetID)
			curInDone := fv.hasDoneDivider() && curIdx >= fv.doneSplitIndex()
			for i := curIdx - 1; i >= 0; i-- {
				if fv.hasDoneDivider() && (i >= fv.doneSplitIndex()) != curInDone {
					break
				}
				if fv.parent(vis[i].ID) == curParent {
					prevSibID = vis[i].ID
					break
				}
			}
		}
		if prevSibID == "" {
			return append(effects, page.Status{Text: "Cannot indent: no previous sibling at this level"})
		}
		if targetKind == "checklist_item" {
			newLevel := len(fv.ancestors(prevSibID)) + 2
			p.b.setPendingFocus(targetID)
			return append(effects, page.Patch{Ref: domain.Ref{Kind: "checklist_item", ID: targetID}, Props: map[string]any{"parentId": prevSibID, "level": newLevel}, Action: "task.indent"})
		}
		runArgs := map[string]any{
			"id":       targetID,
			"parentId": prevSibID,
		}
		p.b.setPendingFocus(targetID)
		return append(effects, page.Run{Action: "task.indent", Args: runArgs})
	}

	if targetKind == "checklist_item" {
		curParent := fv.parent(targetID)
		if curParent == "" {
			return append(effects, page.Status{Text: "Already at top level"})
		}
		newParent := fv.parent(curParent)
		newLevel := len(fv.ancestors(curParent)) + 1
		p.b.setPendingFocus(targetID)
		return append(effects, page.Patch{Ref: domain.Ref{Kind: "checklist_item", ID: targetID}, Props: map[string]any{"parentId": newParent, "level": newLevel}, Action: "task.outdent"})
	}

	runArgs := map[string]any{"id": targetID}
	if curIdx >= 0 {
		curParent := fv.parent(targetID)
		curInDone := fv.hasDoneDivider() && curIdx >= fv.doneSplitIndex()
		afterSibs := []string{}
		for i := curIdx + 1; i < len(vis); i++ {
			if fv.hasDoneDivider() && (i >= fv.doneSplitIndex()) != curInDone {
				break
			}
			rowID := vis[i].ID
			if curParent != "" && rowID != curParent && !hasAncestorInFold(fv, rowID, curParent) {
				break
			}
			if fv.parent(rowID) == curParent {
				afterSibs = append(afterSibs, rowID)
			}
		}
		runArgs["afterSiblingIds"] = afterSibs
	}
	if !p.modal && p.todayOnly && p.activeTodayView(s) == domain.TodayViewAssigned {
		runArgs["todayDate"] = cmp.Or(p.todayDate, todayISO(s))
	}
	if sc, ok := page.ActiveScope(s); ok && !sc.IsEmpty() {
		runArgs["scopeId"] = sc.ID
	}
	p.b.setPendingFocus(targetID)
	return append(effects, page.Run{Action: "task.outdent", Args: runArgs})
}

func hasAncestorInFold(fv taskFoldView, id, anc string) bool {
	for _, a := range fv.ancestors(id) {
		if a == anc {
			return true
		}
	}
	return false
}

// moveTaskAction executes task.move_up / task.move_down / task.move_top /
// task.move_bottom / task.move_done with visible-sibling awareness so shoving
// in Today, Scoped, or Filtered views always steps cleanly over visible rows.
func (p *Page) moveTaskAction(actionID string, count int, s page.Snapshot) []page.Effect {
	var effects []page.Effect
	targetID := ""
	if p.b.isEditing() && p.b.editingID() != "" {
		targetID = p.b.editingID()
		effects = p.b.saveText()
	} else if f := p.Facts(s); f.HasFocused && f.Focused.Kind == "task" {
		targetID = f.Focused.ID
	}
	if targetID == "" {
		return nil
	}

	runArgs := map[string]any{"id": targetID}
	if actionID == "task.move_up" || actionID == "task.move_down" {
		steps := max(1, count)
		fv := p.foldView(s)
		vis := fv.rows()
		curIdx := -1
		for i, r := range vis {
			if r.ID == targetID {
				curIdx = i
				break
			}
		}
		if curIdx >= 0 {
			curParent := fv.parent(targetID)
			curInDone := fv.hasDoneDivider() && curIdx >= fv.doneSplitIndex()
			var sibs []domain.Record
			posInSibs := -1
			for i, r := range vis {
				if fv.hasDoneDivider() && (i >= fv.doneSplitIndex()) != curInDone {
					continue
				}
				if fv.parent(r.ID) == curParent {
					if r.ID == targetID {
						posInSibs = len(sibs)
					}
					sibs = append(sibs, r)
				}
			}
			if posInSibs >= 0 {
				delta := 1
				if actionID == "task.move_up" {
					delta = -1
				}
				nextPos := clamp(posInSibs+delta*steps, len(sibs))
				if nextPos == posInSibs {
					msg := "Already at top of list"
					if delta > 0 {
						msg = "Already at bottom of list"
					}
					return append(effects, page.Status{Text: msg})
				}
				if delta < 0 {
					runArgs["beforeId"] = sibs[nextPos].ID
				} else {
					runArgs["afterId"] = sibs[nextPos].ID
				}
			}
		}
		runArgs["count"] = steps
	}

	if actionID != "task.move_done" {
		p.b.setPendingFocus(targetID)
	}
	return append(effects, page.Run{Action: actionID, Args: runArgs})
}
