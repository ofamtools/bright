package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/optimistic"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/mabuchii/internal/store"
	"ofam.dev/o-term/vt"
)

const (
	pageWrites pageID = "writes"

	// failedBannerSetting shows what could not be saved over every page, until the owner says what
	// to do with it. Without it, that is on the page of the writes and in the status line.
	failedBannerSetting = "ui.failed_write_banner"
)

var _ page.WritesSource = pageSnapshot{}

// Writes are the open and the failed ones, as the owner knows them.
func (d pageSnapshot) Writes() []page.Write { return d.app.pendingWrites() }

func (a *App) pendingWrites() (out []page.Write) {
	if a.store == nil {
		return nil
	}
	for _, op := range a.store.Writes() {
		if op.Open() || op.Phase() == optimistic.Failed {
			out = append(out, a.pendingWrite(op))
		}
	}
	return out
}

func (a *App) pendingWrite(op optimistic.PendingOp) page.Write {
	change := op.Change()
	icon, _, color := a.ui.nounStyle(op.Ref().Kind, render.Palette{})
	w := page.Write{
		ID: strconv.FormatUint(uint64(op.ID()), 10), Ref: op.Ref(), What: a.whatOf(change), Icon: icon, Color: color,
		Failed: op.Phase() == optimistic.Failed, Since: op.At(), Drop: wayToDrop(op.Err()),
		More: max(0, len(change.Refs())-1),
	}
	if w.Failed {
		w.Why = a.whyNotSaved(change, op.Err())
	}
	for _, p := range change.Parts() {
		if p.Ref() != w.Ref {
			continue
		}
		rec := domain.Record{Kind: w.Ref.Kind, ID: w.Ref.ID, Props: p.Patch()}
		for _, name := range change.Names() {
			if !p.New() || !isUnset(rec.Props[name]) {
				w.Values = append(w.Values, page.WriteValue{Label: a.propLabel(rec.Kind, name), Value: domain.HideSecrets(saidValue(rec, name))})
			}
		}
		break
	}
	return w
}

func isUnset(value any) bool { return value == nil || value == "" || value == false }

// wayToDrop names what is there when the owner gives his change up.
func wayToDrop(err error) string {
	var other *store.ConflictError
	if errors.As(err, &other) {
		return "Keep theirs"
	}
	return "Give it up"
}

func (a *App) failedWrites() []optimistic.PendingOp {
	if a.store == nil {
		return nil
	}
	return slices.DeleteFunc(a.store.Writes(), func(op optimistic.PendingOp) bool { return op.Phase() != optimistic.Failed })
}

// drawFailedWrite shows the oldest write that could not be saved, below the top row, with what can be
// done about it.
func (a *App) drawFailedWrite(sw int, pal render.Palette) {
	failed := a.failedWrites()
	if len(failed) == 0 || sw < 50 || a.ui.onPage(pageWrites) || !a.ui.settingBool(failedBannerSetting, true) {
		return
	}
	op := failed[0]
	w := min(76, sw-4)
	r := render.Rect{X: sw - w - 1, Y: 1, W: w, H: 5}
	if _, news := a.queue.shown(time.Now()); news {
		r.Y = 5 // below the message that arrived
	}
	a.screen.DrawBox(r, pal.Crimson, pal.Surface, true)
	x, end := r.X+2, r.X+w-2
	a.screen.DrawTruncated(x, r.Y+1, w-4, "Not saved: "+a.whatOf(op.Change())+".", pal.Crimson, pal.Surface, vt.AttrBold)
	a.screen.DrawTruncated(x, r.Y+2, w-4, domain.HideSecrets(domain.FirstLine(a.whyNotSaved(op.Change(), op.Err()))), pal.Text, pal.Surface, 0)
	pill := func(label, id string, bg vt.Color) {
		x = a.screen.DrawBadgeHitZone(x, r.Y+3, end, label, pal.Bg, bg, true, "shell", "badge", id, int(op.ID())) + 1
	}
	pill("Retry", "write.retry", pal.Emerald)
	pill(wayToDrop(op.Err()), "write.dismiss", pal.Amber)
	pill("Open", "write.open", pal.Sky)
	if more := len(failed) - 1; more > 0 {
		pill(fmt.Sprintf("%d more", more), "ui.page.writes", pal.TextDim)
	}
}

// writeAction runs what the owner does with a write: with the one that he names, or else with the
// oldest that failed.
func (a *App) writeAction(actionID string, args map[string]any) (dispatch.Result, error) {
	if actionID == "ui.page.writes" {
		a.switchPage(pageWrites)
		return dispatch.Result{Message: "Page -> Pending writes"}, nil
	}
	if actionID == "write.list" {
		all := a.pendingWrites()
		lines := make([]string, len(all))
		for i, w := range all {
			lines[i] = "Being saved: " + w.What
			if w.Failed {
				lines[i] = "Not saved: " + w.What + ". " + w.Why
			}
		}
		if len(all) == 0 {
			lines = []string{"Everything is saved"}
		}
		return dispatch.Result{ActionID: actionID, Message: strings.Join(lines, "\n"), Data: all}, nil
	}
	id := strings.TrimSpace(domain.FormatValue(args["id"]))
	i := slices.IndexFunc(a.store.Writes(), func(op optimistic.PendingOp) bool {
		if id == "" {
			return op.Phase() == optimistic.Failed
		}
		return strconv.FormatUint(uint64(op.ID()), 10) == id
	})
	if i < 0 {
		return dispatch.Result{Message: "There is no such write any more"}, nil
	}
	op := a.store.Writes()[i]
	what := a.whatOf(op.Change())
	if actionID == "write.open" {
		if _, ok := a.store.Latest().Record(op.Ref()); !ok {
			return dispatch.Result{Message: "It was never saved, so there is nothing to open"}, nil
		}
		a.openRecordShow(op.Ref())
		return dispatch.Result{}, nil
	}
	if op.Phase() != optimistic.Failed {
		return dispatch.Result{Message: "Still being saved: " + what}, nil
	}
	if !a.queue.byUser() {
		return dispatch.Result{}, errors.New("only the owner can say what becomes of his change")
	}
	if actionID == "write.retry" {
		if _, err := a.store.RetryWrite(context.Background(), op.ID()); err != nil {
			return dispatch.Result{}, err
		}
		a.refreshCacheIfNeeded()
		return dispatch.Result{Message: "Trying again to save " + what}, nil
	}
	a.store.DismissWrite(op.ID())
	return dispatch.Result{Message: "Given up: " + what}, nil
}

func (u *uiState) writesInNavigation() bool { return u.settingBool(domain.WritesPageSetting, true) }

func (u *uiState) writesPickerItems() []picker.Item {
	if !u.writesInNavigation() {
		return nil
	}
	return []picker.Item{{
		ID: "page:" + string(pageWrites), Label: "⇡ Pending writes (Not Saved Yet, or Not at All)", Badge: "page",
		Detail: "Every change of yours that is still being saved, and each that could not be", Color: "sky",
	}}
}
