package keymap

import (
	"strings"
	"testing"
)

func TestCheckTermKeyAndWarnings(t *testing.T) {
	reserved := map[string]TermReservation{
		"super+w":      {Key: "super+w", Terminal: "macos", Action: "close window"},
		"super+c":      {Key: "super+c", Terminal: "ghostty", Action: "copy_to_clipboard:mixed"},
		"ctrl+super+f": {Key: "ctrl+super+f", Terminal: "ghostty", Action: "toggle_fullscreen"},
	}

	if res, ok := CheckTermKey("super+w", reserved); !ok || res.Terminal != "macos" || res.Action != "close window" {
		t.Fatalf("CheckTermKey(super+w) = (%+v, %v), want macos close window", res, ok)
	}
	if res, ok := CheckTermKey("cmd+c", reserved); !ok || res.Terminal != "ghostty" {
		t.Fatalf("CheckTermKey(cmd+c) = (%+v, %v), want ghostty match", res, ok)
	}
	if res, ok := CheckTermKey("ctrl+super+f", reserved); !ok || res.Action != "toggle_fullscreen" {
		t.Fatalf("CheckTermKey(ctrl+super+f) = (%+v, %v), want toggle_fullscreen", res, ok)
	}
	if res, ok := CheckTermKey("g super+w", reserved); !ok || res.Key != "super+w" {
		t.Fatalf("CheckTermKey(g super+w) = (%+v, %v), want chord token match", res, ok)
	}
	if _, ok := CheckTermKey("super+b", reserved); ok {
		t.Fatalf("CheckTermKey(super+b) unexpectedly matched")
	}
	if _, ok := CheckTermKey("super+w", nil); ok {
		t.Fatalf("CheckTermKey with nil reserved map must return false")
	}

	warn := TermKeyWarning("super+w", reserved)
	for _, want := range []string{"Warning:", "macos", "super+w", "close window"} {
		if !strings.Contains(warn, want) {
			t.Errorf("TermKeyWarning(super+w) = %q, want %q", warn, want)
		}
	}
	if got := TermKeyWarning("super+b", reserved); got != "" {
		t.Errorf("TermKeyWarning(super+b) = %q, want empty", got)
	}
	if got := TermKeyReason(reserved["super+w"]); got != "reserved by macos (close window)" {
		t.Errorf("TermKeyReason = %q", got)
	}

	live := ReservedTermKeys()
	if len(live) == 0 {
		t.Fatalf("ReservedTermKeys() returned empty map")
	}
	if _, ok := CheckTermKey("super+w", live); !ok {
		t.Errorf("expected ReservedTermKeys() to include super+w")
	}
}
