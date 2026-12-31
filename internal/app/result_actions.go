package app

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/confirm"
)

// FitsFor lists the actions that take any of these records: those of the noun first, then
// those with a key. What works on one record only is last when there are several.
func (d pageSnapshot) FitsFor(recs []domain.Record) []page.Fit { return d.app.fitsFor(recs) }

func (a *App) fitsFor(recs []domain.Record) []page.Fit {
	kinds := map[string]domain.Record{}
	for _, rec := range recs {
		kinds[rec.Kind] = rec
	}
	type ranked struct {
		page.Fit
		rank int
	}
	var found []ranked
	for _, sp := range a.allActions() {
		general, fits := false, true
		for kind, rec := range kinds {
			fits = fits && domain.FormatValue(commandArgs(sp, rec, true)["id"]) != ""
			general = general || sp.Noun != kind
		}
		if !fits {
			continue
		}
		f := ranked{Fit: page.Fit{
			Action: sp.ID, Title: sp.Title, Label: cmp.Or(sp.ShortLabel, sp.Title, sp.ID), About: sp.Description, Key: cmp.Or(a.normalKeyOf(sp.ID), sp.DefaultKey),
			Single: sp.Single, Confirms: a.ui.asksFirst(sp, len(recs)),
		}}
		_, first := utf8.DecodeRuneInString(f.Label)
		f.Label = strings.ToUpper(f.Label[:first]) + f.Label[first:]
		if needsInput(sp, commandArgs(sp, recs[0], true)) || len(recs) > 1 && !f.Single && len(openValues(sp)) > 0 {
			for _, p := range withoutRecord(sp).Params {
				if p.Required || !needsInput(sp, commandArgs(sp, recs[0], true)) {
					f.Asks = append(f.Asks, strings.ToLower(domain.HumanName(p.Name)))
				}
			}
		}
		for i, last := range []bool{f.Key == "", general, f.Single && len(recs) > 1} {
			if last {
				f.rank += 1 << i
			}
		}
		found = append(found, f)
	}
	slices.SortStableFunc(found, func(x, y ranked) int { return x.rank - y.rank })
	out := make([]page.Fit, len(found))
	for i, f := range found {
		out[i] = f.Fit
	}
	return out
}

// allActions is the catalog with what records and extensions add to it.
func (a *App) allActions() []catalog.ActionSpec {
	all := a.catalog.All()
	for _, sp := range a.dispatcher.DynamicActionSpecs(a.ctxBG()) {
		if _, known := a.catalog.Get(sp.ID); !known {
			all = append(all, sp)
		}
	}
	return all
}

func (u *uiState) asksFirst(sp catalog.ActionSpec, records int) bool {
	return sp.ConfirmTarget != "" || sp.Destructive && u.settingBool("ui.confirm_destructive", true) || sp.Sends && records > 1
}

// withoutRecord is the action without the arguments that name its record.
func withoutRecord(sp catalog.ActionSpec) catalog.ActionSpec {
	sp.Params = slices.DeleteFunc(slices.Clone(sp.Params), func(p catalog.ParamSpec) bool {
		return p.Type == "ref" && (p.Name == "id" || p.Name == "kind")
	})
	return sp
}

// openValues are the arguments that nothing fills in: no default, and no plain yes or no.
func openValues(sp catalog.ActionSpec) []catalog.ParamSpec {
	return slices.DeleteFunc(withoutRecord(sp).Params, func(p catalog.ParamSpec) bool {
		return p.Default != nil || p.Type == "bool"
	})
}

// runEach runs an action on the records of a page. One record goes the way of the palette,
// which marks its row in runAction.
func (a *App) runEach(p page.Page, e page.Each) {
	sp, ok := a.actionSpec(e.Action)
	if !ok || len(e.Records) == 0 {
		return
	}
	if len(e.Records) == 1 {
		a.paletteActionForTarget(sp, e.Records[0], true)
		return
	}
	if sp.Single { // its question is about one thing, with all that is lost with it
		a.ui.setStatus(sp.Title+" works on one at a time", true)
		return
	}
	if a.run.isOn() {
		a.ui.stillRunning()
		return
	}
	run := func(values map[string]any) {
		if !a.ui.asksFirst(sp, len(e.Records)) {
			a.runOnAll(p, sp, e.Records, values)
			return
		}
		opts := a.confirmOptions(sp, values, e.Records[0].Kind, e.Records[0].ID)
		opts.TargetLabel = a.lib.countOf(e.Records)
		opts.TargetMeta = titlesOf(e.Records)
		opts.Body += fmt.Sprintf(" This is for all %d of them.", len(e.Records))
		a.openDialog(overlayConfirm, confirm.Spec(opts), func(answer any) {
			if _, yes := answer.(confirm.Accepted); yes {
				a.runOnAll(p, sp, e.Records, values)
			} else {
				a.ui.setStatus("Cancelled", false)
			}
		})
	}
	if len(openValues(sp)) == 0 && !needsInput(sp, commandArgs(sp, e.Records[0], true)) {
		run(nil)
		return
	}
	asks := withoutRecord(sp)
	asks.Title += " · " + a.lib.countOf(e.Records)
	a.actionFormFor(asks, nil, func(fields int) { a.askOnResult(asks, nil, fields, true) }, run)
}

func (a *App) runOnAll(p page.Page, sp catalog.ActionSpec, recs []domain.Record, values map[string]any) {
	hand, owners := func(run func()) { a.calls.hand(run, a.markDirty) }, a.queue.byUser()
	a.startRun(p, sp.ID, sp.Title, recs, func(rec domain.Record) error {
		args := commandArgs(sp, rec, true)
		for name, v := range values {
			if domain.FormatValue(v) != "" {
				args[name] = v
			}
		}
		// Some actions say nothing when their record is gone.
		_, err := a.stored(a.ctxBG(), rec.Ref())
		there := err == nil
		if !there {
			hand(func() { _, there = a.recordFor(rec.Ref()) })
		}
		if !there {
			return errors.New("it is gone")
		}
		res, err := a.dispatcher.Execute(dispatch.OffWindow(a.ctxBG(), rec, hand), sp.ID, args)
		if answer, ok := res.Answer(); ok && err == nil {
			a.run.gave(rec, answer)
		}
		if owners && err == nil {
			a.run.warn(rec, res.Warnings)
		}
		return err
	})
}

// noteOutcome marks the row of the Result page that an action was for, however it was started.
func (a *App) noteOutcome(actionID string, args map[string]any, err error) {
	if !a.ui.onPage(pageResult) {
		return
	}
	sp, ok := a.actionSpec(actionID)
	id := domain.FormatValue(args["id"])
	if !ok || id == "" || sp.Single {
		return
	}
	kind := cmp.Or(domain.FormatValue(args["kind"]), sp.Noun)
	a.refreshCacheIfNeeded()
	a.tell(pageResult, page.Outcome{Action: actionID, Title: sp.Title, Did: []page.Did{{Ref: domain.Ref{Kind: kind, ID: id}, Err: err}}})
}

func (l *library) countOf(recs []domain.Record) string {
	kind := recs[0].Kind
	if slices.ContainsFunc(recs, func(r domain.Record) bool { return r.Kind != kind }) {
		return fmt.Sprintf("%d records", len(recs))
	}
	return fmt.Sprintf("%d %s", len(recs), strings.ToLower(cmp.Or(l.ui.schemaFor(kind).Plural, kind+"s")))
}

func titlesOf(recs []domain.Record) string {
	var names []string
	for _, rec := range recs {
		names = append(names, truncateTitle(rec.Title(), 24))
	}
	if len(names) > 3 {
		names = append(names[:3], fmt.Sprintf("and %d more", len(names)-3))
	}
	return strings.Join(names, ", ")
}
