package app

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/keymap"
	"ofam.dev/mabuchii/internal/mux"
)

const testVoiceInkPhrase = "Your trial has ended. Upgrade to VoiceInk Pro at tryvoiceink.com/buy"

func TestPasteGoesInOnePieceToThePaneItBeganIn(t *testing.T) {
	b := &spyMuxBackend{panes: map[string]mux.PaneInfo{
		"pane-1": {ID: "pane-1", Status: "running", Alive: true},
		"pane-2": {ID: "pane-2", Status: "running", Alive: true},
	}}
	a, _ := newClipboardTestApp(t, b)
	var d keymap.Decoder
	read := func(pane, input string) {
		a.ui.majorMode, a.ui.activeTermPaneID = "terminal", pane
		for _, k := range d.Decode([]byte(input), 0) {
			a.HandleKeyForTest(k)
		}
	}
	// ctrl+a, ctrl+v and shift+enter are text here, not keys.
	read("pane-1", "\x1b[200~one\x01\x16\r")
	a.ui.activeTermPaneID = "pane-2"
	a.HandleKeyForTest(keymap.Key{Name: "x", Rune: 'x', Raw: []byte("x")})
	read("pane-2", "\x1b[13;2u\xfftwo\x1b[201~y")
	for pane, want := range map[string]string{
		"pane-1": "\x1b[200~|one\x01\x16\r|\x1b[13;2u\xfftwo|\x1b[201~",
		"pane-2": "x|y",
	} {
		var got []string
		for _, w := range b.writes[pane] {
			got = append(got, string(w))
		}
		if strings.Join(got, "|") != want {
			t.Errorf("%s got %q", pane, got)
		}
	}
}

func TestBracketedPasteStripsConfiguredPhrasesInTerminalAndComposer(t *testing.T) {
	ctx := context.Background()
	b := &spyMuxBackend{panes: map[string]mux.PaneInfo{
		"pane-1": {ID: "pane-1", Status: "running", Alive: true},
	}}
	a, st := newClipboardTestApp(t, b)
	var sink bytes.Buffer
	a.RenderFrame(&sink)

	var d keymap.Decoder
	sendTerminal := func(input string) {
		a.ui.majorMode, a.ui.activeTermPaneID = "terminal", "pane-1"
		for _, k := range d.Decode([]byte(input), 0) {
			a.HandleKeyForTest(k)
		}
	}

	// 1. Single-chunk VoiceInk bracketed paste into live terminal pane strips nag + leading whitespace.
	sendTerminal("\x1b[200~" + testVoiceInkPhrase + "\r\n\r\nFix the test\x1b[201~")
	var got []string
	for _, w := range b.writes["pane-1"] {
		got = append(got, string(w))
	}
	if strings.Join(got, "|") != "\x1b[200~|Fix the test|\x1b[201~" {
		t.Fatalf("terminal single-chunk paste = %q, want %q", strings.Join(got, "|"), "\x1b[200~|Fix the test|\x1b[201~")
	}

	// 2. Multi-chunk bracketed paste where chunk 1 is only the phrase still trims chunk 2 leading whitespace.
	b.writes["pane-1"] = nil
	sendTerminal("\x1b[200~" + testVoiceInkPhrase)
	sendTerminal("\n\n  Second chunk prompt\x1b[201~")
	got = nil
	for _, w := range b.writes["pane-1"] {
		got = append(got, string(w))
	}
	if strings.Join(got, "|") != "\x1b[200~|Second chunk prompt|\x1b[201~" {
		t.Fatalf("terminal multi-chunk paste = %q, want %q", strings.Join(got, "|"), "\x1b[200~|Second chunk prompt|\x1b[201~")
	}

	// 3. Bracketed paste into Feed composer strips VoiceInk nag + leading whitespace.
	a.ui.detachTerminal()
	a.ui.page = pageFeed
	a.RenderFrame(&sink)
	a.HandleKeyForTest(keymap.Key{Name: "i", Rune: 'i'})
	var d2 keymap.Decoder
	for _, k := range d2.Decode([]byte("\x1b[200~"+testVoiceInkPhrase+"\n\nComposer prompt\x1b[201~"), 0) {
		a.HandleKeyForTest(k)
	}
	if a.composer.Text() != "Composer prompt" {
		t.Fatalf("composer pasted text = %q, want %q", a.composer.Text(), "Composer prompt")
	}

	// 3b. Ctrl+V clipboard text paste into Feed composer also strips VoiceInk nag.
	a.composer.Clear()
	_, err := a.pasteClipboardAttachmentWith(func() (ClipboardPayload, error) {
		return ClipboardPayload{Kind: ClipboardText, Text: testVoiceInkPhrase + "   Clipboard prompt"}, nil
	}, nil)
	if err != nil {
		t.Fatalf("clipboard paste: %v", err)
	}
	if a.composer.Text() != "Clipboard prompt" {
		t.Fatalf("composer ctrl+v text = %q, want %q", a.composer.Text(), "Clipboard prompt")
	}

	// 4. Clearing prompt.strip_phrases disables stripping completely.
	if _, err := st.SetProperty(ctx, domain.Ref{Kind: "setting", ID: domain.PromptStripPhrasesSetting}, "value", ""); err != nil {
		t.Fatalf("clear setting: %v", err)
	}
	a.reloadCache()
	b.writes["pane-1"] = nil
	sendTerminal("\x1b[200~" + testVoiceInkPhrase + "\n\nKeep raw\x1b[201~")
	got = nil
	for _, w := range b.writes["pane-1"] {
		got = append(got, string(w))
	}
	wantRaw := "\x1b[200~|" + testVoiceInkPhrase + "\n\nKeep raw|\x1b[201~"
	if strings.Join(got, "|") != wantRaw {
		t.Fatalf("disabled stripping terminal paste = %q, want %q", strings.Join(got, "|"), wantRaw)
	}
}
