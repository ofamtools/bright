package app

import (
	"cmp"
	"strings"
	"time"

	"bright/internal/domain"
	"bright/internal/keymap"
	"bright/internal/page"
	"bright/internal/page/reply"
	"bright/internal/render"
)

const (
	replyInCard = "card" // the expanded card modal
	replyDocked = "dock" // the bottom of a page that does not list the thread
)

// startReply opens the reply box below a thread, in the list or card that shows it. A pane
// is not a thread, so it keeps the composer or the prompt dialog.
func (a *App) startReply(rec domain.Record) {
	inCard := a.ui.overlay == overlayCard
	if rec.Kind == "pane" {
		if inCard {
			a.closeCardModal()
		}
		a.promptPane(rec)
		return
	}
	t := reply.Target{Thread: rec.Ref(), Place: replyInCard}
	slides := a.settingBool("ui.reply_slide", true)
	if !inCard {
		if a.tasksModalOpen() {
			a.closeTasksModal()
		}
		t.Host, t.Place = a.replyHost(), string(a.ui.page)
		if !a.selectThread(t) {
			// No slide here: it would resize the terminals on the page in every frame.
			t.Place, slides = replyDocked+t.Place, false
		}
	}
	a.resetPrefixes()
	a.reply.Open(t, time.Now(), slides)
	a.setInsert(true)
}

func (a *App) promptPane(rec domain.Record) {
	alive := a.paneAlive(rec.ID)
	if a.ui.page != pageFeed {
		a.openPanePrompt(rec, alive)
		return
	}
	a.ui.composerTaskID = rec.StringProp("taskId")
	if alive {
		a.ui.composerTgt = rec.ID
		a.setStatus("Replying to "+a.paneTitleByID(rec.ID)+" (1 prompt — resets to New pane after send)", false)
	} else {
		a.ui.composerTgt = ""
		a.setStatus("Original pane exited — replying in New pane", false)
	}
	a.setInsert(true)
}

func (a *App) openPanePrompt(rec domain.Record, alive bool) {
	title := "Reply (New pane — original exited)"
	if alive {
		title = "Reply to " + truncateTitle(cmp.Or(a.paneTitleByID(rec.ID), rec.ID), 36)
	}
	hint := "Enter send reply · alt+enter newline · Esc cancel"
	a.openInputDialog(title, hint, "", func(val string) {
		text := strings.TrimSpace(val)
		if text == "" {
			a.setStatus("Reply cancelled (empty text)", false)
			return
		}
		if alive {
			a.runAction("pane.send", map[string]any{"id": rec.ID, "text": text})
		} else {
			a.runAction("pane.spawn", map[string]any{
				"harness": cmp.Or(rec.StringProp("harness"), a.defaultHarness()),
				"taskId":  rec.StringProp("taskId"),
				"prompt":  text,
			})
		}
		a.reloadCache()
	})
}

func (a *App) paneAlive(id string) bool {
	if id == "" || a.mux == nil {
		return id != ""
	}
	p, ok := a.mux.Get(id)
	return ok && p.Alive
}

func (a *App) reloadCache() {
	a.ui.cache.epoch = -1
	a.refreshCacheIfNeeded()
}

// replyHost is the record whose own list the current page shows, if it shows one.
func (a *App) replyHost() domain.Ref {
	switch a.ui.page {
	case pageTasks:
		task, _ := a.hubTask()
		return task.Ref()
	case pageShow:
		return a.ui.showRef
	}
	return domain.Ref{}
}

// threadRows are the records that the cursor moves through, on a page drawn by App methods.
func (a *App) threadRows() []domain.Record {
	var rows []domain.Record
	switch a.ui.page {
	case pageFeed:
		if !a.ui.feedSignalsView {
			return a.filteredTurns()
		}
	case pageTasks:
		if a.hubFocused() {
			task, _ := a.hubTask()
			return a.hubRows(task)
		}
	case pageShow:
		for _, it := range a.showPageItems() {
			rows = append(rows, it.node.Record)
		}
	}
	return rows
}

// selectThread puts the cursor on the target's thread, wherever a refresh moved it. It is
// false when the page no longer lists the thread.
func (a *App) selectThread(t reply.Target) bool {
	if a.replyHost() != t.Host {
		return false
	}
	if f, hosted := a.hostedFacts(); hosted {
		if f.Insets && f.Focused.Ref() != t.Thread {
			rec, _ := a.storedRecord(t.Thread)
			a.tellShown(page.Show{Record: rec})
			f, _ = a.hostedFacts()
		}
		return f.Insets && f.Focused.Ref() == t.Thread
	}
	if a.ui.page == pageShow && t.Host == t.Thread {
		return true // the thread is the page's header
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
	if a.ui.page != pageTasks || a.replyHost() == t.Host {
		return
	}
	for i, task := range a.visibleTasks() {
		if task.Ref() == t.Host {
			a.ui.taskIdx = i
		}
	}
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
		if a.ui.majorMode == "insert" {
			a.setInsert(false)
		}
		a.setStatus("The thread is not here any more: reply closed, draft kept", true)
	}
}

// strayKey is true for a key still meant for a reply box that just went away.
func (a *App) strayKey(k keymap.Key) bool {
	return a.reply.Stray(time.Now()) && k.Name != "paste_start" && k.Name != "paste_end"
}

func (a *App) replyStays(t reply.Target) bool {
	if _, exists := a.storedRecord(t.Thread); !exists {
		return false
	}
	if a.reply.Editing() && a.ui.majorMode != "insert" {
		return false
	}
	overlay, here := a.ui.overlay, string(a.ui.page)
	switch {
	case t.Place == replyInCard:
		return overlay == overlayCard && a.ui.cardModalRef == t.Thread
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
	return a.ui.overlay == overlayNone || (t.Place == replyInCard && a.ui.overlay == overlayCard)
}

func (a *App) replyKey(k keymap.Key) {
	switch k.Name {
	case "esc":
		a.closeReply()
	case "alt+enter", "shift+enter", "ctrl+j":
		a.reply.Type('\n')
	case "enter", "ctrl+s":
		if a.ui.pasting {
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
	a.setInsert(false)
}

func (a *App) sendReply() {
	text := strings.TrimSpace(a.reply.Text())
	if text == "" {
		a.setStatus("Reply cancelled (empty text)", false)
		a.closeReply()
		return
	}
	t, _ := a.reply.Target()
	a.recordPromptHistory(text)
	a.saveComposerDraft()
	if a.runAction("turn.reply", map[string]any{"id": t.Thread.ID, "text": text}) != nil {
		return // the text stays in the box
	}
	a.reply.Clear()
	a.closeReply()
	a.reloadCache()
	// The feed card turns to the new prompt once the box is gone.
	if rec, ok := a.storedRecord(t.Thread); ok {
		delete(a.ui.feedPaneTurnIdx, rec.StringProp("paneId"))
	}
	// A reply can move its thread in the list.
	t.Host = a.replyHost()
	a.selectThread(t)
}

// replyRecipient names who gets the reply. It is true when that pane is still to be made.
func (a *App) replyRecipient(thread domain.Ref) (string, bool) {
	rec, _ := a.storedRecord(thread)
	pane := rec.StringProp("paneId")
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
	box := a.replyInset(replyDocked+string(a.ui.page), pal)
	h := box.Height(t.Thread, r.W, r.H/2)
	r.H -= h
	box.Draw(t.Thread, render.Rect{X: r.X, Y: r.Y + r.H, W: r.W, H: h})
	return r
}
