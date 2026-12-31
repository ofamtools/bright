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
	"ofam.dev/mabuchii/internal/catalog"
	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/store"
)

const (
	optimisticWritesSetting = "ui.optimistic_writes"
	optimisticNoticeSetting = "ui.optimistic_notice_ms"
	// workingNoticeSetting says "working" for what is shown only when it is done.
	workingNoticeSetting = "ui.working_notice"

	noProjectArg = "withoutProject"

	defaultOptimisticNotice = 1000

	stillSaving = "Still saving: "
)

// What the owner changes is on the screen with the next frame, and is saved after that, in the
// background (see Store.WriteChange). What the window shows is the business of the store, and what an
// action will change is that of its forecast. Here is which changes go that way, and what the owner
// reads when one takes long. What comes of one that fails is in writes_host.go.

// savesSoon runs an action that way when it is known beforehand what it changes. It is false for all
// that starts or stops work, when a rule hears of it, and when the owner turned it off: then the
// action runs at once, as always.
func (a *App) savesSoon(actionID string, args map[string]any, surface string) bool {
	if a.dispatcher == nil || !a.showsWritesFirst() {
		return false
	}
	f, ok := a.dispatcher.Forecast(actionID, args, a.store.Latest())
	if !ok {
		return false
	}
	args = f.Args()
	joins := a.joinsScope(f.Change(), domain.Truthy(args[noProjectArg]))
	wc := a.currentWindowContext()
	var res dispatch.Result
	save := func(ctx context.Context) (err error) {
		ctx, cancel := context.WithTimeout(ctx, slowActionLimit)
		defer cancel()
		ctx = store.ByUser(actionhistory.WithWindowContext(actionhistory.WithSurface(ctx, surface), wc))
		if res, err = a.dispatcher.Execute(ctx, actionID, args); err == nil {
			joins.save(ctx, a.store)
		}
		return err
	}
	if actionhistory.ShouldRecord(actionID, a.ui.settingBool(actionhistory.IncludeNavigationSetting, false)) {
		a.recordedSeq++
	}
	a.ui.setStatus(f.Did(), false)
	a.saveSoon(joins.shown(f.Change()), save, func(err error) {
		a.noteOutcome(actionID, args, err)
		if err == nil {
			a.warn(actionID, res)
		}
	})
	return true
}

// showsWritesFirst is false for keys that an agent sent: it reads the answer, and wants it true.
func (a *App) showsWritesFirst() bool {
	return a.savesLater && a.store != nil && a.queue.byUser() && a.ui.settingBool(optimisticWritesSetting, true)
}

// patchesSoon is savesSoon for a page that changes properties itself.
func (a *App) patchesSoon(p page.Page, e page.Patch) bool {
	e.Props = maps.Clone(e.Props)
	change, ok := a.changeOf(e.Ref, e.Props)
	if !ok {
		return false
	}
	a.saveSoon(change, func(ctx context.Context) error { return a.patchNow(ctx, e) }, func(err error) {
		if e.Action != "" {
			a.do(p, page.Finished{Action: e.Action, Err: err})
		}
	})
	return true
}

// setProperty is for a form, and gives the record as it is shown now. When that is not saved yet and
// can not be, the owner hears of it as of every other change.
func (a *App) setProperty(ref domain.Ref, name string, value any) (rec domain.Record, did string, err error) {
	a.ensurePersistedRef(ref)
	args := map[string]any{"kind": ref.Kind, "id": ref.ID, "key": name, "value": value}
	if a.showsWritesFirst() {
		if f, ok := a.dispatcher.Forecast("record.set", args, a.store.Latest()); ok {
			wc := a.currentWindowContext()
			a.saveSoon(f.Change(), func(ctx context.Context) error {
				_, err := a.dispatcher.Execute(actionhistory.WithWindowContext(ctx, wc), "record.set", args)
				return err
			}, func(error) {})
			rec, _ = a.store.Latest().Record(ref)
			return rec, f.Did(), nil
		}
	}
	res, err := a.execute(a.ctxBG(), "record.set", args)
	rec, _ = res.Data.(domain.Record)
	return rec, res.Message, err
}

// makesSoon makes the record that a change is about, and gives it as it is shown now. Without an
// action nobody else works anything out for it, so the change names all of it.
func (a *App) makesSoon(change optimistic.Change) (domain.Record, error) {
	var failed error
	after := func(err error) { failed = err }
	if a.dispatcher != nil && a.dispatcher.ShownFirst(change, a.store.Latest()) {
		a.saveSoon(change, nil, after)
	} else {
		a.saveNow(change, nil, after)
	}
	if failed != nil {
		return domain.Record{}, failed
	}
	return a.stored(a.ctxBG(), change.Ref())
}

// changeOf is what these values change, also in the subtasks of a task that ends. It is false when
// they have to be saved before the owner sees them.
func (a *App) changeOf(ref domain.Ref, props map[string]any) (optimistic.Change, bool) {
	if len(props) == 0 || a.dispatcher == nil || !a.showsWritesFirst() {
		return optimistic.Change{}, false
	}
	now := a.store.Latest()
	rec, ok := now.Record(ref)
	if !ok {
		return optimistic.Change{}, false
	}
	if len(props) == 1 {
		for name, value := range props {
			if value != nil {
				f, ok := a.dispatcher.Forecast("record.set", map[string]any{"kind": ref.Kind, "id": ref.ID, "key": name, "value": value}, now)
				return f.Change(), ok
			}
		}
	}
	change := optimistic.Setting(rec, props)
	return change, a.dispatcher.ShownFirst(change, now)
}

// saveSoon shows a change and has it saved: by save, or just as it says without one. after runs in
// the window when it is known what came of it; the owner has read by then that it failed. When he
// wants no change before it is saved, it returns with that.
func (a *App) saveSoon(change optimistic.Change, save func(context.Context) error, after func(error)) {
	if !a.showsWritesFirst() {
		a.saveNow(change, save, after)
		return
	}
	ctx := store.ByUser(actionhistory.WithSurface(a.ctxBG(), "tui"))
	_, err := a.store.WriteChange(ctx, change, save, a.whenSaved(change, after))
	a.begun(change, err, after)
}

// whenSaved takes the answer of the writer to the window.
func (a *App) whenSaved(change optimistic.Change, after func(error)) func(optimistic.Receipt) {
	return func(r optimistic.Receipt) {
		a.calls.leave(func() {
			a.wasSaved(change, r.Err())
			after(r.Err())
		}, a.markDirty)
	}
}

// begun shows what the store has taken, or says why it took nothing.
func (a *App) begun(change optimistic.Change, err error, after func(error)) {
	if err != nil {
		a.wasSaved(change, err)
		after(err)
		return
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
}

// saveNow is saveSoon for who has to wait: after has run when it returns.
func (a *App) saveNow(change optimistic.Change, save func(context.Context) error, after func(error)) {
	base := a.writeOriginCtx()
	ctx, cancel := context.WithTimeout(base, slowActionLimit)
	defer cancel()
	came := make(chan error, 1)
	_, err := a.store.WriteChange(base, change, save, func(r optimistic.Receipt) { came <- r.Err() })
	if err == nil {
		select {
		case err = <-came:
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	a.refreshCacheIfNeeded()
	a.wasSaved(change, err)
	after(err)
}

func (a *App) writeOriginCtx() context.Context {
	if a.queue == nil || a.queue.byUser() {
		return store.ByUser(actionhistory.WithSurface(a.ctxBG(), "tui"))
	}
	return domain.WithOrigin(a.ctxBG(), "app.send")
}

// noteSoon keeps what the owner did with a record, such as looking at it, and is for the middle of a
// frame too. It never makes him wait, unless nobody would hear of the end.
func (a *App) noteSoon(change optimistic.Change) error {
	_, err := a.store.WriteChange(a.writeOriginCtx(), change, nil, func(r optimistic.Receipt) {
		if r.Err() != nil {
			a.calls.leave(func() { a.wasSaved(change, r.Err()) }, a.markDirty)
		}
	})
	if err == nil && !a.savesLater {
		a.savedFirst()
	}
	return err
}

// textSoon saves a text that the owner still writes on: a later one takes the place of one that
// waits.
func (a *App) textSoon(change optimistic.Change) {
	_, err := a.store.WriteLast(a.writeOriginCtx(), change, func(r optimistic.Receipt) {
		if r.Err() != nil {
			a.calls.leave(func() { a.wasSaved(change, r.Err()) }, a.markDirty)
		}
	})
	if err != nil {
		a.wasSaved(change, err)
	} else if !a.savesLater {
		a.savedFirst()
	}
}

func (a *App) wasSaved(change optimistic.Change, err error) {
	if err != nil {
		a.ui.setStatus(a.notSaved(change, err), true)
		return
	}
	if text, _ := a.ui.status(); strings.HasPrefix(text, stillSaving) && len(a.openWrites(0)) == 0 {
		a.ui.setStatus("Saved", false)
	}
}

// openWrites are those that are not saved for so long.
func (a *App) openWrites(since time.Duration) (open []optimistic.PendingOp) {
	for _, op := range a.store.Writes() {
		if op.Open() && time.Since(op.At()) >= since {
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
	text := stillSaving + a.whatOf(open[0].Change())
	if more := len(open) - 1; more > 0 {
		text += fmt.Sprintf(" and %d more", more)
	}
	a.ui.setStatus(text, false)
}

// notSaved says what the owner does not have, though it was on the screen, and what is there now.
func (a *App) notSaved(change optimistic.Change, err error) string {
	return "Not saved: " + a.whatOf(change) + ". " + a.whyNotSaved(change, err)
}

func (a *App) whyNotSaved(change optimistic.Change, err error) string {
	var other *store.ConflictError
	if !errors.As(err, &other) {
		return a.store.NotSaved(a.ctxBG(), change.Ref(), err).Error()
	}
	now := make([]string, len(other.Names()))
	for i, name := range other.Names() {
		now[i] = fmt.Sprintf("Somebody else changed it: %s is now %s", a.propLabel(other.Now().Kind, name), saidValue(other.Now(), name))
	}
	return strings.Join(now, ". ")
}

// whatOf names what a change is about as the owner knows it.
func (a *App) whatOf(change optimistic.Change) string {
	ref := change.Ref()
	noun, names := a.nounName(ref.Kind), change.Names()
	title := noun
	if rec, ok := change.Made(time.Time{}); ok {
		if text := strings.TrimSpace(rec.StringProp("title")); text != "" {
			title += " " + truncateTitle(text, 40)
		}
		return "new " + title
	}
	if rec, ok := a.store.Latest().Record(ref); ok {
		title = truncateTitle(rec.Title(), 40)
	}
	if len(names) == 0 {
		return "links of " + title
	}
	labels := make([]string, len(names))
	for i, name := range names {
		labels[i] = a.propLabel(ref.Kind, name)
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

// refused is true while the owner has not said what to do with a write to this record that could not
// be saved.
func (a *App) refused(ref domain.Ref) bool {
	return slices.ContainsFunc(a.store.Writes(), func(op optimistic.PendingOp) bool {
		return op.Phase() == optimistic.Failed && slices.Contains(op.Change().Refs(), ref)
	})
}

// stored is a record as it is saved, or with what the owner did to it when that is not saved yet:
// whoever goes on with it from here, goes on with what he sees.
func (a *App) stored(ctx context.Context, ref domain.Ref) (domain.Record, error) {
	waits := func(op optimistic.PendingOp) bool {
		return op.Phase() != optimistic.Failed && slices.Contains(op.Change().Refs(), ref)
	}
	if slices.ContainsFunc(a.store.Writes(), waits) {
		if rec, ok := a.store.Latest().Record(ref); ok {
			return rec, nil
		}
	}
	return a.store.Get(ctx, ref)
}

// execute runs an action for which the owner waits, after all that he did before. It is for the
// thread of the window, and never for a function that saves: that one has its turn already.
func (a *App) execute(ctx context.Context, actionID string, args map[string]any) (dispatch.Result, error) {
	// What only moves the window does not wait: the owner may want to see what is open.
	if sp, ok := a.actionSpec(actionID); !ok || sp.Surface != catalog.WindowOnly {
		a.sayWorking(sp)
		a.savedFirst()
	}
	ctx = a.withWindowContext(ctx, true)
	if actionhistory.ShouldRecord(actionID, a.ui.settingBool(actionhistory.IncludeNavigationSetting, false)) {
		done := a.beginRecordingAction()
		defer done()
		a.recordedSeq++
	}
	return a.dispatcher.Execute(ctx, actionID, args)
}

// sayWorking tells at once that an action runs which shows nothing before it is done. The window
// draws no frame meanwhile, so this draws the one line.
func (a *App) sayWorking(sp catalog.ActionSpec) {
	if sp.Title == "" || !a.savesLater || !a.ui.settingBool(workingNoticeSetting, true) {
		return
	}
	a.ui.setStatus(sp.Title+"…", false)
	if w, h := a.screen.Size(); h > 0 {
		a.drawBottomBar(w, h-1, a.ui.currentPalette(), a.currentFacts())
		if a.liveOut != nil {
			a.screen.Flush(a.liveOut)
		}
	}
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
