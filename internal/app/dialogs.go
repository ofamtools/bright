package app

import (
	"cmp"
	"maps"
	"strings"

	"ofam.dev/mabuchii/internal/app/visualpick"
	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/input"
	"ofam.dev/mabuchii/internal/page/picker"
	"ofam.dev/mabuchii/internal/page/picker/flow"
	"ofam.dev/mabuchii/internal/pickerhub"
)

// A dialog is a modal that is made each time it opens. Unlike the other hosted modals it
// uses the shell's bindings, counts and text input, and it can open on top of another one.
// Its page owns the state. The shell keeps what happens with the answer.
type dialog struct {
	overlay    overlayKind
	body       page.Page
	keyRows    []page.Key
	first      bool // its keys win over the shell's counts and motions
	onResult   func(any)
	saved      func()              // what follows once this form has saved
	savedAsNew func(domain.Record) // what follows when an edit form saves as a new record
}

func (d dialog) kind() overlayKind { return d.overlay }
func (d dialog) page() page.Page   { return d.body }
func (d dialog) keys() []page.Key  { return d.keyRows }
func (d dialog) keysFirst() bool   { return d.first }
func (d dialog) answer() func(any) { return d.onResult }

// withSaved is the dialog with what follows once its form has saved.
func (d dialog) withSaved(after func()) dialog {
	d.saved = after
	return d
}

func (d dialog) runSaved() {
	if d.saved != nil {
		d.saved()
	}
}

func (d dialog) withSavedAsNew(after func(domain.Record)) dialog {
	d.savedAsNew = after
	return d
}

func (d dialog) runSavedAsNew(rec domain.Record) bool {
	if d.savedAsNew != nil {
		d.savedAsNew(rec)
		return true
	}
	return false
}

// dialogStack is the open dialogs. ui.overlay says whether the last one shows: a stack left
// behind by another overlay is dropped when the next dialog opens.
type dialogStack struct {
	open          []dialog
	under         overlayKind // what shows again after the last one: About, Palette, or nothing
	underInsert   bool        // overlayInsert of under, restored when the last dialog closes
	next          flow.Pending
	nextSaveAsNew func(domain.Record)
}

func (s *dialogStack) pending() *flow.Pending                { return &s.next }
func (h *pageHost) nextForm() *flow.Pending                  { return h.dialogs.pending() }
func (s *dialogStack) armSavedAsNew(fn func(domain.Record))  { s.nextSaveAsNew = fn }
func (h *pageHost) armFormSavedAsNew(fn func(domain.Record)) { h.dialogs.armSavedAsNew(fn) }
func (s *dialogStack) takeSavedAsNew() func(domain.Record) {
	fn := s.nextSaveAsNew
	s.nextSaveAsNew = nil
	return fn
}
func (h *pageHost) takeFormSavedAsNew() func(domain.Record) { return h.dialogs.takeSavedAsNew() }

func (s *dialogStack) top(shown overlayKind) (dialog, bool) {
	if n := len(s.open); n > 0 && s.open[n-1].kind() == shown {
		return s.open[n-1], true
	}
	return dialog{}, false
}

// over says what stays below the dialogs that open next, along with its insert-mode state.
func (s *dialogStack) over(under overlayKind, insert bool) {
	s.under, s.underInsert = under, insert
}

func (s *dialogStack) underOverlay() overlayKind { return s.under }

func (h *pageHost) dialogsOver(under overlayKind, insert bool) { h.dialogs.over(under, insert) }
func (h *pageHost) dialogsUnder() overlayKind                  { return h.dialogs.underOverlay() }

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
	_, next, _, _ := s.popEntry()
	return next
}

// popEntry removes and returns the last dialog, the overlay revealed underneath,
// and whether the stack emptied onto its saved non-dialog under-overlay (with its insert state).
func (s *dialogStack) popEntry() (popped dialog, next overlayKind, underInsert bool, revealedUnder bool) {
	n := len(s.open)
	popped = s.open[n-1]
	s.open = s.open[:n-1]
	if len(s.open) > 0 {
		return popped, s.open[len(s.open)-1].kind(), false, false
	}
	next, underInsert = s.under, s.underInsert
	s.under, s.underInsert = overlayNone, false
	return popped, next, underInsert, next != overlayNone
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
	return kind == overlayAbout || kind == overlayTasks || kind == overlayToday || kind == overlayChecklist || kind == overlayPage
}

func isPickerOverlay(kind overlayKind) bool {
	return kind == overlayPicker || kind == overlayHelp || kind == overlayActions || kind == overlayPalette
}

func (a *App) showDialog(d dialog, nest bool) {
	cur := a.ui.currentOverlay()
	if d.kind() == overlayForm {
		if saved := a.hosted.nextForm().Take(); saved != nil {
			d, nest = d.withSaved(saved), true
		}
		if onNew := a.hosted.takeFormSavedAsNew(); onNew != nil {
			d = d.withSavedAsNew(onNew)
		}
	}
	if isPreservedModal(cur) {
		a.hosted.dialogsOver(cur, a.ui.isOverlayInsert())
	} else if !a.over.dialogOpen() {
		if nest && cur != overlayNone {
			a.hosted.dialogsOver(cur, a.ui.isOverlayInsert())
		} else {
			a.hosted.dialogsOver(overlayNone, false)
		}
	}
	if nest {
		a.hosted.pushDialog(d, cur)
	} else {
		a.hosted.resetDialog(d)
	}
	if under := a.hosted.dialogsUnder(); isPreservedModal(under) {
		a.ui.showOverlays(under, d.kind())
	} else {
		a.ui.setOverlay(d.kind())
	}
	box := a.ui.modalBox(a.chrome.modalBounds())
	a.tellOpenModal(page.Settle{W: box.W, H: box.H, Scrolloff: a.ui.scrolloff()})
}

func (o *overlays) dialogOpen() bool {
	_, ok := o.hosted.dialogTop(o.ui.currentOverlay())
	return ok
}

func (a *App) dialogOpen() bool { return a.over.dialogOpen() }

// dialogHasKey reports whether the top dialog binds name in its current mode, so single-digit
// dialog shortcuts (such as Dictation's 1/2/3 route keys) are not swallowed as Vim counts.
func (a *App) dialogHasKey(name string) bool {
	d, ok := a.hosted.dialogTop(a.ui.currentOverlay())
	if !ok || a.replyFocused() {
		return false
	}
	guards := a.ui.keyGuards()
	maps.Copy(guards, d.page().Facts(newPageSnapshot(a)).Extra)
	_, matched := matchKey(d.keys(), name, a.ui.dialogMode(), guards)
	return matched
}

// dialogKeyFirst gives a key to the open dialog before the shell reads it as a count or a
// motion, when the dialog asks for that (Spec.KeysFirst) and has the key in this mode.
func (a *App) dialogKeyFirst(name string) bool {
	d, ok := a.hosted.dialogTop(a.ui.currentOverlay())
	if !ok || !d.keysFirst() || a.replyFocused() || a.keymap.Pending() != "" {
		return false
	}
	guards := a.ui.keyGuards()
	maps.Copy(guards, d.page().Facts(newPageSnapshot(a)).Extra)
	k, ok := matchKey(d.keys(), name, a.ui.dialogMode(), guards)
	if !ok {
		return false
	}
	a.ui.takeVimCount(0)
	a.tellOpenModal(k.Intent)
	return true
}

func (a *App) dialogFacts() (page.Facts, bool) {
	d, ok := a.hosted.dialogTop(a.ui.currentOverlay())
	if !ok {
		return page.Facts{}, false
	}
	return a.lib.storedFacts(d.page().Facts(newPageSnapshot(a))), true
}

func (a *App) syncDialogInsert() {
	if f, ok := a.dialogFacts(); ok {
		a.ui.setOverlayInsert(f.Editing)
	} else if !a.ui.hasOverlay() {
		a.ui.setOverlayInsert(false)
	}
}

// tellOpenModal sends an intent to the open modal. The mode follows a dialog's page, or the
// one that shows after it closed.
func (a *App) tellOpenModal(in page.Intent) {
	if p, ok := a.hosted.modal(a.ui.currentOverlay()); ok {
		a.do(p, in)
	}
	a.syncDialogInsert()
}

func (a *App) popDialogOverlay() dialog {
	popped, next, underInsert, revealedUnder := a.hosted.popDialogEntry()
	a.ui.setOverlay(next)
	if revealedUnder {
		a.ui.setOverlayInsert(underInsert)
	} else {
		a.syncDialogInsert()
	}
	return popped
}

func (a *App) closeModal() {
	if a.over.dialogOpen() {
		a.popDialogOverlay()
		a.refreshRevealedPicker()
	} else {
		if a.ui.showsOverlay(overlayPage) {
			a.hosted.clearPageModal()
			a.ui.clearModalPage()
		}
		a.ui.clearOverlay()
	}
	if !a.ui.hasOverlay() {
		a.maybeReturnToOmniComposer()
	}
}

func (a *App) pickerConfig(id string) pickerhub.Config {
	return pickerhub.ConfigOf(a.lib.storedRecord, id)
}

// startsInFilter says if a list with n rows starts in its filter, as its picker record says.
func (a *App) startsInFilter(id string, asked bool, n int) bool {
	return a.pickerConfig(id).Starts(asked, a.ui.settingInt("ui.picker_auto_filter_min", 11), n)
}

func (a *App) refreshRevealedPicker() {
	if isPickerOverlay(a.ui.currentOverlay()) && a.over.dialogOpen() {
		a.refreshCacheIfNeeded()
		a.tellOpenModal(picker.Refresh())
	}
}

// openCommandList opens the palette, the actions or the help, or the nouns first.
func (a *App) openCommandList(kind overlayKind) {
	if a.pickerConfig("picker." + string(kind)).ByNoun() {
		a.pickerHub().Nouns(string(kind))
		return
	}
	a.openFlatList(kind)
}

func (a *App) openFlatList(kind overlayKind) {
	if kind == overlayHelp {
		a.openHelpModal()
		return
	}
	a.openCommandModal(kind)
}

// dialogMode is the mode of a modal's keys.
func (u *uiState) dialogMode() string {
	if u.isOverlayInsert() {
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
		initial = a.ui.overlayDraft(title)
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
			a.ui.clearOverlayDraft(ask.Title)
			if onSubmit != nil {
				onSubmit(answer.Text)
			}
		case input.Cancelled:
			if strings.TrimSpace(answer.Text) != "" {
				a.keepPrompt(answer.Text)
				a.ui.keepDraft(ask.Title, answer.Text)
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
	a.openKeyedPicker(picker.Ask{Title: title, Hint: hint, Items: items, Insert: true}, false, false, onSelect, nil)
}
func (a *App) openNestedPicker(title, hint string, items []picker.Item, onSelect func(picker.Item)) {
	a.openKeyedPicker(picker.Ask{Title: title, Hint: hint, Items: items, Insert: true}, true, true, onSelect, nil)
}
func (a *App) openDrillPicker(title, hint string, items []picker.Item, onDrill func(picker.Item)) {
	a.openKeyedPicker(picker.Ask{Title: title, Hint: hint, Items: items, CanDrill: true, Insert: true}, false, false, onDrill, nil)
}
func (a *App) pushPicker(title, hint string, items []picker.Item, canDrill, keepInsert bool, onSelect func(picker.Item)) {
	a.openKeyedPicker(picker.Ask{Title: title, Hint: hint, Items: items, CanDrill: canDrill, HasParent: true, Insert: keepInsert}, true, false, onSelect, nil)
}
func (a *App) openPickerWith(ask picker.Ask, nest, popOne bool, onSelect func(picker.Item)) {
	a.openKeyedPicker(ask, nest, popOne, onSelect, nil)
}

// openKeyedPicker also passes the list's own row keys (Ask.RowKeys) to onKey, by name. The
// list stays open.
func (a *App) openKeyedPicker(ask picker.Ask, nest, popOne bool, onSelect func(picker.Item), onKey func(picker.Item, string)) {
	ask.PickerID = cmp.Or(ask.PickerID, pickerhub.IDFor(ask.Title))
	ask.StartMode = a.pickerConfig(ask.PickerID).StartMode()
	ask.Insert = a.startsInFilter(ask.PickerID, ask.Insert, len(ask.Items))
	inline := flow.Open(a.pickerFlowHost(), &ask)
	open := a.openDialog
	if nest {
		open = a.pushDialog
	}
	pop := func() {
		if popOne {
			a.closeModal()
		} else {
			a.closePicker()
		}
	}
	chosen := func(it picker.Item) {
		if !ask.KeepOpen && !ask.CanDrill {
			pop()
		}
		if onSelect != nil {
			onSelect(it)
		}
	}
	open(overlayPicker, picker.Spec(ask), func(answer any) {
		switch answer := answer.(type) {
		case picker.CreateRecord:
			inline.Answer(answer, chosen)
		case picker.EditRecord:
			a.hosted.armFormSavedAsNew(func(rec domain.Record) {
				a.reloadCache()
				chosen(a.ui.createdPickerItem(rec, false))
			})
			inline.Answer(answer, chosen)
		case picker.Closed:
			pop()
		case picker.Back:
			a.tellOpenModal(page.Command{Name: "normal"})
		case picker.Drilled:
			a.ui.setOverlayInsert(answer.Insert)
			if onSelect != nil {
				onSelect(answer.Item)
			}
		case picker.Picked:
			chosen(answer.Item)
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
	for isPickerOverlay(a.ui.currentOverlay()) && a.over.dialogOpen() {
		a.closeModal()
	}
}

func (a *App) filteredPickerItems() []picker.Item {
	if pk, ok := a.over.activePickerPage(); ok {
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
		case form.UpdateRequested:
			a.handleFormUpdate(answer)
		case form.SaveAsNewRequested:
			a.handleFormSaveAsNew(answer)
		case form.Submitted:
			popped := a.popDialogOverlay()
			if onSubmit != nil {
				onSubmit(answer.Values)
			}
			if msg, isErr := a.ui.status(); isErr {
				a.showDialog(popped, true)
				a.tellOpenModal(form.SetError(msg))
			} else {
				a.refreshRevealedPicker()
				popped.runSaved()
				if !a.ui.hasOverlay() {
					a.maybeReturnToOmniComposer()
				}
			}
		case form.OpenDropdown:
			a.openFieldDropdown(answer.FieldIdx, answer.Field, answer.Multi)
		case form.PickField:
			if answer.Field.Type == domain.PropRef && answer.Field.TargetKind == "" && answer.DependsField != "" {
				parentForm, _ := a.over.activeFormPage()
				items := a.allRecordTargetPickerItems()
				a.openNestedPicker("Pick Target Record", "Search any record — sets both kind and id", items, func(it picker.Item) {
					kind, id, ok := strings.Cut(it.ID, ":")
					if !ok || kind == "" || id == "" {
						return
					}
					if parentForm != nil {
						for i, f := range parentForm.Fields() {
							if f.Name == answer.DependsField {
								a.applyFieldToForm(parentForm, i, kind)
								break
							}
						}
						a.applyFieldToForm(parentForm, answer.FieldIdx, id)
					}
				})
				return
			}
			items := a.fieldItems(answer.Field, answer.Required)
			if answer.Field.Type == domain.PropRef && answer.Field.TargetKind != "" {
				noticeMsg, noticeTone, paneHint := panePickerFeedback("", answer.Field.TargetKind, items)
				a.openPickerWith(picker.Ask{
					Title:      answer.Field.Label,
					Hint:       cmp.Or(paneHint, "Choose "+answer.Field.TargetKind),
					Notice:     noticeMsg,
					NoticeTone: noticeTone,
					Items:      items,
					Insert:     true,
					TargetKind: answer.Field.TargetKind,
				}, true, true, func(it picker.Item) {
					a.applyFormField(answer.FieldIdx, it.ID)
				})
				if answer.Field.TargetKind != "action" {
					a.enablePickerCreate(answer.Field.TargetKind)
				}
			} else {
				a.openNestedPicker(answer.Field.Label, "Choose value", items, func(it picker.Item) {
					a.applyFormField(answer.FieldIdx, it.ID)
				})
			}
		case form.EditEntries:
			a.editEntries(answer.FieldIdx, answer.Field)
		case form.PickPlace:
			a.pickFormPlace(answer)
		case form.PickVisual:
			a.pushDialog(overlayPicker, visualpick.Spec(answer, a.ui.listOf("theme")), func(res any) {
				if val, ok := visualpick.Picked(res); ok {
					a.applyFormField(answer.FieldIdx, val)
				}
			})
		case form.CustomProperty:
			a.customProperty()
		}
	})
}

func (a *App) openDropdownDialog(ask form.DropdownAsk, nest bool, onConfirm func([]string), onSingle func(string), onCancel func()) {
	a.openTreeDropdownDialog(ask, nest, onConfirm, onSingle, onCancel, nil)
}

func (a *App) openTreeDropdownDialog(ask form.DropdownAsk, nest bool, onConfirm func([]string), onSingle func(string), onCancel func(), onDrill func(string)) {
	ask.NormalStart = !a.startsInFilter(pickerhub.IDFor(ask.Title), !ask.NormalStart, len(ask.Items))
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

func (o *overlays) openModalPage(kind overlayKind) (page.Page, bool) {
	if o.ui.currentOverlay() != kind {
		return nil, false
	}
	return o.hosted.modal(kind)
}

func (o *overlays) activeFormPage() (*form.Page, bool) {
	p, ok := o.openModalPage(overlayForm)
	fp, is := p.(*form.Page)
	return fp, ok && is
}

func (o *overlays) activeDropdownPage() (*form.Dropdown, bool) {
	p, ok := o.openModalPage(overlayForm)
	dd, is := p.(*form.Dropdown)
	return dd, ok && is
}

func (o *overlays) activePickerPage() (*picker.Page, bool) {
	kind := o.ui.currentOverlay()
	if !isPickerOverlay(kind) {
		return nil, false
	}
	p, ok := o.openModalPage(kind)
	pk, is := p.(*picker.Page)
	return pk, ok && is
}
