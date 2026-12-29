package app

import (
	"cmp"
	"maps"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/cycles"
)

// cycleAction runs the action behind a key of the t menu. For subtabs, the row of tabs that the
// page stands in, such as Work, counts before the tabs of the page itself.
func (a *App) cycleAction(id string, step int) (dispatch.Result, bool, error) {
	of, none := cycles.Subtab, "This page has no subtabs"
	_, _, at := a.ui.tabRow()
	switch {
	case id == "ui.card.flip":
		return a.flipCard()
	case id == "ui.view.cycle":
		of, none = cycles.View, "This page has no other view"
	case at >= 0:
		return a.stepWorkTab(cmp.Or(step, 1)), true, nil
	}
	f, _ := a.hostedFacts()
	guards := a.ui.keyGuards()
	maps.Copy(guards, f.Extra)
	holds := func(when string) bool { return keymap.EvalWhen(when, domain.Facts{Extra: guards}) }
	in := cycles.Next(a.hosted.spec(a.ui.currentPage()), of, step, holds)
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
