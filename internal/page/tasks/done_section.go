package tasks

import (
	"fmt"
	"strings"

	"bright/internal/domain"
	"bright/internal/page"
	"bright/internal/render"
	"bright/internal/vt"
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

// fullyDoneRootTrees computes which top-level roots in base have status=="done"
// AND every descendant subtask (including folded descendants and any descendants
// in fullTree) also has status=="done".
func fullyDoneRootTrees(base, fullTree []domain.Record, fv taskFoldView) map[string]bool {
	if len(base) == 0 {
		return nil
	}
	byID := make(map[string]domain.Record, len(base)+len(fullTree))
	for _, t := range fullTree {
		byID[t.ID] = t
	}
	for _, t := range base {
		byID[t.ID] = t
	}

	children := make(map[string][]string, len(base))
	added := make(map[string]map[string]bool)
	addEdge := func(pid, cid string) {
		if pid == "" || cid == "" || pid == cid {
			return
		}
		if added[pid] == nil {
			added[pid] = map[string]bool{}
		}
		if !added[pid][cid] {
			added[pid][cid] = true
			children[pid] = append(children[pid], cid)
		}
	}
	for _, t := range base {
		if pid := fv.parent(t.ID); pid != "" {
			addEdge(pid, t.ID)
		}
	}
	for _, t := range fullTree {
		if pid := strings.TrimSpace(t.StringProp("parentId")); pid != "" {
			if _, ok := byID[pid]; ok {
				addEdge(pid, t.ID)
			}
		}
	}

	memo := make(map[string]bool, len(base))
	state := make(map[string]uint8, len(base)) // 1=visiting, 2=done
	var subtreeDone func(id string) bool
	subtreeDone = func(id string) bool {
		if state[id] == 2 {
			return memo[id]
		}
		if state[id] == 1 {
			return true
		}
		state[id] = 1
		rec, ok := byID[id]
		okDone := !ok || isTaskStatusDone(rec) || isBlankSpacerTask(rec)
		if okDone {
			for _, cid := range children[id] {
				if !subtreeDone(cid) {
					okDone = false
					break
				}
			}
		}
		state[id] = 2
		memo[id] = okDone
		return okDone
	}

	// Walk up to the true root in fullTree when a filtered view omits a task's parent,
	// so a done subtask of an unfinished root is never misclassified as a done root tree.
	trueRootOf := func(id string) string {
		cur := id
		visited := map[string]bool{}
		for !visited[cur] {
			visited[cur] = true
			rec, ok := byID[cur]
			if !ok {
				return cur
			}
			pid := strings.TrimSpace(rec.StringProp("parentId"))
			if pid == "" || pid == cur {
				return cur
			}
			if _, hasParent := byID[pid]; !hasParent {
				return cur
			}
			cur = pid
		}
		return cur
	}

	out := map[string]bool{}
	for _, t := range base {
		if fv.parent(t.ID) != "" {
			continue
		}
		rootID := trueRootOf(t.ID)
		if rootRec, ok := byID[rootID]; ok && isTaskStatusDone(rootRec) && subtreeDone(rootID) {
			out[t.ID] = true
		}
	}
	return out
}

// drawDoneSectionDivider draws a standout, high-contrast horizontal rule with
// the done root tree count ("─── Done (N) ────"), distinct from muted done
// tasks and strictly never using pal.Focus or pal.FocusBg.
func drawDoneSectionDivider(scr *render.Screen, x, y, w, count int, bg vt.Color, pal render.Palette) {
	if w <= 0 {
		return
	}
	label := fmt.Sprintf("Done (%d)", count)
	labelFG := nonFocusGutterColor(pal.Cyan, pal)
	ruleFG := nonFocusGutterColor(pal.Cyan, pal)
	if w < len(label)+7 {
		scr.DrawTruncated(x, y, w, label, labelFG, bg, vt.AttrBold)
		return
	}
	cx := scr.DrawText(x, y, 4, "─── ", ruleFG, bg, 0)
	cx = scr.DrawText(cx, y, len(label), label, labelFG, bg, vt.AttrBold)
	cx = scr.DrawText(cx, y, 1, " ", ruleFG, bg, 0)
	if rem := x + w - cx; rem > 0 {
		scr.DrawText(cx, y, rem, strings.Repeat("─", rem), ruleFG, bg, 0)
	}
}
