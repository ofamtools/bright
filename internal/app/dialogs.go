package app

import (
	"maps"
	"strings"

	"bright/internal/page"
	"bright/internal/page/form"
	"bright/internal/page/input"
	"bright/internal/page/picker"
	"bright/internal/render"
)

// A dialog is a modal that is made each time it opens. Unlike the other hosted modals it
// uses the shell's bindings, counts and text input, and it can open on top of another one.
// Its page owns the state. The shell keeps what happens with the answer.
type dialog struct {
	overlay  overlayKind
	body     page.Page
	keyRows  []page.Key
	first    bool // its keys win over the shell's counts and motions
	onResult func(any)
}

func (d dialog) kind() overlayKind { return d.overlay }
func (d dialog) page() page.Page   { return d.body }
func (d dialog) keys() []page.Key  { return d.keyRows }
func (d dialog) keysFirst() bool   { return d.first }
func (d dialog) answer() func(any) { return d.onResult }

// dialogStack is the open dialogs. ui.overlay says whether the last one shows: a stack left
// behind by another overlay is dropped when the next dialog opens.
type dialogStack struct {
	open  []dialog
	under overlayKind // what shows again after the last one: About, or nothing
}

func (s *dialogStack) top(shown overlayKind) (dialog, bool) {
	if n := len(s.open); n > 0 && s.open[n-1].kind() == shown {
		return s.open[n-1], true
	}
	return dialog{}, false
}

// over says what stays below the dialogs that open next.
func (s *dialogStack) over(under overlayKind) { s.under = under }

func (h *pageHost) dialogsOver(under overlayKind) { h.dialogs.over(under) }

func (s *dialogStack) reset(d dialog) {
	s.open = []dialog{d}
}

func (s *dialogStack) push(d dialog, shown overlayKind) {
	if _, ok := s.top(shown); !ok {
		s.open = nil
	}
	s.open = append(s.open, d)
}

// pop closes the last dialog and returns what shows then.
func (s *dialogStack) pop() overlayKind {
	_, next := s.popEntry()
	return next
}

// popEntry removes and returns the last dialog along with the overlay revealed underneath.
func (s *dialogStack) popEntry() (dialog, overlayKind) {
	n := len(s.open)
	popped := s.open[n-1]
	s.open = s.open[:n-1]
	if len(s.open) > 0 {
		return popped, s.open[len(s.open)-1].kind()
	}
	return popped, s.under
}

func (s *dialogStack) answerOf(p page.Page) func(any) {
	for _, d := range s.open {
		if d.page() == p {
			return d.answer()
		}
	}
	return nil
}

func (s *dialogStack) holds(kind overlayKind) bool {
	for _, d := range s.open {
		if d.kind() == kind {
			return true
		}
	}
	return false
}

// find is the last dialog of one kind, also when another dialog is on top of it.
func (s *dialogStack) find(kind overlayKind) (page.Page, bool) {
	for i := len(s.open) - 1; i >= 0; i-- {
		if s.open[i].kind() == kind {
			return s.open[i].page(), true
		}
	}
	return nil, false
}

func (s *dialogStack) topForm(shown overlayKind) (*form.Page, bool) {
	if _, ok := s.top(shown); !ok {
		return nil, false
	}
	for i := len(s.open) - 1; i >= 0; i-- {
		if fp, ok := s.open[i].page().(*form.Page); ok {
			return fp, true
		}
	}
	return nil, false
}

func (a *App) openDialog(kind overlayKind, spec page.Spec, answer func(any)) {
	a.showDialog(dialog{overlay: kind, body: spec.New(), keyRows: spec.Keys, first: spec.KeysFirst, onResult: answer}, false)
}

func (a *App) pushDialog(kind overlayKind, spec page.Spec, answer func(any)) {
	a.showDialog(dialog{overlay: kind, body: spec.New(), keyRows: spec.Keys, first: spec.KeysFirst, onResult: answer}, true)
}

func isPreservedModal(kind overlayKind) bool {
	return kind == overlayAbout || kind == overlayTasks || kind == overlayToday
}

func (a *App) showDialog(d dialog, nest bool) {
	if cur := a.ui.currentOverlay(); isPreservedModal(cur) {
		a.hosted.dialogsOver(cur)
	} else if !a.dialogOpen() {
		a.hosted.dialogsOver(overlayNone)
	}
	if nest {
		a.hosted.pushDialog(d, a.ui.overlay)
	} else {
		a.hosted.resetDialog(d)
	}
	a.ui.overlay = d.kind()
	w, h := a.screen.Size()
	box := a.modalBox(render.Rect{W: w, H: max(4, h-2)})
	a.tellOpenModal(page.Settle{W: box.W, H: box.H, Scrolloff: a.scrolloff()})
}

func (a *App) dialogOpen() bool {
	_, ok := a.hosted.dialogTop(a.ui.overlay)
	return ok
}

// dialogKeyFirst gives a key to the open dialog before the shell reads it as a count or a
// motion, when the dialog asks for that (Spec.KeysFirst) and has the key in this mode.
func (a *App) dialogKeyFirst(name string) bool {
	d, ok := a.hosted.dialogTop(a.ui.currentOverlay())
	if !ok || !d.keysFirst() || a.replyFocused() || a.keymap.Pending() != "" {
		return false
	}
	guards := a.keyGuards()
	maps.Copy(guards, d.page().Facts(newPageSnapshot(a)).Extra)
	k, ok := matchKey(d.keys(), name, a.dialogMode(), guards)
	if !ok {
		return false
	}
	a.takeVimCount(0)
	a.tellOpenModal(k.Intent)
	return true
}

func (a *App) dialogFacts() (page.Facts, bool) {
	d, ok := a.hosted.dialogTop(a.ui.overlay)
	if !ok {
		return page.Facts{}, false
	}
	return a.storedFacts(d.page().Facts(newPageSnapshot(a))), true
}

// tellOpenModal sends an intent to the open modal. The mode follows a dialog's page, or the
// one that shows after it closed.
func (a *App) tellOpenModal(in page.Intent) {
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
		if f, ok := a.dialogFacts(); ok {
			a.ui.overlayInsert = f.Editing
		} else if a.ui.overlay == overlayNone {
			a.ui.overlayInsert = false
		}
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
	a.openInput(input.Prompt{Title: title, Body: body, Hint: hint, Text: initial}, false, onSubmit, nil)
}

func (a *App) openInput(ask input.Prompt, nest bool, onSubmit func(string), onCancel func()) {
	open := a.openDialog
	if nest {
		open = a.pushDialog
	}
	open(overlayInput, input.Spec(ask), func(answer any) {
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

func (a *App) openPicker(title, hint string, items []picker.Item, onSelect func(picker.Item)) {
	a.openPickerWith(picker.Ask{Title: title, Hint: hint, Items: items, Insert: true}, false, false, onSelect)
}

func (a *App) openNestedPicker(title, hint string, items []picker.Item, onSelect func(picker.Item)) {
	a.openPickerWith(picker.Ask{Title: title, Hint: hint, Items: items, Insert: true}, true, false, onSelect)
}

func (a *App) openDrillPicker(title, hint string, items []picker.Item, onDrill func(picker.Item)) {
	a.openPickerWith(picker.Ask{Title: title, Hint: hint, Items: items, CanDrill: true, Insert: true}, false, false, onDrill)
}

func (a *App) pushPicker(title, hint string, items []picker.Item, canDrill, keepInsert bool, onSelect func(picker.Item)) {
	a.openPickerWith(picker.Ask{Title: title, Hint: hint, Items: items, CanDrill: canDrill, HasParent: true, Insert: keepInsert}, true, false, onSelect)
}

func (a *App) openPickerWith(ask picker.Ask, nest, popOne bool, onSelect func(picker.Item)) {
	a.openKeyedPicker(ask, nest, popOne, onSelect, nil)
}

// openKeyedPicker also passes the list's own row keys (Ask.RowKeys) to onKey, by name. The
// list stays open.
func (a *App) openKeyedPicker(ask picker.Ask, nest, popOne bool, onSelect func(picker.Item), onKey func(picker.Item, string)) {
	open := a.openDialog
	if nest {
		open = a.pushDialog
	}
	open(overlayPicker, picker.Spec(ask), func(answer any) {
		switch answer := answer.(type) {
		case picker.Closed:
			a.closePicker()
		case picker.Back:
			a.tellOpenModal(page.Command{Name: "normal"})
		case picker.Drilled:
			a.ui.overlayInsert = answer.Insert
			if onSelect != nil {
				onSelect(answer.Item)
			}
		case picker.Picked:
			if popOne {
				a.closeModal()
			} else {
				a.closePicker()
			}
			if onSelect != nil {
				onSelect(answer.Item)
			}
		case picker.RowKeyed:
			if onKey != nil {
				onKey(answer.Item, answer.Name)
			}
		case picker.Create:
			a.triggerPickerCreate(answer, ask.CanDrill, onSelect)
		}
	})
}

func (a *App) closePicker() {
	for a.ui.overlay == overlayPicker && a.dialogOpen() {
		a.closeModal()
	}
}

func (a *App) filteredPickerItems() []picker.Item {
	p, ok := a.hosted.modal(overlayPicker)
	if !ok || a.ui.overlay != overlayPicker {
		return nil
	}
	if pk, ok := p.(*picker.Page); ok {
		return pk.Filtered(newPageSnapshot(a))
	}
	return nil
}

func (a *App) openFormDialog(ask form.Ask, nest bool, onSubmit func(map[string]any)) {
	open := a.openDialog
	if nest {
		open = a.pushDialog
	}
	open(overlayForm, form.Spec(ask), func(answer any) {
		switch answer := answer.(type) {
		case form.CommitField:
			a.commitFormFieldValue(answer.Index, answer.Name, answer.Value)
		case form.Submitted:
			popped, next := a.hosted.popDialogEntry()
			a.ui.overlay = next
			if f, ok := a.dialogFacts(); ok {
				a.ui.overlayInsert = f.Editing
			} else if next == overlayNone {
				a.ui.overlayInsert = false
			}
			if onSubmit != nil {
				onSubmit(answer.Values)
			}
			if a.ui.statusIsErr {
				a.showDialog(popped, true)
				a.tellOpenModal(form.SetError(a.ui.statusMsg))
			}
		case form.OpenDropdown:
			a.openFieldDropdown(answer.FieldIdx, answer.Field, answer.Multi)
		case form.PickField:
			items := a.fieldItems(answer.Field, answer.Required)
			a.openNestedPicker(answer.Field.Label, "Choose value", items, func(it picker.Item) {
				a.applyFormField(answer.FieldIdx, it.ID)
			})
			if answer.Field.Type == "ref" && answer.Field.TargetKind != "" {
				a.enablePickerCreate(answer.Field.TargetKind)
			}
		case form.EditEntries:
			a.editEntries(answer.FieldIdx, answer.Field)
		case form.PickPlace:
			a.pickFormPlace(answer)
		case form.CustomProperty:
			a.customProperty()
		}
	})
}

func (a *App) openDropdownDialog(ask form.DropdownAsk, nest bool, onConfirm func([]string), onSingle func(string), onCancel func()) {
	a.openTreeDropdownDialog(ask, nest, onConfirm, onSingle, onCancel, nil)
}

func (a *App) openTreeDropdownDialog(ask form.DropdownAsk, nest bool, onConfirm func([]string), onSingle func(string), onCancel func(), onDrill func(string)) {
	open := a.openDialog
	if nest {
		open = a.pushDialog
	}
	open(overlayForm, form.DropdownSpec(ask), func(answer any) {
		switch answer := answer.(type) {
		case form.DropdownCancelled:
			if onCancel != nil {
				onCancel()
			}
		case form.DropdownConfirmed:
			if answer.Multi {
				if onConfirm != nil {
					onConfirm(answer.Chosen)
				} else {
					a.applyFormField(answer.FieldIdx, answer.Chosen)
				}
			} else {
				if onSingle != nil {
					onSingle(answer.Single)
				} else {
					a.applyFormField(answer.FieldIdx, answer.Single)
				}
			}
		case form.DropdownCreate:
			a.triggerDropdownCreate(answer)
		case form.DropdownDrill:
			if onDrill != nil {
				onDrill(answer.Target)
			}
		}
	})
}

func (a *App) activeFormPage() (*form.Page, bool) {
	if a.ui.overlay != overlayForm {
		return nil, false
	}
	p, ok := a.hosted.modal(overlayForm)
	if !ok {
		return nil, false
	}
	fp, ok := p.(*form.Page)
	return fp, ok
}

func (a *App) activeDropdownPage() (*form.Dropdown, bool) {
	if a.ui.overlay != overlayForm {
		return nil, false
	}
	p, ok := a.hosted.modal(overlayForm)
	if !ok {
		return nil, false
	}
	dd, ok := p.(*form.Dropdown)
	return dd, ok
}
