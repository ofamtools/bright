package app

import (
	"cmp"
	"strings"

	"ofam.dev/mabuchii/internal/dispatch"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/mux"
	"ofam.dev/mabuchii/internal/page/input"
	"ofam.dev/mabuchii/internal/page/picker"
)

// paneInLiveMode reports whether the owner is currently attached to paneID in LIVE terminal mode.
func (a *App) paneInLiveMode(paneID string) bool {
	if paneID == "" {
		return false
	}
	attachedPane, attached := a.ui.attachedTerminal()
	return attached && attachedPane == paneID
}

// resolveUnsentTextIfBlocked checks whether an action result queued an approved message because
// the target pane has unsent text in its input box. When the owner is NOT in LIVE mode on that
// pane, it immediately opens an interactive resolver prefilled with the pane's current box text
// so the user can edit, delete, or send the message along with it.
func (a *App) resolveUnsentTextIfBlocked(res dispatch.Result) {
	if a.mux == nil {
		return
	}
	var rec domain.Record
	if done, ok := res.Done.(domain.Record); ok && done.Kind == "message" && done.ID != "" {
		rec = done
	} else if id, _ := res.Meta[dispatch.MetaUnsentBox].(string); id != "" {
		a.refreshCacheIfNeeded()
		if stored, ok := a.lib.storedRecord(domain.Ref{Kind: "message", ID: id}); ok {
			rec = stored
		}
	}
	if rec.ID == "" || rec.StringProp("state") != domain.MessageApproved {
		return
	}
	paneID := rec.StringProp("paneId")
	if paneID == "" || a.paneInLiveMode(paneID) {
		return
	}
	info, ok := a.livePane(paneID)
	if !ok || !info.Alive || info.Box == mux.BoxEmpty {
		return
	}
	a.openUnsentTextResolver([]domain.Record{rec}, "")
}

// resolveUnsentTextMessages opens the unsent-text resolver when recs target a non-LIVE pane
// whose input box currently holds text. Returns true if the resolver was opened.
func (a *App) resolveUnsentTextMessages(recs []domain.Record, back string) bool {
	if len(recs) == 0 || a.mux == nil {
		return false
	}
	paneID := recs[0].StringProp("paneId")
	if paneID == "" || a.paneInLiveMode(paneID) {
		return false
	}
	info, ok := a.livePane(paneID)
	if !ok || !info.Alive || info.Box == mux.BoxEmpty {
		return false
	}
	a.openUnsentTextResolver(recs, back)
	return true
}

// openUnsentTextResolver prefills the pane's current unsent box text in an editable input modal
// so the user can edit it, clear it (deleting the box text & sending the waiting message), or
// combine it with the waiting message and send together. Strictly skips when paneID is in LIVE mode.
func (a *App) openUnsentTextResolver(recs []domain.Record, back string) {
	if len(recs) == 0 || a.mux == nil {
		return
	}
	primary := recs[0]
	paneID := primary.StringProp("paneId")
	if paneID == "" || a.paneInLiveMode(paneID) {
		return
	}
	info, ok := a.livePane(paneID)
	if !ok || !info.Alive {
		return
	}
	paneName := cmp.Or(a.paneTitleByID(paneID), info.Title, paneID)
	draft := info.Unsent
	msgText := primary.StringProp("text")
	preview := domain.FirstLine(msgText)
	if len(recs) > 1 {
		preview += " (+" + countMessages(len(recs)-1, "more", "more") + ")"
	}
	body := "Waiting message for " + paneName + ":\n" + preview
	if draft == "" {
		body += "\n\nThe pane's input box has text that could not be read verbatim. Leave empty to clear the box and send the message, or type replacement text."
	}

	approveExtra := func() {
		for _, extra := range recs[1:] {
			_ = a.messageAction("message.approve", map[string]any{
				"id":   extra.ID,
				"text": extra.StringProp("text"),
				"now":  false,
			})
		}
	}

	sendResolved := func(finalText, status string) {
		if _, err := a.dispatcher.ResolveUnsentBox(a.ctxBG(), primary.ID, finalText, true); err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
		approveExtra()
		a.refreshCacheIfNeeded()
		a.ui.setStatus(status, false)
		a.returnToTerminal(back)
	}

	keepDraft := func(edited string) {
		if _, err := a.dispatcher.ResolveUnsentBox(a.ctxBG(), primary.ID, edited, false); err != nil {
			a.ui.setStatus(err.Error(), true)
			return
		}
		a.refreshCacheIfNeeded()
		a.ui.setStatus("Kept edited text in "+paneName+" and held message", false)
		a.returnToTerminal(back)
	}

	onCancel := func() {
		a.returnToTerminal(back)
	}

	ask := input.Prompt{
		Title:      "Unsent text in " + paneName,
		Body:       body,
		Hint:       "Clear text and submit to delete box text and send the message, or keep text to combine, clear, or save draft",
		Text:       draft,
		ExpandMode: input.ExpandAlways,
	}
	a.openInput(ask, false, func(edited string) {
		trimmed := strings.TrimSpace(edited)
		if trimmed == "" {
			sendResolved(msgText, "Cleared field text and sent message to "+paneName)
			return
		}
		combined := trimmed + "\n\n" + msgText
		items := []picker.Item{
			{
				ID:     "combine",
				Label:  "Send message along with this text",
				Badge:  "combine",
				Detail: domain.FirstLine(trimmed) + " + " + domain.FirstLine(msgText),
				Color:  "emerald",
			},
			{
				ID:     "clear",
				Label:  "Delete box text and send only the message",
				Badge:  "clear",
				Detail: domain.FirstLine(msgText),
				Color:  "amber",
			},
			{
				ID:     "draft",
				Label:  "Keep edited text in pane and hold message",
				Badge:  "draft",
				Detail: domain.FirstLine(trimmed),
				Color:  "cyan",
			},
		}
		a.openPicker("How should "+paneName+" handle this text?", "Choose an option to send or keep the edited box text", items, func(choice picker.Item) {
			switch choice.ID {
			case "combine":
				sendResolved(combined, "Sent combined text and message to "+paneName)
			case "clear":
				sendResolved(msgText, "Cleared field text and sent message to "+paneName)
			case "draft":
				keepDraft(edited)
			}
		})
	}, onCancel)
}
