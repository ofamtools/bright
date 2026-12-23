package app

import (
	"strings"

	"bright/internal/page"
	"bright/internal/page/input"
	"bright/internal/render"
)

// A dialog is a modal that is made each time it opens. Unlike the other hosted modals it
// uses the shell's bindings, counts and text input, and it can open on top of another one.
// Its page owns the state. The shell keeps what happens with the answer.
type dialog struct {
	overlay  overlayKind
	body     page.Page
	keyRows  []page.Key
	onResult func(any)
}

func (d dialog) kind() overlayKind { return d.overlay }
func (d dialog) page() page.Page   { return d.body }
func (d dialog) keys() []page.Key  { return d.keyRows }
func (d dialog) answer() func(any) { return d.onResult }

// dialogStack is the open dialogs. ui.overlay says whether the last one shows: a stack left
// behind by another overlay is dropped when the next dialog opens.
type dialogStack struct{ open []dialog }

func (s *dialogStack) top(shown overlayKind) (dialog, bool) {
	if n := len(s.open); n > 0 && s.open[n-1].kind() == shown {
		return s.open[n-1], true
	}
	return dialog{}, false
}

func (s *dialogStack) push(d dialog, shown overlayKind) {
	if _, ok := s.top(shown); !ok {
		s.open = nil
	}
	s.open = append(s.open, d)
}

// pop closes the last dialog and returns what shows then.
func (s *dialogStack) pop() overlayKind {
	s.open = s.open[:len(s.open)-1]
	if n := len(s.open); n > 0 {
		return s.open[n-1].kind()
	}
	return overlayNone
}

func (s *dialogStack) answerOf(p page.Page) func(any) {
	for _, d := range s.open {
		if d.page() == p {
			return d.answer()
		}
	}
	return nil
}

func (a *App) openDialog(kind overlayKind, spec page.Spec, answer func(any)) {
	a.showDialog(dialog{overlay: kind, body: spec.New(), keyRows: spec.Keys, onResult: answer})
}

func (a *App) showDialog(d dialog) {
	a.hosted.pushDialog(d, a.ui.overlay)
	a.ui.overlay = d.kind()
	w, h := a.screen.Size()
	box := a.modalBox(render.Rect{W: w, H: max(4, h-2)})
	a.tellModal(page.Settle{W: box.W, H: box.H})
}

func (a *App) dialogOpen() bool {
	_, ok := a.hosted.dialogTop(a.ui.overlay)
	return ok
}

func (a *App) dialogFacts() (page.Facts, bool) {
	d, ok := a.hosted.dialogTop(a.ui.overlay)
	if !ok {
		return page.Facts{}, false
	}
	return d.page().Facts(newPageSnapshot(a)), true
}

// tellModal sends an intent to the open modal. The mode follows a dialog's page, or the one
// that shows after it closed.
func (a *App) tellModal(in page.Intent) {
	if p, ok := a.hosted.modal(a.ui.overlay); ok {
		a.do(p, in)
	}
	f, open := a.dialogFacts()
	if open || a.ui.overlay == overlayNone {
		a.ui.overlayInsert = f.Editing
	}
}

func (a *App) closeModal() {
	if a.dialogOpen() {
		a.ui.overlay = a.hosted.popDialog()
	} else {
		a.ui.overlay = overlayNone
		a.ui.overlayInsert = false
	}
}

// dialogMode is the mode of a modal's keys.
func (a *App) dialogMode() string {
	if a.ui.overlayInsert {
		return "insert"
	}
	return "normal"
}

func (a *App) openInputDialog(title, hint, initial string, onSubmit func(string)) {
	a.openInputDialogWithContext(title, "", hint, initial, onSubmit)
}

// openInputDialogWithContext starts with the text that was last left behind under this title.
func (a *App) openInputDialogWithContext(title, body, hint, initial string, onSubmit func(string)) {
	if initial == "" {
		initial = a.ui.overlayDrafts[title]
	}
	a.openInput(input.Prompt{Title: title, Body: body, Hint: hint, Text: initial}, onSubmit, nil)
}

func (a *App) openInput(ask input.Prompt, onSubmit func(string), onCancel func()) {
	a.openDialog(overlayInput, input.Spec(ask), func(answer any) {
		switch answer := answer.(type) {
		case input.Submitted:
			a.keepPrompt(answer.Text)
			delete(a.ui.overlayDrafts, ask.Title)
			if onSubmit != nil {
				onSubmit(answer.Text)
			}
		case input.Cancelled:
			if strings.TrimSpace(answer.Text) != "" {
				a.keepPrompt(answer.Text)
				a.ui.overlayDrafts[ask.Title] = answer.Text
			}
			if onCancel != nil {
				onCancel()
			}
		}
	})
}

// keepPrompt adds a text to the prompt history.
func (a *App) keepPrompt(text string) {
	if strings.TrimSpace(text) != "" {
		a.recordPromptHistory(text)
		a.saveComposerDraft()
	}
}
