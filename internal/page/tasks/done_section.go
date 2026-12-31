package tasks

import (
	"strings"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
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

// doneTrees says of each task whether it is done, whether something in its tree is not, and what is at the
// top of its tree. It is worked out once for a state of the store.
type doneTrees struct {
	done, unfinished, noDoneBottom map[string]bool
	top                            map[string]string
}

func readDoneTrees(tasks []domain.Record, s page.Snapshot) doneTrees {
	d := doneTrees{
		done:         make(map[string]bool, len(tasks)),
		unfinished:   make(map[string]bool, len(tasks)),
		noDoneBottom: make(map[string]bool),
		top:          make(map[string]string, len(tasks)),
	}
	parents := make(map[string]string, len(tasks))
	for _, t := range tasks {
		parents[t.ID] = strings.TrimSpace(t.StringProp("parentId"))
	}
	for _, t := range tasks {
		cfg := checklistConfigFor(t, s)
		if !cfg.doneAtBottom {
			d.noDoneBottom[t.ID] = true
		}
		done := domain.IsTerminalState(cfg.states, effectiveItemStatus(t, cfg))
		d.done[t.ID] = done
		for up := t.ID; !done && !isBlankSpacerTask(t) && !d.unfinished[up]; up = parents[up] {
			if _, ok := parents[up]; !ok {
				break
			}
			d.unfinished[up] = true
		}
		top := t.ID
		for range tasks { // no further than that, also in a circle
			if up := parents[top]; up == top {
				break
			} else if _, ok := parents[up]; !ok {
				break
			} else {
				top = up
			}
		}
		d.top[t.ID] = top
	}
	return d
}

// fullyDoneRootTrees are the top-level tasks of base that are done with everything below them, folded or
// filtered out or not. fv may put a task under another one without a parentId.
func fullyDoneRootTrees(base []domain.Record, d doneTrees, fv taskFoldView) map[string]bool {
	unfinished := map[string]bool{}
	for _, t := range base {
		if up := fv.parent(t.ID); up != "" && d.unfinished[t.ID] {
			for ; up != "" && !unfinished[up]; up = fv.parent(up) {
				unfinished[up], unfinished[d.top[up]] = true, true
			}
		}
	}
	out := map[string]bool{}
	for _, t := range base {
		top := d.top[t.ID] // a filtered list may leave it out, but it has to be done too
		if d.noDoneBottom[t.ID] || d.noDoneBottom[top] {
			continue
		}
		if fv.parent(t.ID) == "" && d.done[top] && !d.unfinished[top] && !unfinished[top] && !unfinished[t.ID] {
			out[t.ID] = true
		}
	}
	return out
}
