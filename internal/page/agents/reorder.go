package agents

import (
	"cmp"
	"fmt"
	"slices"

	"bright/internal/domain"
	"bright/internal/page"
)

const (
	settingPaneReorder = "ui.agents_pane_reorder"
	paneOrderStep      = 10
)

// SwapPrev swaps the focused pane with the previous pane in linear reading order.
func SwapPrev() page.Command { return page.Command{Name: "pane_swap_prev"} }

// SwapNext swaps the focused pane with the next pane in linear reading order.
func SwapNext() page.Command { return page.Command{Name: "pane_swap_next"} }

func paneReorderEnabled(s page.Snapshot) bool {
	if s == nil {
		return true
	}
	return s.Flag(settingPaneReorder, true)
}

func storedPaneOrder(rec domain.Record) int {
	if ord := rec.IntProp("order"); ord > 0 {
		return ord
	}
	if ord := rec.IntProp("paneOrder"); ord > 0 {
		return ord
	}
	return 0
}

func (p *Page) paneOrderValue(pane page.Pane) int {
	if p.paneOrder != nil {
		if ord, ok := p.paneOrder[pane.Record.ID]; ok && ord > 0 {
			return ord
		}
	}
	return storedPaneOrder(pane.Record)
}

// sortWorkspacePanes applies a stable ascending sort when any pane carries a positive
// explicit order (from session state or its record's order/paneOrder property).
// Panes without an explicit order keep their original relative order after ordered panes.
func (p *Page) sortWorkspacePanes(panes []page.Pane, s page.Snapshot) []page.Pane {
	if len(panes) <= 1 || !paneReorderEnabled(s) {
		return panes
	}
	hasOrder := false
	orders := make([]int, len(panes))
	for i, pane := range panes {
		if ord := p.paneOrderValue(pane); ord > 0 {
			orders[i] = ord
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
		default:
			return 0
		}
	})
	out := make([]page.Pane, len(items))
	for i, it := range items {
		out[i] = it.pane
	}
	return out
}

func paneLabel(pane page.Pane) string {
	if t := title(pane); t != "" {
		return t
	}
	if pane.Record.ID != "" {
		return pane.Record.ID
	}
	return "pane"
}

// swapPane moves the focused pane by delta slots in linear reading order (across grid rows,
// grid pages, and all layouts), moves focus with it, updates immediate session ordering,
// and emits page.Patch effects to persist sequential order values (10, 20, 30, ...).
func (p *Page) swapPane(delta int, s page.Snapshot) []page.Effect {
	if delta == 0 || !paneReorderEnabled(s) {
		return nil
	}
	panes := p.workspacePanes(s)
	if len(panes) == 0 || p.onEmptySlot(len(panes), p.effectiveLayout(s)) {
		return nil
	}
	if len(panes) == 1 {
		return []page.Effect{page.Status{Text: "Only one pane in workspace — nothing to swap"}}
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

	reordered := make([]page.Pane, len(panes))
	copy(reordered, panes)
	stepDir := 1
	if target < idx {
		stepDir = -1
	}
	for cur := idx; cur != target; cur += stepDir {
		next := cur + stepDir
		reordered[cur], reordered[next] = reordered[next], reordered[cur]
	}

	if p.paneOrder == nil {
		p.paneOrder = map[string]int{}
	}
	effects := make([]page.Effect, 0, len(reordered)+1)
	for i, pane := range reordered {
		ord := (i + 1) * paneOrderStep
		p.paneOrder[pane.Record.ID] = ord
		ref := pane.Record.Ref()
		if ref.Kind == "" {
			ref.Kind = "pane"
		}
		if ref.ID != "" && pane.Record.IntProp("order") != ord {
			effects = append(effects, page.Patch{
				Ref:   ref,
				Props: map[string]any{"order": ord},
			})
		}
	}

	p.pane = target
	p.sideDockIdx = 0

	moved := reordered[target]
	keysHint := "< / > · alt+h/l"
	if _, isPipe := p.pipelineSlotFor(moved.Record.ID, s); isPipe {
		keysHint = "alt+h/alt+l"
	}
	effects = append(effects, page.Status{
		Text: fmt.Sprintf("Moved %s to slot %d/%d (%s)", paneLabel(moved), target+1, len(reordered), keysHint),
	})
	return effects
}
