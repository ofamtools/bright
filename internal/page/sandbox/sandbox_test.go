package sandbox

import (
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type fakeSnap struct {
	page.Snapshot
	bindings []domain.Record
	now      time.Time
}

func (f fakeSnap) Records(kind string) iter.Seq[domain.Record] {
	if kind == "binding" {
		return slices.Values(f.bindings)
	}
	return slices.Values([]domain.Record(nil))
}

func (f fakeSnap) Now() time.Time {
	if f.now.IsZero() {
		return time.Date(2026, 12, 24, 15, 4, 5, 123_000_000, time.UTC)
	}
	return f.now
}

func screenText(sc *render.Screen) string {
	w, h := sc.Size()
	var b strings.Builder
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := sc.CellAt(x, y)
			if c.Width == 0 {
				continue
			}
			if c.Rune == 0 {
				b.WriteByte(' ')
			} else {
				b.WriteRune(c.Rune)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func TestRecordKeyInspectsHexEscapedRuneMouseAndBindings(t *testing.T) {
	s := fakeSnap{
		bindings: []domain.Record{
			{
				Kind: "binding", ID: "live.detach.f14",
				Props: map[string]any{
					"key": "f14", "mode": "minor.pane.live", "action": "pane.detach",
					"when": "liveAttach", "enabled": true, "priority": 75,
				},
			},
			{
				Kind: "binding", ID: "user.f14.disabled",
				Props: map[string]any{
					"key": "f14", "mode": "normal", "action": "ui.help.open",
					"enabled": false, "priority": 100,
				},
			},
		},
	}

	p := New()
	p.Do(page.Settle{W: 110, H: 28, Scrolloff: 2}, s)

	// Record printable rune, mouse event, unknown CSI, and F14.
	p.Do(RecordKey(KeyEvent{Name: "a", Rune: 'a', Raw: []byte{'a'}}), s)
	p.Do(RecordKey(KeyEvent{
		Name: "mouse:left", Raw: []byte("\x1b[<20;13;5M"),
		IsMouse: true, MouseKind: "press", MouseBtn: 0, MouseX: 12, MouseY: 4,
		MouseCtrl: true, MouseShift: true,
	}), s)
	p.Do(RecordKey(KeyEvent{Name: "csi:99;9u", Raw: []byte("\x1b[99;9u")}), s)
	p.Do(RecordKey(KeyEvent{Name: "f14", Raw: []byte{0x1b, '[', '2', '6', '~'}}), s)

	// Reverse-chronological: F14 is newest at index 0.
	f := p.Facts(s)
	if f.Cursor.Size != 4 || f.Cursor.At != 0 || f.Extra["selectedKey"] != "f14" {
		t.Fatalf("unexpected facts after recording 4 keys: %+v", f)
	}

	sc := render.NewScreen(110, 28)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 110, H: 28}, Palette: pal, Live: true}, s)
	txt := screenText(sc)

	for _, want := range []string{
		"CAPTURE",
		"Live Key Inspector",
		"f14",
		"1b 5b 32 36 7e",
		`\x1b[26~`,
		"minor.pane.live",
		"pane.detach",
		"when: liveAttach",
		"[ON]",
		"[OFF]",
		"csi:99;9u",
		"mouse:left",
	} {
		if !strings.Contains(txt, want) {
			t.Errorf("expected screen to contain %q, got:\n%s", want, txt)
		}
	}

	// Verify decoded key name cell uses bold Cyan and Capture mode never uses pal.Focus.
	foundBoldCyanF14 := false
	for y := 0; y < 28; y++ {
		for x := 0; x < 110; x++ {
			c := sc.CellAt(x, y)
			if c.FG == pal.Focus || c.BG == pal.FocusBg {
				t.Errorf("Capture mode must not use exclusive Focus color at (%d,%d)", x, y)
			}
			if c.Rune == 'f' && c.FG == pal.Cyan && (c.Attrs&vt.AttrBold != 0) &&
				sc.CellAt(x+1, y).Rune == '1' && sc.CellAt(x+2, y).Rune == '4' {
				foundBoldCyanF14 = true
			}
		}
	}
	if !foundBoldCyanF14 {
		t.Errorf("expected decoded key name 'f14' rendered in bold Cyan")
	}

	// Browse down to mouse event and printable rune to verify inspector updates live.
	p.Do(StopCapture(), s)
	p.Do(page.Select{Index: 2}, s) // mouse:left
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 110, H: 28}, Palette: pal, Live: true}, s)
	mouseTxt := screenText(sc)
	if !strings.Contains(mouseTxt, "press · btn=left(0) · pos=(12,4) · mods=ctrl+shift") {
		t.Errorf("expected mouse metadata in inspector, got:\n%s", mouseTxt)
	}

	p.Do(page.Select{Index: 3}, s) // 'a'
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 110, H: 28}, Palette: pal, Live: true}, s)
	runeTxt := screenText(sc)
	if !strings.Contains(runeTxt, "Rune 'a' (U+0061)") {
		t.Errorf("expected printable rune metadata in inspector, got:\n%s", runeTxt)
	}
}

func TestCaptureExitDoubleEscAndCtrlG(t *testing.T) {
	s := fakeSnap{}
	p := New()

	if f := p.Facts(s); f.Extra["capturing"] != "true" {
		t.Fatalf("expected sandbox to start in Capture mode, got %+v", f.Extra)
	}

	// Single esc records esc and arms escPending, staying in Capture mode.
	p.Do(RecordKey(KeyEvent{Name: "esc", Raw: []byte{0x1b}}), s)
	if f := p.Facts(s); f.Extra["capturing"] != "true" || f.Extra["escPending"] != "true" || f.Cursor.Size != 1 {
		t.Fatalf("expected single esc to stay in capture with escPending=true, got %+v", f)
	}

	// Any other key cancels escPending.
	p.Do(RecordKey(KeyEvent{Name: "insert", Raw: []byte("\x1b[2~")}), s)
	if f := p.Facts(s); f.Extra["capturing"] != "true" || f.Extra["escPending"] != "" || f.Cursor.Size != 2 {
		t.Fatalf("expected non-esc key to clear escPending, got %+v", f)
	}

	// Double esc exits Capture mode cleanly without recording a duplicate esc.
	p.Do(RecordKey(KeyEvent{Name: "esc", Raw: []byte{0x1b}}), s)
	p.Do(RecordKey(KeyEvent{Name: "esc", Raw: []byte{0x1b}}), s)
	if f := p.Facts(s); f.Extra["capturing"] != "" || f.Extra["mode"] != "browse" || f.Cursor.Size != 3 {
		t.Fatalf("expected double esc to exit into browse mode with 3 entries, got %+v", f)
	}

	// Re-enter Capture mode and exit immediately with ctrl+g, keeping captured key at index 0.
	p.Do(StartCapture(), s)
	p.Do(RecordKey(KeyEvent{Name: "ctrl+shift+o", Raw: []byte("\x1b[79;6u")}), s)
	p.Do(RecordKey(KeyEvent{Name: "ctrl+g", Raw: []byte{0x07}}), s)
	f := p.Facts(s)
	if f.Extra["capturing"] != "" || f.Extra["mode"] != "browse" {
		t.Fatalf("expected ctrl+g to exit Capture mode, got %+v", f.Extra)
	}
	if f.Extra["selectedKey"] != "ctrl+shift+o" {
		t.Fatalf("expected ctrl+g exit to preserve last captured key at index 0, got %q", f.Extra["selectedKey"])
	}
}

func TestHistoryCappedAt100AndScrollable(t *testing.T) {
	s := fakeSnap{}
	p := New()
	p.Do(page.Settle{W: 100, H: 22, Scrolloff: 2}, s)

	for i := 0; i < 125; i++ {
		p.Do(RecordKey(KeyEvent{Name: "k" + string(rune('a'+(i%26))), Raw: []byte{byte(i)}}), s)
	}
	f := p.Facts(s)
	if f.Cursor.Size != maxHistory {
		t.Fatalf("expected history capped at %d, got %d", maxHistory, f.Cursor.Size)
	}

	p.Do(StopCapture(), s)
	p.Do(page.Select{Index: 40}, s)
	p.Do(page.Wheel{Delta: 5}, s)
	f = p.Facts(s)
	if f.Cursor.At != 45 {
		t.Fatalf("expected cursor at 45 after select+wheel, got %d", f.Cursor.At)
	}

	// Verify Browse mode renders focused row with exclusive Focus bar and scroll badge.
	sc := render.NewScreen(100, 22)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 100, H: 22}, Palette: pal, Live: true}, s)
	hasFocusBar := false
	for y := 0; y < 22; y++ {
		for x := 0; x < 100; x++ {
			c := sc.CellAt(x, y)
			if c.Rune == '▌' && c.FG == pal.Focus {
				hasFocusBar = true
			}
		}
	}
	if !hasFocusBar {
		t.Errorf("expected focused row in Browse mode to render exclusive pal.Focus bar")
	}
}

func TestEnterAndDoubleClickEmitBoundEffect(t *testing.T) {
	s := fakeSnap{}
	p := New()
	p.Do(StopCapture(), s)

	// Empty history returns error status.
	eff := p.Do(page.Command{Name: "bind"}, s)
	if len(eff) != 1 {
		t.Fatalf("expected 1 error status effect on empty history, got %+v", eff)
	}
	if st, ok := eff[0].(page.Status); !ok || !st.IsErr {
		t.Fatalf("expected error Status on empty bind, got %+v", eff[0])
	}

	// Record keys, navigate to alt+enter, press Enter -> page.Bound{Action: BindAction, Args: {"key": "alt+enter"}}.
	p.Do(StartCapture(), s)
	p.Do(RecordKey(KeyEvent{Name: "alt+enter", Raw: []byte{0x1b, '\r'}}), s)
	p.Do(RecordKey(KeyEvent{Name: "f15", Raw: []byte("\x1b[28~")}), s)
	p.Do(StopCapture(), s)
	p.Do(page.Select{Index: 1}, s)

	eff = p.Do(page.Command{Name: "bind"}, s)
	if len(eff) != 1 {
		t.Fatalf("expected 1 Bound effect, got %+v", eff)
	}
	bound, ok := eff[0].(page.Bound)
	if !ok || bound.Action != BindAction || bound.Args["key"] != "alt+enter" {
		t.Fatalf("unexpected bind effect: %+v", eff[0])
	}

	// Double-click on row 0 binds f15.
	eff = p.Do(page.Click{Kind: "row", Index: 0, Double: true}, s)
	if len(eff) != 1 {
		t.Fatalf("expected 1 Bound effect on double-click, got %+v", eff)
	}
	if b2, ok := eff[0].(page.Bound); !ok || b2.Args["key"] != "f15" {
		t.Fatalf("unexpected double-click effect: %+v", eff[0])
	}

	// Clear history empties list.
	p.Do(ClearHistory(), s)
	if f := p.Facts(s); f.Cursor.Size != 0 {
		t.Fatalf("expected empty history after clear, got %d", f.Cursor.Size)
	}
}

func TestSpecKeysAndFormattingHelpers(t *testing.T) {
	spec := Spec()
	if !spec.KeysFirst {
		t.Fatalf("expected Spec().KeysFirst == true")
	}
	wantKeys := map[string]string{
		"i":     "capture_start",
		"c":     "capture_start",
		"enter": "bind",
		"x":     "clear",
		"C":     "clear",
	}
	for _, k := range spec.Keys {
		if wantCmd, ok := wantKeys[k.Name]; ok {
			cmd, _ := k.Intent.(page.Command)
			if cmd.Name != wantCmd || k.When != "!capturing" {
				t.Errorf("key %q got cmd=%q when=%q, want cmd=%q when=!capturing", k.Name, cmd.Name, k.When, wantCmd)
			}
			delete(wantKeys, k.Name)
		}
	}
	if len(wantKeys) != 0 {
		t.Errorf("missing expected Spec().Keys: %+v", wantKeys)
	}

	if got := FormatHex([]byte{0x1b, 0x5b, 0x32, 0x36, 0x7e}); got != "1b 5b 32 36 7e" {
		t.Errorf("FormatHex = %q, want %q", got, "1b 5b 32 36 7e")
	}
	if got := FormatEscaped([]byte{0x1b, '[', '2', '6', '~'}); got != `\x1b[26~` {
		t.Errorf("FormatEscaped = %q, want %q", got, `\x1b[26~`)
	}
	if got := FormatEscaped([]byte{0x01, '\r', '\n', '\t', '\\'}); got != `\x01\r\n\t\\` {
		t.Errorf("FormatEscaped control bytes = %q", got)
	}
}

func TestBoxesAndActionsTakeTheMouseWithoutCapturedKeys(t *testing.T) {
	s := fakeSnap{bindings: []domain.Record{{
		Kind: "binding", ID: "b.used",
		Props: map[string]any{"key": "ctrl+w a", "mode": "normal", "action": "ui.help.open", "enabled": true},
	}}}
	p := New()
	p.Do(page.Settle{W: 110, H: 28, Scrolloff: 2}, s)
	p.Do(StopCapture(), s)
	p.Do(page.Command{Name: "view_next"}, s)

	p.Do(page.Wheel{Delta: 3}, s)
	if at := p.Facts(s).Cursor.At; at != 3 {
		t.Errorf("wheel in Key Boxes: cursor at %d, want 3", at)
	}
	p.Do(page.Click{Kind: "row", Index: 1}, s)
	if at := p.Facts(s).Cursor.At; at != 1 {
		t.Errorf("click in Key Boxes: cursor at %d, want 1", at)
	}

	// A free slot stands out, a used one steps back.
	sc := render.NewScreen(110, 28)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 110, H: 28}, Palette: pal, Live: true}, s)
	free, used := false, false
	for y := range 28 {
		for x := range 100 {
			var word strings.Builder
			for i := range 4 {
				word.WriteRune(sc.CellAt(x+i, y).Rune)
			}
			free = free || word.String() == "FREE" && sc.CellAt(x, y).FG == pal.Emerald
			used = used || word.String() == "USED" && sc.CellAt(x, y).FG == pal.Muted
		}
	}
	if !free || !used {
		t.Errorf("free slot in emerald: %v, used slot muted: %v\n%s", free, used, screenText(sc))
	}
}

func TestBrowseLeavesPageSwitchingKeysAlone(t *testing.T) {
	for _, k := range Spec().Keys {
		if k.Name == "[" || k.Name == "]" {
			t.Errorf("%q is taken by the page: it switches pages everywhere", k.Name)
		}
	}
}
