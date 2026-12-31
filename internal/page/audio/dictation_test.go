package audio

import (
	"testing"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
)

func TestDictationKeepsTheTextAndRouteThePersonChose(t *testing.T) {
	sp := DictationSpec(domain.DictationSession{Route: domain.DictationRouteFocused})
	if sp.KeysFirst {
		t.Fatal("DictationSpec must not set KeysFirst")
	}
	d := sp.New().(*DictationPage)
	want := func(when, text, route string) {
		t.Helper()
		if got := d.Facts(nil); got.EditText != text || got.Extra["route"] != route {
			t.Errorf("%s: %q to %s, want %q to %s", when, got.EditText, got.Extra["route"], text, route)
		}
	}

	d.Do(page.Column{Step: 1}, nil)
	want("l", "", domain.DictationRoutePane)
	d.Do(page.Column{Step: -1}, nil)
	d.Do(page.Column{Step: -1}, nil)
	want("h h", "", domain.DictationRouteBank)

	d.Do(page.DictationProgress{State: domain.DictationRecording}, nil)
	want("recording", "", domain.DictationRouteBank)
	d.Do(page.DictationTranscribed{Transcript: "hello"}, nil)
	want("transcribed", "hello", domain.DictationRouteBank)

	d.Do(page.Command{Name: "edit"}, nil)
	d.Do(page.Type{Rune: '!'}, nil)
	d.Do(page.Command{Name: "normal"}, nil)
	d.Do(page.DictationPaneChosen{PaneID: "p1", Title: "Worker"}, nil)
	want("pane picked", "hello!", domain.DictationRoutePane)
	d.Do(page.DictationProgress{State: domain.DictationFailed, Error: "no microphone"}, nil)
	want("failed", "hello!", domain.DictationRoutePane)

	// Newline readline edit (alt+enter) while editing submits and closes the dialog.
	d.Do(page.Command{Name: "edit"}, nil)
	eff := d.Do(page.Edit{Op: "newline"}, nil)
	if len(eff) != 2 {
		t.Fatalf("newline edit submit effects = %#v, want [Result, Close]", eff)
	}
	if sub, ok := eff[0].(page.Result).Value.(DictationSubmit); !ok || sub.Transcript != "hello!" {
		t.Fatalf("newline edit result = %#v, want DictationSubmit(hello!)", eff[0])
	}
}
