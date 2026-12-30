package app

import (
	"strings"

	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
)

// panePaste is the pane that a paste goes to. The whole paste goes there, whatever gets the
// focus in between.
type panePaste struct{ pane string }

func (p *panePaste) begin(paneID string) { p.pane = paneID }

func (p *panePaste) end() (paneID string) {
	paneID, p.pane = p.pane, ""
	return paneID
}

func (p *panePaste) into() string { return p.pane }

// pasteKey handles the text and the end of a paste. A pane gets the bytes as they are, in one
// piece; the fields of Bright get them key by key.
func (a *App) pasteKey(k keymap.Key) bool {
	paneID := a.paste.into()
	switch {
	case k.Name == keymap.PasteText && paneID == "":
		for _, key := range keymap.DecodeKeys(k.Raw) {
			a.handleKey(key)
		}
		return true
	case k.Name == keymap.PasteText:
		a.sendPaneInput(paneID, k.Raw, mux.Backend.Write)
		a.notePastedPrompt(paneID, k.Raw)
		return true
	case k.Name == "paste_end" && paneID != "":
		a.sendPaneInput(a.paste.end(), k.Raw, mux.Backend.Write)
		return true
	}
	return false
}

// notePastedPrompt adds a paste to the prompt that is being typed in a pane.
func (a *App) notePastedPrompt(paneID string, text []byte) {
	clean := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.ToValidUTF8(string(text), ""))
	a.typed.add(paneID, []rune(clean)...)
}
