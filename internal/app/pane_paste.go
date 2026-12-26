package app

import (
	"strings"

	"bright/internal/keymap"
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
		_ = a.mux.Write(paneID, k.Raw)
		a.notePastedPrompt(paneID, k.Raw)
		return true
	case k.Name == "paste_end" && paneID != "":
		_ = a.mux.Write(a.paste.end(), k.Raw)
		return true
	}
	return false
}

func (ui *uiState) addPanePrompt(paneID string, text []rune) {
	ui.termInputBuf[paneID] = append(ui.termInputBuf[paneID], text...)
}

// notePastedPrompt adds a paste to the prompt that is being typed in a pane.
func (a *App) notePastedPrompt(paneID string, text []byte) {
	clean := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(strings.ToValidUTF8(string(text), ""))
	a.ui.addPanePrompt(paneID, []rune(clean))
}
