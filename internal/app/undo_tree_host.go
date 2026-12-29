package app

import (
	"context"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page/picker"
)

const pageUndoTree pageID = "undo_tree"

func (u *uiState) undoTreeInNavigation() bool {
	return u.settingBool(domain.UndoTreePageSetting, true)
}

func (a *App) openUndoTree() dispatch.Result {
	if !a.ui.undoTreeInNavigation() {
		return dispatch.Result{Message: "Undo tree page is off (" + domain.UndoTreePageSetting + ")"}
	}
	a.switchPage(pageUndoTree)
	return dispatch.Result{Message: "Page -> Undo tree"}
}

func (a *App) undoTreeSnapshot() domain.UndoTreeSnapshot {
	if a.store == nil {
		return domain.UndoTreeSnapshot{}
	}
	return a.ui.cachedUndoTree(a.store.Epoch(), func() domain.UndoTreeSnapshot {
		tree, err := a.store.UndoTree(context.Background(), 200)
		if err != nil {
			return domain.UndoTreeSnapshot{}
		}
		return tree
	})
}

func (u *uiState) undoTreePickerItems() []picker.Item {
	if !u.undoTreeInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID:     "page:" + string(pageUndoTree),
		Label:  "⎇ Undo tree (Branching Undo & Redo Graph)",
		Badge:  "page",
		Detail: "Compare-style branching undo/redo timeline with Walk Here (LCA) and single-node undo/redo",
		Color:  "violet",
	}}
}
