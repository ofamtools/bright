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
	st := a.store
	return a.ui.lists().cachedUndoTree(st.Epoch(), func(result chan<- *domain.UndoTreeSnapshot) {
		a.inBackground(func(ctx context.Context) {
			tree, err := st.UndoTree(ctx, 200)
			if err != nil {
				result <- nil
				return
			}
			result <- &tree
		})
	})
}

// Only the UI loop touches the cache. One buffered reply lets the worker finish
// even after leaving the page. If writes arrive during a load, display its
// result while requesting the newest epoch. A failed read retains the last
// snapshot and waits for another epoch instead of spinning on redraw.
func (c *dataCache) cachedUndoTree(epoch int64, start func(chan<- *domain.UndoTreeSnapshot)) domain.UndoTreeSnapshot {
	select {
	case tree := <-c.undoTreePending:
		c.undoTreePending = nil
		c.undoTreeLoaded = true
		if tree != nil {
			c.undoTree = *tree
		}
	default:
	}
	if c.undoTreePending == nil && (!c.undoTreeRequested || c.undoTreeEpoch != epoch) {
		c.undoTreeRequested = true
		result := make(chan *domain.UndoTreeSnapshot, 1)
		c.undoTreePending, c.undoTreeEpoch = result, epoch
		start(result)
	}
	out := c.undoTree
	if !c.undoTreeLoaded && c.undoTreePending != nil {
		out.Loading = true
	}
	return out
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
