package app

import (
	"testing"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/page/confirm"
	"ofam.dev/mabuchii/internal/page/form"
	"ofam.dev/mabuchii/internal/page/picker"
)

// dialogTitle is the title of the open dialog.
func dialogTitle(a *App) string {
	p, _ := a.hosted.modal(a.ui.overlay)
	if d, ok := p.(interface{ Title() string }); ok {
		return d.Title()
	}
	return ""
}

func pickerItems(a *App) []picker.Item {
	p, _ := a.hosted.modal(a.ui.overlay)
	if pk, ok := p.(*picker.Page); ok {
		return pk.Items()
	}
	return nil
}

func pickerFact(a *App, key string) bool {
	f, ok := a.dialogFacts()
	return ok && f.Extra[key] == "true"
}

func pickerCursor(a *App) int {
	f, _ := a.dialogFacts()
	return f.Cursor.At
}

func formPage(a *App) (*form.Page, bool) {
	return a.hosted.topForm(a.ui.overlay)
}

func dropdownPage(a *App) (*form.Dropdown, bool) {
	return a.over.activeDropdownPage()
}

func confirmPage(a *App) *confirm.Dialog {
	p, ok := a.hosted.modal(a.ui.overlay)
	if !ok || a.ui.overlay != overlayConfirm {
		return nil
	}
	c, _ := p.(*confirm.Dialog)
	return c
}

func dialogHeld(a *App, kind overlayKind) bool {
	return a.hosted.dialogHolds(kind)
}

func TestInputDialogKeepsTextThatWasNotSent(t *testing.T) {
	a := newUI(t).a
	var sent []string
	open := func() { a.openInputDialog("Ask", "", "", func(v string) { sent = append(sent, v) }) }

	open()
	typeKeys(a, "half")
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	a.HandleKeyForTest(keymap.Key{Name: "esc"})
	if a.over.dialogOpen() || a.ui.overlayInsert {
		t.Fatal("the dialog is still open")
	}
	open()
	typeKeys(a, " done")
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	open()
	a.HandleKeyForTest(keymap.Key{Name: "enter"})
	if len(sent) != 2 || sent[0] != "half done" || sent[1] != "" {
		t.Fatalf("sent %q", sent)
	}
}
