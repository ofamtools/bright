package app

import (
	"cmp"
	"maps"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
)

func (a *App) cycleHolds(f page.Facts) func(string) bool {
	guards := a.ui.keyGuards()
	maps.Copy(guards, f.Extra)
	maps.Copy(guards, f.Guards)
	_, dotFocused := a.dots.Focused()
	return func(when string) bool {
		return keymap.EvalWhen(when, domain.Facts{DotFocused: dotFocused, Extra: guards})
	}
}

func (a *App) hasCycle(of string, f page.Facts) bool {
	return a.hasCycleFor(a.ui.currentPage(), of, f)
}

func (a *App) hasCycleFor(id pageID, of string, f page.Facts) bool {
	spec := a.hosted.spec(id)
	if spec.Cycles == nil {
		return false
	}
	next, back := spec.Cycles(of, a.cycleHolds(f))
	return next != nil || back != nil
}

func (a *App) withCycleFacts(extra map[string]string, f page.Facts) map[string]string {
	return a.withCycleFactsFor(a.ui.currentPage(), extra, f)
}

func (a *App) withCycleFactsFor(id pageID, extra map[string]string, f page.Facts) map[string]string {
	subtabs := a.hasCycleFor(id, cycles.Subtab, f)
	views := a.hasCycleFor(id, cycles.View, f)
	splits := !subtabs && a.hasCycleFor(id, cycles.Split, f)
	if !subtabs && !views && !splits {
		return extra
	}
	out := maps.Clone(extra)
	if out == nil {
		out = map[string]string{}
	}
	if subtabs {
		out["hasSubtabs"] = "true"
	}
	if views {
		out["hasViews"] = "true"
	}
	if splits {
		out["hasSplit"] = "true"
	}
	return out
}

func cycleKind(actionID string) (string, bool) {
	switch actionID {
	case "ui.subtab.cycle":
		return cycles.Subtab, true
	case "ui.view.cycle":
		return cycles.View, true
	case "ui.split.cycle":
		return cycles.Split, true
	default:
		return "", false
	}
}

// cycleAction runs the action behind a key of the t menu or trait cycling bindings. For subtabs,
// the row of tabs that the page stands in, such as Work, counts before the tabs of the page itself
// unless scope=="page" (used by minor.trait.tabs).
func (a *App) cycleAction(id string, step int, scope string) (dispatch.Result, bool, error) {
	of, none := cycles.Subtab, "This page has no subtabs"
	_, _, at := a.ui.tabRow()
	switch {
	case id == "ui.card.flip":
		return a.flipCard()
	case id == "ui.view.cycle":
		of, none = cycles.View, "This page has no other view"
	case id == "ui.split.cycle":
		of, none = cycles.Split, "This page has no split panels"
	case at >= 0 && scope != "page":
		return a.stepWorkTab(cmp.Or(step, 1)), true, nil
	}
	f, _ := a.hostedFacts()
	in := cycles.Next(a.hosted.spec(a.ui.currentPage()), of, step, a.cycleHolds(f))
	if in == nil {
		return dispatch.Result{Message: none}, true, nil
	}
	a.tellShown(in)
	return dispatch.Result{}, true, nil
}

// flipCard runs the action that shows the next side of what has the focus, if its noun has one.
func (a *App) flipCard() (dispatch.Result, bool, error) {
	rec, _ := a.focusedRecord()
	if _, known := a.catalog.Get(rec.Kind + ".cycle_view"); !known {
		return dispatch.Result{Message: "No card has the focus here"}, true, nil
	}
	return a.handleUIAction(rec.Kind+".cycle_view", map[string]any{"id": rec.ID})
}
