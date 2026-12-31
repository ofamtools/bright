package app

import (
	"strings"
	"unicode"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
)

// panePaste is the pane that a paste goes to. The whole paste goes there, whatever gets the
// focus in between.
type panePaste struct {
	pane        string
	trimLeading bool
}

func (p *panePaste) begin(paneID string) {
	p.pane = paneID
	p.trimLeading = false
}

func (p *panePaste) end() (paneID string) {
	paneID, p.pane, p.trimLeading = p.pane, "", false
	return paneID
}

func (p *panePaste) into() string { return p.pane }

// clean strips configured noise phrases from a bracketed-paste chunk targeted at a pane,
// carrying leading-whitespace trimming across chunk boundaries if an earlier chunk became empty.
func (p *panePaste) clean(raw []byte, phrases []string) []byte {
	if len(raw) == 0 || (len(phrases) == 0 && !p.trimLeading) {
		return raw
	}
	in := string(raw)
	out := in
	if p.trimLeading {
		out = strings.TrimLeftFunc(out, unicode.IsSpace)
	}
	stripped := domain.StripPromptPhrases(out, phrases)
	if stripped == in {
		if p.trimLeading && out != "" {
			p.trimLeading = false
		}
		return raw
	}
	if stripped == "" {
		p.trimLeading = true
		return nil
	}
	p.trimLeading = false
	return []byte(stripped)
}

func (a *App) promptStripPhrases() []string {
	return domain.ParsePromptStripPhrases(a.ui.settingValue(domain.PromptStripPhrasesSetting, ""))
}

func (a *App) stripPromptText(text string) string {
	return domain.StripPromptPhrases(text, a.promptStripPhrases())
}

func (a *App) editingSettingRecord() bool {
	if fp, ok := a.over.activeFormPage(); ok {
		return fp.Record().Kind == "setting"
	}
	return false
}

// pasteKey handles the text and the end of a paste. A pane gets the bytes as they are, in one
// piece; the fields of Mabuchii get them key by key.
func (a *App) pasteKey(k keymap.Key) bool {
	paneID := a.paste.into()
	switch {
	case k.Name == keymap.PasteText && paneID == "":
		a.ui.beginBracketedPaste() // refresh paste timestamp for multi-chunk pastes
		raw := k.Raw
		if !a.editingSettingRecord() {
			if stripped := a.stripPromptText(string(raw)); stripped != string(raw) {
				raw = []byte(stripped)
			}
		}
		for _, key := range keymap.DecodeKeys(raw) {
			a.handleKey(key)
		}
		return true
	case k.Name == keymap.PasteText:
		cleaned := a.paste.clean(k.Raw, a.promptStripPhrases())
		if len(cleaned) > 0 {
			a.sendPaneInput(paneID, cleaned, mux.Backend.Write)
			a.notePastedPrompt(paneID, cleaned)
		}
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
