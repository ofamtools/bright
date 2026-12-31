package agents

import (
	"cmp"
	"fmt"
	"slices"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

const (
	settingPaneReorder = "ui.agents_pane_reorder"
	paneOrderStep      = 10
)

func SwapPrev() page.Command { return page.Command{Name: "pane_swap_prev"} }
func SwapNext() page.Command { return page.Command{Name: "pane_swap_next"} }

func paneReorderEnabled(s page.Snapshot) bool { return s == nil || s.Flag(settingPaneReorder, true) }

func storedPaneOrder(rec domain.Record) int {
	return cmp.Or(max(0, rec.IntProp("order")), max(0, rec.IntProp("paneOrder")))
}

func (p *Page) paneOrderValue(pane page.Pane) int {
	if ord := p.paneOrder[pane.Record.ID]; ord > 0 {
		return ord
	}
	return storedPaneOrder(pane.Record)
}

func (p *Page) sortWorkspacePanes(panes []page.Pane, s page.Snapshot) []page.Pane {
	if len(panes) <= 1 || !paneReorderEnabled(s) {
		return panes
	}
	orders, hasOrder := make([]int, len(panes)), false
	for i, pane := range panes {
		if orders[i] = p.paneOrderValue(pane); orders[i] > 0 {
			hasOrder = true
		}
	}
	if !hasOrder {
		return panes
	}
	type orderedPane struct {
		pane  page.Pane
		order int
	}
	items := make([]orderedPane, len(panes))
	for i, pane := range panes {
		items[i] = orderedPane{pane: pane, order: orders[i]}
	}
	slices.SortStableFunc(items, func(a, b orderedPane) int {
		switch {
		case a.order > 0 && b.order > 0:
			return cmp.Compare(a.order, b.order)
		case a.order > 0:
			return -1
		case b.order > 0:
			return 1
		}
		return 0
	})
	out := make([]page.Pane, len(items))
	for i, it := range items {
		out[i] = it.pane
	}
	return out
}

func paneLabel(pane page.Pane) string { return cmp.Or(title(pane), pane.Record.ID, "pane") }

func (p *Page) swapPane(delta int, s page.Snapshot) []page.Effect {
	if delta == 0 || !paneReorderEnabled(s) {
		return nil
	}
	panes := p.workspacePanes(s)
	if len(panes) == 0 || p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
		return nil
	}
	if len(panes) == 1 {
		return []page.Effect{page.Status{Text: "Only one pane here: nothing to swap"}}
	}
	idx := clamp(p.pane, len(panes))
	if delta < 0 && idx == 0 {
		return []page.Effect{page.Status{Text: fmt.Sprintf("%s is already first (1/%d)", paneLabel(panes[idx]), len(panes))}}
	}
	if delta > 0 && idx == len(panes)-1 {
		return []page.Effect{page.Status{Text: fmt.Sprintf("%s is already last (%d/%d)", paneLabel(panes[idx]), len(panes), len(panes))}}
	}
	target := clamp(idx+delta, len(panes))
	if target == idx {
		return nil
	}
	reordered := slices.Clone(panes)
	stepDir := map[bool]int{true: -1, false: 1}[target < idx]
	for cur := idx; cur != target; cur += stepDir {
		reordered[cur], reordered[cur+stepDir] = reordered[cur+stepDir], reordered[cur]
	}
	if p.paneOrder == nil {
		p.paneOrder = map[string]int{}
	}
	effects := make([]page.Effect, 0, len(reordered)+1)
	for i, pane := range reordered {
		ord := (i + 1) * paneOrderStep
		p.paneOrder[pane.Record.ID] = ord
		ref := pane.Record.Ref()
		ref.Kind = cmp.Or(ref.Kind, "pane")
		if ref.ID != "" && pane.Record.IntProp("order") != ord {
			effects = append(effects, page.Patch{Ref: ref, Props: map[string]any{"order": ord}})
		}
	}
	p.pane, p.sideDockIdx = target, 0
	moved := reordered[target]
	prevAlt := page.OtherCommandKey(s, "agents", "pane_swap_prev", 0, defaultSwapPrevAltKey)
	nextAlt := page.OtherCommandKey(s, "agents", "pane_swap_next", 0, defaultSwapNextAltKey)
	keysHint := page.JoinKeys("/", prevAlt, nextAlt)
	if _, isPipe := p.pipelineSlotFor(moved.Record.ID, s); !isPipe {
		prevPlain := page.CommandKey(s, "agents", "pane_swap_prev", 0, "<")
		nextPlain := page.CommandKey(s, "agents", "pane_swap_next", 0, ">")
		keysHint = page.JoinHints(page.JoinKeys(" / ", prevPlain, nextPlain), keysHint)
	}
	return append(effects, page.Status{Text: fmt.Sprintf("Moved %s to slot %d/%d (%s)", paneLabel(moved), target+1, len(reordered), keysHint)})
}

const (
	defaultSwapPrevAltKey = "alt+h"
	defaultSwapNextAltKey = "alt+l"
)
