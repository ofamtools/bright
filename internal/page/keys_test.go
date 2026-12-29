package page

import "testing"

type fakeKeySnap struct {
	Snapshot
	keys      map[string]string
	modeKeys  map[string]string
	pageKeys  map[string]string
	muxLeader string
}

func (f fakeKeySnap) KeyFor(action string) string           { return f.keys[action] }
func (f fakeKeySnap) KeyForMode(action, mode string) string { return f.modeKeys[mode+":"+action] }
func (f fakeKeySnap) PageKey(pageID string) string          { return f.pageKeys[pageID] }
func (f fakeKeySnap) MuxLeader() string                     { return f.muxLeader }

func TestKeyLookupHelpersAndFormatKeyHint(t *testing.T) {
	if KeyFor(nil, "a") != "" || KeyForMode(nil, "a", "insert") != "" || PageKey(nil, "tasks") != "" || MuxLeader(nil) != "" {
		t.Fatal("nil snapshot must return empty strings")
	}
	s := fakeKeySnap{
		keys: map[string]string{"app.upgrade": "g U"},
		modeKeys: map[string]string{
			"insert:ui.filter_mode.cycle":   "ctrl+m",
			"normal:ui.filter_mode.cycle":   "ctrl+k",
			"insert:ui.search_style.toggle": "alt+/",
		},
		pageKeys:  map[string]string{"tasks": "g 3"},
		muxLeader: "ctrl+b",
	}
	if got := KeyFor(s, "app.upgrade"); got != "g U" {
		t.Fatalf("KeyFor = %q, want g U", got)
	}
	if got := KeyForMode(s, "ui.filter_mode.cycle", "insert"); got != "ctrl+m" {
		t.Fatalf("KeyForMode = %q, want ctrl+m", got)
	}
	if got := PageKey(s, "tasks"); got != "g 3" {
		t.Fatalf("PageKey = %q, want g 3", got)
	}
	if got := MuxLeader(s); got != "ctrl+b" {
		t.Fatalf("MuxLeader = %q, want ctrl+b", got)
	}
	if got := CompactKey("ctrl+m"); got != "^m" {
		t.Fatalf("CompactKey = %q, want ^m", got)
	}

	got := FormatKeyHint(s, " · ",
		KeyHint{Key: "enter", Label: "apply"},
		KeyHint{Action: "ui.filter_mode.cycle", Mode: "insert", Label: "mode"},
		KeyHint{Action: "ui.disabled.action", Mode: "insert", Label: "dead"},
		KeyHint{Action: "ui.filter_mode.cycle", Mode: "normal", Label: "pill", Compact: true},
		KeyHint{Label: "Readline"},
	)
	want := "enter apply · ctrl+m mode · ^k pill · Readline"
	if got != want {
		t.Fatalf("FormatKeyHint = %q, want %q", got, want)
	}
}
