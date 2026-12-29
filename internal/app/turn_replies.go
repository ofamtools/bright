package app

import (
	"errors"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
)

// toggleReplies opens or closes the earlier replies of a turn, in every place that shows it.
// A report stands for the turn it is about.
func (a *App) toggleReplies(rec domain.Record, ok bool) (dispatch.Result, bool, error) {
	if ok && rec.Kind == "summary_report" {
		ids := domain.RecordStringSlice(rec.Props["turnIds"])
		if len(ids) == 0 {
			ids = []string{rec.StringProp("sourceId")}
		}
		rec, ok = a.lib.storedRecord(domain.Ref{Kind: "turn", ID: ids[len(ids)-1]})
	}
	if !ok || rec.Kind != "turn" {
		return dispatch.Result{}, true, errors.New("no turn is in focus")
	}
	if stored, found := a.lib.storedRecord(rec.Ref()); found {
		rec = stored // the copy in focus has only the last reply
	}
	if !domain.SeveralReplies(rec.StringProp("response")) {
		return dispatch.Result{Message: "This turn has one reply"}, true, nil
	}
	said := "Earlier replies closed"
	if a.turnTexts.toggleReplies(rec.ID) {
		said = "Earlier replies opened"
	}
	a.markDirty()
	return dispatch.Result{Message: said}, true, nil
}
