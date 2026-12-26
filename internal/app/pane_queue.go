package app

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"bright/internal/dispatch"
	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/mux"
	"bright/internal/page"
	"bright/internal/page/input"
	"bright/internal/page/messages"
	"bright/internal/render"
	"bright/internal/store"
	"bright/internal/vt"
)

const (
	// visitTime is how long a pane has to have the focus before leaving it asks about its
	// messages. Passing over panes is no visit. Attaching always is.
	visitTime = 1500 * time.Millisecond
	// noticeTime is how long the corner shows a new message.
	noticeTime = 6 * time.Second
	// awayTime without a key means that the user was away.
	awayTime = 5 * time.Minute
	// hereTime after the last key or click, the user is no longer in a pane, also if the app
	// still shows it.
	hereTime = 2 * time.Minute
	// attendEvery is how often the daemon hears which pane the user is in.
	attendEvery = 2 * time.Second
)

// paneQueue is what the app remembers about the messages that wait for panes.
type paneQueue struct {
	remote atomic.Bool // the key comes from app.send, not from the user

	loaded bool
	epoch  int64
	open   map[string][]domain.Record
	checks messageChecks

	pane     string // where the user is
	attached bool
	since    time.Time
	asked    map[string]bool // messages of this visit that the user has seen the question for

	seen     map[string]bool // messages that arrived already; nil before the first look
	notice   domain.Record
	until    time.Time
	lastKey  time.Time
	attendAt time.Time
}

func newPaneQueue() *paneQueue {
	return &paneQueue{open: map[string][]domain.Record{}, asked: map[string]bool{}}
}

func (q *paneQueue) byUser() bool { return !q.remote.Load() }

func (q *paneQueue) asRemote(run func()) {
	q.remote.Store(true)
	defer q.remote.Store(false)
	run()
}

func (q *paneQueue) stale(epoch int64) bool { return !q.loaded || q.epoch != epoch }

func (q *paneQueue) load(epoch int64, open []domain.Record, checks messageChecks) {
	q.checks = checks
	q.loaded, q.epoch, q.open = true, epoch, map[string][]domain.Record{}
	for _, rec := range open {
		id := rec.StringProp("paneId")
		q.open[id] = append(q.open[id], rec)
	}
}

func (q *paneQueue) of(paneID string) []domain.Record { return q.open[paneID] }

func (q *paneQueue) found() messageChecks { return q.checks }

func (q *paneQueue) panes() []string {
	ids := make([]string, 0, len(q.open))
	for id := range q.open {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// arrived returns the newest message that was not there before. What waits at the start is
// not news.
func (q *paneQueue) arrived() (domain.Record, bool) {
	first := q.seen == nil
	if first {
		q.seen = map[string]bool{}
	}
	var newest domain.Record
	for _, recs := range q.open {
		for _, rec := range recs {
			if !q.seen[rec.ID] && (newest.ID == "" || rec.CreatedAt.After(newest.CreatedAt)) {
				newest = rec
			}
			q.seen[rec.ID] = true
		}
	}
	return newest, !first && newest.ID != ""
}

func (q *paneQueue) show(rec domain.Record, now time.Time) {
	q.notice, q.until = rec, now.Add(noticeTime)
}
func (q *paneQueue) shown(now time.Time) (domain.Record, bool) {
	return q.notice, now.Before(q.until)
}

// expired is true once, when the notice has to go.
func (q *paneQueue) expired(now time.Time) bool {
	if q.until.IsZero() || now.Before(q.until) {
		return false
	}
	q.until = time.Time{}
	return true
}

// move notes where the user is now. It returns the pane that they left, if they were in one,
// and the messages of that visit that they were asked about already.
func (q *paneQueue) move(pane string, attached bool, now time.Time) (left string, asked map[string]bool) {
	asked = q.asked
	switch {
	case q.pane == "":
	case pane != q.pane && (q.attached || now.Sub(q.since) >= visitTime), q.attached && !attached:
		left = q.pane
	}
	if pane != q.pane {
		q.since = now
	}
	if pane != q.pane && pane != "" || attached && !q.attached {
		q.asked = map[string]bool{} // another visit, so the question may come again
	}
	q.pane, q.attached = pane, attached
	return left, asked
}

func (q *paneQueue) noteAsked(recs []domain.Record) {
	for _, rec := range recs {
		q.asked[rec.ID] = true
	}
}

// keyed notes a key of the user and reports whether they were away before it.
func (q *paneQueue) keyed(now time.Time) bool {
	back := now.Sub(q.lastKey) >= awayTime
	q.lastKey = now
	return back
}

// attendDue is false when the user is not at the keys: an open app must not stop messages.
func (q *paneQueue) attendDue(now time.Time) bool {
	if now.Sub(q.attendAt) < attendEvery || now.Sub(q.lastKey) >= hereTime {
		return false
	}
	q.attendAt = now
	return true
}

// handleRemoteKey handles a key that an agent sent with app.send.
func (a *App) handleRemoteKey(k keymap.Key) {
	a.queue.asRemote(func() { a.handleKey(k) })
}

// paneMessages are the messages for a pane that are not sent yet, the oldest first.
func (a *App) paneMessages(paneID string) []domain.Record {
	a.loadPaneMessages()
	return a.queue.of(paneID)
}

func (a *App) loadPaneMessages() {
	epoch := a.ui.cacheEpoch()
	if !a.queue.stale(epoch) {
		return
	}
	open := a.ui.cachedRecords("message", func(rec domain.Record) bool {
		state := rec.StringProp("state")
		return state == domain.MessageWaiting || state == domain.MessageApproved
	})
	slices.SortFunc(open, func(x, y domain.Record) int {
		return cmp.Or(x.CreatedAt.Compare(y.CreatedAt), strings.Compare(x.ID, y.ID))
	})
	a.queue.load(epoch, open, a.loadMessageChecks(open))
}

func isWaiting(rec domain.Record) bool { return rec.StringProp("state") == domain.MessageWaiting }

// needsOkay is false for messages that go by themselves. The record comes from paneMessages.
func (a *App) needsOkay(rec domain.Record) bool {
	if !isWaiting(rec) {
		return false
	}
	if a.queue.found().isHeld(rec.ID) {
		return true
	}
	if a.lettingThrough() {
		return false
	}
	own := ""
	if pane, ok := a.savedPaneByID(rec.StringProp("paneId")); ok {
		own = pane.StringProp("messageQueue")
	}
	return domain.QueueMode(a.ui.settingValue(domain.MessageQueueSetting, ""), own) == domain.QueueAsk
}

// messagesWaiting counts only messages for panes that run.
func (a *App) messagesWaiting() int {
	a.loadPaneMessages()
	n := 0
	for _, id := range a.queue.panes() {
		if !a.paneRuns(id) {
			continue
		}
		for _, rec := range a.queue.of(id) {
			if isWaiting(rec) {
				n++
			}
		}
	}
	return n
}

func (a *App) paneRuns(id string) bool {
	if a.mux == nil {
		return false
	}
	info, ok := a.mux.Get(id)
	return ok && info.Alive
}

// queuePalette is the theme for a pane with messages. Without one, the normal theme stays.
func (a *App) queuePalette(pal render.Palette) (render.Palette, bool) {
	id := a.ui.settingValue(domain.PaneQueueThemeSetting, store.QueueTheme)
	if id == "" {
		return pal, false
	}
	theme, ok := a.ui.theme(id)
	if !ok {
		return pal, false
	}
	own := render.PaletteFromRecord(theme)
	if own.Accent == pal.Focus {
		own.Accent = pal.Amber // the focus colour means only focus
	}
	return own, true
}

func (a *App) paneWaiting(paneID string) page.Waiting {
	recs := a.paneMessages(paneID)
	if len(recs) == 0 {
		return page.Waiting{}
	}
	pal := a.ui.currentPalette()
	own, themed := a.queuePalette(pal)
	return page.Waiting{Count: len(recs), Newest: recs[len(recs)-1], Themed: themed, Mark: a.paneQueueAccent(pal), Bg: own.Bg}
}

func (a *App) paneQueueAccent(pal render.Palette) vt.Color {
	if own, ok := a.queuePalette(pal); ok {
		return own.Accent
	}
	return pal.Amber
}

// queueBg is the background of a pane's terminal.
func (a *App) queueBg(paneID string, pal render.Palette) vt.Color {
	if len(a.paneMessages(paneID)) > 0 {
		if own, ok := a.queuePalette(pal); ok {
			return own.Bg
		}
	}
	return pal.Bg
}

// waitingMark is put before a pane's name in pickers.
func (a *App) waitingMark(paneID string) string {
	if n := len(a.paneMessages(paneID)); n > 0 {
		return fmt.Sprintf("✉ %d  ", n)
	}
	return ""
}

// paneHere is the pane that the user is in: the one that gets the keys, or the one with the
// focus on the Agents page.
func (a *App) paneHere() (id string, attached bool) {
	id, attached = a.ui.attachedTerminal()
	if id != "" || !attached && !(a.ui.onPage(pageAgents) && a.agentTerminalsFocused()) {
		return id, attached
	}
	panes := a.visibleWorkspacePanes()
	if at := a.agentPane(); at >= 0 && at < len(panes) {
		id = panes[at].ID
	}
	return id, attached
}

// settlePaneQueue runs after every key and click. If the user has left a pane with messages,
// it asks what to do with them.
func (a *App) settlePaneQueue() {
	if a.quit.Load() || a.mux == nil {
		return
	}
	id, attached := a.paneHere()
	if !attached && (a.ui.hasOverlay() || a.keymap.Pending() != "" || a.ui.isWinPrefixPending()) {
		return // on the way somewhere
	}
	left, asked := a.queue.move(id, attached, time.Now())
	if left == "" || !a.paneRuns(left) {
		return
	}
	var ask []domain.Record
	fresh := false
	for _, rec := range a.paneMessages(left) {
		if a.needsOkay(rec) {
			ask = append(ask, rec)
			fresh = fresh || !asked[rec.ID]
		}
	}
	if !fresh {
		return
	}
	back := ""
	if attached {
		back = id // the keys must go to the question, and then to the terminal again
		a.ui.detachTerminal()
	}
	a.askAboutMessages(left, ask, back)
}

func (a *App) askAboutMessages(paneID string, recs []domain.Record, back string) {
	a.queue.noteAsked(recs)
	info, _ := a.mux.Get(paneID)
	a.openDialog(overlayMessages, messages.Spec(messages.Options{
		Pane: cmp.Or(a.paneTitleByID(paneID), "this pane"), Messages: recs, Accent: a.paneQueueAccent(a.ui.currentPalette()), Opened: time.Now(),
		Unsent: info.Unsent, Unsure: info.Box != mux.BoxEmpty,
		Held: a.queue.found().heldFor(), Flagged: a.queue.found().flaggedFor(),
	}), func(answer any) { a.answerMessages(paneID, back, answer) })
}

func (a *App) answerMessages(paneID, back string, answer any) {
	again := func() {
		if recs := a.messagesToReview(paneID); len(recs) > 0 {
			a.askAboutMessages(paneID, recs, back)
			return
		}
		a.returnToTerminal(back)
	}
	switch answer := answer.(type) {
	case messages.Send:
		sent := 0
		for _, rec := range answer.Messages {
			if a.messageAction("message.approve", map[string]any{"id": rec.ID, "text": rec.StringProp("text"), "now": answer.Now}) {
				sent++
			}
		}
		a.returnToTerminal(back)
		if sent == len(answer.Messages) {
			a.setStatus(a.sendNote(paneID, sent, answer.Now), false)
		}
	case messages.Wait:
		a.returnToTerminal(back)
		if n := len(a.paneMessages(paneID)); n > 0 {
			a.setStatus(fmt.Sprintf("%s for %s · g n to look again", countMessages(n, "waits", "wait"), a.paneTitleByID(paneID)), false)
		}
	case messages.Drop:
		if answer.Message.StringProp("state") == domain.MessageSent {
			a.forgetFlag(answer.Message.ID)
			return
		}
		a.messageAction("message.drop", map[string]any{"id": answer.Message.ID})
	case messages.Edit:
		text := answer.Message.StringProp("text")
		a.openInput(input.Prompt{Title: "Edit message", Hint: "Enter save · shift+enter / alt+enter newline · Esc cancel", Text: text, ExpandMode: input.ExpandAlways}, false, func(edited string) {
			if edited != text {
				a.messageAction("message.edit", map[string]any{"id": answer.Message.ID, "text": edited})
			}
			again()
		}, again)
	}
}

func (a *App) returnToTerminal(paneID string) {
	if paneID != "" && a.paneRuns(paneID) {
		a.attachLivePane(paneID)
	}
}

func (a *App) sendNote(paneID string, n int, now bool) string {
	info, _ := a.mux.Get(paneID)
	what, to := countMessages(n, "goes", "go"), cmp.Or(a.paneTitleByID(paneID), "the pane")
	switch {
	case now:
		return what + " to " + to + " now"
	case info.Box != mux.BoxEmpty:
		return what + " to " + to + " when your text there is sent or cleared"
	}
	return what + " to " + to + " when it is free"
}

func countMessages(n int, one, many string) string {
	if n == 1 {
		return "1 message " + one
	}
	return fmt.Sprintf("%d messages %s", n, many)
}

func (a *App) messageAction(id string, args map[string]any) bool {
	_, err := a.dispatcher.Execute(context.Background(), id, args)
	a.refreshCacheIfNeeded()
	if err != nil {
		a.setStatus(err.Error(), true)
	}
	return err == nil
}

// reviewMessages opens the messages of the pane the user is on, or else of the next pane.
func (a *App) reviewMessages(paneID string) (dispatch.Result, bool, error) {
	a.loadPaneMessages()
	if paneID == "" {
		paneID, _ = a.paneHere()
	}
	if len(a.messagesToReview(paneID)) == 0 {
		paneID = a.queue.found().nextPane()
		for _, id := range a.queue.panes() {
			if a.paneRuns(id) {
				paneID = id
				break
			}
		}
	}
	if paneID == "" {
		return dispatch.Result{Message: "No messages are waiting"}, true, nil
	}
	a.askAboutMessages(paneID, a.messagesToReview(paneID), "")
	return dispatch.Result{}, true, nil
}

// noteUserKey ends "let messages through" when the user is back.
func (a *App) noteUserKey(now time.Time) {
	if !a.queue.byUser() || !a.queue.keyed(now) || !a.lettingThrough() {
		return
	}
	if a.messageAction("message.let_through", map[string]any{"on": "false"}) {
		a.setStatus("Welcome back. Messages wait for your okay again.", false)
	}
}

func (a *App) lettingThrough() bool {
	return a.ui.settingValue(domain.LetMessagesSetting, "false") == "true"
}

// tickPaneQueue reports whether the screen has to be drawn again.
func (a *App) tickPaneQueue(now time.Time) bool {
	redraw := a.queue.expired(now)
	if desk, ok := a.mux.(interface{ Attend(string) error }); ok && a.queue.attendDue(now) {
		id, _ := a.paneHere()
		go func() { _ = desk.Attend(id) }() // an older daemon does not know this
	}
	return redraw
}

// drawMessageNotice shows a message that arrived for another pane, in a corner and without
// taking any key.
func (a *App) drawMessageNotice(sw int, pal render.Palette) {
	now := time.Now()
	a.loadPaneMessages()
	if rec, ok := a.queue.arrived(); ok && a.needsOkay(rec) {
		if here, _ := a.paneHere(); rec.StringProp("paneId") != here {
			a.queue.show(rec, now)
		}
	}
	rec, ok := a.queue.shown(now)
	if !ok || sw < 60 {
		return
	}
	accent := a.paneQueueAccent(pal)
	w := min(56, sw-4)
	r := render.Rect{X: sw - w - 1, Y: 1, W: w, H: 4}
	a.screen.DrawBox(r, accent, pal.Surface, true)
	from, to := domain.FirstLine(rec.StringProp("from")), a.paneTitleByID(rec.StringProp("paneId"))
	a.screen.DrawTruncated(r.X+2, r.Y+1, w-4, "✉ "+from+" → "+to, accent, pal.Surface, vt.AttrBold)
	const hint = "g n look"
	a.screen.DrawTruncated(r.X+2, r.Y+2, w-5-len(hint), domain.HideSecrets(domain.FirstLine(rec.StringProp("text"))), pal.Text, pal.Surface, 0)
	a.screen.DrawText(r.X+w-2-len(hint), r.Y+2, len(hint), hint, pal.Muted, pal.Surface, 0)
}

// messageBadge is the count for the top bar, or empty.
func (a *App) messageBadge() string {
	label := ""
	if n := a.messagesWaiting(); n > 0 {
		label = fmt.Sprintf("✉ %d", n)
	}
	if n := a.queue.found().count(); n > 0 {
		label = strings.TrimSpace(fmt.Sprintf("%s  %d flagged", label, n))
	}
	if a.lettingThrough() {
		label = strings.TrimSpace(label + " ✉ let through")
	}
	return label
}
