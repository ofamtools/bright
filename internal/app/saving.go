package app

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/actionhistory"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/store"
)

const (
	optimisticWritesSetting = "ui.optimistic_writes"
	optimisticNoticeSetting = "ui.optimistic_notice_ms"

	defaultOptimisticNotice = 1000

	stillSaving = "Still saving: "
)

// Stars, pins and marks are on the screen with the next frame, and are saved after that, in the
// background (see Store.Write). What the window shows is the business of the store. Here is only
// which changes go that way, and what the owner reads when one takes long or fails.

// savesSoon runs an action that way when it only switches a star, a pin or a mark. It is false for
// all others, when a rule hears of it, and when the owner turned it off: then the action runs at once, as always.
func (a *App) savesSoon(actionID string, args map[string]any, surface string) bool {
	if a.dispatcher == nil || !a.showsWritesFirst() {
		return false
	}
	toggle, ok := dispatch.ToggleOf(actionID, args)
	if !ok {
		return false
	}
	rec, ok := a.store.Latest().Record(toggle.Ref())
	if !ok {
		return false
	}
	next := toggle.Next(rec)
	if a.dispatcher.RulesHear(a.ctxBG(), rec, toggle.Prop(), next) {
		return false
	}
	args = toggle.Args(args, next)
	var res dispatch.Result
	save := func(ctx context.Context) (err error) {
		ctx, cancel := context.WithTimeout(ctx, slowActionLimit)
		defer cancel()
		res, err = a.dispatcher.Execute(actionhistory.WithSurface(ctx, surface), actionID, args)
		return err
	}
	a.ui.setStatus(toggle.Did(next)+" "+truncateTitle(rec.Title(), 40), false)
	err := a.saveSoon(rec.Ref(), map[string]any{toggle.Prop(): next}, save, func(err error) {
		a.noteOutcome(actionID, args, err)
		if err == nil {
			a.warn(actionID, res)
		}
	})
	if err != nil {
		a.ui.setStatus("Not saved: "+err.Error(), true)
	}
	return true
}

// showsWritesFirst is false for keys that an agent sent: it reads the answer, and wants it true.
func (a *App) showsWritesFirst() bool {
	return a.store != nil && a.queue.byUser() && a.ui.settingBool(optimisticWritesSetting, true)
}

// patchesSoon is savesSoon for a page that changes a star, a pin or a mark itself.
func (a *App) patchesSoon(p page.Page, e page.Patch) bool {
	rec, ok := a.store.Latest().Record(e.Ref)
	if !ok || len(e.Props) != 1 || a.dispatcher == nil || !a.showsWritesFirst() {
		return false
	}
	for prop, value := range e.Props {
		next, isBool := value.(bool)
		if !isBool || !dispatch.Toggled(prop) || a.dispatcher.RulesHear(a.ctxBG(), rec, prop, next) {
			return false
		}
	}
	e.Props = maps.Clone(e.Props)
	err := a.saveSoon(e.Ref, e.Props, func(ctx context.Context) error { return a.patchNow(ctx, e) }, func(err error) {
		if e.Action != "" {
			a.do(p, page.Finished{Action: e.Action, Err: err})
		}
	})
	if err != nil {
		a.ui.setStatus("Not saved: "+err.Error(), true)
	}
	return true
}

// saveSoon shows other values of a record and has them saved. after runs in the window when it is
// known what came of it; the owner has read by then that it failed.
func (a *App) saveSoon(ref domain.Ref, set map[string]any, save func(context.Context) error, after func(error)) error {
	_, err := a.store.Write(a.ctxBG(), ref, set, save, func(r optimistic.Receipt) {
		a.calls.leave(func() {
			a.wasSaved(ref, set, r)
			after(r.Err())
		}, a.markDirty)
	})
	if err != nil {
		return err
	}
	a.refreshCacheIfNeeded()
	if wait := a.ui.settingInt(optimisticNoticeSetting, defaultOptimisticNotice); wait > 0 {
		late := time.Duration(wait) * time.Millisecond
		time.AfterFunc(late, func() {
			if len(a.openWrites(late)) > 0 {
				a.calls.leave(func() { a.saySaving(late) }, a.markDirty)
			}
		})
	}
	return nil
}

func (a *App) wasSaved(ref domain.Ref, set map[string]any, r optimistic.Receipt) {
	if r.Err() != nil {
		a.ui.setStatus(a.notSaved(ref, slices.Sorted(maps.Keys(set)), r.Err()), true)
		a.store.DismissWrite(r.ID()) // the owner knows, and the same key tries it again
		return
	}
	if text, _ := a.ui.status(); strings.HasPrefix(text, stillSaving) && len(a.openWrites(0)) == 0 {
		a.ui.setStatus("Saved", false)
	}
}

// openWrites are those that are not saved for so long.
func (a *App) openWrites(since time.Duration) (open []optimistic.PendingOp) {
	for _, op := range a.store.Writes() {
		waits := op.Phase() == optimistic.Dispatched || op.Phase() == optimistic.OptimisticRendered
		if waits && time.Since(op.At()) >= since {
			open = append(open, op)
		}
	}
	return open
}

func (a *App) saySaving(late time.Duration) {
	open := a.openWrites(late)
	if len(open) == 0 {
		return
	}
	text := stillSaving + a.whatOf(open[0].Ref(), open[0].Names())
	if more := len(open) - 1; more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	a.ui.setStatus(text, false)
}

// notSaved says what the owner does not have, though it was on the screen, and what is there now.
func (a *App) notSaved(ref domain.Ref, names []string, err error) string {
	text := "Not saved: " + a.whatOf(ref, names)
	var other *store.ConflictError
	if !errors.As(err, &other) {
		return text + ". " + a.store.NotSaved(a.ctxBG(), ref, err).Error()
	}
	for _, name := range other.Names() {
		text += fmt.Sprintf(". Somebody else changed it: %s is now %s", a.propLabel(ref.Kind, name), saidValue(other.Now(), name))
	}
	return text
}

// whatOf names some properties of a record as the owner knows them.
func (a *App) whatOf(ref domain.Ref, names []string) string {
	labels := make([]string, len(names))
	for i, name := range names {
		labels[i] = a.propLabel(ref.Kind, name)
	}
	title := a.nounName(ref.Kind)
	if rec, ok := a.store.Latest().Record(ref); ok {
		title = truncateTitle(rec.Title(), 40)
	}
	return strings.Join(labels, ", ") + " of " + title
}

func (a *App) propLabel(kind, name string) string {
	return domain.RecordTimePropLabel(name, []domain.NounSchema{a.ui.schemaFor(kind)})
}

func saidValue(rec domain.Record, name string) string {
	value, ok := rec.Prop(name)
	switch {
	case !ok || value == nil || value == "" || value == false:
		return "off or empty"
	case value == true:
		return "on"
	}
	return truncateTitle(domain.FormatValue(value), 40)
}

// savedFirst waits for the open writes before something else is written, or undone: everything has
// to happen in the order in which the owner did it. Mostly there are none.
func (a *App) savedFirst() {
	if a.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(a.ctxBG(), slowActionLimit)
	defer cancel()
	_ = a.store.Flush(ctx)
}
