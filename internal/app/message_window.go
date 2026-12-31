package app

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/input"
	"ofam.dev/mabuchii/internal/page/messages"
	"ofam.dev/mabuchii/internal/page/picker"
)

// canReview is false for old messages of panes that ended, unless the user gave the okay: then
// they have to learn that it did not arrive.
func (a *App) canReview(rec domain.Record) bool {
	id := rec.StringProp("paneId")
	return id == "" || a.paneRuns(id) || rec.StringProp("note") == domain.NotePaneEnded
}

// runsIn says in words what gets a text that goes to a pane.
func (a *App) runsIn(paneID string) string {
	if paneID == "" {
		return "It is not certain which agent asked. Choose who gets the answer."
	}
	info, ok := a.livePane(paneID)
	switch {
	case !ok || !info.Alive:
		return "That pane has ended. Choose another pane."
	case info.Shell == mux.ShellPrompt:
		return "Goes to a plain shell: no agent is running."
	case info.Shell == mux.ShellProgram:
		return "Goes to a shell where a program is running."
	case strings.EqualFold(info.Harness, "shell"):
		return "Goes to a shell."
	}
	return "Goes to the agent there: " + cmp.Or(a.lib.harnessName(info.Harness), "unknown")
}

func (l *library) harnessName(id string) string {
	if rec, ok := l.storedRecord(domain.Ref{Kind: "harness", ID: id}); ok {
		return rec.Title()
	}
	return id
}

func (a *App) askAboutMessages(paneID string, recs []domain.Record, back string) {
	a.queue.noteAsked(recs)
	info, ok := a.livePane(paneID)
	name := cmp.Or(a.paneTitleByID(paneID), "this pane")
	if paneID == "" {
		name = "an agent"
	}
	a.openDialog(overlayMessages, messages.Spec(messages.Options{
		PaneID: paneID, Pane: name, Messages: recs, Accent: a.ui.paneQueueAccent(a.ui.currentPalette()), Opened: time.Now(),
		Runs: a.runsIn(paneID), Shell: info.Shell == mux.ShellPrompt, Nowhere: !ok || !info.Alive,
		Unsent: info.Unsent, Unsure: info.Box != mux.BoxEmpty,
		Held: a.queue.found().heldFor(), Flagged: a.queue.found().flaggedFor(),
	}), func(answer any) { a.answerMessages(paneID, back, answer) })
}

func (a *App) answerMessages(paneID, back string, answer any) {
	again := func() {
		if recs := a.mail.messagesToReview(paneID); len(recs) > 0 {
			a.askAboutMessages(paneID, recs, back)
			return
		}
		a.returnToTerminal(back)
	}
	switch answer := answer.(type) {
	case messages.Send:
		if !answer.Now && a.resolveUnsentTextMessages(answer.Messages, back) {
			return
		}
		for _, rec := range answer.Messages {
			args := map[string]any{"id": rec.ID, "text": rec.StringProp("text"), "now": answer.Now}
			if !a.windowAction("message.approve", args) {
				return
			}
		}
	case messages.Move:
		a.choosePane(answer.Message, true)
	case messages.Done:
		a.returnToTerminal(back)
		a.ui.setStatus(countMessages(answer.Sent, "was sent", "were sent"), false)
	case messages.Wait:
		a.returnToTerminal(back)
		if note := a.waitNote(paneID); note != "" {
			a.ui.setStatus(note, false)
		}
	case messages.Drop:
		if answer.Message.StringProp("state") == domain.MessageSent {
			a.forgetFlag(answer.Message.ID)
			return
		}
		if a.windowAction("message.drop", map[string]any{"id": answer.Message.ID}) {
			a.tellMessageWindow("said", "Deleted: "+domain.HideSecrets(answer.Message.Title()))
		}
	case messages.Edit:
		text := answer.Message.StringProp("text")
		a.openInput(input.Prompt{Title: "Edit message", Hint: "Enter save · shift+enter / alt+enter newline · Esc cancel", Text: text, ExpandMode: input.ExpandAlways}, false, func(edited string) {
			if edited != text {
				a.messageAction("message.edit", map[string]any{"id": answer.Message.ID, "text": edited})
			}
			again()
		}, again)
	case messages.ResolveBox:
		if a.paneInLiveMode(answer.Message.StringProp("paneId")) {
			a.returnToTerminal(back)
			return
		}
		a.openUnsentTextResolver([]domain.Record{answer.Message}, back)
	}
}

// waitNote says what still waits after the window closed, and for what.
func (a *App) waitNote(paneID string) string {
	recs := a.mail.paneMessages(paneID)
	if len(recs) == 0 {
		return ""
	}
	name := a.paneTitleByID(paneID)
	lookAgain := page.Hint("to look again", a.actionKey("ui.message.review", "g n"))
	for _, rec := range recs {
		if !isWaiting(rec) {
			return page.JoinHints(fmt.Sprintf("Not sent yet to %s: %s", name, rec.StringProp("note")), lookAgain)
		}
	}
	if paneID == "" {
		name = "an agent"
	}
	return page.JoinHints(fmt.Sprintf("%s for %s", countMessages(len(recs), "waits", "wait"), name), lookAgain)
}

func (a *App) returnToTerminal(paneID string) {
	if paneID != "" && a.paneRuns(paneID) {
		a.attachLivePane(paneID)
	}
}

func (a *App) tellMessageWindow(name, text string) {
	if a.ui.currentOverlay() == overlayMessages {
		a.tellOpenModal(page.Command{Name: name, Arg: text})
	}
}

// windowAction also shows a problem in the window, where the user looks.
func (a *App) windowAction(id string, args map[string]any) bool {
	_, err := a.execute(context.Background(), id, args)
	a.refreshCacheIfNeeded()
	if err != nil {
		a.ui.setStatus(err.Error(), true)
		a.tellMessageWindow("failed", "Not sent: "+err.Error())
	}
	return err == nil
}

// settleMessageWindow closes the window once all of its messages are sent.
func (a *App) settleMessageWindow() bool {
	if a.ui.currentOverlay() != overlayMessages {
		return false
	}
	a.tellMessageWindow("settle", "")
	return a.ui.currentOverlay() != overlayMessages
}

// choosePane asks which pane gets a message. inWindow keeps the message window beneath it.
func (a *App) choosePane(rec domain.Record, inWindow bool) {
	var items []picker.Item
	for _, p := range a.dispatcher.PanesFor(context.Background(), rec) {
		detail := cmp.Or(a.lib.harnessName(p.Harness), p.Harness)
		if p.Shell == mux.ShellProgram {
			detail = "a shell where a program is running"
		}
		if task := a.ui.taskTitleByID(p.TaskID); task != "" {
			detail += " · " + task
		}
		items = append(items, picker.Item{ID: p.ID, Label: p.Title, Badge: p.Status, Detail: a.mail.waitingMark(p.ID) + detail, Color: p.Status})
	}
	if len(items) == 0 {
		a.ui.setStatus("No agent is running that could get it", true)
		a.tellMessageWindow("failed", "No agent is running that could get it.")
		return
	}
	open := a.openPicker
	if inWindow {
		open = a.openNestedPicker
	}
	open("Which agent gets “"+domain.HideSecrets(rec.Title())+"”?", "The likely one is first. Esc leaves the message waiting", items, func(it picker.Item) {
		if a.windowAction("message.move", map[string]any{"id": rec.ID, "paneId": it.ID}) {
			a.ui.setStatus("Goes to "+it.Label+" as soon as it is free", false)
		}
	})
}

// chooseAsker opens the choice at once for an answer that has no certain agent.
func (a *App) chooseAsker(res dispatch.Result) {
	ids, _ := res.Meta[dispatch.MetaNoPane].([]string)
	if len(ids) == 0 {
		return
	}
	a.refreshCacheIfNeeded()
	if len(ids) == 1 {
		if rec, ok := a.lib.storedRecord(domain.Ref{Kind: "message", ID: ids[0]}); ok {
			a.choosePane(rec, false)
			return
		}
	}
	a.askAboutMessages("", a.mail.messagesToReview(""), "")
}
