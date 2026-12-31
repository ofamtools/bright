package app

import (
	"cmp"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/reply"
	"ofam.dev/mabuchii/internal/render"
)

const (
	replyInCard = "card" // the expanded card modal
	replyDocked = "dock" // the bottom of a page that does not list the thread
)

// startReply opens the reply box below a thread or a pane, in the list or card that shows it.
func (a *App) startReply(rec domain.Record) {
	inCard := a.ui.showsOverlay(overlayCard)
	t := reply.Target{Thread: rec.Ref(), Place: replyInCard}
	slides := a.ui.settingBool("ui.reply_slide", true)
	if !inCard {
		if a.ui.tasksModalOpen() {
			a.closeTasksModal()
		}
		t.Host, t.Place = a.replyHost(), string(a.ui.currentPage())
		if !a.selectThread(t) {
			// No slide here: it would resize the terminals on the page in every frame.
			t.Place, slides = replyDocked+t.Place, false
		}
	}
	a.resetPrefixes()
	a.reply.Open(t, time.Now(), slides)
	a.ui.setInsert(true)
}

// replyPaneID is the pane that gets a reply to a record: a pane itself, or the pane of a thread.
func replyPaneID(rec domain.Record) string {
	if rec.Kind == "pane" {
		return rec.ID
	}
	return rec.StringProp("paneId")
}

// replyAction is what sends a reply. A pane that has exited gets a new one in its place.
func (a *App) replyAction(to domain.Ref, text string) (string, map[string]any) {
	switch {
	case to.Kind != "pane":
		return "turn.reply", map[string]any{"id": to.ID, "text": text}
	case a.paneAlive(to.ID):
		return "pane.send", map[string]any{"id": to.ID, "text": text}
	}
	rec, _ := a.lib.storedRecord(to)
	return "pane.spawn", map[string]any{
		"harness": cmp.Or(rec.StringProp("harness"), a.ui.defaultHarness()),
		"taskId":  rec.StringProp("taskId"),
		"prompt":  text,
	}
}

func (a *App) paneAlive(id string) bool {
	if id == "" || a.mux == nil {
		return id != ""
	}
	p, ok := a.livePane(id)
	return ok && p.Alive
}

func (a *App) reloadCache() {
	a.ui.forgetLoaded()
	a.refreshCacheIfNeeded()
	if cur := a.ui.currentOverlay(); (cur == overlayHelp || cur == overlayActions || cur == overlayPalette) && a.over.dialogOpen() {
		a.tellOpenModal(picker.Refresh())
	}
}

// replyHost is the record whose own list the current page shows, if it shows one.
func (a *App) replyHost() domain.Ref {
	switch a.ui.currentPage() {
	case pageTasks:
		if id := a.tasksFacts().Extra["task"]; id != "" {
			return domain.Ref{Kind: "task", ID: id}
		}
		return domain.Ref{}
	case pageShow:
		return a.showRef()
	}
	return domain.Ref{}
}

// threadRows are the records that the cursor moves through, on a page drawn by App methods.
func (a *App) threadRows() []domain.Record {
	return nil
}

// selectThread puts the cursor on the target's thread, wherever a refresh moved it. It is
// false when the page no longer lists the thread.
func (a *App) selectThread(t reply.Target) bool {
	if a.replyHost() != t.Host {
		return false
	}
	if f, hosted := a.hostedFacts(); hosted {
		if f.Insets && f.Focused.Ref() != t.Thread {
			rec, _ := a.lib.storedRecord(t.Thread)
			a.tellShown(page.Show{Record: rec})
			f, _ = a.hostedFacts()
		}
		return f.Insets && f.Focused.Ref() == t.Thread
	}
	rows := a.threadRows()
	m := a.motionTarget(a.baseFacts())
	if at := motionTargetPos(m); at >= 0 && at < len(rows) && rows[at].Ref() == t.Thread {
		return true
	}
	for i, rec := range rows {
		if rec.Ref() == t.Thread {
			a.selectIndex(m, i)
			return true
		}
	}
	return false
}

// selectReplyTask keeps the task selected whose thread is being answered.
func (a *App) selectReplyTask(t reply.Target) {
	if !a.ui.onPage(pageTasks) || a.replyHost() == t.Host {
		return
	}
	a.tell(pageTasks, page.Show{Record: domain.Record{Kind: t.Host.Kind, ID: t.Host.ID}})
}

// settleReply keeps the box with its thread after the data or the page changed, or closes it.
func (a *App) settleReply() {
	t, open := a.reply.Target()
	if !open || a.replyStays(t) {
		return
	}
	typing := a.reply.Editing()
	a.reply.Drop(time.Now())
	if typing {
		if a.ui.typing() {
			a.ui.setInsert(false)
		}
		a.ui.setStatus("The thread is not here any more: reply closed, draft kept", true)
	}
}

// strayKey is true for a key still meant for a reply box that just went away.
func (a *App) strayKey(k keymap.Key) bool {
	return a.reply.Stray(time.Now()) && !k.IsMouse() && k.Name != "paste_start" && k.Name != "paste_end"
}

func (a *App) replyStays(t reply.Target) bool {
	if _, exists := a.lib.storedRecord(t.Thread); !exists {
		return false
	}
	if a.reply.Editing() && !a.ui.typing() {
		return false
	}
	overlay, here := a.ui.currentOverlay(), string(a.ui.currentPage())
	switch {
	case t.Place == replyInCard:
		return overlay == overlayCard && a.cardModalRef() == t.Thread
	case t.Place == replyDocked+here:
		return true
	case t.Place != here:
		return false
	case overlay != overlayNone:
		return true
	case !a.reply.Editing():
		// The cursor is free again while the box closes.
		rec, _ := a.focusedRecord()
		return rec.Ref() == t.Thread
	}
	a.selectReplyTask(t)
	return a.selectThread(t)
}

// replyFocused is true while typed text goes to the reply box.
func (a *App) replyFocused() bool {
	if !a.reply.Editing() {
		return false
	}
	t, _ := a.reply.Target()
	return !a.ui.hasOverlay() || (t.Place == replyInCard && a.ui.showsOverlay(overlayCard))
}

func (a *App) replyKey(k keymap.Key) {
	switch k.Name {
	case "esc":
		a.closeReply()
	case "enter", "ctrl+s":
		if a.ui.isPasting() {
			a.reply.Type('\n')
			return
		}
		a.sendReply()
	default:
		if k.Rune != 0 {
			a.reply.Type(k.Rune)
		}
	}
}

func (a *App) closeReply() {
	a.reply.Close(time.Now())
	a.ui.setInsert(false)
}

func (a *App) sendReply() {
	text := strings.TrimSpace(a.stripPromptText(a.reply.Text()))
	if text == "" {
		a.ui.setStatus("Reply cancelled (empty text)", false)
		a.closeReply()
		return
	}
	t, _ := a.reply.Target()
	a.recordPromptHistory(text)
	a.saveComposerDraft()
	action, args := a.replyAction(t.Thread, text)
	if rec, ok := a.lib.storedRecord(t.Thread); ok && !a.paneAlive(replyPaneID(rec)) && a.ui.promptLaunchPickerEnabled() {
		a.closeReply()
		projID := a.lib.resolveLaunchProjectID("", rec.Ref(), domain.Ref{Kind: "task", ID: rec.StringProp("taskId")})
		var cwd string
		if origPane, pok := a.lib.storedRecord(domain.Ref{Kind: "pane", ID: replyPaneID(rec)}); pok {
			cwd = origPane.StringProp("cwd")
		}
		harnessHint := cmp.Or(rec.StringProp("harness"), a.ui.defaultHarness())
		a.openPromptLaunchDialog(form.LaunchAsk{
			Title:         "Reply (New Agent Pane)",
			Subtitle:      truncateTitle(text, 60),
			PromptPreview: a.fixedLaunchPromptPreview(text, harnessHint),
			ProfileID:     a.defaultLaunchProfileID("", harnessHint),
			ProjectID:     projID,
			Cwd:           cwd,
		}, func(chosen form.LaunchConfirmed) {
			a.lib.applyChosenLaunchArgs(args, chosen)
			res, err := a.runActionResult(action, args, "tui")
			if err != nil {
				return
			}
			a.reply.Clear()
			a.reloadCache()
			a.finishReplySubmit(t, action, args, res)
		})
		return
	}
	res, err := a.runActionResult(action, args, "tui")
	if err != nil {
		return // the text stays in the box
	}
	a.reply.Clear()
	a.closeReply()
	a.reloadCache()
	a.finishReplySubmit(t, action, args, res)
}

func replyResultPaneAndTurn(actionID string, args map[string]any, res dispatch.Result) (paneID, turnID string) {
	switch actionID {
	case "pane.send":
		if tr, ok := res.Done.(domain.Record); ok && tr.Kind == "turn" {
			return cmp.Or(tr.StringProp("paneId"), domain.FormatValue(args["id"])), tr.ID
		}
		return domain.FormatValue(args["id"]), ""
	case "turn.reply":
		if tr, ok := res.Done.(domain.Record); ok && tr.Kind == "turn" {
			return tr.StringProp("paneId"), tr.ID
		}
	case "task.send_prompt":
		if m, ok := res.Done.(map[string]any); ok {
			return domain.FormatValue(m["paneId"]), domain.FormatValue(m["turnId"])
		}
	case "pane.spawn":
		if pRec, ok := res.Data.(domain.Record); ok && pRec.Kind == "pane" {
			return pRec.ID, ""
		}
	}
	return "", ""
}

// advancePaneCardsToLatestTurn notifies hosted pages (and an open expanded card modal) that
// the owner just submitted a reply/prompt to paneID, so pane and lane cards advance to the
// newly started latest turn unless ui.reply_advances_to_latest_turn is disabled.
func (a *App) advancePaneCardsToLatestTurn(paneID, turnID string) {
	if paneID == "" || !a.ui.settingBool(domain.ReplyAdvancesToLatestTurnSetting, true) {
		return
	}
	in := page.PaneReplied{PaneID: paneID, TurnID: turnID}
	for _, id := range []pageID{pageFeed, pageTasks, pageByPane, pageAgents} {
		a.tell(id, in)
	}
	if a.ui.showsOverlay(overlayCard) {
		a.tellModal(overlayCard, in)
	}
}

func (a *App) finishReplySubmit(t reply.Target, action string, args map[string]any, res dispatch.Result) {
	pid, turnID := replyResultPaneAndTurn(action, args, res)
	if pid == "" {
		if rec, ok := a.lib.storedRecord(t.Thread); ok {
			pid = replyPaneID(rec)
		}
	}
	if pid != "" && (action == "pane.send" || (a.ui.inTerminal() && a.ui.attachedPane() == pid)) {
		a.markLivePaneRead(pid)
	}
	a.advancePaneCardsToLatestTurn(pid, turnID)
	if a.ui.settingBool(domain.ReplyAdvancesToLatestTurnSetting, true) && turnID != "" {
		nextRef := domain.Ref{Kind: "turn", ID: turnID}
		if t.Place == replyInCard && a.ui.showsOverlay(overlayCard) {
			a.reply.Retarget(nextRef)
			return
		}
		if a.ui.onPage(pageFeed) || a.ui.onPage(pageTasks) {
			next := t
			next.Host = a.replyHost()
			next.Thread = nextRef
			if a.selectThread(next) {
				a.reply.Retarget(nextRef)
				return
			}
		}
	}
	// A reply can move its thread in the list.
	t.Host = a.replyHost()
	a.selectThread(t)
}

// replyRecipient names who gets the reply. It is true when that pane is still to be made.
func (a *App) replyRecipient(thread domain.Ref) (string, bool) {
	rec, _ := a.lib.storedRecord(thread)
	pane := replyPaneID(rec)
	switch {
	case a.paneAlive(pane):
		return cmp.Or(a.paneTitleByID(pane), pane), false
	case pane != "":
		return "New pane, original exited", true
	}
	return "New pane", true
}

// replyInset is the reply box for the page or card at place. It is no inset when the box is
// not open there.
func (a *App) replyInset(place string, pal render.Palette) page.Inset {
	t, open := a.reply.Target()
	if !open || t.Place != place {
		return page.Inset{}
	}
	size := func(w, room int) (now, full int) {
		return a.reply.Height(w, room), a.reply.FullHeight(w, room)
	}
	return page.NewInset(t.Thread, size, func(r render.Rect) {
		to, fresh := a.replyRecipient(t.Thread)
		a.reply.Draw(page.Canvas{Screen: a.screen, Area: r, Palette: pal, Live: a.replyFocused()}, to, fresh)
	})
}

// dockReply draws the box at the bottom of a page that does not list the thread, and
// returns what is left for the page.
func (a *App) dockReply(r render.Rect, pal render.Palette) render.Rect {
	t, _ := a.reply.Target()
	box := a.replyInset(replyDocked+string(a.ui.currentPage()), pal)
	h := box.Height(t.Thread, r.W, r.H/2)
	r.H -= h
	box.Draw(t.Thread, render.Rect{X: r.X, Y: r.Y + r.H, W: r.W, H: h})
	return r
}
