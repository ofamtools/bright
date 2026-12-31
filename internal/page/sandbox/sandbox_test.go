package sandbox

import (
	"iter"
	"slices"
	"strings"
	"testing"
	"time"

	"ofam.dev/mabuchii/internal/domain"
	"ofam.dev/mabuchii/internal/page"
	"ofam.dev/mabuchii/internal/page/cycles"
	"ofam.dev/mabuchii/internal/page/sandbox/audit"
	"ofam.dev/mabuchii/internal/page/sandbox/minormodes"
	"ofam.dev/mabuchii/internal/render"
	"ofam.dev/o-term/vt"
)

type fakeSnap struct {
	page.Snapshot
	bindings []domain.Record
	modes    []domain.Record
	schemas  []domain.NounSchema
	defaults map[string]domain.Builtin
	flags    map[string]bool
	search   string
	now      time.Time
}

func (f fakeSnap) Records(kind string) iter.Seq[domain.Record] {
	switch kind {
	case "binding":
		return slices.Values(f.bindings)
	case "mode":
		return slices.Values(f.modes)
	}
	return slices.Values([]domain.Record(nil))
}

func (f fakeSnap) Schemas() []domain.NounSchema { return f.schemas }
func (f fakeSnap) Search() string               { return f.search }
func (f fakeSnap) FilterMode(kind string) domain.FilterModeSpec {
	return domain.ResolveFilterMode(domain.ApplicableFilterModes(nil, kind), "")
}
func (f fakeSnap) Flag(name string, fallback bool) bool {
	if v, ok := f.flags[name]; ok {
		return v
	}
	return fallback
}
func (f fakeSnap) Release(string) (domain.Release, bool) { return domain.Release{}, false }
func (f fakeSnap) Members(string) []page.Choice          { return nil }
func (f fakeSnap) Default(ref domain.Ref) (domain.Builtin, bool) {
	if ref.Kind == "binding" {
		if d, ok := f.defaults[ref.ID]; ok {
			return d, true
		}
	}
	return domain.Builtin{}, false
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
	p.Do(StartCapture(), s)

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

	if f := p.Facts(s); f.Extra["capturing"] == "true" || f.Extra["mode"] != "browse" || f.Extra["keyboxGrid"] != "true" {
		t.Fatalf("expected sandbox New() to default to Key Boxes browse mode, got %+v", f.Extra)
	}

	p.Do(StartCapture(), s)
	if f := p.Facts(s); f.Extra["capturing"] != "true" {
		t.Fatalf("expected StartCapture to enter Capture mode, got %+v", f.Extra)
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
	p.Do(StartCapture(), s)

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
	p.Do(OpenView("capture"), s)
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
	if spec.KeysFirst {
		t.Fatalf("expected Spec().KeysFirst == false (browse keys live in minor.page.sandbox)")
	}
	if len(spec.Keys) != 0 {
		t.Fatalf("expected empty Spec().Keys (all browse keys live in minor.page.sandbox), got %+v", spec.Keys)
	}
	p := New()
	if got := p.Facts(fakeSnap{}).Guards["sandboxMode"]; got != "browse" {
		t.Fatalf("default Guards[sandboxMode] = %q, want browse", got)
	}
	if got := p.Facts(fakeSnap{}).Extra["keyboxGrid"]; got != "true" {
		t.Fatalf("default Extra[keyboxGrid] = %q, want true", got)
	}
	p.Do(OpenView("capture"), fakeSnap{})
	if got := p.Facts(fakeSnap{}).Guards["sandboxMode"]; got != "capture" {
		t.Fatalf("capture Guards[sandboxMode] = %q, want capture", got)
	}
	p.Do(OpenView("keyboxes"), fakeSnap{})
	if got := p.Facts(fakeSnap{}); got.Guards["sandboxMode"] != "browse" || got.Extra["keyboxGrid"] != "true" {
		t.Fatalf("OpenView(keyboxes) = %+v, want browse + keyboxGrid", got)
	}
	p.Do(OpenView("actions"), fakeSnap{})
	if p.activeView(fakeSnap{}) != 2 {
		t.Fatalf("OpenView(actions) view = %d, want 2", p.activeView(fakeSnap{}))
	}
	p.Do(OpenView("base"), fakeSnap{})
	if p.activeView(fakeSnap{}) != 3 {
		t.Fatalf("OpenView(base) view = %d, want 3", p.activeView(fakeSnap{}))
	}
	p.Do(OpenView("minor"), fakeSnap{})
	if p.activeView(fakeSnap{}) != 4 {
		t.Fatalf("OpenView(minor) view = %d, want 4", p.activeView(fakeSnap{}))
	}
	p.Do(StartCapture(), fakeSnap{})
	if got := p.Facts(fakeSnap{}).Guards["sandboxMode"]; got != "capture" {
		t.Fatalf("StartCapture Guards[sandboxMode] = %q, want capture", got)
	}
	p.Do(StopCapture(), fakeSnap{})
	if got := p.Facts(fakeSnap{}).Guards["sandboxMode"]; got != "browse" {
		t.Fatalf("browse Guards[sandboxMode] = %q, want browse", got)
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
	s := fakeSnap{
		bindings: []domain.Record{{
			Kind: "binding", ID: "b.used",
			Props: map[string]any{"key": "ctrl+w a", "mode": "normal", "action": "ui.help.open", "enabled": true},
		}},
		flags: map[string]bool{settingKeyboxGrid: false},
	}
	p := New()
	p.Do(page.Settle{W: 110, H: 28, Scrolloff: 2}, s)
	p.Do(OpenView("keyboxes"), s)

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

func TestKeyBoxesCardGridTabsFilters2DNavClickSearchAndOptOut(t *testing.T) {
	s := fakeSnap{
		bindings: []domain.Record{
			{Kind: "binding", ID: "b.j", Props: map[string]any{"key": "j", "mode": "normal", "action": "ui.motion", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "b.minor.a", Props: map[string]any{"key": "a", "mode": "minor.task", "action": "task.add", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "sandbox.normal.Fa", Props: map[string]any{"key": "F a", "mode": "normal", "action": "filter.all", "enabled": true, "builtin": false}},
		},
	}

	p := New()
	p.Do(page.Settle{W: 160, H: 36, Scrolloff: 2}, s)
	p.Do(StartCapture(), s)

	// Draw in Capture mode -> clickable sandbox_tab HitZones exist.
	sc := render.NewScreen(160, 36)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 160, H: 36}, Palette: pal, Live: true}, s)
	boxesTab, ok := sc.FindHit("page", "sandbox_tab", "boxes", 1)
	if !ok {
		t.Fatalf("expected clickable sandbox_tab 'boxes' HitZone")
	}

	// Clicking Key Boxes tab exits Capture mode and enters Key Boxes Card Grid.
	p.Do(page.Click{Kind: boxesTab.Kind, ID: boxesTab.ID, Index: boxesTab.Index}, s)
	f := p.Facts(s)
	if f.Extra["capturing"] != "" || f.Extra["keyboxGrid"] != "true" || f.Cursor.Size == 0 {
		t.Fatalf("expected active Key Boxes grid after tab click, got %+v", f)
	}

	// Render Key Boxes Card Grid -> modifier toggles, filter chips, color legend, full-alphabet cards, and pills have HitZones.
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 160, H: 36}, Palette: pal, Live: true}, s)
	txt := screenText(sc)
	for _, want := range []string{"Mod:", "CMD", "All Keys", "Open", "Minor-Only", "Prefixes", "Legend:", "Minor-only", "Used", "Warn", "Clash", "Global a–z A–Z", "Symbols", "Fn Keys"} {
		if !strings.Contains(txt, want) {
			t.Errorf("expected Key Boxes grid screen to contain %q", want)
		}
	}
	if _, ok := sc.FindHit("page", "sandbox_filter", "prefixes", 3); !ok {
		t.Errorf("expected clickable sandbox_filter 'prefixes' HitZone")
	}
	for i, id := range []string{"ctrl", "alt", "shift", "cmd"} {
		if _, ok := sc.FindHit("page", "sandbox_mod", id, i); !ok {
			t.Errorf("expected clickable sandbox_mod %q HitZone", id)
		}
	}

	// Clicking CMD modifier toggle switches keys to super+<k>; clicking again restores full a-z / A-Z.
	p.Do(page.Click{Kind: "sandbox_mod", ID: "cmd", Index: 3}, s)
	if got := p.Facts(s).Extra["selectedKey"]; !strings.HasPrefix(got, "super+") {
		t.Fatalf("expected selectedKey with CMD toggle to start with super+, got %q", got)
	}
	p.Do(page.Click{Kind: "sandbox_mod", ID: "cmd", Index: 3}, s)

	// 2D keyboard nav: horizontal l/h, vertical j/k, card jump JumpRoot.
	firstKey := p.Facts(s).Extra["selectedKey"]
	p.Do(page.Command{Name: "group_next"}, s)
	secondKey := p.Facts(s).Extra["selectedKey"]
	if secondKey == "" || secondKey == firstKey {
		t.Fatalf("expected group_next to step to next pill: first=%q second=%q", firstKey, secondKey)
	}
	p.Do(page.Command{Name: "grid_down"}, s)
	downKey := p.Facts(s).Extra["selectedKey"]
	if downKey == secondKey {
		t.Fatalf("expected grid_down to move vertically from %q", secondKey)
	}
	p.Do(page.JumpRoot{Delta: 1}, s)
	if jumpedKey := p.Facts(s).Extra["selectedKey"]; jumpedKey == downKey {
		t.Fatalf("expected JumpRoot to jump to next card from %q", downKey)
	}

	// Click "Prefixes" filter chip -> double-click pill "F b" emits Bound with exact chord "F b".
	p.Do(page.Click{Kind: "sandbox_filter", ID: "prefixes", Index: 3}, s)
	eff := p.Do(page.Click{Kind: "keybox_pill", ID: "F b", Double: true}, s)
	if len(eff) != 1 {
		t.Fatalf("expected 1 Bound effect on double-click of 'F b', got %+v", eff)
	}
	if b, ok := eff[0].(page.Bound); !ok || b.Action != BindAction || b.Args["key"] != "F b" {
		t.Fatalf("unexpected double-click bind effect: %+v", eff[0])
	}

	// Enter on focused pill also emits Bound.
	eff = p.Do(page.Command{Name: "bind"}, s)
	if b, ok := eff[0].(page.Bound); !ok || b.Args["key"] != "F b" {
		t.Fatalf("unexpected Enter bind effect: %+v", eff)
	}

	// Live / search filters cards & pills; Used filter allows u toggle / x unbind on custom "F a".
	p.Do(page.Click{Kind: "sandbox_filter", ID: "used", Index: 4}, s)
	sSearch := s
	sSearch.search = "filter.all"
	sSearch.flags = map[string]bool{settingConfirmDestructive: false}
	if got := p.Facts(sSearch).Extra["selectedKey"]; got != "F a" {
		t.Fatalf("expected search 'filter.all' to focus 'F a', got %q", got)
	}
	eff = p.Do(page.Command{Name: "unset_toggle"}, sSearch)
	if pt, ok := eff[0].(page.Patch); !ok || pt.Ref.ID != "sandbox.normal.Fa" {
		t.Fatalf("expected toggle Patch for sandbox.normal.Fa, got %+v", eff)
	}
	eff = p.Do(page.Command{Name: "clear"}, sSearch)
	if del, ok := eff[0].(page.Delete); !ok || del.Ref.ID != "sandbox.normal.Fa" {
		t.Fatalf("expected Delete for custom binding sandbox.normal.Fa, got %+v", eff)
	}

	// Mouse wheel scrolls cleanly.
	p.Do(page.Click{Kind: "sandbox_filter", ID: "all", Index: 5}, s)
	p.Do(page.Wheel{Delta: 4}, s)
	if vt := p.Facts(s).Cursor.ViewTop; vt == 0 {
		t.Errorf("expected wheel scroll to advance ViewTop in All Keys grid")
	}

	// Opt-out ui.sandbox_keybox_grid=false falls back to classic list mode.
	optOut := s
	optOut.flags = map[string]bool{settingKeyboxGrid: false}
	if optOutFacts := p.Facts(optOut); optOutFacts.Extra["keyboxGrid"] != "" {
		t.Fatalf("expected ui.sandbox_keybox_grid=false to disable grid mode, got %+v", optOutFacts.Extra)
	}
}

func TestBrowseLeavesPageSwitchingKeysAlone(t *testing.T) {
	for _, k := range Spec().Keys {
		if k.Name == "[" || k.Name == "]" {
			t.Errorf("%q is taken by the page: it switches pages everywhere", k.Name)
		}
	}
}

func TestBaseAndMinorViewsBindUnbindResetAndOptOut(t *testing.T) {
	s := fakeSnap{
		bindings: []domain.Record{
			{Kind: "binding", ID: "bind.motion.normal.down", Props: map[string]any{"key": "j", "mode": "normal", "action": "ui.motion", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "sandbox.normal.q", Props: map[string]any{"key": "q", "mode": "normal", "action": "ui.help.open", "enabled": true, "builtin": false}},
			{Kind: "binding", ID: "bind.file.open", Props: map[string]any{"key": "o", "mode": "minor.file", "action": "file.open", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "bind.image.open", Props: map[string]any{"key": "o", "mode": "minor.image", "action": "image.open", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "bind.task.run", Props: map[string]any{"key": "r", "mode": "minor.task", "action": "task.run", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "bind.pr.review", Props: map[string]any{"key": "r", "mode": "minor.pr", "action": "pr.review", "enabled": true, "builtin": true}},
		},
		schemas: []domain.NounSchema{
			{Kind: "file", MinorMode: "minor.file"},
			{Kind: "image", MinorMode: "minor.image", Also: []string{"file"}},
		},
		defaults: map[string]domain.Builtin{
			"bind.motion.normal.down": {ID: "bind.motion.normal.down", Key: "j", Mode: "normal", Action: "ui.motion"},
		},
	}

	p := New()
	p.Do(page.Settle{W: 110, H: 28, Scrolloff: 2}, s)
	p.Do(StopCapture(), s)

	// Opt-out setting limits tab cycling to 3 views (Capture, Boxes, Actions).
	optOut := s
	optOut.flags = map[string]bool{settingBaseAndOverlaps: false}
	if p.viewCount(optOut) != 3 || p.viewCount(s) != 5 {
		t.Fatalf("unexpected viewCount: optOut=%d default=%d", p.viewCount(optOut), p.viewCount(s))
	}

	// Switch to Base Bindings by Modifier (0 minor modes).
	p.Do(OpenView("base"), s)

	// Filter with search "q" -> focuses custom binding sandbox.normal.q.
	sSearch := s
	sSearch.search = "ui.help.open"
	sSearch.flags = map[string]bool{settingConfirmDestructive: false}
	p.Do(page.Settle{W: 110, H: 28, Scrolloff: 2}, sSearch)
	// b launches ui.sandbox.bind for key q.
	eff := p.Do(page.Command{Name: "rebind"}, sSearch)
	if b, ok := eff[0].(page.Bound); !ok || b.Action != BindAction || b.Args["key"] != "q" {
		t.Fatalf("expected Bound effect for key q, got %+v", eff)
	}
	// x deletes custom binding cleanly (direct when confirm opt-out is false).
	eff = p.Do(page.Command{Name: "clear"}, sSearch)
	if del, ok := eff[0].(page.Delete); !ok || del.Ref.ID != "sandbox.normal.q" {
		t.Fatalf("expected Delete effect for custom binding, got %+v", eff)
	}
	// R resets custom override cleanly (direct when confirm opt-out is false).
	eff = p.Do(page.Command{Name: "reset"}, sSearch)
	if del, ok := eff[0].(page.Delete); !ok || del.Ref.ID != "sandbox.normal.q" {
		t.Fatalf("expected Delete effect on reset of custom binding, got %+v", eff)
	}

	// Builtin binding -> x disables via Patch when confirm opt-out is false.
	sBuiltin := s
	sBuiltin.search = "ui.motion"
	sBuiltin.flags = map[string]bool{settingConfirmDestructive: false}
	p.Do(page.Settle{W: 110, H: 28, Scrolloff: 2}, sBuiltin)
	eff = p.Do(page.Command{Name: "clear"}, sBuiltin)
	if pt, ok := eff[0].(page.Patch); !ok || pt.Ref.ID != "bind.motion.normal.down" || pt.Props["enabled"] != false {
		t.Fatalf("expected Patch enabled=false for builtin binding, got %+v", eff)
	}
}

func TestConfirmDestructiveUnbindResetAndNoOpSkip(t *testing.T) {
	s := fakeSnap{
		bindings: []domain.Record{
			{Kind: "binding", ID: "sandbox.normal.a", Props: map[string]any{"key": "a", "mode": "normal", "action": "ui.help.open", "enabled": true, "builtin": false, "priority": 100}},
			{Kind: "binding", ID: "bind.task.add", Props: map[string]any{"key": "a", "mode": "minor.task", "action": "task.add", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "bind.pr.approve", Props: map[string]any{"key": "a", "mode": "minor.pr", "action": "pr.approve", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "bind.motion.down", Props: map[string]any{"key": "j", "mode": "normal", "action": "ui.motion", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "bind.disabled.k", Props: map[string]any{"key": "k", "mode": "normal", "action": "ui.up", "enabled": false, "builtin": true}},
		},
		defaults: map[string]domain.Builtin{
			"bind.motion.down": {ID: "bind.motion.down", Key: "j", Mode: "normal", Action: "ui.motion"},
			"bind.disabled.k":  {ID: "bind.disabled.k", Key: "k", Mode: "normal", Action: "ui.up"},
		},
	}

	p := New()
	p.Do(page.Settle{W: 140, H: 32, Scrolloff: 2}, s)

	// 1. x on custom 'a' with multiple matches emits Confirm naming Key, Mode, Action, and "1 of 3 bindings on \"a\"".
	p.Do(page.Click{Kind: "keybox_pill", ID: "a"}, s)
	eff := p.Do(page.Command{Name: "clear"}, s)
	if len(eff) != 1 {
		t.Fatalf("expected 1 Confirm effect for unbind, got %+v", eff)
	}
	cf, ok := eff[0].(page.Confirm)
	if !ok {
		t.Fatalf("expected page.Confirm for destructive unbind, got %T (%+v)", eff[0], eff[0])
	}
	for _, want := range []string{"a", "normal", "ui.help.open", `1 of 3 bindings on "a"`} {
		if !strings.Contains(cf.Body, want) {
			t.Errorf("expected unbind Confirm body to contain %q, got:\n%s", want, cf.Body)
		}
	}
	thenBound, ok := cf.Then.(page.Bound)
	if !ok || thenBound.Action != "ui.page.command" || thenBound.Args["command"] != "confirm_unbind" || thenBound.Args["arg"] != "sandbox.normal.a" {
		t.Fatalf("unexpected Confirm.Then for unbind: %+v", cf.Then)
	}
	// Executing the confirm callback executes the exact Delete + Status.
	ran := p.Do(page.Command{Name: thenBound.Args["command"].(string), Arg: thenBound.Args["arg"].(string)}, s)
	if del, ok := ran[0].(page.Delete); !ok || del.Ref.ID != "sandbox.normal.a" {
		t.Fatalf("expected Delete for sandbox.normal.a on confirm_unbind, got %+v", ran)
	}

	// 2. R on custom override 'a' emits Confirm and confirm_reset executes Delete.
	eff = p.Do(page.Command{Name: "reset"}, s)
	cfR, ok := eff[0].(page.Confirm)
	if !ok {
		t.Fatalf("expected page.Confirm for destructive reset, got %+v", eff)
	}
	thenR, ok := cfR.Then.(page.Bound)
	if !ok || thenR.Args["command"] != "confirm_reset" || thenR.Args["arg"] != "sandbox.normal.a" {
		t.Fatalf("unexpected Confirm.Then for reset: %+v", cfR.Then)
	}
	ran = p.Do(page.Command{Name: thenR.Args["command"].(string), Arg: thenR.Args["arg"].(string)}, s)
	if del, ok := ran[0].(page.Delete); !ok || del.Ref.ID != "sandbox.normal.a" {
		t.Fatalf("expected Delete for sandbox.normal.a on confirm_reset, got %+v", ran)
	}

	// 3. No-op skip: R on builtin 'j' already at default returns Status directly (no Confirm).
	p.Do(page.Click{Kind: "keybox_pill", ID: "j"}, s)
	eff = p.Do(page.Command{Name: "reset"}, s)
	if _, isConfirm := eff[0].(page.Confirm); isConfirm {
		t.Fatalf("expected no Confirm on already-default reset, got %+v", eff)
	}
	if st, ok := eff[0].(page.Status); !ok || !strings.Contains(st.Text, "already at builtin default") {
		t.Fatalf("expected already-at-default Status, got %+v", eff)
	}

	// 4. No-op skip: x on already-disabled builtin 'k' returns Status directly (no Confirm); R prompts Confirm and re-enables.
	p.Do(page.Click{Kind: "keybox_pill", ID: "k"}, s)
	eff = p.Do(page.Command{Name: "clear"}, s)
	if _, isConfirm := eff[0].(page.Confirm); isConfirm {
		t.Fatalf("expected no Confirm on already-disabled unbind, got %+v", eff)
	}
	eff = p.Do(page.Command{Name: "reset"}, s)
	cfK, ok := eff[0].(page.Confirm)
	if !ok {
		t.Fatalf("expected Confirm on resetting disabled builtin k, got %+v", eff)
	}
	thenK := cfK.Then.(page.Bound)
	ran = p.Do(page.Command{Name: thenK.Args["command"].(string), Arg: thenK.Args["arg"].(string)}, s)
	if pt, ok := ran[0].(page.Patch); !ok || pt.Ref.ID != "bind.disabled.k" || pt.Props["enabled"] != true {
		t.Fatalf("expected Patch enabled=true on confirm_reset for k, got %+v", ran)
	}

	// 5. No-op skip: x on open unbound key 'q' returns Status directly (no Confirm).
	p.Do(page.Click{Kind: "keybox_pill", ID: "q"}, s)
	eff = p.Do(page.Command{Name: "clear"}, s)
	if st, ok := eff[0].(page.Status); !ok || !strings.Contains(st.Text, "already unbound") {
		t.Fatalf("expected already-unbound Status without Confirm, got %+v", eff)
	}
}

func TestColorLegendClickToggleAndOptOut(t *testing.T) {
	s := fakeSnap{
		bindings: []domain.Record{
			{Kind: "binding", ID: "b.minor.a", Props: map[string]any{"key": "a", "mode": "minor.task", "action": "task.add", "enabled": true, "builtin": true}},
		},
	}

	p := New()
	p.Do(page.Settle{W: 160, H: 34, Scrolloff: 2}, s)

	sc := render.NewScreen(160, 34)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 160, H: 34}, Palette: pal, Live: true}, s)
	txt := screenText(sc)
	for _, want := range []string{"Legend:", "Open", "Minor-only", "Used", "Warn", "Clash"} {
		if !strings.Contains(txt, want) {
			t.Errorf("expected Key Boxes grid with ui.sandbox_color_legend=true to render %q", want)
		}
	}

	// Clicking a legend/filter pill activates Minor-Only; clicking it again toggles back to All Keys.
	eff := p.Do(page.Click{Kind: "sandbox_filter", ID: "minor", Index: 2}, s)
	if st, ok := eff[0].(page.Status); !ok || !strings.Contains(st.Text, "Minor-Only") {
		t.Fatalf("expected Minor-Only filter status, got %+v", eff)
	}
	eff = p.Do(page.Click{Kind: "sandbox_filter", ID: "minor", Index: 2}, s)
	if st, ok := eff[0].(page.Status); !ok || !strings.Contains(st.Text, "All Keys") {
		t.Fatalf("expected clicking active legend filter again to toggle back to All Keys, got %+v", eff)
	}

	// Opt-out ui.sandbox_color_legend=false hides the legend and draws the ─ divider instead.
	optOut := s
	optOut.flags = map[string]bool{settingColorLegend: false}
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 160, H: 34}, Palette: pal, Live: true}, optOut)
	offTxt := screenText(sc)
	if strings.Contains(offTxt, "Legend:") {
		t.Errorf("expected ui.sandbox_color_legend=false to hide Legend, got:\n%s", offTxt)
	}
	if !strings.Contains(offTxt, "────────") {
		t.Errorf("expected ui.sandbox_color_legend=false to fall back to ─ divider line")
	}
}

func TestMinorModesViewShowsPageMinorModesSectionAndBadges(t *testing.T) {
	s := fakeSnap{
		modes: []domain.Record{
			{Kind: "mode", ID: "minor.task", Props: map[string]any{"title": "Task Mode", "targetKind": "task", "enabled": true}},
			{Kind: "mode", ID: "minor.page.tasks", Props: map[string]any{"title": "Tasks Page Mode", "when": "page==tasks", "enabled": true}},
			{Kind: "mode", ID: "minor.page.feed", Props: map[string]any{"title": "Feed Page Mode", "when": "page==feed", "enabled": true}},
		},
		bindings: []domain.Record{
			{Kind: "binding", ID: "b.tasks.fold", Props: map[string]any{"key": "h", "mode": "minor.page.tasks", "action": "task.fold", "when": "page==tasks && tasksList==one && taskUnfolded==true && !dotFocused", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "b.tasks.back", Props: map[string]any{"key": "h", "mode": "minor.page.tasks", "action": "task.leave_list", "when": "page==tasks && tasksList==one && taskUnfolded!=true && !dotFocused", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "b.tasks.m", Props: map[string]any{"key": "m", "mode": "minor.page.tasks", "action": "task.hub_compose", "when": "page==tasks", "enabled": true, "builtin": true}},
			{Kind: "binding", ID: "b.feed.m", Props: map[string]any{"key": "m", "mode": "minor.page.feed", "action": "feed.pick_profile", "when": "page==feed && focusedKind==turn", "enabled": true, "builtin": true}},
		},
	}

	secs := minormodes.BuildSections(s, audit.LoadBindings(s))
	var pageSec *minormodes.Section
	for i := range secs {
		if secs[i].ID == "minor:pages" {
			pageSec = &secs[i]
			break
		}
	}
	if pageSec == nil {
		t.Fatalf("expected dedicated minor:pages section in Minor Modes view, got %+v", secs)
	}
	if pageSec.Clashes != 0 {
		t.Fatalf("expected 0 clashes in minor:pages (disjoint taskUnfolded guards), got %d", pageSec.Clashes)
	}
	if len(pageSec.Rows) != 2 {
		t.Fatalf("expected 2 minor.page.* rows in minor:pages, got %d", len(pageSec.Rows))
	}
	for _, r := range pageSec.Rows {
		if !strings.HasPrefix(r.Mode, "minor.page.") || !strings.Contains(r.Composed, "page-scoped") {
			t.Errorf("unexpected page minor mode row: %+v", r)
		}
	}
}

func TestFilterPrevClickableSimPillsAndLiveKeycapHints(t *testing.T) {
	baseBindings := []domain.Record{
		{Kind: "binding", ID: "bind.trait.tabs.next", Props: map[string]any{"key": "tab", "mode": "minor.trait.tabs", "action": "ui.subtab.cycle", "args": map[string]any{"delta": 1}, "enabled": true, "builtin": true, "priority": 40}},
		{Kind: "binding", ID: "bind.trait.tabs.prev", Props: map[string]any{"key": "backtab", "mode": "minor.trait.tabs", "action": "ui.subtab.cycle", "args": map[string]any{"delta": -1}, "enabled": true, "builtin": true, "priority": 40}},
		{Kind: "binding", ID: "bind.trait.views.next", Props: map[string]any{"key": "]", "mode": "minor.trait.views", "action": "ui.view.cycle", "args": map[string]any{"delta": 1}, "enabled": true, "builtin": true, "priority": 40}},
		{Kind: "binding", ID: "bind.trait.views.prev", Props: map[string]any{"key": "[", "mode": "minor.trait.views", "action": "ui.view.cycle", "args": map[string]any{"delta": -1}, "enabled": true, "builtin": true, "priority": 40}},
		{Kind: "binding", ID: "bind.sandbox.filter", Props: map[string]any{"key": "f", "mode": "minor.page.sandbox", "action": "ui.page.command", "args": map[string]any{"command": "filter_cycle"}, "enabled": true, "builtin": true, "priority": 50}},
		{Kind: "binding", ID: "bind.sandbox.sim_mode", Props: map[string]any{"key": "m", "mode": "minor.page.sandbox", "action": "ui.page.command", "args": map[string]any{"command": "sim_mode"}, "enabled": true, "builtin": true, "priority": 50}},
		{Kind: "binding", ID: "bind.sandbox.sim_page", Props: map[string]any{"key": "p", "mode": "minor.page.sandbox", "action": "ui.page.command", "args": map[string]any{"command": "sim_page"}, "enabled": true, "builtin": true, "priority": 50}},
		{Kind: "binding", ID: "bind.sandbox.sim_noun", Props: map[string]any{"key": "n", "mode": "minor.page.sandbox", "action": "ui.page.command", "args": map[string]any{"command": "sim_noun"}, "enabled": true, "builtin": true, "priority": 50}},
	}
	s := fakeSnap{bindings: baseBindings}

	// 1. Spec().Cycles exposes both Subtab and View under sandboxMode==browse and stays off during capture.
	spec := Spec()
	browseHolds := func(w string) bool { return w == "" || w == "sandboxMode==browse" }
	captureHolds := func(w string) bool { return w == "" }
	if next := cycles.Next(spec, cycles.Subtab, 1, browseHolds); next != (page.Command{Name: "view_next"}) {
		t.Fatalf("Subtab +1 = %+v, want view_next", next)
	}
	if prev := cycles.Next(spec, cycles.Subtab, -1, browseHolds); prev != (page.Command{Name: "view_prev"}) {
		t.Fatalf("Subtab -1 = %+v, want view_prev", prev)
	}
	if next := cycles.Next(spec, cycles.View, 1, browseHolds); next != (page.Command{Name: "filter_cycle"}) {
		t.Fatalf("View +1 = %+v, want filter_cycle", next)
	}
	if prev := cycles.Next(spec, cycles.View, -1, browseHolds); prev != (page.Command{Name: "filter_prev"}) {
		t.Fatalf("View -1 = %+v, want filter_prev", prev)
	}
	if got := cycles.Next(spec, cycles.Subtab, 1, captureHolds); got != nil {
		t.Fatalf("Subtab during capture must be nil, got %+v", got)
	}
	if got := cycles.Next(spec, cycles.View, 1, captureHolds); got != nil {
		t.Fatalf("View during capture must be nil, got %+v", got)
	}

	// 2. filter_cycle and filter_prev cycle forward and backward cleanly.
	p := New()
	p.Do(page.Settle{W: 160, H: 36, Scrolloff: 2}, s)
	eff := p.Do(page.Command{Name: "filter_cycle"}, s)
	if st, ok := eff[0].(page.Status); !ok || !strings.Contains(st.Text, "Open") {
		t.Fatalf("filter_cycle status = %+v, want Open", eff)
	}
	eff = p.Do(page.Command{Name: "filter_prev"}, s)
	if st, ok := eff[0].(page.Status); !ok || !strings.Contains(st.Text, "All Keys") {
		t.Fatalf("filter_prev status = %+v, want All Keys", eff)
	}
	eff = p.Do(page.Command{Name: "filter_prev"}, s)
	if st, ok := eff[0].(page.Status); !ok || !strings.Contains(st.Text, "Clashes") {
		t.Fatalf("filter_prev wrap status = %+v, want Clashes", eff)
	}
	p.Do(page.Command{Name: "filter_cycle"}, s) // back to All Keys

	// 3. Render shows live keycap hints on Tabs, Filters, and always-visible clickable Simulate pills.
	sc := render.NewScreen(160, 36)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 160, H: 36}, Palette: pal, Live: true}, s)
	txt := screenText(sc)
	for _, want := range []string{"⇧tab", "tab", "[m] Mode: all", "[p] Page", "[n] Noun"} {
		if !strings.Contains(txt, want) {
			t.Errorf("expected Key Boxes toolbars to render %q, got:\n%s", want, txt)
		}
	}
	modeHit, ok := sc.FindHit("page", "sandbox_sim", "mode", 0)
	if !ok {
		t.Fatalf("expected clickable sandbox_sim mode HitZone")
	}
	if _, ok := sc.FindHit("page", "sandbox_cycle", "view_next", 1); !ok {
		t.Errorf("expected clickable sandbox_cycle view_next keycap HitZone")
	}
	if _, ok := sc.FindHit("page", "sandbox_cycle", "filter_prev", -1); !ok {
		t.Errorf("expected clickable sandbox_cycle filter_prev keycap HitZone")
	}

	// Toolbar rows (y=1 tabs, y=2 filters) must never use exclusive pal.Focus.
	for y := 1; y <= 2; y++ {
		for x := range 160 {
			c := sc.CellAt(x, y)
			if c.FG == pal.Focus || c.BG == pal.Focus || c.BG == pal.FocusBg {
				t.Errorf("toolbar cell (%d,%d) must not use exclusive Focus color", x, y)
			}
		}
	}

	// 4. Clicking Mode pill cycles sim_mode (all -> normal) and updates the pill label.
	eff = p.Do(page.Click{Kind: modeHit.Kind, ID: modeHit.ID, Index: modeHit.Index}, s)
	if st, ok := eff[0].(page.Status); !ok || !strings.Contains(st.Text, "normal") {
		t.Fatalf("clicking mode pill status = %+v, want normal", eff)
	}
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 160, H: 36}, Palette: pal, Live: true}, s)
	if !strings.Contains(screenText(sc), "[m] Mode: normal") {
		t.Errorf("expected updated pill '[m] Mode: normal' after click")
	}

	// 5. Rebinding sim_mode to M updates the rendered keycap live.
	rebound := fakeSnap{bindings: append(slices.Clone(baseBindings), domain.Record{
		Kind: "binding", ID: "user.sandbox.sim_mode",
		Props: map[string]any{"key": "M", "mode": "minor.page.sandbox", "action": "ui.page.command", "args": map[string]any{"command": "sim_mode"}, "enabled": true, "builtin": false, "priority": 100},
	})}
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 160, H: 36}, Palette: pal, Live: true}, rebound)
	if !strings.Contains(screenText(sc), "[M] Mode: normal") {
		t.Errorf("expected rebound live keycap '[M] Mode: normal'")
	}

	// 6. Opt-out ui.chrome_key_hints=false hides keycap hints while keeping clickable Mode pill visible.
	off := s
	off.flags = map[string]bool{domain.ChromeKeyHintsSetting: false}
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 160, H: 36}, Palette: pal, Live: true}, off)
	offTxt := screenText(sc)
	for _, hidden := range []string{"⇧tab", "[m] Mode:", "[p] Page", "[n] Noun"} {
		if strings.Contains(offTxt, hidden) {
			t.Errorf("ui.chrome_key_hints=false must hide %q, got:\n%s", hidden, offTxt)
		}
	}
	if !strings.Contains(offTxt, "Mode: normal") {
		t.Errorf("ui.chrome_key_hints=false must keep clickable 'Mode: normal' pill visible")
	}
	if _, ok := sc.FindHit("page", "sandbox_sim", "mode", 0); !ok {
		t.Errorf("ui.chrome_key_hints=false must keep mode pill clickable")
	}
}

func TestSandboxKeyBoxesTermKeyInspectorAndOptOut(t *testing.T) {
	p := New()
	s := fakeSnap{}
	p.Do(page.Settle{W: 140, H: 32, Scrolloff: 2}, s)

	// Toggle CMD modifier so keys become super+a..super+z; focus super+w (always reserved in macOS baseline).
	p.Do(page.Click{Kind: "sandbox_mod", ID: "cmd"}, s)
	p.Do(page.Click{Kind: "keybox_pill", ID: "super+w"}, s)

	sc := render.NewScreen(140, 32)
	pal := render.DefaultPalette()
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 140, H: 32}, Palette: pal, Live: true}, s)
	txt := screenText(sc)
	for _, want := range []string{"super+w", "⚠", "reserves super+w"} {
		if !strings.Contains(txt, want) {
			t.Errorf("expected CMD Key Boxes inspector to contain %q, got:\n%s", want, txt)
		}
	}

	// Opt-out ui.bindings_termkey_warnings=false removes reservation warnings & glyphs.
	off := fakeSnap{flags: map[string]bool{domain.BindingsTermkeyWarningsSetting: false}}
	sc.BeginFrame(pal.Bg)
	p.Draw(page.Canvas{Screen: sc, Area: render.Rect{W: 140, H: 32}, Palette: pal, Live: true}, off)
	offTxt := screenText(sc)
	if strings.Contains(offTxt, "reserves super+w") || strings.Contains(offTxt, "⚠") {
		t.Errorf("expected ui.bindings_termkey_warnings=false to suppress terminal reservation annotations, got:\n%s", offTxt)
	}
}
