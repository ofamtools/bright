package tasks

import (
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
)

const (
	doneViewIndex        = 3 // "done" in workViews
	doneDividerLines     = 3 // 1 blank row above + 1 standout divider row + 1 blank row below
	doneDividerRowOffset = 2 // divider sits on the middle row (spans[splitIdx].start - 2)
)

// tasksDoneBottomEnabled reports whether fully-done root task trees move to the
// bottom Done section (opt-out via `ui.tasks_done_bottom`).
func tasksDoneBottomEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag("ui.tasks_done_bottom", true)
}

func isTaskStatusDone(t domain.Record) bool {
	return strings.EqualFold(strings.TrimSpace(t.StringProp("status")), "done")
}

// fullyDoneRootTrees are the top-level tasks of base that are done with everything below them. What is folded
// or filtered out counts too: it is in fullTree.
func fullyDoneRootTrees(base, fullTree []domain.Record, fv taskFoldView) map[string]bool {
	byID := make(map[string]*domain.Record, len(base)+len(fullTree))
	for _, list := range [][]domain.Record{fullTree, base} {
		for i := range list {
			byID[list[i].ID] = &list[i]
		}
	}
	parent := func(t *domain.Record) *domain.Record {
		return byID[strings.TrimSpace(t.StringProp("parentId"))]
	}
	unfinished := make(map[string]bool, len(byID)) // they are not done, or something below them is not
	var mark func(t *domain.Record)
	mark = func(t *domain.Record) {
		if t == nil || unfinished[t.ID] {
			return
		}
		unfinished[t.ID] = true
		mark(parent(t))
		mark(byID[fv.parent(t.ID)])
	}
	for _, t := range byID {
		if !isTaskStatusDone(*t) && !isBlankSpacerTask(*t) {
			mark(t)
		}
	}
	out := map[string]bool{}
	for i := range base {
		t := &base[i]
		if unfinished[t.ID] || fv.parent(t.ID) != "" {
			continue
		}
		// A filtered list may leave out what holds a task. That one has to be done too.
		root, seen := t, map[string]bool{}
		for up := parent(root); up != nil && !seen[root.ID]; up = parent(root) {
			seen[root.ID], root = true, up
		}
		if isTaskStatusDone(*root) && !unfinished[root.ID] {
			out[t.ID] = true
		}
	}
	return out
}
